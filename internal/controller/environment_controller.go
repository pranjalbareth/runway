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
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
	"github.com/pranjalbareth/runway/internal/plan"
)

const (
	// templateIndex is the cache index from template name to Environments.
	templateIndex = "spec.template"
	// namespaceGonePoll is the fallback for noticing that a namespace has
	// finished terminating. The watch on owned Namespaces normally fires first.
	namespaceGonePoll = 2 * time.Second
	// blockedRetry is how often to look again at something that is in the way
	// or missing, and that no watch would tell us about.
	blockedRetry = 30 * time.Second
)

// EnvironmentReconciler reconciles a Environment object
type EnvironmentReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// Clock is the only source of "now". Tests inject a fake one.
	Clock    clock.PassiveClock
	Recorder events.EventRecorder
	// Live reads from the API server, past the cache. Defaults to Client.
	Live client.Reader
	// Logs reads container logs. Without it, none are saved.
	Logs LogReader
	// SystemNamespace is where Runway runs and keeps private objects.
	SystemNamespace string
	// Have says which optional APIs the cluster served at startup.
	Have Capabilities
	// Public says where public addresses live.
	Public PublicAccess
}

// +kubebuilder:rbac:groups=runway.pranjalbareth.github.io,resources=environments,verbs=get;list;watch;update;patch;delete;administer
// +kubebuilder:rbac:groups=runway.pranjalbareth.github.io,resources=environments/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=runway.pranjalbareth.github.io,resources=environments/finalizers,verbs=update
// +kubebuilder:rbac:groups=runway.pranjalbareth.github.io,resources=environmenttemplates,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces;resourcequotas;limitranges;services;secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=pods/log,verbs=get
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=rolebindings;roles,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,resourceNames=edit,verbs=bind
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile moves one Environment a step closer to its spec.
//
// It is level-triggered: it reads the current state, decides what should be
// true right now, and makes it so. It keeps no memory between calls, so it
// does not matter why it was called or how many calls were missed.
func (r *EnvironmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// 1. Read the Environment. Gone means there is nothing left to do.
	env := &runwayv1alpha1.Environment{}
	if err := r.Get(ctx, req.NamespacedName, env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// 2. Being deleted: tear down, then release the finalizer.
	if !env.DeletionTimestamp.IsZero() {
		return r.finalize(ctx, env)
	}

	// 3. Take the finalizer before creating anything, so deletion always
	// passes through finalize. The update triggers the next reconcile.
	if !controllerutil.ContainsFinalizer(env, runwayv1alpha1.Finalizer) {
		patch := client.MergeFrom(env.DeepCopy())
		controllerutil.AddFinalizer(env, runwayv1alpha1.Finalizer)
		return ctrl.Result{}, r.Patch(ctx, env, patch)
	}

	// Everything below edits env.Status in memory; one patch at the end
	// writes whatever changed.
	original := env.DeepCopy()
	now := r.Clock.Now()

	// 4. Work out expiry from the object itself.
	expiresAt := metav1.NewTime(ExpiresAt(env))
	env.Status.ExpiresAt = &expiresAt
	env.Status.ObservedGeneration = env.Generation

	// 5. Out of time: delete the Environment. Step 2 finishes the job.
	if Expired(env, now) {
		return r.expire(ctx, env, original, now)
	}

	// 6. Open the activity log, then make the cluster match the spec. The log
	// comes first, so nothing is ever created that has no record.
	history, fingerprint, err := r.openLog(ctx, env)
	if err != nil {
		return ctrl.Result{}, err
	}
	recorded := history.Record.DeepCopy()
	history.Edits(env, fingerprint)

	found := &findings{env: env}
	blocked, buildErr := r.ensureResources(ctx, found)
	if errors.Is(buildErr, errNotOurs) {
		blocked = true
		env.Status.Phase = runwayv1alpha1.PhasePending
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonObjectConflict, buildErr.Error())
		buildErr = nil
	}

	// 7. Write down what is there now: first in the log, then in the status.
	// This happens even if step 6 failed half way, because the first half is
	// real.
	if buildErr == nil {
		if err := r.findRemoved(ctx, history.Record, found); err != nil {
			return ctrl.Result{}, err
		}
	}
	history.Objects(found.objects)
	history.State(buildErr == nil && env.Status.Phase == runwayv1alpha1.PhaseReady, problemOf(env, blocked, buildErr))
	if err := r.saveLog(ctx, env, recorded, history); err != nil {
		return ctrl.Result{}, err
	}
	if buildErr != nil {
		return ctrl.Result{}, buildErr
	}
	if !blocked && original.Status.Phase != runwayv1alpha1.PhaseReady && env.Status.Phase == runwayv1alpha1.PhaseReady {
		timeToReady.Observe(now.Sub(env.CreationTimestamp.Time).Seconds())
	}
	if err := r.patchStatus(ctx, env, original); err != nil {
		return ctrl.Result{}, err
	}

	// 8. Come back when the TTL runs out. This is a wake-up call, not the
	// source of truth: if it is lost, the next reconcile for any reason
	// (including the full resync after a restart) reaches step 5 anyway.
	log.V(1).Info("Reconciled", "phase", env.Status.Phase, "expiresAt", expiresAt)
	wake := Remaining(env, now)
	switch readyReason(env) {
	case runwayv1alpha1.ReasonObjectConflict, runwayv1alpha1.ReasonNamespaceConflict, runwayv1alpha1.ReasonConnectionMissing:
		// Nothing tells us when an object that is not ours goes away, or when
		// an admin sets up a cloud.
		wake = min(blockedRetry, wake)
	}
	return ctrl.Result{RequeueAfter: wake}, nil
}

