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
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
)

// This file connects the activity log (internal/activity, which only
// compares) to the cluster: it loads and stores the record, and saves
// container logs before they disappear.

const (
	// DefaultSystemNamespace is where Runway itself runs.
	DefaultSystemNamespace = "runway-system"

	fingerprintKey = "fingerprint-key"

	savedLogLines = 200
	savedLogBytes = 64 * 1024
	// readLogTimeout keeps a pod that does not answer from holding up deletion.
	readLogTimeout = 10 * time.Second
	// deleteRequestWindow is how long before the deletion a "delete requested"
	// stamp may be. An older one belongs to a delete that did not happen.
	deleteRequestWindow = time.Minute
)

// LogReader reads the end of a container's log.
type LogReader interface {
	Tail(ctx context.Context, namespace, pod string, lines int64) ([]byte, error)
}

// PodLogs reads logs through the API server.
type PodLogs struct {
	Clientset kubernetes.Interface
}

// Tail implements LogReader.
func (p PodLogs) Tail(ctx context.Context, namespace, pod string, lines int64) ([]byte, error) {
	limit := int64(1 << 20)
	stream, err := p.Clientset.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{
		Container: containerName, TailLines: &lines, LimitBytes: &limit,
	}).Stream(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	return io.ReadAll(stream)
}

// openLog loads the Environment's record, or starts one. The record exists
// before anything is provisioned, so nothing can be created unrecorded.
func (r *EnvironmentReconciler) openLog(ctx context.Context, env *runwayv1alpha1.Environment) (*activity.Log, activity.Fingerprinter, error) {
	now := r.Clock.Now()
	rec := &runwayv1alpha1.EnvironmentRecord{}
	var log *activity.Log
	err := r.live().Get(ctx, types.NamespacedName{Name: activity.RecordName(env)}, rec)
	switch {
	case err == nil:
		log = activity.Open(rec, now)
	case apierrors.IsNotFound(err):
		started := activity.Start(env, now)
		if err := r.Create(ctx, started.Record); err != nil {
			return nil, activity.Fingerprinter{}, fmt.Errorf("starting the activity log: %w", err)
		}
		r.publish(ctx, env, started.New)
		log = activity.Open(started.Record, now)
	default:
		return nil, activity.Fingerprinter{}, err
	}
	private, err := r.privateSecret(ctx, log.Record)
	if err != nil {
		return nil, activity.Fingerprinter{}, err
	}
	return log, activity.Fingerprinter{Key: private.Data[fingerprintKey]}, nil
}

// saveLog stores what was added to the log, then tells the same story as
// Kubernetes Events and as one JSON log line per entry. Storing comes first:
// the record is the truth and the other two are copies. The update carries
// the version we read, so if the record moved on meanwhile this fails and the
// next reconcile compares again; an entry is never written twice.
func (r *EnvironmentReconciler) saveLog(ctx context.Context, env *runwayv1alpha1.Environment, before *runwayv1alpha1.EnvironmentRecord, log *activity.Log) error {
	if equality.Semantic.DeepEqual(before.Spec, log.Record.Spec) {
		return nil
	}
	if err := r.Update(ctx, log.Record); err != nil {
		return fmt.Errorf("saving the activity log: %w", err)
	}
	r.publish(ctx, env, log.New)
	log.New = nil
	return nil
}

func (r *EnvironmentReconciler) publish(ctx context.Context, env *runwayv1alpha1.Environment, entries []runwayv1alpha1.LogEntry) {
	for _, e := range entries {
		logf.FromContext(ctx).Info("Activity", "id", e.ID, "actor", e.Actor, "action", e.Action,
			"kind", e.Object.Kind, "object", e.Object.Name, "objectNamespace", e.Object.Namespace,
			"backend", e.Backend, "result", e.Result, "reason", e.Reason, "message", e.Message, "duration", e.Duration)
		eventType := corev1.EventTypeNormal
		if e.Result != "Succeeded" {
			eventType = corev1.EventTypeWarning
		}
		// The related object also keeps Kubernetes from folding "Created
		// Service" and "Created Deployment" into one event.
		related := &corev1.ObjectReference{Kind: e.Object.Kind, Name: e.Object.Name, Namespace: e.Object.Namespace}
		r.Recorder.Eventf(env, related, eventType, string(e.Action), "Reconcile", "%s", e.Message)
	}
}

