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
	"fmt"
	"maps"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/plan"
)

// This file only describes what each object should look like. Every function
// fills in an object in place and is safe to run on every reconcile.

const (
	objectName      = "runway"
	containerName   = "app"
	ownerEditRole   = "edit"
	managedByLabel  = "app.kubernetes.io/managed-by"
	managedByRunway = "runway"
)

func labelsFor(env *runwayv1alpha1.Environment) map[string]string {
	return map[string]string{
		managedByLabel:                  managedByRunway,
		runwayv1alpha1.LabelEnvironment: env.Name,
	}
}

func addLabels(obj metav1.Object, env *runwayv1alpha1.Environment) {
	obj.SetLabels(withLabels(obj.GetLabels(), labelsFor(env)))
}

// withLabels adds labels to a map that may be nil.
func withLabels(labels, extra map[string]string) map[string]string {
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, extra)
	return labels
}

// urlFor is the in-cluster address of the entry component's Service.
func urlFor(env *runwayv1alpha1.Environment, p *plan.Plan) string {
	entry := p.EntryComponent()
	return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", entry.Name, env.NamespaceName(), entry.Port)
}

// mutateNamespace marks namespaces the Gateway may accept a route from.
func mutateNamespace(ns *corev1.Namespace, public bool) {
	if public {
		ns.Labels = withLabels(ns.Labels, map[string]string{runwayv1alpha1.LabelPublic: "true"})
	} else {
		delete(ns.Labels, runwayv1alpha1.LabelPublic)
	}
}

func mutateQuota(q *corev1.ResourceQuota, size runwayv1alpha1.TemplateSize) {
	q.Spec.Hard = corev1.ResourceList{
		corev1.ResourceRequestsCPU:    size.CPU,
		corev1.ResourceRequestsMemory: size.Memory,
		corev1.ResourceLimitsCPU:      size.CPU,
		corev1.ResourceLimitsMemory:   size.Memory,
		corev1.ResourcePods:           *resource.NewQuantity(int64(size.Pods), resource.DecimalSI),
	}
}

// mutateLimitRange gives every container a default request and limit of
// (size / max pods). Without it, pods that set no resources are rejected by
// the ResourceQuota.
func mutateLimitRange(lr *corev1.LimitRange, size runwayv1alpha1.TemplateSize) {
	perContainer := perPod(size)
	lr.Spec.Limits = []corev1.LimitRangeItem{{
		Type:           corev1.LimitTypeContainer,
		Default:        perContainer,
		DefaultRequest: perContainer,
	}}
}

const mebibyte = 1 << 20

// perPod is the equal share of the size that each pod gets.
func perPod(size runwayv1alpha1.TemplateSize) corev1.ResourceList {
	pods := int64(size.Pods)
	memory := size.Memory.Value() / pods
	if memory > mebibyte { // whole MiB, so that people can read it
		memory -= memory % mebibyte
	}
	return corev1.ResourceList{
		corev1.ResourceCPU:    *resource.NewMilliQuantity(size.CPU.MilliValue()/pods, resource.DecimalSI),
		corev1.ResourceMemory: *resource.NewQuantity(memory, resource.BinarySI),
	}
}

// mutateNetworkPolicy denies all ingress except from pods in the same namespace.
func mutateNetworkPolicy(np *networkingv1.NetworkPolicy) {
	np.Spec = networkingv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{},
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{{
			From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
		}},
	}
}

// mutateRoleBinding gives the owner the built-in "edit" role in the namespace.
func mutateRoleBinding(rb *rbacv1.RoleBinding, env *runwayv1alpha1.Environment) {
	rb.RoleRef = rbacv1.RoleRef{
		APIGroup: rbacv1.GroupName,
		Kind:     "ClusterRole",
		Name:     ownerEditRole,
	}
	rb.Subjects = []rbacv1.Subject{{
		APIGroup: rbacv1.GroupName,
		Kind:     rbacv1.UserKind,
		Name:     env.Spec.Owner,
	}}
}

