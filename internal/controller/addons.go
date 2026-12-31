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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
	"github.com/pranjalbareth/runway/internal/plan"
)

// This file asks Crossplane for databases, buckets, queues, tables and topics,
// watches how that goes, and makes sure they are really gone before an Environment is.
//
// Runway writes one small object per add-on. A Crossplane Composition
// (config/crossplane) turns it into the real thing. Which cloud that is on is
// one field, so MockCloud and AWS take the same path through all of this.

// +kubebuilder:rbac:groups=addons.runway.pranjalbareth.github.io,resources=postgreses;buckets;queues;tables;topics;cloudaccesses,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=s3.aws.m.upbound.io,resources=buckets,verbs=get;list;watch
// +kubebuilder:rbac:groups=sqs.aws.m.upbound.io,resources=queues,verbs=get;list;watch
// +kubebuilder:rbac:groups=dynamodb.aws.m.upbound.io,resources=tables,verbs=get;list;watch
// +kubebuilder:rbac:groups=sns.aws.m.upbound.io,resources=topics;topicsubscriptions,verbs=get;list;watch
// +kubebuilder:rbac:groups=iam.aws.m.upbound.io,resources=users;policies;accesskeys,verbs=get;list;watch

const (
	postgresPort = "5432"
	postgresUser = "app"
	postgresDB   = "app"
	// passwordKey is the one generated value in the postgres Secret.
	passwordKey = "POSTGRES_PASSWORD"
	endpointKey = "AWS_ENDPOINT_URL"

	// createdAnnotation is written by Crossplane each time it creates the
	// thing in the cloud. When a bucket is lost and made again the object in
	// Kubernetes stays the same, and only this changes.
	createdAnnotation = "crossplane.io/external-create-succeeded"

	// AnnotationCredentials on a pod template changes when the credentials
	// do, which restarts the pods. A running program cannot see a new value.
	AnnotationCredentials = "runway.pranjalbareth.github.io/credentials"
)

// addonObjects names the object behind each add-on. Its Secret has the same name.
var addonObjects = map[runwayv1alpha1.AddonName]struct {
	gvk  schema.GroupVersionKind
	name string
}{
	runwayv1alpha1.AddonPostgres: {postgresKind, plan.PostgresName},
	runwayv1alpha1.AddonBucket:   {bucketKind, plan.BucketName},
	runwayv1alpha1.AddonQueue:    {queueKind, plan.QueueName},
	runwayv1alpha1.AddonTable:    {tableKind, plan.TableName},
	runwayv1alpha1.AddonTopic:    {topicKind, plan.TopicName},
}

// cloudAddons are the add-ons that live in a cloud. The queue comes before
// the topic, which needs its address.
var cloudAddons = []runwayv1alpha1.AddonName{
	runwayv1alpha1.AddonBucket, runwayv1alpha1.AddonQueue, runwayv1alpha1.AddonTable, runwayv1alpha1.AddonTopic,
}

// missingConnection names what a plan needs and this cluster does not have,
// or "".
func (r *EnvironmentReconciler) missingConnection(ctx context.Context, env *runwayv1alpha1.Environment, p *plan.Plan) (string, error) {
	switch {
	case p.PublicURL && !r.Have.Gateway:
		return "A public URL needs the Gateway API, which is not installed in this cluster", nil
	case len(p.Addons) > 0 && !r.Have.Addons:
		return fmt.Sprintf("The add-on %q needs Crossplane, which is not installed in this cluster", p.Addons[0]), nil
	case !p.HasCloud():
		return "", nil
	case !r.Have.Cloud:
		return "Cloud add-ons need Crossplane's AWS provider, which is not installed in this cluster", nil
	}
	backend, err := r.backendOf(ctx, env)
	if err != nil {
		return "", err
	}
	if backend == runwayv1alpha1.CloudNone {
		return "Cloud add-ons are switched off: an admin set the cloud to \"none\" on the Connections page", nil
	}
	config := newUnstructured(providerConfigKind, "", string(backend))
	err = r.live().Get(ctx, client.ObjectKeyFromObject(config), config)
	if apierrors.IsNotFound(err) {
		return fmt.Sprintf("Cloud add-ons need %s, which is not set up", backendWords(backend)), nil
	}
	return "", err
}

