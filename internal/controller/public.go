/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/plan"
)

// This file gives an environment an address outside the cluster, and takes it
// away again.

// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;create;update;patch;delete

const (
	// DefaultPublicDomain resolves to this computer without any setup.
	DefaultPublicDomain = "runway.localhost"
	// DefaultPublicPort is where the local cluster listens.
	DefaultPublicPort = 8080
	// DefaultProxyNamespace is where Envoy Gateway runs its proxies.
	DefaultProxyNamespace = "envoy-gateway-system"
)

// PublicAccess says where public addresses live.
type PublicAccess struct {
	Domain string
	Port   int
	// ProxyNamespace is where the pods run that carry public traffic.
	ProxyNamespace string
}

func (a PublicAccess) withDefaults() PublicAccess {
	if a.Domain == "" {
		a.Domain = DefaultPublicDomain
	}
	if a.Port == 0 {
		a.Port = DefaultPublicPort
	}
	if a.ProxyNamespace == "" {
		a.ProxyNamespace = DefaultProxyNamespace
	}
	return a
}

func (a PublicAccess) hostname(env *runwayv1alpha1.Environment) string {
	return env.Name + "." + a.Domain
}

func (a PublicAccess) url(env *runwayv1alpha1.Environment) string {
	if a.Port == 80 {
		return "http://" + a.hostname(env)
	}
	return fmt.Sprintf("http://%s:%d", a.hostname(env), a.Port)
}

// ensurePublic opens or closes the environment to the outside. It returns
// whether everything about it is settled.
//
// Two locks have to open. The NetworkPolicy lets the gateway's pods reach the
// entry component, and the HTTPRoute tells the gateway to send it traffic.
func (r *EnvironmentReconciler) ensurePublic(ctx context.Context, f *findings, p *plan.Plan) (ready bool, err error) {
	env, access := f.env, r.Public.withDefaults()
	ns := env.NamespaceName()
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: plan.PublicPolicyName, Namespace: ns}}
	route := newUnstructured(httpRouteKind, ns, plan.PublicRouteName)

	if !p.PublicURL {
		env.Status.ExternalURL = ""
		if err := r.deleteOwned(ctx, env, policy); err != nil {
			return false, err
		}
		if r.Have.Gateway {
			return true, r.deleteOwned(ctx, env, route)
		}
		return true, nil
	}

	entry := p.EntryComponent()
	if err := r.ensure(ctx, f, policy, func() { mutatePublicPolicy(policy, env, entry, access, r.systemNamespace()) }); err != nil {
		return false, err
	}
	if err := r.ensure(ctx, f, route, func() { mutateRoute(route, access.hostname(env), entry, r.systemNamespace()) }); err != nil {
		return false, err
	}
	accepted, problem := routeAccepted(route)
	seen := &f.objects[len(f.objects)-1]
	seen.Starts, seen.Ready, seen.Problem = true, accepted, problem
	env.Status.ExternalURL = ""
	if accepted {
		env.Status.ExternalURL = access.url(env)
	}
	return accepted, nil
}

func (r *EnvironmentReconciler) deleteOwned(ctx context.Context, env *runwayv1alpha1.Environment, obj client.Object) error {
	if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(obj, env) {
		return nil
	}
	return client.IgnoreNotFound(r.Delete(ctx, obj))
}

// mutatePublicPolicy lets the gateway's pods, and nobody else, reach the
// entry component's port, and nothing else. Policies add up, so the one that
// keeps other environments out stays exactly as it is.
func mutatePublicPolicy(np *networkingv1.NetworkPolicy, env *runwayv1alpha1.Environment, entry plan.Component, access PublicAccess, gatewayNamespace string) {
	tcp, port := corev1.ProtocolTCP, intstr.FromInt32(entry.Port)
	np.Spec = networkingv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: componentLabels(env, entry.Name)},
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{{
			Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}},
			From: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: access.ProxyNamespace}},
				PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
					"gateway.envoyproxy.io/owning-gateway-name":      GatewayName,
					"gateway.envoyproxy.io/owning-gateway-namespace": gatewayNamespace,
				}},
			}},
		}},
	}
}

// mutateRoute writes the whole spec, with the values the API server would
// fill in, so that comparing it with what is stored finds no difference.
func mutateRoute(route *unstructured.Unstructured, hostname string, entry plan.Component, gatewayNamespace string) {
	route.Object["spec"] = map[string]any{
		"parentRefs": []any{map[string]any{
			"group": gatewayKind.Group, fieldKind: gatewayKind.Kind, fieldName: GatewayName, "namespace": gatewayNamespace,
		}},
		"hostnames": []any{hostname},
		"rules": []any{map[string]any{
			"matches":     []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/"}}},
			"backendRefs": []any{map[string]any{"group": "", fieldKind: "Service", fieldName: entry.Name, "port": int64(entry.Port), "weight": int64(1)}},
		}},
	}
}

// routeAccepted reports whether the Gateway has taken the route as it is now.
func routeAccepted(route *unstructured.Unstructured) (accepted bool, problem string) {
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	for _, item := range parents {
		parent, _ := item.(map[string]any)
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		status, _, message, generation := findCondition(conditions, "Accepted")
		if generation != route.GetGeneration() {
			continue // about an older version of the route
		}
		if status == stateTrue {
			return true, ""
		}
		problem = "the gateway refused it: " + message
	}
	return false, problem
}
