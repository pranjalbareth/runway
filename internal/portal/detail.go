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
package portal

import (
	"cmp"
	"net/http"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
	"github.com/pranjalbareth/runway/internal/plan"
)

// logTail is how many old lines a live log starts with.
const logTail = 200

// podView is what the page shows of a pod.
type podView struct {
	Name      string `json:"name"`
	Component string `json:"component,omitempty"`
	Phase     string `json:"phase"`
	Ready     bool   `json:"ready"`
	Restarts  int32  `json:"restarts"`
	// Problem is why a container is not running, for example "ImagePullBackOff".
	Problem string `json:"problem,omitempty"`
}

// usage is one line of the quota.
type usage struct {
	Name string `json:"name"`
	Used string `json:"used"`
	Hard string `json:"hard"`
	// Share is used divided by hard, for the bar.
	Share float64 `json:"share"`
}

// detail is everything the page of one environment shows at once.
type detail struct {
	Environment *runwayv1alpha1.Environment         `json:"environment"`
	Template    *runwayv1alpha1.EnvironmentTemplate `json:"template,omitempty"`
	Record      *runwayv1alpha1.EnvironmentRecord   `json:"record,omitempty"`
	Components  []plan.Component                    `json:"components"`
	Entry       string                              `json:"entry,omitempty"`
	Pods        []podView                           `json:"pods"`
	Quota       []usage                             `json:"quota"`
	// Private is why pods and quota are missing: only the owner may look
	// inside the namespace.
	Private string `json:"private,omitempty"`
	YAML    string `json:"yaml"`
}

func (s *Server) environment(c call) error {
	ctx := c.r.Context()
	env, err := c.environment()
	if err != nil {
		return err
	}
	d := detail{Environment: env, Components: []plan.Component{}, Pods: []podView{}, Quota: []usage{}, YAML: manifest(env, "Environment")}
	env.ManagedFields = nil

	rec := &runwayv1alpha1.EnvironmentRecord{}
	switch err := c.kube.Get(ctx, types.NamespacedName{Name: activity.RecordName(env)}, rec); {
	case err == nil:
		rec.ManagedFields = nil
		d.Record = rec
	case !apierrors.IsNotFound(err):
		return err
	}

	tmpl := &runwayv1alpha1.EnvironmentTemplate{}
	switch err := c.kube.Get(ctx, types.NamespacedName{Name: env.Spec.Template}, tmpl); {
	case err == nil:
		d.Template = tmpl
		// If this fails the environment's own condition says why.
		if p, err := plan.Resolve(env, tmpl); err == nil {
			d.Components, d.Entry = p.Components, p.Entry
		}
	case !apierrors.IsNotFound(err):
		return err
	}

	if env.Status.Namespace == "" {
		return c.reply(d)
	}
	err = d.lookInside(c)
	if apierrors.IsForbidden(err) {
		d.Private, err = "Only the owner can look inside this environment.", nil
	}
	if err != nil {
		return err
	}
	return c.reply(d)
}

// lookInside reads what is in the environment's namespace.
func (d *detail) lookInside(c call) error {
	ctx, in := c.r.Context(), client.InNamespace(d.Environment.Status.Namespace)
	var pods corev1.PodList
	if err := c.kube.List(ctx, &pods, in); err != nil {
		return err
	}
	for i := range pods.Items {
		d.Pods = append(d.Pods, viewPod(&pods.Items[i]))
	}
	slices.SortFunc(d.Pods, func(a, b podView) int { return cmp.Compare(a.Name, b.Name) })

	var quotas corev1.ResourceQuotaList
	if err := c.kube.List(ctx, &quotas, in); err != nil {
		return err
	}
	for _, q := range quotas.Items {
		for name, hard := range q.Status.Hard {
			used := q.Status.Used[name]
			u := usage{Name: string(name), Used: used.String(), Hard: hard.String()}
			if limit := hard.AsApproximateFloat64(); limit > 0 {
				u.Share = used.AsApproximateFloat64() / limit
			}
			d.Quota = append(d.Quota, u)
		}
	}
	slices.SortFunc(d.Quota, func(a, b usage) int { return cmp.Compare(a.Name, b.Name) })
	return nil
}