// backendOf is the cloud an environment uses. Once one of its add-ons exists,
// that one decides, and after it the status. Only a new environment looks at
// what the admin chose. So changing the choice never moves, and never
// orphans, anything that is already there.
func (r *EnvironmentReconciler) backendOf(ctx context.Context, env *runwayv1alpha1.Environment) (runwayv1alpha1.CloudBackend, error) {
	for _, gvk := range []schema.GroupVersionKind{cloudAccessKind, bucketKind, queueKind, tableKind, topicKind} {
		items, err := r.listUnstructured(ctx, gvk, env.NamespaceName())
		if err != nil {
			return "", err
		}
		for i := range items {
			if backend := nested(&items[i], "spec", "backend"); backend != "" {
				return runwayv1alpha1.CloudBackend(backend), nil
			}
		}
	}
	for _, a := range env.Status.Addons {
		if a.Backend == runwayv1alpha1.BackendMockCloud || a.Backend == runwayv1alpha1.BackendAWS {
			return runwayv1alpha1.CloudBackend(a.Backend), nil
		}
	}
	return r.cloudNow(ctx)
}

// addonState is what ensureAddons found out.
type addonState struct {
	// waiting lists the add-ons that are not ready.
	waiting []string
	// env holds the variables for every component.
	env []corev1.EnvVar
	// credentials changes when one of the values behind env does.
	credentials string
	// complete says that every Secret behind env exists. Before that a pod
	// could not start.
	complete bool
}

// ensureAddons asks for every add-on in the plan, removes the ones that are
// not in it any more, and reports each in the status.
func (r *EnvironmentReconciler) ensureAddons(ctx context.Context, f *findings, p *plan.Plan) (addonState, error) {
	state := addonState{complete: true}
	if !r.Have.Addons {
		f.env.Status.Addons = nil
		return state, nil
	}
	secrets := []string{}
	if p.Has(runwayv1alpha1.AddonPostgres) {
		if err := r.ensurePostgres(ctx, f); err != nil {
			return state, err
		}
		secrets = append(secrets, plan.PostgresName)
	}
	backend := runwayv1alpha1.CloudBackend("")
	if p.HasCloud() {
		var err error
		if backend, err = r.backendOf(ctx, f.env); err != nil {
			return state, err
		}
		if err := r.ensureCloud(ctx, f, p, backend); err != nil {
			return state, err
		}
		secrets = append(secrets, plan.CloudAccessName)
	}
	if err := r.pruneAddons(ctx, f.env, p); err != nil {
		return state, err
	}
	problems, err := r.findCloudResources(ctx, f)
	if err != nil {
		return state, err
	}

	f.env.Status.Addons = nil
	for _, a := range p.Addons {
		o := addonObjects[a]
		status := runwayv1alpha1.AddonStatus{Name: a, Backend: runwayv1alpha1.Backend(backend), SecretName: o.name}
		if a == runwayv1alpha1.AddonPostgres {
			status.Backend = runwayv1alpha1.BackendCluster
		} else {
			secrets = append(secrets, o.name)
		}
		seen := f.object(o.gvk.Kind, o.name)
		status.Ready = seen.Ready
		if access := f.object(cloudAccessKind.Kind, plan.CloudAccessName); a != runwayv1alpha1.AddonPostgres && access != nil {
			status.Ready = status.Ready && access.Ready
		}
		if !status.Ready {
			status.Message = orElse(problems[a], "Being created")
			state.waiting = append(state.waiting, string(a))
		}
		f.env.Status.Addons = append(f.env.Status.Addons, status)
	}
	return state, r.readSecrets(ctx, f, p, secrets, &state)
}

// object finds what this pass saw of one object.
func (f *findings) object(kind, name string) *activity.Observed {
	for i := range f.objects {
		if f.objects[i].Kind == kind && f.objects[i].Name == name {
			return &f.objects[i]
		}
	}
	return nil
}