// problemOf is what the log should say is wrong with the environment as a
// whole. Conflicts between two writers are normal and fix themselves.
func problemOf(env *runwayv1alpha1.Environment, blocked bool, err error) string {
	switch {
	case blocked:
		return meta.FindStatusCondition(env.Status.Conditions, runwayv1alpha1.ConditionReady).Message
	case apierrors.IsForbidden(err) || apierrors.IsInvalid(err):
		return err.Error()
	}
	return ""
}

func readyReason(env *runwayv1alpha1.Environment) string {
	if c := meta.FindStatusCondition(env.Status.Conditions, runwayv1alpha1.ConditionReady); c != nil {
		return c.Reason
	}
	return ""
}

// findRemoved looks for objects the record knows and this pass did not touch.
// If one does not exist any more, that is worth an entry. A repaired object is
// not affected: it was just made again, so this pass did touch it.
func (r *EnvironmentReconciler) findRemoved(ctx context.Context, rec *runwayv1alpha1.EnvironmentRecord, f *findings) error {
	namespaceGone := false
	if f.env.DeletionTimestamp != nil {
		err := r.live().Get(ctx, types.NamespacedName{Name: f.env.NamespaceName()}, &corev1.Namespace{})
		if client.IgnoreNotFound(err) != nil {
			return err
		}
		namespaceGone = err != nil
	}
	for _, known := range rec.Spec.Objects {
		if slices.ContainsFunc(f.objects, func(o activity.Observed) bool { return o.ObjectReference == known.ObjectReference }) {
			continue
		}
		if isCloudKind(known.Kind) {
			// Crossplane drops its object only once the cloud has confirmed
			// that the resource is gone. f.cloud is nil if nobody looked.
			if _, exists := f.cloud[known.ObjectReference]; f.cloud != nil && r.Have.Cloud && !exists {
				f.objects = append(f.objects, activity.Observed{ObjectReference: known.ObjectReference, Gone: true})
			}
			continue
		}
		// Everything in a namespace that is gone is gone with it.
		gone := namespaceGone
		if !gone {
			obj, ok := newObject(known.Kind)
			if !ok {
				continue
			}
			err := r.live().Get(ctx, types.NamespacedName{Namespace: known.Namespace, Name: known.Name}, obj)
			if meta.IsNoMatchError(err) {
				continue // the API itself is gone, so this cannot be known
			}
			if client.IgnoreNotFound(err) != nil {
				return err
			}
			gone = err != nil
		}
		if gone {
			f.objects = append(f.objects, activity.Observed{ObjectReference: known.ObjectReference, Gone: true})
		}
	}
	return nil
}