// privateSecret holds what belongs to a record but must not be readable by
// everyone: the key behind the fingerprints and, later, the container logs.
// It lives next to Runway, not in the environment's namespace, because it has
// to outlive that namespace. It is owned by the record and goes with it.
func (r *EnvironmentReconciler) privateSecret(ctx context.Context, rec *runwayv1alpha1.EnvironmentRecord) (*corev1.Secret, error) {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: rec.Name, Namespace: r.systemNamespace()}}
	err := r.live().Get(ctx, client.ObjectKeyFromObject(secret), secret)
	if err == nil && len(secret.Data[fingerprintKey]) > 0 {
		return secret, nil
	}
	if client.IgnoreNotFound(err) != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	secret = &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: rec.Name, Namespace: r.systemNamespace(),
			Labels: map[string]string{managedByLabel: managedByRunway, runwayv1alpha1.LabelRecord: rec.Name},
		},
		Data: map[string][]byte{fingerprintKey: key},
	}
	if err := controllerutil.SetControllerReference(rec, secret, r.Scheme); err != nil {
		return nil, err
	}
	if err := r.Create(ctx, secret); err != nil {
		return nil, fmt.Errorf("creating the record's private Secret: %w", err)
	}
	return secret, nil
}

// endedBy works out how the Environment ended and who asked for it.
func endedBy(env *runwayv1alpha1.Environment) (outcome, by string) {
	for _, c := range env.Status.Conditions {
		if c.Type == runwayv1alpha1.ConditionReady && c.Reason == runwayv1alpha1.ReasonExpired {
			return runwayv1alpha1.OutcomeExpired, runwayv1alpha1.ActorRunway
		}
	}
	at, user, ok := strings.Cut(env.Annotations[runwayv1alpha1.AnnotationDeleteRequestedBy], " ")
	if requested, err := time.Parse(time.RFC3339, at); ok && err == nil {
		if gap := env.DeletionTimestamp.Sub(requested); gap > -deleteRequestWindow && gap < deleteRequestWindow {
			return runwayv1alpha1.OutcomeDeleted, user
		}
	}
	return runwayv1alpha1.OutcomeDeleted, runwayv1alpha1.ActorUnknown
}

// saveContainerLogs copies the end of each component's log before its pods
// are deleted. Programs can print anything, so the copy goes into the private
// Secret and passwords Runway generated are masked. A log that cannot be read
// is noted and skipped: it must never keep an environment from going away.
func (r *EnvironmentReconciler) saveContainerLogs(ctx context.Context, env *runwayv1alpha1.Environment, log *activity.Log) error {
	if log.Record.Spec.LogsSecret != "" || r.Logs == nil {
		return nil
	}
	secret, err := r.privateSecret(ctx, log.Record)
	if err != nil {
		return err
	}
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(env.NamespaceName()),
		client.MatchingLabels{runwayv1alpha1.LabelEnvironment: env.Name}); err != nil {
		return err
	}
	hidden := r.generatedPasswords(ctx, env)
	saved := map[string][]byte{}
	for component, pod := range podPerComponent(pods.Items) {
		readCtx, cancel := context.WithTimeout(ctx, readLogTimeout)
		text, err := r.Logs.Tail(readCtx, pod.Namespace, pod.Name, savedLogLines)
		cancel()
		if err != nil {
			log.Note(fmt.Sprintf("The container log of %q could not be saved", component), "The pod did not hand over its log")
			logf.FromContext(ctx).Info("Could not read a container log", "pod", pod.Name, "error", err.Error())
			continue
		}
		saved[activity.LogKey(component)] = tail(mask(text, hidden), savedLogBytes)
	}
	maps.Copy(secret.Data, saved)
	if err := r.Update(ctx, secret); err != nil {
		return err
	}
	if err := r.letOwnerReadLogs(ctx, env, log.Record, secret.Name); err != nil {
		return err
	}
	log.Record.Spec.LogsSecret, log.Record.Spec.LogsNamespace = secret.Name, secret.Namespace
	return nil
}