// ensurePostgres makes the password and asks for the database.
func (r *EnvironmentReconciler) ensurePostgres(ctx context.Context, f *findings) error {
	named := metav1.ObjectMeta{Name: plan.PostgresName, Namespace: f.env.NamespaceName()}
	secret := &corev1.Secret{ObjectMeta: named}
	var randErr error
	if err := r.ensure(ctx, f, secret, func() {
		if secret.Data == nil {
			secret.Data = map[string][]byte{}
		}
		// Made once. A new password would lock everyone out of the database
		// that was started with the old one.
		if len(secret.Data[passwordKey]) == 0 {
			random := make([]byte, 24)
			_, randErr = rand.Read(random)
			secret.Data[passwordKey] = []byte(hex.EncodeToString(random))
		}
		secret.Data["POSTGRES_HOST"] = []byte(plan.PostgresName)
		secret.Data["POSTGRES_PORT"] = []byte(postgresPort)
		secret.Data["POSTGRES_USER"] = []byte(postgresUser)
		secret.Data["POSTGRES_DB"] = []byte(postgresDB)
	}); err != nil || randErr != nil {
		return errors.Join(err, randErr)
	}

	pg := newUnstructured(postgresKind, named.Namespace, named.Name)
	if err := r.ensureAddon(ctx, f, pg, runwayv1alpha1.BackendCluster, map[string]any{
		"environment": f.env.Name,
		"secretName":  secret.Name,
		"secretUID":   string(secret.UID),
	}); err != nil {
		return err
	}

	// What Crossplane made from it lives in the same namespace and belongs in
	// the log as well.
	for _, obj := range []client.Object{&appsv1.Deployment{ObjectMeta: named}, &corev1.Service{ObjectMeta: named}} {
		err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		seen := observedOf(obj, kindOf(obj, r.Scheme), runwayv1alpha1.BackendCluster, runwayv1alpha1.ViaCrossplane, settingsOf(obj))
		if d, ok := obj.(*appsv1.Deployment); ok {
			seen.Starts, seen.Ready = true, deploymentReady(d)
		}
		f.objects = append(f.objects, seen)
	}
	return nil
}

// ensureCloud asks for the environment's cloud user, and for its cloud add-ons.
func (r *EnvironmentReconciler) ensureCloud(ctx context.Context, f *findings, p *plan.Plan, backend runwayv1alpha1.CloudBackend) error {
	config := newUnstructured(providerConfigKind, "", string(backend))
	if err := r.live().Get(ctx, client.ObjectKeyFromObject(config), config); err != nil {
		return err
	}
	common := map[string]any{
		"backend":              string(backend),
		"cloudName":            cloudName(f.env),
		activity.SettingRegion: orElse(config.GetAnnotations()[runwayv1alpha1.AnnotationRegion], "us-east-1"),
		"tags":                 cloudTags(f.env),
	}
	access := maps.Clone(common)
	for _, a := range cloudAddons {
		access[string(a)] = p.Has(a)
	}
	// The provider config already knows where the cloud is. AWS has no such
	// setting, and then programs get no address either and use the real one.
	access["endpointURL"] = nested(config, "spec", "endpoint", "url", "static")

	where := runwayv1alpha1.Backend(backend)
	ns := f.env.NamespaceName()
	if err := r.ensureAddon(ctx, f, newUnstructured(cloudAccessKind, ns, plan.CloudAccessName), where, access); err != nil {
		return err
	}
	queue := newUnstructured(queueKind, ns, plan.QueueName)
	for _, a := range cloudAddons {
		if !p.Has(a) {
			continue
		}
		o := addonObjects[a]
		u, want := newUnstructured(o.gvk, ns, o.name), common
		switch a {
		case runwayv1alpha1.AddonQueue:
			u = queue // remembered for the topic
		case runwayv1alpha1.AddonTopic:
			want = maps.Clone(common)
			want["toQueue"] = p.Has(runwayv1alpha1.AddonQueue)
			arn, url := nested(queue, "status", "arn"), nested(queue, "status", "url")
			if !p.Has(runwayv1alpha1.AddonQueue) || (arn != "" && url != "") {
				// Not known for a moment is not the same as gone: leaving them
				// out keeps what is there, and so keeps the subscription.
				want["queueARN"], want["queueURL"] = arn, url
			}
		}
		if err := r.ensureAddon(ctx, f, u, where, want); err != nil {
			return err
		}
	}
	return nil
}