// newObject makes an empty object of a kind Runway creates.
func newObject(kind string) (client.Object, bool) {
	switch kind {
	case httpRouteKind.Kind:
		return newUnstructured(httpRouteKind, "", ""), true
	case postgresKind.Kind:
		return newUnstructured(postgresKind, "", ""), true
	case bucketKind.Kind:
		return newUnstructured(bucketKind, "", ""), true
	case queueKind.Kind:
		return newUnstructured(queueKind, "", ""), true
	case tableKind.Kind:
		return newUnstructured(tableKind, "", ""), true
	case topicKind.Kind:
		return newUnstructured(topicKind, "", ""), true
	case cloudAccessKind.Kind:
		return newUnstructured(cloudAccessKind, "", ""), true
	case "Namespace":
		return &corev1.Namespace{}, true
	case "ResourceQuota":
		return &corev1.ResourceQuota{}, true
	case "LimitRange":
		return &corev1.LimitRange{}, true
	case "NetworkPolicy":
		return &networkingv1.NetworkPolicy{}, true
	case "RoleBinding":
		return &rbacv1.RoleBinding{}, true
	case "Deployment":
		return &appsv1.Deployment{}, true
	case "Service":
		return &corev1.Service{}, true
	case "Secret":
		return &corev1.Secret{}, true
	}
	return nil, false
}

// expire marks the Environment as expiring and deletes it.
func (r *EnvironmentReconciler) expire(ctx context.Context, env, original *runwayv1alpha1.Environment, now time.Time) (ctrl.Result, error) {
	history, _, err := r.openLog(ctx, env)
	if err != nil {
		return ctrl.Result{}, err
	}
	recorded := history.Record.DeepCopy()
	history.Ending(runwayv1alpha1.OutcomeExpired, runwayv1alpha1.ActorRunway, env.Spec.TTL.Duration)
	if err := r.saveLog(ctx, env, recorded, history); err != nil {
		return ctrl.Result{}, err
	}

	env.Status.Phase = runwayv1alpha1.PhaseExpiring
	setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonExpired, "TTL has run out")
	if err := r.patchStatus(ctx, env, original); err != nil {
		return ctrl.Result{}, err
	}

	// The UID precondition makes sure we delete the object we looked at and
	// not a new Environment that was created with the same name meanwhile.
	uid := env.UID
	if err := r.Delete(ctx, env, client.Preconditions{UID: &uid}); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	expiryLag.Observe(now.Sub(ExpiresAt(env)).Seconds())
	return ctrl.Result{}, nil
}

