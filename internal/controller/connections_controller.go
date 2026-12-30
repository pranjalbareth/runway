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
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/discovery"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
)

const (
	// connectionCheck is how often every connection is tried.
	connectionCheck = 20 * time.Second
	// answerWithin is how long a cloud may take to answer before it counts as
	// offline. Together with connectionCheck it keeps the state no more than
	// about a minute behind.
	answerWithin = 40 * time.Second
	// maxChanges is how much history the Connections object keeps.
	maxChanges = 50

	// GatewayName is the one shared Gateway, in Runway's own namespace.
	GatewayName = "runway"

	crossplaneNamespace = "crossplane-system"
	stateTrue           = "True"
	fieldKind           = "kind"
	fieldName           = "name"
	// packagePermissions grants rights while a Crossplane package is being
	// installed. What is installed already runs without it.
	packagePermissions = "crossplane-rbac-manager"
	// providerBookkeeping is in the provider's errors about its own notes in
	// Kubernetes. They say nothing about the cloud and pass by themselves.
	providerBookkeeping = "cannot track ProviderConfig usage"
	// askedTag carries the time of the question on a probe object.
	askedTag = "asked"
)

var (
	providerKind = schema.GroupVersionKind{Group: "pkg.crossplane.io", Version: "v1", Kind: "Provider"}
	functionKind = schema.GroupVersionKind{Group: "pkg.crossplane.io", Version: "v1", Kind: "Function"}
)

// ConnectionsReconciler keeps the one Connections object up to date: what
// Runway depends on, and whether each of those things works right now.
//
// It has no cloud credentials. To find out whether a cloud answers, it asks
// Crossplane to read something there and looks at how that went.
type ConnectionsReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Clock  clock.PassiveClock
	// Live reads from the API server, past the cache. Defaults to Client.
	Live      client.Reader
	Discovery discovery.DiscoveryInterface
	Have      Capabilities
	// SystemNamespace is where Runway, its Gateway and the probes live.
	SystemNamespace string
	ClusterName     string
	// MockCloudHealth is the URL that says whether MockCloud is alive.
	MockCloudHealth string
}

// +kubebuilder:rbac:groups=runway.pranjalbareth.github.io,resources=connections,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=runway.pranjalbareth.github.io,resources=connections/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gateways,verbs=get
// +kubebuilder:rbac:groups=pkg.crossplane.io,resources=providers;functions,verbs=get;list
// +kubebuilder:rbac:groups=aws.m.upbound.io,resources=clusterproviderconfigs,verbs=get
// +kubebuilder:rbac:groups=iam.aws.m.upbound.io,resources=users,namespace=system,verbs=create;update;patch;delete

// Reconcile checks every connection and writes down what it found. What it
// compares with is the object's own status, so it remembers nothing itself.
func (r *ConnectionsReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	conns := &runwayv1alpha1.Connections{}
	if err := r.Get(ctx, req.NamespacedName, conns); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.createDefault(ctx)
		}
		return ctrl.Result{}, err
	}
	before := conns.DeepCopy()
	now := metav1.NewTime(r.Clock.Now().UTC().Truncate(time.Second))

	r.recordBackend(conns, now)
	for _, check := range []func(context.Context, *runwayv1alpha1.ConnectionStatus) error{
		r.checkKubernetes, r.checkPublicURLs, r.checkCrossplane, r.checkMockCloud, r.checkAWS,
	} {
		found := runwayv1alpha1.ConnectionStatus{LastChecked: now}
		if err := check(ctx, &found); err != nil {
			return ctrl.Result{}, err
		}
		record(conns, found, now)
	}

	if !equality.Semantic.DeepEqual(before.Status, conns.Status) {
		if err := r.Status().Patch(ctx, conns, client.MergeFrom(before)); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: connectionCheck}, nil
}

