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

package v1alpha1

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/plan"
)

const (
	// DefaultTTL is used when an Environment is created without spec.ttl.
	DefaultTTL = 24 * time.Hour
	// MaxEnvironmentsPerOwner is how many Environments one user may have at once.
	MaxEnvironmentsPerOwner = 3
	// maxLabelValueLength is the Kubernetes limit for a label value.
	maxLabelValueLength = 63
)

var environmentKind = runwayv1alpha1.SchemeGroupVersion.WithKind("Environment").GroupKind()

// SetupEnvironmentWebhookWithManager registers the webhook for Environment in the manager.
func SetupEnvironmentWebhookWithManager(mgr ctrl.Manager) error {
	self, err := whoAmI(mgr)
	if err != nil {
		return err
	}
	return ctrl.NewWebhookManagedBy(mgr, &runwayv1alpha1.Environment{}).
		// Admission reads go straight to the API server instead of the
		// informer cache, so an Environment created a moment ago is counted.
		WithValidator(&EnvironmentValidator{Reader: mgr.GetAPIReader()}).
		WithDefaulter(&EnvironmentDefaulter{Self: self, Clock: clock.RealClock{}}).
		Complete()
}

// whoAmI asks the API server for the manager's own username. The webhook uses
// it to tell the controller's writes from a person's, without the name of a
// service account being written down anywhere.
func whoAmI(mgr ctrl.Manager) (string, error) {
	clientset, err := kubernetes.NewForConfig(mgr.GetConfig())
	if err != nil {
		return "", err
	}
	review, err := clientset.AuthenticationV1().SelfSubjectReviews().Create(context.Background(),
		&authenticationv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("asking the API server who we are: %w", err)
	}
	return review.Status.UserInfo.Username, nil
}

// +kubebuilder:webhook:path=/mutate-runway-pranjalbareth-github-io-v1alpha1-environment,mutating=true,failurePolicy=fail,sideEffects=None,groups=runway.pranjalbareth.github.io,resources=environments,verbs=create;update,versions=v1alpha1,name=menvironment-v1alpha1.kb.io,admissionReviewVersions=v1

// EnvironmentDefaulter fills in the fields a user may leave out, and stamps
// who made the request.
type EnvironmentDefaulter struct {
	// Self is the controller's own username. Its writes are not a person's.
	Self  string
	Clock clock.PassiveClock
}

// Default implements admission.Defaulter so a webhook will be registered for the Kind Environment.
func (d *EnvironmentDefaulter) Default(ctx context.Context, obj *runwayv1alpha1.Environment) error {
	if obj.Spec.TTL.Duration == 0 {
		obj.Spec.TTL.Duration = DefaultTTL
	}

	if len(obj.Spec.Template) <= maxLabelValueLength {
		if obj.Labels == nil {
			obj.Labels = map[string]string{}
		}
		obj.Labels[runwayv1alpha1.LabelTemplate] = obj.Spec.Template
	}

	// On create, the owner is whoever the API server authenticated. Users do
	// not have to type it, and the validator rejects any other value, so the
	// per-owner limit cannot be dodged by naming someone else.
	req, err := admission.RequestFromContext(ctx)
	if err != nil {
		return nil // called directly, not for a request
	}
	if req.Operation == admissionv1.Create && obj.Spec.Owner == "" {
		obj.Spec.Owner = req.UserInfo.Username
	}
	return d.stamp(req, obj)
}

// stamp records which user is behind a request, for the activity log.
//
// The stamps are annotations, and a client can put anything in an annotation.
// So whatever the client sent is thrown away first: the old values are put
// back, and only the authenticated username is ever written.
func (d *EnvironmentDefaulter) stamp(req admission.Request, obj *runwayv1alpha1.Environment) error {
	old := &runwayv1alpha1.Environment{}
	if len(req.OldObject.Raw) > 0 {
		if err := json.Unmarshal(req.OldObject.Raw, old); err != nil {
			return err
		}
	}
	if obj.Annotations == nil {
		obj.Annotations = map[string]string{}
	}
	_, deleting := obj.Annotations[runwayv1alpha1.AnnotationDeleteRequested]
	delete(obj.Annotations, runwayv1alpha1.AnnotationDeleteRequested)
	for _, key := range []string{runwayv1alpha1.AnnotationChangedBy, runwayv1alpha1.AnnotationDeleteRequestedBy} {
		if value, had := old.Annotations[key]; had {
			obj.Annotations[key] = value
		} else {
			delete(obj.Annotations, key)
		}
	}

	user := req.UserInfo.Username
	if user == d.Self {
		return nil
	}
	// Only a changed spec changes the stamp. If alice edits and bob then adds
	// a label, the edit is still alice's.
	if req.Operation == admissionv1.Create || !equality.Semantic.DeepEqual(old.Spec, obj.Spec) {
		obj.Annotations[runwayv1alpha1.AnnotationChangedBy] = user
	}
	if deleting && req.Operation == admissionv1.Update {
		obj.Annotations[runwayv1alpha1.AnnotationDeleteRequestedBy] = d.Clock.Now().UTC().Format(time.RFC3339) + " " + user
	}
	return nil
}

// The verbs stay create;update on purpose: with failurePolicy=fail, also
// intercepting DELETE would let a webhook outage block cleanup.
// +kubebuilder:webhook:path=/validate-runway-pranjalbareth-github-io-v1alpha1-environment,mutating=false,failurePolicy=fail,sideEffects=None,groups=runway.pranjalbareth.github.io,resources=environments,verbs=create;update,versions=v1alpha1,name=venvironment-v1alpha1.kb.io,admissionReviewVersions=v1