// finalize removes everything and waits until it is really gone before letting
// the Environment go. That makes deletion foreground: when `kubectl delete
// environment` returns, nothing is left behind.
//
// The order matters. Container logs are saved first, because pods take them
// along. Then the add-ons go, and only when the cloud has confirmed that is
// the namespace deleted. The activity log is closed last, just before the
// finalizer is released.
func (r *EnvironmentReconciler) finalize(ctx context.Context, env *runwayv1alpha1.Environment) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(env, runwayv1alpha1.Finalizer) {
		return ctrl.Result{}, nil
	}
	history, _, err := r.openLog(ctx, env)
	if err != nil {
		return ctrl.Result{}, err
	}
	recorded := history.Record.DeepCopy()
	outcome, by := endedBy(env)
	history.Ending(outcome, by, env.Spec.TTL.Duration)

	// Read past the cache: one that has not heard of a new namespace yet would
	// let the Environment go before the namespace is gone.
	ns := &corev1.Namespace{}
	err = r.live().Get(ctx, types.NamespacedName{Name: env.NamespaceName()}, ns)
	if client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, err
	}
	// A namespace with our name that we never owned is left alone.
	present := err == nil && metav1.IsControlledBy(ns, env)
	if present && ns.DeletionTimestamp.IsZero() {
		if err := r.saveContainerLogs(ctx, env, history); err != nil {
			logf.FromContext(ctx).Error(err, "Could not save container logs; deleting anyway")
			history.Note("The container logs could not be saved", "Runway could not store them")
		}
	}

	found := &findings{env: env}
	addonsLeft, err := r.removeAddons(ctx, found, history.Record.Spec.Objects)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.findRemoved(ctx, history.Record, found); err != nil {
		return ctrl.Result{}, err
	}
	history.Objects(found.objects)
	history.Stuck(stuckOn(found, addonsLeft))
	done := !present && addonsLeft == ""
	if done {
		history.Close(env.DeletionTimestamp.Time)
	}
	if err := r.saveLog(ctx, env, recorded, history); err != nil {
		return ctrl.Result{}, err
	}

	if !done {
		message := addonsLeft
		if message == "" {
			message = "Waiting for namespace " + ns.Name + " to be removed"
		}
		if addonsLeft == "" && ns.DeletionTimestamp.IsZero() {
			if err := r.Delete(ctx, ns); err != nil && !apierrors.IsNotFound(err) {
				return ctrl.Result{}, err
			}
		}
		if r.Have.Cloud && present && !ns.DeletionTimestamp.IsZero() {
			if err := releaseUsages(ctx, r.Client, r.live(), ns.Name); err != nil {
				return ctrl.Result{}, err
			}
		}
		original := env.DeepCopy()
		env.Status.Phase = runwayv1alpha1.PhaseDeleting
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonDeleting, message)
		if err := r.patchStatus(ctx, env, original); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: namespaceGonePoll}, nil
	}

	patch := client.MergeFrom(env.DeepCopy())
	controllerutil.RemoveFinalizer(env, runwayv1alpha1.Finalizer)
	return ctrl.Result{}, client.IgnoreNotFound(r.Patch(ctx, env, patch))
}

// stuckOn is what keeps a deletion from finishing, if it is more than time.
func stuckOn(f *findings, left string) string {
	if left == "" || f.cloud == nil {
		return left
	}
	for _, problem := range f.cloud {
		if problem != "" {
			return left
		}
	}
	return ""
}

// findings is what one reconcile found or made for an Environment.
type findings struct {
	env     *runwayv1alpha1.Environment
	objects []activity.Observed
	// cloud is every cloud resource Crossplane still looks after, with what
	// is wrong with it, if anything.
	cloud map[runwayv1alpha1.ObjectReference]string
}