// fixedFields of an add-on are decided when it is created. The API refuses a
// change as well, so a new default region cannot get an environment stuck.
var fixedFields = []string{"backend", "cloudName", activity.SettingRegion}

func (r *EnvironmentReconciler) ensureAddon(ctx context.Context, f *findings, u *unstructured.Unstructured, backend runwayv1alpha1.Backend, want map[string]any) error {
	if err := r.ensure(ctx, f, u, func() {
		spec, _, _ := unstructured.NestedMap(u.Object, "spec")
		if spec == nil {
			spec = map[string]any{}
		}
		for k, v := range want {
			if _, has := spec[k]; has && slices.Contains(fixedFields, k) {
				continue
			}
			if v == "" {
				delete(spec, k)
				continue
			}
			spec[k] = v
		}
		u.Object["spec"] = spec
	}); err != nil {
		return err
	}
	seen := &f.objects[len(f.objects)-1]
	status, _, _, _ := condition(u, "Ready")
	seen.Backend, seen.Starts, seen.Ready = backend, true, status == stateTrue
	return nil
}

// cloudName is unique across accounts, as S3 demands, and the same on every
// reconcile. It starts with the environment's name so that people can tell
// what a bucket is for.
func cloudName(env *runwayv1alpha1.Environment) string {
	sum := sha256.Sum256([]byte(env.UID))
	return "rw-" + env.Name + "-" + hex.EncodeToString(sum[:])[:10]
}

// cloudTags let somebody who only sees the cloud account find out what a
// resource is, whose it is, and when it should have been gone.
func cloudTags(env *runwayv1alpha1.Environment) map[string]any {
	tags := map[string]any{
		"managed-by":  managedByRunway,
		"environment": env.Name,
		"template":    env.Spec.Template,
		"expires":     ExpiresAt(env).UTC().Format(time.RFC3339),
	}
	if owner := tagValue(env.Spec.Owner); owner != "" {
		tags["owner"] = owner
	}
	return tags
}

// tagValue keeps what AWS allows in a tag: letters, digits and _.:/=+-@.
func tagValue(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(" _.:/=+-@", c) {
			return c
		}
		return '_'
	}, s)
}

// pruneAddons removes add-ons that the environment no longer asks for.
func (r *EnvironmentReconciler) pruneAddons(ctx context.Context, env *runwayv1alpha1.Environment, p *plan.Plan) error {
	wanted := map[string]bool{cloudAccessKind.Kind: p.HasCloud()}
	for a, o := range addonObjects {
		wanted[o.gvk.Kind] = p.Has(a)
	}
	for _, gvk := range addonKinds {
		if wanted[gvk.Kind] {
			continue
		}
		if _, err := r.deleteAddons(ctx, env, gvk); err != nil {
			return err
		}
	}
	return nil
}

// deleteAddons deletes the environment's add-on objects of one kind and
// returns how many there still are. Foreground deletion keeps each of them
// until everything Crossplane made for it is gone, in the cloud too.
func (r *EnvironmentReconciler) deleteAddons(ctx context.Context, env *runwayv1alpha1.Environment, gvk schema.GroupVersionKind) (left int, err error) {
	items, err := r.listUnstructured(ctx, gvk, env.NamespaceName())
	if err != nil {
		return 0, err
	}
	for i := range items {
		if !metav1.IsControlledBy(&items[i], env) {
			continue
		}
		left++
		if items[i].GetDeletionTimestamp() != nil {
			continue
		}
		err := r.Delete(ctx, &items[i], client.PropagationPolicy(metav1.DeletePropagationForeground))
		if client.IgnoreNotFound(err) != nil {
			return left, err
		}
	}
	return left, nil
}