// podPerComponent picks the newest pod of each component that has started. A pod
// that is still starting, for example after an edit, has no log to read.
func podPerComponent(pods []corev1.Pod) map[string]*corev1.Pod {
	out := map[string]*corev1.Pod{}
	for i := range pods {
		p := &pods[i]
		name := p.Labels[runwayv1alpha1.LabelComponent]
		if name == "" {
			continue
		}
		best := out[name]
		if best == nil || hasStarted(p) && !hasStarted(best) ||
			hasStarted(p) == hasStarted(best) && best.CreationTimestamp.Before(&p.CreationTimestamp) {
			out[name] = p
		}
	}
	return out
}

func hasStarted(p *corev1.Pod) bool {
	return slices.ContainsFunc(p.Status.ContainerStatuses, func(c corev1.ContainerStatus) bool {
		return c.State.Running != nil || c.State.Terminated != nil || c.LastTerminationState.Terminated != nil
	})
}

// generatedPasswords collects the sensitive values of the Secrets made for
// this environment.
func (r *EnvironmentReconciler) generatedPasswords(ctx context.Context, env *runwayv1alpha1.Environment) [][]byte {
	var secrets corev1.SecretList
	if err := r.live().List(ctx, &secrets, client.InNamespace(env.NamespaceName()),
		client.MatchingLabels{managedByLabel: managedByRunway}); err != nil {
		return nil
	}
	var out [][]byte
	for _, s := range secrets.Items {
		for k, v := range s.Data {
			k = strings.ToUpper(k)
			if len(v) >= 8 && (strings.Contains(k, "PASSWORD") || strings.Contains(k, "KEY")) {
				out = append(out, v)
			}
		}
	}
	// Longest first, in case one value is part of another.
	slices.SortFunc(out, func(a, b []byte) int { return len(b) - len(a) })
	return out
}

func mask(text []byte, hidden [][]byte) []byte {
	for _, h := range hidden {
		text = bytes.ReplaceAll(text, h, []byte("[hidden]"))
	}
	return text
}

// tail keeps the last n bytes, starting at a whole line.
func tail(text []byte, n int) []byte {
	if len(text) <= n {
		return text
	}
	text = text[len(text)-n:]
	if i := bytes.IndexByte(text, '\n'); i >= 0 {
		text = text[i+1:]
	}
	return text
}

// letOwnerReadLogs gives the owner read access to this one Secret.
func (r *EnvironmentReconciler) letOwnerReadLogs(ctx context.Context, env *runwayv1alpha1.Environment, rec *runwayv1alpha1.EnvironmentRecord, secretName string) error {
	if env.Spec.Owner == "" {
		return nil
	}
	named := metav1.ObjectMeta{Name: secretName, Namespace: r.systemNamespace()}
	role := &rbacv1.Role{ObjectMeta: named}
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, role, func() error {
		role.Rules = []rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{secretName}, Verbs: []string{"get"},
		}}
		return controllerutil.SetControllerReference(rec, role, r.Scheme)
	}); err != nil {
		return err
	}
	binding := &rbacv1.RoleBinding{ObjectMeta: named}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, binding, func() error {
		binding.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: secretName}
		binding.Subjects = []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: env.Spec.Owner}}
		return controllerutil.SetControllerReference(rec, binding, r.Scheme)
	})
	return err
}

// live reads from the API server instead of the cache. "This object is gone"
// must not be concluded from a cache that has not heard of it yet.
func (r *EnvironmentReconciler) live() client.Reader {
	if r.Live != nil {
		return r.Live
	}
	return r.Client
}

func (r *EnvironmentReconciler) systemNamespace() string {
	if r.SystemNamespace != "" {
		return r.SystemNamespace
	}
	return DefaultSystemNamespace
}