// ensureResources creates or updates everything an Environment owns and sets
// the phase, namespace, URL and Ready condition on env.Status.
//
// blocked is true when provisioning cannot continue until something outside
// the controller changes (a missing template or a namespace name clash).
func (r *EnvironmentReconciler) ensureResources(ctx context.Context, f *findings) (blocked bool, err error) {
	env := f.env
	tmpl := &runwayv1alpha1.EnvironmentTemplate{}
	if err := r.Get(ctx, types.NamespacedName{Name: env.Spec.Template}, tmpl); err != nil {
		if !apierrors.IsNotFound(err) {
			return false, err
		}
		env.Status.Phase = runwayv1alpha1.PhasePending
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonTemplateNotFound,
			fmt.Sprintf("EnvironmentTemplate %q does not exist", env.Spec.Template))
		return true, nil
	}

	// The same function the webhook used to accept the request. It can still
	// fail here if the template was edited since; then what is already
	// running is left alone.
	p, err := plan.Resolve(env, tmpl)
	if err != nil {
		env.Status.Phase = runwayv1alpha1.PhasePending
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonInvalidPlan,
			fmt.Sprintf("This environment no longer fits template %q: %s", tmpl.Name, err))
		return true, nil
	}

	// Anything the plan needs that is not installed. Saying so at once is
	// better than building half of it.
	if missing, err := r.missingConnection(ctx, env, p); err != nil {
		return false, err
	} else if missing != "" {
		env.Status.Phase = runwayv1alpha1.PhasePending
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonConnectionMissing, missing)
		return true, nil
	}

	// Namespace. Never adopt one we did not create: it may hold someone
	// else's workloads, and owning it would delete them on expiry.
	nsName := env.NamespaceName()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}}
	if err := r.Get(ctx, client.ObjectKeyFromObject(ns), ns); err == nil && !metav1.IsControlledBy(ns, env) {
		env.Status.Phase = runwayv1alpha1.PhasePending
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonNamespaceConflict,
			fmt.Sprintf("Namespace %q already exists and is not owned by this Environment", nsName))
		return true, nil
	} else if err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	if err := r.ensure(ctx, f, ns, func() { mutateNamespace(ns, p.PublicURL) }); err != nil {
		return false, err
	}
	env.Status.Namespace = nsName

	fixed := metav1.ObjectMeta{Name: objectName, Namespace: nsName}

	quota := &corev1.ResourceQuota{ObjectMeta: fixed}
	if err := r.ensure(ctx, f, quota, func() { mutateQuota(quota, p.Size) }); err != nil {
		return false, err
	}
	limits := &corev1.LimitRange{ObjectMeta: fixed}
	if err := r.ensure(ctx, f, limits, func() { mutateLimitRange(limits, p.Size) }); err != nil {
		return false, err
	}
	policy := &networkingv1.NetworkPolicy{ObjectMeta: fixed}
	if err := r.ensure(ctx, f, policy, func() { mutateNetworkPolicy(policy) }); err != nil {
		return false, err
	}
	if env.Spec.Owner != "" {
		binding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: plan.OwnerBindingName, Namespace: nsName}}
		if err := r.ensure(ctx, f, binding, func() { mutateRoleBinding(binding, env) }); err != nil {
			return false, err
		}
	}

	addons, err := r.ensureAddons(ctx, f, p)
	if err != nil {
		return false, err
	}
	waiting := addons.waiting
	if !addons.complete {
		// The components read their connection details when they start, so
		// they wait for them. What already runs is left alone.
		env.Status.URL = urlFor(env, p)
		env.Status.Phase = runwayv1alpha1.PhaseProvisioning
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonProvisioning, addonMessage(env))
		return false, nil
	}

	// Pods are only read to explain why something does not start.
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(nsName), client.HasLabels{runwayv1alpha1.LabelComponent}); err != nil {
		return false, err
	}

	for _, comp := range p.Components {
		named := metav1.ObjectMeta{Name: comp.Name, Namespace: nsName}
		deploy := &appsv1.Deployment{ObjectMeta: named}
		if err := r.ensure(ctx, f, deploy, func() { mutateDeployment(deploy, env, comp, perPod(p.Size), addons) }); err != nil {
			return false, err
		}
		seen := &f.objects[len(f.objects)-1]
		seen.Starts, seen.Ready = true, deploymentReady(deploy)
		if !seen.Ready {
			waiting = append(waiting, comp.Name)
			seen.Problem = componentProblem(pods.Items, comp.Name)
		}
		svc := &corev1.Service{ObjectMeta: named}
		if err := r.ensure(ctx, f, svc, func() { mutateService(svc, env, comp) }); err != nil {
			return false, err
		}
	}
	if err := r.pruneComponents(ctx, env, p); err != nil {
		return false, err
	}
	env.Status.URL = urlFor(env, p)
	public, err := r.ensurePublic(ctx, f, p)
	if err != nil {
		return false, err
	}
	if !public {
		waiting = append(waiting, "the public address")
	}

	if len(waiting) == 0 {
		env.Status.Phase = runwayv1alpha1.PhaseReady
		setReady(env, metav1.ConditionTrue, runwayv1alpha1.ReasonAvailable, "Everything is up")
	} else {
		env.Status.Phase = runwayv1alpha1.PhaseProvisioning
		setReady(env, metav1.ConditionFalse, runwayv1alpha1.ReasonProvisioning, "Waiting for "+strings.Join(waiting, ", ")+" to start")
	}
	return false, nil
}

// addonMessage says which add-on is waited for, and why.
func addonMessage(env *runwayv1alpha1.Environment) string {
	for _, a := range env.Status.Addons {
		if !a.Ready {
			return fmt.Sprintf("Waiting for the add-on %q: %s", a.Name, a.Message)
		}
	}
	return "Waiting for the add-ons' connection details"
}