func (r *ConnectionsReconciler) createDefault(ctx context.Context) error {
	err := r.Create(ctx, &runwayv1alpha1.Connections{
		ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName},
		Spec:       runwayv1alpha1.ConnectionsSpec{CloudBackend: runwayv1alpha1.CloudMockCloud},
	})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

// recordBackend notices that an admin chose another cloud. The webhook has
// stamped who did.
func (r *ConnectionsReconciler) recordBackend(c *runwayv1alpha1.Connections, now metav1.Time) {
	from, to := c.Status.CloudBackend, c.Spec.CloudBackend
	if from == to {
		return
	}
	c.Status.CloudBackend = to
	if from == "" {
		return // the first look
	}
	user := c.Annotations[runwayv1alpha1.AnnotationChangedBy]
	if user == "" {
		user = runwayv1alpha1.ActorUnknown
	}
	addChange(c, runwayv1alpha1.ConnectionChange{
		Time: now, What: "cloudBackend", From: string(from), To: string(to), User: user,
		Message: fmt.Sprintf("%s switched new environments from %s to %s", user, backendWords(from), backendWords(to)),
	})
}

func backendWords(b runwayv1alpha1.CloudBackend) string {
	if b == runwayv1alpha1.CloudNone {
		return "no cloud"
	}
	return activity.CloudName(runwayv1alpha1.Backend(b))
}

// record stores what was found about one connection, and a line of history if
// its state changed.
func record(c *runwayv1alpha1.Connections, found runwayv1alpha1.ConnectionStatus, now metav1.Time) {
	old, known := c.Get(found.Name)
	if found.State == "" {
		// Asked, but no answer yet: what was true a moment ago still stands.
		old.LastChecked = found.LastChecked
		if !known {
			old.State, old.Message = runwayv1alpha1.StateOffline, "Waiting for the first answer"
		}
		found = old
	}
	if found.LastWorked == nil {
		found.LastWorked = old.LastWorked
	}
	if known && old.State != found.State {
		addChange(c, runwayv1alpha1.ConnectionChange{
			Time: now, What: string(found.Name), From: string(old.State), To: string(found.State),
			Message: fmt.Sprintf("%s %s: %s", ConnectionTitle(found.Name), stateWords(found.State), found.Message),
		})
	}
	i := slices.IndexFunc(c.Status.Connections, func(s runwayv1alpha1.ConnectionStatus) bool { return s.Name == found.Name })
	if i < 0 {
		c.Status.Connections = append(c.Status.Connections, found)
	} else {
		c.Status.Connections[i] = found
	}
}

func addChange(c *runwayv1alpha1.Connections, change runwayv1alpha1.ConnectionChange) {
	c.Status.Changes = append(c.Status.Changes, change)
	if extra := len(c.Status.Changes) - maxChanges; extra > 0 {
		c.Status.Changes = slices.Delete(c.Status.Changes, 0, extra)
	}
}

// ConnectionTitle is how people write the name of a connection.
func ConnectionTitle(name runwayv1alpha1.ConnectionName) string {
	switch name {
	case runwayv1alpha1.ConnectionKubernetes:
		return "Kubernetes"
	case runwayv1alpha1.ConnectionPublicURLs:
		return "Public URLs"
	case runwayv1alpha1.ConnectionCrossplane:
		return "Crossplane"
	case runwayv1alpha1.ConnectionMockCloud:
		return "MockCloud"
	case runwayv1alpha1.ConnectionAWS:
		return "AWS"
	}
	return string(name)
}

func stateWords(s runwayv1alpha1.ConnectionState) string {
	switch s {
	case runwayv1alpha1.StateConnected:
		return "is connected"
	case runwayv1alpha1.StateOffline:
		return "went offline"
	}
	return "is not set up"
}

func connected(s *runwayv1alpha1.ConnectionStatus, message string, details map[string]string) {
	at := s.LastChecked
	s.State, s.Message, s.Details, s.LastWorked = runwayv1alpha1.StateConnected, message, details, &at
}