// findCloudResources looks at the provider's objects, one for each thing in
// the cloud, and reports them for the log. It also explains, per add-on, what
// is wrong.
func (r *EnvironmentReconciler) findCloudResources(ctx context.Context, f *findings) (map[runwayv1alpha1.AddonName]string, error) {
	problems := map[runwayv1alpha1.AddonName]string{}
	f.cloud = map[runwayv1alpha1.ObjectReference]string{}
	if !r.Have.Cloud {
		return problems, nil
	}
	for _, kind := range cloudKinds {
		items, err := r.listUnstructured(ctx, kind.gvk, f.env.NamespaceName())
		if err != nil {
			return nil, err
		}
		for i := range items {
			u := &items[i]
			backend := runwayv1alpha1.Backend(nested(u, "spec", "providerConfigRef", "name"))
			addon := addonOf(kind.gvk)
			ref := runwayv1alpha1.ObjectReference{Kind: kind.name, Name: nameInCloud(u, f.env)}
			problem := problemWith(u, backend)
			f.cloud[ref] = problem
			if problem != "" {
				if addon != "" {
					problems[addon] = problem
				} else { // the user is needed by all of them
					for _, a := range cloudAddons {
						problems[a] = orElse(problems[a], problem)
					}
				}
			}
			made := u.GetAnnotations()[createdAnnotation]
			created, err := time.Parse(time.RFC3339, made)
			if err != nil {
				continue // not created yet
			}
			status, _, _, _ := condition(u, "Ready")
			f.objects = append(f.objects, activity.Observed{
				ObjectReference: ref, UID: string(u.GetUID()) + "@" + made,
				Backend: backend, Via: runwayv1alpha1.ViaCrossplane, Config: cloudSettings(u, addon), Created: created,
				Starts: true, Ready: status == stateTrue && problem == "" && u.GetDeletionTimestamp() == nil,
			})
		}
	}
	// The add-on's own object carries the problem in the log, so it is there
	// even when nothing could be created at all. Crossplane keeps calling a
	// resource ready while the cloud does not answer; Runway does not.
	for a, problem := range problems {
		if seen := f.object(addonObjects[a].gvk.Kind, addonObjects[a].name); seen != nil {
			seen.Ready, seen.Problem = false, problem
		}
	}
	return problems, nil
}

func addonOf(gvk schema.GroupVersionKind) runwayv1alpha1.AddonName {
	switch gvk {
	case s3BucketKind:
		return runwayv1alpha1.AddonBucket
	case sqsQueueKind:
		return runwayv1alpha1.AddonQueue
	case dynamoTableKind:
		return runwayv1alpha1.AddonTable
	case snsTopicKind, snsSubscribeKind:
		return runwayv1alpha1.AddonTopic
	}
	return ""
}

// nameInCloud is the name somebody would look for in the cloud's console.
func nameInCloud(u *unstructured.Unstructured, env *runwayv1alpha1.Environment) string {
	if name := nested(u, "spec", "forProvider", "name"); name != "" {
		return name // a queue; its external name is a URL
	}
	return cloudName(env)
}

func cloudSettings(u *unstructured.Unstructured, addon runwayv1alpha1.AddonName) map[string]string {
	out := map[string]string{
		activity.SettingAddon:  string(addon),
		"arn":                  nested(u, "status", "atProvider", "arn"),
		"url":                  nested(u, "status", "atProvider", "url"),
		activity.SettingRegion: nested(u, "spec", "forProvider", activity.SettingRegion),
		"rules":                nested(u, "spec", "forProvider", "policy"),
		"failed messages":      nested(u, "spec", "forProvider", "redrivePolicy"),
	}
	if addon == runwayv1alpha1.AddonBucket {
		out["when deleted"] = "emptied first"
	}
	maps.DeleteFunc(out, func(_, v string) bool { return v == "" })
	return out
}

// problemWith says what is wrong with a cloud resource, or "".
func problemWith(u *unstructured.Unstructured, backend runwayv1alpha1.Backend) string {
	for _, kind := range []string{"Synced", "LastAsyncOperation"} {
		if status, _, message, _ := condition(u, kind); status == "False" {
			// One resource waits for another that is being made. Crossplane
			// tries again by itself, and what is really wrong shows on the other.
			if strings.HasPrefix(message, "cannot resolve references") {
				continue
			}
			return cloudProblem(activity.CloudName(backend), message)
		}
	}
	return ""
}

