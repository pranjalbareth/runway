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
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
)

// settingsOf picks the settings of an object that belong in the activity log.
//
// The log is readable by everyone, so this is also where secrets are kept out
// of it: for a variable it gives the name and where the value comes from, and
// for a Secret only the names of its keys.
func settingsOf(obj client.Object) map[string]string {
	switch o := obj.(type) {
	case *corev1.ResourceQuota:
		return map[string]string{
			activity.SettingCPU:    o.Spec.Hard.Name(corev1.ResourceLimitsCPU, "").String(),
			activity.SettingMemory: o.Spec.Hard.Name(corev1.ResourceLimitsMemory, "").String(),
			activity.SettingPods:   o.Spec.Hard.Pods().String(),
		}
	case *corev1.LimitRange:
		if len(o.Spec.Limits) > 0 {
			return map[string]string{
				activity.SettingCPU:    o.Spec.Limits[0].Default.Cpu().String(),
				activity.SettingMemory: o.Spec.Limits[0].Default.Memory().String(),
			}
		}
	case *networkingv1.NetworkPolicy:
		return map[string]string{activity.SettingAllows: allowedBy(o)}
	case *rbacv1.RoleBinding:
		out := map[string]string{activity.SettingRole: o.RoleRef.Name}
		if len(o.Subjects) > 0 {
			out[activity.SettingUser] = o.Subjects[0].Name
		}
		return out
	case *appsv1.Deployment:
		return deploymentSettings(o)
	case *corev1.Service:
		if len(o.Spec.Ports) > 0 {
			return map[string]string{activity.SettingPort: fmt.Sprint(o.Spec.Ports[0].Port)}
		}
	case *corev1.Namespace:
		if o.Labels[runwayv1alpha1.LabelPublic] != "" {
			return map[string]string{activity.SettingPublic: "allowed"}
		}
	case *unstructured.Unstructured:
		return unstructuredSettings(o)
	case *corev1.Secret:
		return map[string]string{activity.SettingKeys: strings.Join(slices.Sorted(maps.Keys(o.Data)), ", ")}
	}
	return map[string]string{}
}

func unstructuredSettings(u *unstructured.Unstructured) map[string]string {
	if u.GetKind() == httpRouteKind.Kind {
		hostnames, _, _ := unstructured.NestedStringSlice(u.Object, "spec", "hostnames")
		out := map[string]string{activity.SettingHostname: strings.Join(hostnames, ", ")}
		rules, _, _ := unstructured.NestedSlice(u.Object, "spec", "rules")
		for _, rule := range rules {
			backends, _, _ := unstructured.NestedSlice(rule.(map[string]any), "backendRefs")
			for _, b := range backends {
				to := b.(map[string]any)
				out[activity.SettingTo] = fmt.Sprintf("%v on port %v", to[fieldName], to["port"])
			}
		}
		return out
	}
	// An add-on object: every simple setting it has.
	out := map[string]string{}
	spec, _, _ := unstructured.NestedMap(u.Object, "spec")
	for k, v := range spec {
		switch v := v.(type) {
		case string:
			out[k] = v
		case bool:
			out[k] = fmt.Sprint(v)
		}
	}
	for a, o := range addonObjects {
		if o.gvk.Kind == u.GetKind() {
			out[activity.SettingAddon] = string(a)
		}
	}
	return out
}

func deploymentSettings(d *appsv1.Deployment) map[string]string {
	out := map[string]string{}
	if d.Spec.Replicas != nil {
		out[activity.SettingReplicas] = fmt.Sprint(*d.Spec.Replicas)
	}
	if len(d.Spec.Template.Spec.Containers) == 0 {
		return out
	}
	c := d.Spec.Template.Spec.Containers[0]
	out[activity.SettingImage] = c.Image
	out[activity.SettingCPU] = c.Resources.Limits.Cpu().String()
	out[activity.SettingMemory] = c.Resources.Limits.Memory().String()
	if len(c.Ports) > 0 {
		out[activity.SettingPort] = fmt.Sprint(c.Ports[0].ContainerPort)
	}
	vars := make([]string, 0, len(c.Env))
	for _, v := range c.Env {
		if v.ValueFrom != nil && v.ValueFrom.SecretKeyRef != nil {
			vars = append(vars, fmt.Sprintf("%s (from Secret %s)", v.Name, v.ValueFrom.SecretKeyRef.Name))
		} else {
			vars = append(vars, v.Name+" (plain)")
		}
	}
	out[activity.SettingEnv] = strings.Join(vars, ", ")
	return out
}

func allowedBy(np *networkingv1.NetworkPolicy) string {
	var from []string
	for _, rule := range np.Spec.Ingress {
		for _, peer := range rule.From {
			who := "pods in the same environment"
			if peer.NamespaceSelector != nil {
				who = "the public gateway"
			}
			for _, port := range rule.Ports {
				if port.Port != nil {
					who += " on port " + port.Port.String()
				}
			}
			from = append(from, who)
		}
	}
	if len(from) == 0 {
		return "nobody"
	}
	return strings.Join(from, " and ")
}

// podProblem says in plain words why a pod does not start, or "".
func podProblem(pod *corev1.Pod) string {
	for _, s := range pod.Status.ContainerStatuses {
		if s.State.Waiting == nil {
			continue
		}
		switch s.State.Waiting.Reason {
		case "ImagePullBackOff", "ErrImagePull", "InvalidImageName":
			return fmt.Sprintf("the image %q could not be downloaded", s.Image)
		case "CrashLoopBackOff":
			return "the program starts and then stops again; its logs say why"
		case "CreateContainerError", "RunContainerError":
			return "the container could not be started: " + s.State.Waiting.Message
		}
	}
	return ""
}