func offline(s *runwayv1alpha1.ConnectionStatus, message string) {
	s.State, s.Message = runwayv1alpha1.StateOffline, message
}

func notSetUp(s *runwayv1alpha1.ConnectionStatus, message string) {
	s.State, s.Message = runwayv1alpha1.StateNotSetUp, message
}

func (r *ConnectionsReconciler) checkKubernetes(ctx context.Context, s *runwayv1alpha1.ConnectionStatus) error {
	s.Name = runwayv1alpha1.ConnectionKubernetes
	version, err := r.Discovery.ServerVersion()
	if err != nil {
		return err // then the status could not be written either
	}
	var nodes corev1.NodeList
	if err := r.live().List(ctx, &nodes); err != nil {
		return err
	}
	ready := 0
	for _, n := range nodes.Items {
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
				ready++
			}
		}
	}
	connected(s, "The API server answers", map[string]string{
		"version": version.GitVersion, "nodes": fmt.Sprintf("%d of %d ready", ready, len(nodes.Items)), "cluster": r.ClusterName,
	})
	return nil
}

func (r *ConnectionsReconciler) checkPublicURLs(ctx context.Context, s *runwayv1alpha1.ConnectionStatus) error {
	s.Name = runwayv1alpha1.ConnectionPublicURLs
	if !r.Have.Gateway {
		notSetUp(s, "The Gateway API is not installed")
		return nil
	}
	gw := newUnstructured(gatewayKind, r.SystemNamespace, GatewayName)
	if err := r.live().Get(ctx, client.ObjectKeyFromObject(gw), gw); err != nil {
		if apierrors.IsNotFound(err) {
			notSetUp(s, fmt.Sprintf("The Gateway %s/%s does not exist", r.SystemNamespace, GatewayName))
			return nil
		}
		return err
	}
	status, _, message, _ := condition(gw, "Programmed")
	if status != stateTrue {
		offline(s, "The gateway is not running: "+orElse(message, "nothing has picked it up"))
		return nil
	}
	connected(s, "The gateway is running", map[string]string{
		"gateway": r.SystemNamespace + "/" + GatewayName, "class": nested(gw, "spec", "gatewayClassName"),
	})
	return nil
}

func (r *ConnectionsReconciler) checkCrossplane(ctx context.Context, s *runwayv1alpha1.ConnectionStatus) error {
	s.Name = runwayv1alpha1.ConnectionCrossplane
	if !r.Have.Addons {
		notSetUp(s, "Crossplane, or Runway's add-ons for it, is not installed")
		return nil
	}
	// The pods first: when they are down nobody updates the rest.
	var deploys appsv1.DeploymentList
	if err := r.live().List(ctx, &deploys, client.InNamespace(crossplaneNamespace)); err != nil {
		return err
	}
	for i := range deploys.Items {
		d := &deploys.Items[i]
		if d.Name == packagePermissions {
			continue
		}
		if d.Spec.Replicas != nil && *d.Spec.Replicas > 0 && d.Status.AvailableReplicas == 0 {
			offline(s, fmt.Sprintf("Its program %q is not running", d.Name))
			return nil
		}
	}
	details := map[string]string{}
	for _, gvk := range []schema.GroupVersionKind{functionKind, providerKind} {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk)
		if err := r.live().List(ctx, list); err != nil {
			if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
				notSetUp(s, "Crossplane is not installed")
				return nil
			}
			return err
		}
		for i := range list.Items {
			p := &list.Items[i]
			if status, _, message, _ := condition(p, "Healthy"); status != stateTrue {
				offline(s, fmt.Sprintf("%s %q is not healthy: %s", gvk.Kind, p.GetName(), orElse(message, "it is still starting")))
				return nil
			}
			_, version, _ := cutLast(nested(p, "spec", "package"), ":")
			details[p.GetName()] = version
		}
	}
	connected(s, "It is healthy and serves the add-ons", details)
	return nil
}