// readSecrets builds the variables for the components from the Secrets.
func (r *EnvironmentReconciler) readSecrets(ctx context.Context, f *findings, p *plan.Plan, names []string, state *addonState) error {
	where := map[string]string{} // variable -> Secret that holds it
	hash := sha256.New()
	slices.Sort(names)
	for _, name := range names {
		secret := &corev1.Secret{}
		err := r.live().Get(ctx, types.NamespacedName{Namespace: f.env.NamespaceName(), Name: name}, secret)
		if apierrors.IsNotFound(err) {
			state.complete = false
			continue
		}
		if err != nil {
			return err
		}
		if f.object("Secret", name) == nil {
			f.objects = append(f.objects, observedOf(secret, "Secret", runwayv1alpha1.BackendCluster, runwayv1alpha1.ViaCrossplane, settingsOf(secret)))
		}
		for _, key := range slices.Sorted(maps.Keys(secret.Data)) {
			where[key] = name
			_, _ = fmt.Fprintf(hash, "%s=%s\n", key, secret.Data[key])
		}
	}
	seen := map[string]bool{}
	for _, a := range p.Addons {
		for _, key := range plan.AddonEnv(a) {
			if seen[key] {
				continue
			}
			seen[key] = true
			secret, ok := where[key]
			if !ok {
				// AWS has no endpoint. Anything else has to be there.
				state.complete = state.complete && key == endpointKey
				continue
			}
			state.env = append(state.env, corev1.EnvVar{Name: key, ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: secret}, Key: key},
			}})
		}
	}
	if len(names) > 0 {
		// Half a hash is enough to notice a change. The values are long and
		// random, so it does not help anyone to guess them.
		state.credentials = hex.EncodeToString(hash.Sum(nil))[:32]
	}
	return nil
}

func observedOf(obj client.Object, kind string, backend runwayv1alpha1.Backend, via string, config map[string]string) activity.Observed {
	return activity.Observed{
		ObjectReference: runwayv1alpha1.ObjectReference{Kind: kind, Name: obj.GetName(), Namespace: obj.GetNamespace()},
		UID:             string(obj.GetUID()), Backend: backend, Via: via, Config: config, Created: obj.GetCreationTimestamp().Time,
	}
}

// removeAddons is the first half of deletion: everything outside the
// namespace. It returns what is still there, as a sentence, or "" when it is
// all gone. As long as it returns something the Environment stays, however
// long that takes. Letting go would leave things in a cloud account that
// nobody looks after and, on AWS, that somebody pays for.
func (r *EnvironmentReconciler) removeAddons(ctx context.Context, f *findings, known []runwayv1alpha1.RecordedObject) (string, error) {
	if !r.Have.Addons || !r.Have.Cloud {
		for _, o := range known {
			if isCloudKind(o.Kind) {
				return fmt.Sprintf("%s %q is still on %s, and Crossplane, which could remove it, is not installed any more",
					o.Kind, o.Name, activity.CloudName(o.Backend)), nil
			}
		}
	}
	if !r.Have.Addons {
		return "", nil
	}
	left := 0
	for _, gvk := range addonKinds {
		n, err := r.deleteAddons(ctx, f.env, gvk)
		if err != nil {
			return "", err
		}
		left += n
	}
	if _, err := r.findCloudResources(ctx, f); err != nil {
		return "", err
	}
	refs := slices.SortedFunc(maps.Keys(f.cloud), func(a, b runwayv1alpha1.ObjectReference) int {
		return strings.Compare(a.Kind+a.Name, b.Kind+b.Name)
	})
	for _, ref := range refs {
		if problem := f.cloud[ref]; problem != "" {
			return fmt.Sprintf("%s %q cannot be removed yet: %s", ref.Kind, ref.Name, problem), nil
		}
	}
	if len(refs) > 0 {
		return fmt.Sprintf("Waiting for %s %q to be removed", refs[0].Kind, refs[0].Name), nil
	}
	if left > 0 {
		return "Waiting for the add-ons to be removed", nil
	}
	return "", nil
}