// componentLabels select the pods of one component. A Deployment's selector
// cannot be changed later, so these must never depend on anything that can.
func componentLabels(env *runwayv1alpha1.Environment, component string) map[string]string {
	return map[string]string{
		runwayv1alpha1.LabelEnvironment: env.Name,
		runwayv1alpha1.LabelComponent:   component,
	}
}

func mutateDeployment(d *appsv1.Deployment, env *runwayv1alpha1.Environment, comp plan.Component, share corev1.ResourceList, addons addonState) {
	labels := componentLabels(env, comp.Name)
	d.Labels = withLabels(d.Labels, labels)
	d.Spec.Replicas = &comp.Replicas
	d.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
	// Replace pods one by one without starting extra ones first. A size may
	// be exactly full, and then an extra pod would be refused by the quota
	// and the rollout would hang.
	one, zero := intstr.FromInt32(1), intstr.FromInt32(0)
	d.Spec.Strategy = appsv1.DeploymentStrategy{
		Type:          appsv1.RollingUpdateDeploymentStrategyType,
		RollingUpdate: &appsv1.RollingUpdateDeployment{MaxUnavailable: &one, MaxSurge: &zero},
	}
	// A program that crashes at once still runs for a moment. Do not call that up.
	d.Spec.MinReadySeconds = 5
	d.Spec.Template.Labels = withLabels(labelsFor(env), labels)
	delete(d.Spec.Template.Annotations, AnnotationCredentials)
	if addons.credentials != "" {
		d.Spec.Template.Annotations = withLabels(d.Spec.Template.Annotations, map[string]string{AnnotationCredentials: addons.credentials})
	}

	// Edit the first container in place so that fields the API server
	// defaulted are kept and the update is a no-op when nothing changed.
	if len(d.Spec.Template.Spec.Containers) == 0 {
		d.Spec.Template.Spec.Containers = []corev1.Container{{}}
	}
	c := &d.Spec.Template.Spec.Containers[0]
	c.Name = containerName
	c.Image = comp.Image
	c.Command = comp.Command
	c.Args = comp.Args
	c.Env = containerEnv(comp, addons.env)
	// The LimitRange would give the same amount, but only to new pods.
	// Writing it here makes a change of size reach the running ones.
	c.Resources = corev1.ResourceRequirements{Requests: share, Limits: share}
	if len(c.Ports) == 0 {
		c.Ports = []corev1.ContainerPort{{}}
	}
	c.Ports[0].ContainerPort = comp.Port
	c.Ports[0].Protocol = corev1.ProtocolTCP
	c.ReadinessProbe = nil
	if comp.MustListen {
		// Every field is set, defaults too, or each reconcile would see a change.
		c.ReadinessProbe = &corev1.Probe{
			ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(comp.Port)}},
			PeriodSeconds: 5, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3,
		}
	}
}

// containerEnv puts the add-ons' variables first: a template may refer to them
// in its own, as $(POSTGRES_HOST), and that only works for earlier ones.
func containerEnv(comp plan.Component, addons []corev1.EnvVar) []corev1.EnvVar {
	out := make([]corev1.EnvVar, 0, len(comp.Env)+len(addons))
	out = append(out, addons...)
	for _, v := range comp.Env {
		out = append(out, corev1.EnvVar{Name: v.Name, Value: v.Value})
	}
	return out
}

func mutateService(s *corev1.Service, env *runwayv1alpha1.Environment, comp plan.Component) {
	labels := componentLabels(env, comp.Name)
	s.Labels = withLabels(s.Labels, labels)
	s.Spec.Selector = labels
	if len(s.Spec.Ports) == 0 {
		s.Spec.Ports = []corev1.ServicePort{{}}
	}
	p := &s.Spec.Ports[0]
	p.Port = comp.Port
	p.TargetPort = intstr.FromInt32(comp.Port)
	p.Protocol = corev1.ProtocolTCP
}