func (r *ConnectionsReconciler) checkMockCloud(ctx context.Context, s *runwayv1alpha1.ConnectionStatus) error {
	s.Name = runwayv1alpha1.ConnectionMockCloud
	if err := r.checkCloud(ctx, s, runwayv1alpha1.CloudMockCloud); err != nil || s.State == runwayv1alpha1.StateNotSetUp {
		return err
	}
	// The health endpoint notices a dead MockCloud sooner than a read through
	// the provider does, which first tries again a few times.
	if r.MockCloudHealth != "" {
		if err := healthy(ctx, r.MockCloudHealth); err != nil {
			offline(s, "MockCloud does not answer at "+r.MockCloudHealth)
		}
	}
	return nil
}

func (r *ConnectionsReconciler) checkAWS(ctx context.Context, s *runwayv1alpha1.ConnectionStatus) error {
	s.Name = runwayv1alpha1.ConnectionAWS
	return r.checkCloud(ctx, s, runwayv1alpha1.CloudAWS)
}

// checkCloud reads one IAM user through a provider config.
//
// The user is an observe-only managed resource: Crossplane reads it and never
// creates, changes or deletes it. Every answer is used once. After a success
// the probe is deleted, and the next check makes a new one. A new probe has no
// answer yet, so an old one can never pass for it. After a failure the probe
// stays: Crossplane keeps trying, and its success is then a fresh answer too.
func (r *ConnectionsReconciler) checkCloud(ctx context.Context, s *runwayv1alpha1.ConnectionStatus, backend runwayv1alpha1.CloudBackend) error {
	name := backendWords(backend)
	if !r.Have.Cloud {
		notSetUp(s, "Crossplane's AWS provider is not installed")
		return nil
	}
	config := newUnstructured(providerConfigKind, "", string(backend))
	err := r.live().Get(ctx, client.ObjectKeyFromObject(config), config)
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	probe := newUnstructured(iamUserKind, r.SystemNamespace, "probe-"+string(backend))
	if err != nil || config.GetDeletionTimestamp() != nil {
		// The probe uses the config, and a config in use cannot be deleted.
		if derr := r.Delete(ctx, probe); client.IgnoreNotFound(derr) != nil {
			return derr
		}
		notSetUp(s, name+" has no provider config")
		return nil
	}

	if err := releaseUsages(ctx, r.Client, r.live(), r.SystemNamespace); err != nil {
		return err
	}

	now := r.Clock.Now()
	err = r.live().Get(ctx, client.ObjectKeyFromObject(probe), probe)
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	if err != nil {
		fillProbe(probe, config, now)
		return r.Create(ctx, probe)
	}

	asked, _ := time.Parse(time.RFC3339, nested(probe, "spec", "forProvider", "tags", askedTag))
	status, _, message, _ := condition(probe, "Synced")
	if strings.Contains(message, providerBookkeeping) {
		status = "" // it did not get as far as asking the cloud, and tries again
	}
	switch {
	case status == "False":
		offline(s, cloudProblem(name, message))
		return nil
	case status != stateTrue || probe.GetDeletionTimestamp() != nil:
		// No answer yet, or the last one was used and the probe is on its way
		// out. Crossplane needs the cloud for that too.
		since := asked
		if gone := probe.GetDeletionTimestamp(); gone != nil {
			since = gone.Time
		}
		if now.Sub(since) > answerWithin {
			offline(s, name+" did not answer")
		}
		return nil
	}
	details := map[string]string{activity.SettingRegion: config.GetAnnotations()[runwayv1alpha1.AnnotationRegion]}
	if account := accountOf(nested(probe, "status", "atProvider", "arn")); account != "" {
		details["account"] = account
	}
	connected(s, name+" answered", details)
	at := metav1.NewTime(now.UTC().Truncate(time.Second))
	s.LastWorked = &at
	return client.IgnoreNotFound(r.Delete(ctx, probe))
}