// EnvironmentValidator enforces the rules that need other objects: the
// template must exist, the request must fit it (internal/plan decides that),
// the TTL must fit too, and each owner gets a limited number of Environments.
// Rules that only need the object itself live
// in the ValidatingAdmissionPolicy under config/admission.
type EnvironmentValidator struct {
	Reader client.Reader
}

// ValidateCreate implements admission.Validator so a webhook will be registered for the type Environment.
func (v *EnvironmentValidator) ValidateCreate(ctx context.Context, obj *runwayv1alpha1.Environment) (admission.Warnings, error) {
	spec := field.NewPath("spec")

	if req, err := admission.RequestFromContext(ctx); err == nil && obj.Spec.Owner != req.UserInfo.Username {
		return nil, invalid(obj, field.Forbidden(spec.Child("owner"),
			fmt.Sprintf("must be empty or your own username %q", req.UserInfo.Username)))
	}

	tmpl, ferr := v.template(ctx, obj)
	if ferr != nil {
		return nil, invalid(obj, ferr)
	}
	if obj.Spec.TTL.Duration > tmpl.Spec.MaxTTL.Duration {
		return nil, invalid(obj, field.Invalid(spec.Child("ttl"), obj.Spec.TTL.Duration.String(),
			fmt.Sprintf("template %q allows at most %s at creation", tmpl.Name, tmpl.Spec.MaxTTL.Duration)))
	}
	if _, err := plan.Resolve(obj, tmpl); err != nil {
		return nil, invalid(obj, plan.FieldErrors(err)...)
	}

	// Environments that are still being deleted count too: their namespace
	// and workloads exist until the finalizer lets go.
	var all runwayv1alpha1.EnvironmentList
	if err := v.Reader.List(ctx, &all); err != nil {
		return nil, apierrors.NewInternalError(err)
	}
	owned := 0
	for i := range all.Items {
		if all.Items[i].Spec.Owner == obj.Spec.Owner {
			owned++
		}
	}
	if owned >= MaxEnvironmentsPerOwner {
		return nil, invalid(obj, field.Forbidden(spec.Child("owner"),
			fmt.Sprintf("%q already has %d environments (limit %d); delete one first", obj.Spec.Owner, owned, MaxEnvironmentsPerOwner)))
	}
	return nil, nil
}

// ValidateUpdate implements admission.Validator so a webhook will be registered for the type Environment.
func (v *EnvironmentValidator) ValidateUpdate(ctx context.Context, oldObj, newObj *runwayv1alpha1.Environment) (admission.Warnings, error) {
	// Never stand in the way of deletion: removing the finalizer is an update.
	if !newObj.DeletionTimestamp.IsZero() {
		return nil, nil
	}
	// Only a changed spec needs checking. Everything else (labels, the
	// controller adding its finalizer) passes without reading the template.
	if equality.Semantic.DeepEqual(newObj.Spec, oldObj.Spec) {
		return nil, nil
	}

	tmpl, ferr := v.template(ctx, newObj)
	if ferr != nil {
		return nil, invalid(newObj, ferr)
	}
	if newObj.Spec.TTL.Duration != oldObj.Spec.TTL.Duration && newObj.Spec.TTL.Duration > tmpl.Spec.MaxLifetime.Duration {
		return nil, invalid(newObj, field.Invalid(field.NewPath("spec", "ttl"), newObj.Spec.TTL.Duration.String(),
			fmt.Sprintf("template %q allows a total lifetime of at most %s", tmpl.Name, tmpl.Spec.MaxLifetime.Duration)))
	}

	// A template can be edited after an environment was built from it, so the
	// environment may no longer fit. Extending it must still work: check the
	// plan only when something other than the TTL changed.
	rest := newObj.Spec.DeepCopy()
	rest.TTL = oldObj.Spec.TTL
	if equality.Semantic.DeepEqual(*rest, oldObj.Spec) {
		return nil, nil
	}
	if _, err := plan.Resolve(newObj, tmpl); err != nil {
		return nil, invalid(newObj, plan.FieldErrors(err)...)
	}
	return nil, nil
}

// ValidateDelete implements admission.Validator so a webhook will be registered for the type Environment.
// It is never called because the webhook is not registered for DELETE.
func (v *EnvironmentValidator) ValidateDelete(context.Context, *runwayv1alpha1.Environment) (admission.Warnings, error) {
	return nil, nil
}

func (v *EnvironmentValidator) template(ctx context.Context, env *runwayv1alpha1.Environment) (*runwayv1alpha1.EnvironmentTemplate, *field.Error) {
	path := field.NewPath("spec", "template")
	tmpl := &runwayv1alpha1.EnvironmentTemplate{}
	err := v.Reader.Get(ctx, types.NamespacedName{Name: env.Spec.Template}, tmpl)
	switch {
	case apierrors.IsNotFound(err):
		return nil, field.NotFound(path, env.Spec.Template)
	case err != nil:
		return nil, field.InternalError(path, err)
	}
	return tmpl, nil
}

func invalid(env *runwayv1alpha1.Environment, errs ...*field.Error) error {
	return apierrors.NewInvalid(environmentKind, env.Name, errs)
}