func viewPod(p *corev1.Pod) podView {
	v := podView{Name: p.Name, Component: p.Labels[runwayv1alpha1.LabelComponent], Phase: string(p.Status.Phase)}
	if p.DeletionTimestamp != nil {
		v.Phase = "Stopping"
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			v.Ready = c.Status == corev1.ConditionTrue
		}
	}
	for _, c := range p.Status.ContainerStatuses {
		v.Restarts += c.RestartCount
		if w := c.State.Waiting; w != nil && w.Reason != "ContainerCreating" {
			v.Problem = cmp.Or(w.Message, w.Reason)
		}
	}
	return v
}

// podLogs streams one pod's log until the browser goes away.
func (s *Server) podLogs(c call) error {
	env, err := c.environment()
	if err != nil {
		return err
	}
	tail := int64(logTail)
	stream, err := c.kube.Pods.Pods(env.NamespaceName()).
		GetLogs(c.r.PathValue("pod"), &corev1.PodLogOptions{Follow: true, TailLines: &tail}).Stream(c.r.Context())
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()
	c.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.w.Header().Set("Cache-Control", "no-store")
	c.w.Header().Set("X-Accel-Buffering", "no")
	out := http.NewResponseController(c.w)
	_ = out.Flush() // the page shows an empty log instead of waiting
	buf := make([]byte, 8<<10)
	for {
		n, err := stream.Read(buf)
		if n > 0 {
			if _, err := c.w.Write(buf[:n]); err != nil {
				return nil // the browser went away
			}
			_ = out.Flush()
		}
		if err != nil {
			return nil // the container ended, or the browser went away
		}
	}
}

// credentials are read only when somebody asks for them. The namespace's
// "edit" role decides who may.
func (s *Server) credentials(c call) error {
	env, err := c.environment()
	if err != nil {
		return err
	}
	name := c.r.PathValue("secret")
	// Only what the page offers, not any Secret somebody put there.
	if !slices.Contains([]string{plan.PostgresName, plan.BucketName, plan.QueueName, plan.TableName, plan.TopicName, plan.CloudAccessName}, name) {
		return problem{Status: http.StatusNotFound, Message: "There is no add-on with that name."}
	}
	secret := &corev1.Secret{}
	if err := c.kube.Get(c.r.Context(), types.NamespacedName{Namespace: env.NamespaceName(), Name: name}, secret); err != nil {
		return err
	}
	out := map[string]string{}
	for k, v := range secret.Data {
		out[k] = string(v)
	}
	return c.reply(out)
}

// eventView is one Kubernetes Event.
type eventView struct {
	Time    string `json:"time"`
	Type    string `json:"type"`
	Reason  string `json:"reason"`
	Object  string `json:"object"`
	Message string `json:"message"`
	Count   int32  `json:"count"`
}

func (s *Server) kubernetesEvents(c call) error {
	env, err := c.environment()
	if err != nil {
		return err
	}
	var events corev1.EventList
	if err := c.kube.List(c.r.Context(), &events, client.InNamespace(env.NamespaceName())); err != nil {
		return err
	}
	out := []eventView{}
	for _, e := range events.Items {
		at := e.LastTimestamp.Time
		if at.IsZero() {
			at = cmp.Or(e.EventTime.Time, e.CreationTimestamp.Time)
		}
		out = append(out, eventView{
			Time: at.UTC().Format("2006-01-02T15:04:05Z"), Type: e.Type, Reason: e.Reason,
			Object: e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name, Message: e.Message, Count: max(e.Count, 1),
		})
	}
	slices.SortFunc(out, func(a, b eventView) int { return cmp.Compare(b.Time, a.Time) })
	return c.reply(out)
}

// savedLogs are the container logs kept after an environment ended. They are
// in a Secret that only its owner and admins can read.
func (s *Server) savedLogs(c call) error {
	rec := &runwayv1alpha1.EnvironmentRecord{}
	if err := c.kube.Get(c.r.Context(), types.NamespacedName{Name: c.r.PathValue("name")}, rec); err != nil {
		return err
	}
	out := map[string]string{}
	if rec.Spec.LogsSecret == "" {
		return c.reply(out)
	}
	secret := &corev1.Secret{}
	err := c.kube.Get(c.r.Context(), types.NamespacedName{Namespace: rec.Spec.LogsNamespace, Name: rec.Spec.LogsSecret}, secret)
	if apierrors.IsForbidden(err) {
		return problem{Status: http.StatusForbidden, Message: "Only the owner and admins can read the saved container logs."}
	}
	if err != nil {
		return err
	}
	for key, text := range secret.Data {
		if component, ok := activity.ComponentOfLog(key); ok {
			out[component] = string(text)
		}
	}
	return c.reply(out)
}