func fillProbe(probe, config *unstructured.Unstructured, now time.Time) {
	user := config.GetAnnotations()[runwayv1alpha1.AnnotationProbeUser]
	probe.SetAnnotations(map[string]string{"crossplane.io/external-name": user})
	probe.SetLabels(map[string]string{managedByLabel: managedByRunway})
	probe.Object["spec"] = map[string]any{
		"managementPolicies": []any{"Observe"},
		"providerConfigRef":  map[string]any{fieldKind: providerConfigKind.Kind, fieldName: config.GetName()},
		"forProvider":        map[string]any{"tags": map[string]any{askedTag: now.UTC().Format(time.RFC3339)}},
	}
}

// accountOf takes the account ID out of an ARN such as
// arn:aws:iam::123456789012:user/name.
func accountOf(arn string) string {
	if parts := strings.Split(arn, ":"); len(parts) > 5 {
		return parts[4]
	}
	return ""
}

var requestID = regexp.MustCompile(`(?i)request ?id: [0-9a-z-]*,? *`)

// cloudProblem turns a provider's error into a sentence.
func cloudProblem(cloud, message string) string {
	lower := strings.ToLower(message)
	for _, sign := range []string{"connection refused", "no such host", "i/o timeout", "deadline exceeded", "connection reset", "no route to host", "eof"} {
		if strings.Contains(lower, sign) {
			return cloud + " did not answer"
		}
	}
	for _, sign := range []string{"invalidclienttokenid", "invalidaccesskeyid", "signaturedoesnotmatch", "expiredtoken", "unrecognizedclient"} {
		if strings.Contains(lower, sign) {
			return cloud + " refused Runway's credentials"
		}
	}
	if strings.Contains(lower, "accessdenied") || strings.Contains(lower, "not authorized") {
		return cloud + " does not allow Runway to do this"
	}
	// Every attempt has its own request ID. Without this the log would take
	// each retry for a new problem.
	message = requestID.ReplaceAllString(message, "")
	// The useful part of a wrapped error is at its end.
	const longest = 200
	if len(message) > longest {
		message = "..." + strings.ToValidUTF8(message[len(message)-longest:], "")
	}
	return orElse(message, cloud+" has not finished yet")
}

func orElse(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

func healthy(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", url, res.Status)
	}
	return nil
}

func (r *ConnectionsReconciler) live() client.Reader {
	if r.Live != nil {
		return r.Live
	}
	return r.Client
}

// SetupWithManager sets up the controller with the Manager.
func (r *ConnectionsReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Clock == nil {
		r.Clock = clock.RealClock{}
	}
	if r.Live == nil {
		r.Live = mgr.GetAPIReader()
	}
	// The object has to exist before anything can reconcile it. The webhook
	// may need a moment to come up, so this is tried until it works.
	err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		_ = wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
			err := r.createDefault(ctx)
			if err != nil {
				logf.FromContext(ctx).Info("Could not create the Connections object yet", "error", err.Error())
			}
			return err == nil, nil
		})
		return nil
	}))
	if err != nil {
		return err
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&runwayv1alpha1.Connections{}).
		Named("connections").
		Complete(r)
}

// cloudNow reads which cloud new environments use.
func (r *EnvironmentReconciler) cloudNow(ctx context.Context) (runwayv1alpha1.CloudBackend, error) {
	conns := &runwayv1alpha1.Connections{}
	err := r.live().Get(ctx, types.NamespacedName{Name: runwayv1alpha1.ConnectionsName}, conns)
	if apierrors.IsNotFound(err) || conns.Spec.CloudBackend == "" {
		return runwayv1alpha1.CloudMockCloud, client.IgnoreNotFound(err)
	}
	return conns.Spec.CloudBackend, err
}