func componentProblem(pods []corev1.Pod, component string) string {
	for i := range pods {
		if pods[i].Labels[runwayv1alpha1.LabelComponent] == component && pods[i].DeletionTimestamp.IsZero() {
			if problem := podProblem(&pods[i]); problem != "" {
				return problem
			}
		}
	}
	return ""
}

// pruneComponents removes what is left of components the template no longer has.
func (r *EnvironmentReconciler) pruneComponents(ctx context.Context, env *runwayv1alpha1.Environment, p *plan.Plan) error {
	stale := func(obj client.Object) bool {
		name := obj.GetLabels()[runwayv1alpha1.LabelComponent]
		return name != "" && metav1.IsControlledBy(obj, env) &&
			!slices.ContainsFunc(p.Components, func(c plan.Component) bool { return c.Name == name })
	}
	var deploys appsv1.DeploymentList
	if err := r.List(ctx, &deploys, client.InNamespace(env.NamespaceName())); err != nil {
		return err
	}
	var services corev1.ServiceList
	if err := r.List(ctx, &services, client.InNamespace(env.NamespaceName())); err != nil {
		return err
	}
	var gone []client.Object
	for i := range deploys.Items {
		gone = append(gone, &deploys.Items[i])
	}
	for i := range services.Items {
		gone = append(gone, &services.Items[i])
	}
	for _, obj := range gone {
		if stale(obj) {
			if err := r.Delete(ctx, obj); client.IgnoreNotFound(err) != nil {
				return err
			}
		}
	}
	return nil
}

// errNotOurs means an object with a name we need exists but was not created
// by this Environment.
var errNotOurs = errors.New("already exists and was not created by Runway")

// ensure creates obj if it is missing, or updates it if mutate changes it.
// Every object gets the Environment as its controller owner, which does two
// things: garbage collection removes it with the Environment, and a change to
// it wakes up the reconciler. An object somebody else made is never adopted:
// the owner may edit their namespace, and taking over their object would
// overwrite it now and delete it at expiry.
func (r *EnvironmentReconciler) ensure(ctx context.Context, f *findings, obj client.Object, mutate func()) error {
	var before, after map[string]string
	result, err := controllerutil.CreateOrUpdate(ctx, r.Client, obj, func() error {
		if obj.GetUID() != "" && !metav1.IsControlledBy(obj, f.env) {
			return errNotOurs
		}
		before = settingsOf(obj)
		mutate()
		addLabels(obj, f.env)
		after = settingsOf(obj)
		return controllerutil.SetControllerReference(f.env, obj, r.Scheme)
	})
	if err != nil {
		return fmt.Errorf("%s %s: %w", kindOf(obj, r.Scheme), client.ObjectKeyFromObject(obj), err)
	}
	seen := observedOf(obj, kindOf(obj, r.Scheme), runwayv1alpha1.BackendCluster, runwayv1alpha1.ViaRunway, after)
	if result == controllerutil.OperationResultUpdated {
		// If the record already has the new settings, nobody asked for a
		// change and this undid one made by hand. Unlike everything else in
		// the log this is noticed in passing: a crash right here loses it.
		seen.Drift = activity.Diff(before, after)
	}
	f.objects = append(f.objects, seen)
	return nil
}

func kindOf(obj client.Object, scheme *runtime.Scheme) string {
	gvk, err := apiutil.GVKForObject(obj, scheme)
	if err != nil {
		return fmt.Sprintf("%T", obj)
	}
	return gvk.Kind
}

// patchStatus writes env.Status if it differs from the original's.
func (r *EnvironmentReconciler) patchStatus(ctx context.Context, env, original *runwayv1alpha1.Environment) error {
	if equality.Semantic.DeepEqual(original.Status, env.Status) {
		return nil
	}
	return r.Status().Patch(ctx, env, client.MergeFrom(original))
}

func setReady(env *runwayv1alpha1.Environment, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
		Type:               runwayv1alpha1.ConditionReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: env.Generation,
	})
}

