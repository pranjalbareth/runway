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

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// SetupConnectionsWebhookWithManager registers the webhook for Connections in the manager.
func SetupConnectionsWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &runwayv1alpha1.Connections{}).
		WithDefaulter(&ConnectionsDefaulter{}).
		Complete()
}

// +kubebuilder:webhook:path=/mutate-runway-pranjalbareth-github-io-v1alpha1-connections,mutating=true,failurePolicy=fail,sideEffects=None,groups=runway.pranjalbareth.github.io,resources=connections,verbs=create;update,versions=v1alpha1,name=mconnections-v1alpha1.kb.io,admissionReviewVersions=v1

// ConnectionsDefaulter starts with MockCloud, which costs nothing, and stamps
// who chose the cloud. Who may choose it is not
// decided here but by RBAC: ordinary users can only read this object.
type ConnectionsDefaulter struct{}

// Default implements admission.Defaulter so a webhook will be registered for the Kind Connections.
func (d *ConnectionsDefaulter) Default(ctx context.Context, obj *runwayv1alpha1.Connections) error {
	if obj.Spec.CloudBackend == "" {
		obj.Spec.CloudBackend = runwayv1alpha1.CloudMockCloud
	}
	req, err := admission.RequestFromContext(ctx)
	if err != nil {
		return nil // called directly, not for a request
	}
	old := &runwayv1alpha1.Connections{}
	if len(req.OldObject.Raw) > 0 {
		if err := json.Unmarshal(req.OldObject.Raw, old); err != nil {
			return err
		}
	}
	// Whatever the client sent is overwritten, so the stamp cannot be forged.
	by := old.Annotations[runwayv1alpha1.AnnotationChangedBy]
	if old.Spec.CloudBackend != obj.Spec.CloudBackend {
		by = req.UserInfo.Username
	}
	delete(obj.Annotations, runwayv1alpha1.AnnotationChangedBy)
	if by != "" {
		if obj.Annotations == nil {
			obj.Annotations = map[string]string{}
		}
		obj.Annotations[runwayv1alpha1.AnnotationChangedBy] = by
	}
	return nil
}