// deploymentReady reports whether the Deployment runs the version we asked
// for, with every pod up. The "Available" condition alone is not enough. It
// can describe the previous version. And because a rollout may take one pod
// down, it is true for a single replica that never started.
func deploymentReady(d *appsv1.Deployment) bool {
	if d.Status.ObservedGeneration < d.Generation ||
		d.Status.UpdatedReplicas < *d.Spec.Replicas || d.Status.AvailableReplicas < *d.Spec.Replicas {
		return false
	}
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentAvailable {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// environmentsForTemplate maps a changed template to the Environments built
// from it, so an edit to a template rolls out without waiting for expiry.
func (r *EnvironmentReconciler) environmentsForTemplate(ctx context.Context, tmpl client.Object) []reconcile.Request {
	var list runwayv1alpha1.EnvironmentList
	if err := r.List(ctx, &list, client.MatchingFields{templateIndex: tmpl.GetName()}); err != nil {
		logf.FromContext(ctx).Error(err, "Listing Environments for template", "template", tmpl.GetName())
		return nil
	}
	requests := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		requests = append(requests, reconcile.Request{NamespacedName: types.NamespacedName{Name: list.Items[i].Name}})
	}
	return requests
}

func environmentOfPod(_ context.Context, pod client.Object) []reconcile.Request {
	name := pod.GetLabels()[runwayv1alpha1.LabelEnvironment]
	if name == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: name}}}
}

func environmentOfNamespace(_ context.Context, obj client.Object) []reconcile.Request {
	name, ours := strings.CutPrefix(obj.GetNamespace(), runwayv1alpha1.NamespacePrefix)
	if !ours {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: name}}}
}

// CacheOptions keeps the manager's memory in proportion to Runway's own
// objects: of all pods in the cluster it only stores the labelled ones.
func CacheOptions() cache.Options {
	mine, err := labels.NewRequirement(runwayv1alpha1.LabelEnvironment, selection.Exists, nil)
	utilruntime.Must(err)
	return cache.Options{ByObject: map[client.Object]cache.ByObject{
		&corev1.Pod{}: {Label: labels.NewSelector().Add(*mine)},
	}}
}

// SetupWithManager sets up the controller with the Manager.
func (r *EnvironmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Clock == nil {
		r.Clock = clock.RealClock{}
	}
	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorder("runway")
	}
	if r.Live == nil {
		r.Live = mgr.GetAPIReader()
	}
	registerMetrics(metrics.Registry, mgr.GetClient())

	err := mgr.GetFieldIndexer().IndexField(context.Background(), &runwayv1alpha1.Environment{}, templateIndex,
		func(obj client.Object) []string {
			return []string{obj.(*runwayv1alpha1.Environment).Spec.Template}
		})
	if err != nil {
		return err
	}

	b := ctrl.NewControllerManagedBy(mgr).
		For(&runwayv1alpha1.Environment{}).
		// Watching everything we own means drift is repaired at once: delete
		// the Service by hand and the next reconcile puts it back.
		Owns(&corev1.Namespace{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ResourceQuota{}).
		Owns(&corev1.LimitRange{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Owns(&rbacv1.RoleBinding{}).
		// Pods belong to a ReplicaSet, not to us, so they are found by label.
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(environmentOfPod)).
		Watches(&runwayv1alpha1.EnvironmentTemplate{}, handler.EnqueueRequestsFromMapFunc(r.environmentsForTemplate)).
		Named("environment")
	// Optional APIs are watched only if they exist. CapabilityWatcher starts
	// the manager again when that changes.
	if r.Have.Gateway {
		b = b.Owns(newUnstructured(httpRouteKind, "", ""))
	}
	if r.Have.Addons {
		for _, gvk := range addonKinds {
			b = b.Owns(newUnstructured(gvk, "", ""))
		}
	}
	if r.Have.Cloud {
		// These belong to Crossplane's objects, not to us, so they are found
		// by the namespace they are in.
		for _, kind := range cloudKinds {
			b = b.Watches(newUnstructured(kind.gvk, "", ""), handler.EnqueueRequestsFromMapFunc(environmentOfNamespace))
		}
	}
	return b.Complete(r)
}
