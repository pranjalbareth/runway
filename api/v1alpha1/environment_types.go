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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// EnvironmentPhase is a one-word summary of where an Environment is in its
// lifecycle. It is computed on every reconcile and never used as input.
type EnvironmentPhase string

const (
	// PhasePending means the Environment is accepted but something blocks
	// provisioning (see the Ready condition for the reason).
	PhasePending EnvironmentPhase = "Pending"
	// PhaseProvisioning means the objects exist but the workload is not available yet.
	PhaseProvisioning EnvironmentPhase = "Provisioning"
	// PhaseReady means the workload is available.
	PhaseReady EnvironmentPhase = "Ready"
	// PhaseExpiring means the TTL has run out and the Environment is being deleted.
	PhaseExpiring EnvironmentPhase = "Expiring"
	// PhaseDeleting means the Environment is waiting for its namespace to be gone.
	PhaseDeleting EnvironmentPhase = "Deleting"
)

const (
	// ConditionReady is the single condition type an Environment reports.
	ConditionReady = "Ready"

	// Reasons used on the Ready condition.
	ReasonAvailable         = "WorkloadAvailable"
	ReasonProvisioning      = "Provisioning"
	ReasonTemplateNotFound  = "TemplateNotFound"
	ReasonNamespaceConflict = "NamespaceConflict"
	ReasonExpired           = "Expired"
	ReasonDeleting          = "Deleting"
	// ReasonInvalidPlan means the template was edited so that this
	// environment's choices no longer fit it.
	ReasonInvalidPlan = "InvalidPlan"
	// ReasonObjectConflict means an object with a name Runway needs already
	// exists in the namespace and was not created by Runway.
	ReasonObjectConflict = "ObjectConflict"
	// ReasonConnectionMissing means the environment asks for something this
	// cluster is not connected to. The message names it.
	ReasonConnectionMissing = "ConnectionMissing"
)

const (
	// Finalizer makes Environment deletion wait until its namespace is fully gone.
	Finalizer = "runway.pranjalbareth.github.io/finalizer"
	// LabelEnvironment is set on every object the operator creates.
	LabelEnvironment = "runway.pranjalbareth.github.io/environment"
	// LabelTemplate records which template an Environment was created from.
	LabelTemplate = "runway.pranjalbareth.github.io/template"
	// LabelComponent names the component a Deployment, Service or pod belongs to.
	LabelComponent = "runway.pranjalbareth.github.io/component"
	// NamespacePrefix is put in front of the Environment name to get its namespace.
	NamespacePrefix = "env-"
)

// ComponentOverride changes one component of the template. If the template is
// a custom one, it is a whole component and needs an image and a port.
type ComponentOverride struct {
	// name of the template component to change.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=30
	Name string `json:"name"`

	// image replaces the template's container image.
	// +optional
	// +kubebuilder:validation:MaxLength=255
	Image string `json:"image,omitempty"`

	// port the program listens on. Only for components of a custom template.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port,omitempty"`

	// command replaces the image's entrypoint. Only for components of a
	// custom template.
	// +optional
	// +kubebuilder:validation:MaxItems=20
	Command []string `json:"command,omitempty"`

	// replicas replaces the template's number of pods.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10
	Replicas *int32 `json:"replicas,omitempty"`

	// env adds variables, or replaces template variables with the same name.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=30
	Env []EnvVar `json:"env,omitempty"`
}

// EnvironmentSpec defines the desired state of Environment
type EnvironmentSpec struct {
	// template is the name of the EnvironmentTemplate to build from.
	// +required
	// +kubebuilder:validation:MinLength=1
	Template string `json:"template"`

	// owner is the user who gets edit rights in the environment's namespace.
	// The defaulting webhook sets it to the authenticated user on create.
	// +optional
	Owner string `json:"owner,omitempty"`

	// ttl is how long the environment lives, counted from its creation.
	// To extend an environment, raise this value. Defaults to 24h.
	// +optional
	TTL metav1.Duration `json:"ttl,omitzero"`

	// size is one of the template's sizes. Defaults to the first.
	// +optional
	// +kubebuilder:validation:MaxLength=20
	Size string `json:"size,omitempty"`

	// publicURL gives the environment an address outside the cluster.
	// +optional
	PublicURL bool `json:"publicURL,omitempty"`

	// addons are backing services to add, from those the template allows.
	// +optional
	// +listType=set
	Addons []AddonName `json:"addons,omitempty"`

	// components override parts of the template, by component name. With a
	// custom template they are all there is, and the first gets public traffic.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=4
	Components []ComponentOverride `json:"components,omitempty"`
}

// Backend is where an add-on really runs.
// +kubebuilder:validation:Enum=cluster;mockcloud;aws
type Backend string

const (
	// BackendCluster means the add-on runs in the environment's namespace.
	BackendCluster Backend = "cluster"
	// BackendMockCloud means the add-on runs on MockCloud, the AWS emulator.
	BackendMockCloud Backend = "mockcloud"
	// BackendAWS means the add-on runs on real AWS.
	BackendAWS Backend = "aws"
)

// AddonStatus is what is known about one add-on.
type AddonStatus struct {
	// name of the add-on.
	Name AddonName `json:"name"`

	// backend it was created on. It never changes afterwards.
	// +optional
	Backend Backend `json:"backend,omitempty"`

	// ready is true once the add-on can be used.
	Ready bool `json:"ready"`

	// message says what is being waited for, or what went wrong.
	// +optional
	Message string `json:"message,omitempty"`

	// secretName is the Secret in the environment's namespace that holds the
	// connection details. The details themselves are never copied here.
	// +optional
	SecretName string `json:"secretName,omitempty"`
}

// EnvironmentStatus defines the observed state of Environment.
type EnvironmentStatus struct {
	// phase is a one-word summary of the lifecycle state.
	// +optional
	Phase EnvironmentPhase `json:"phase,omitempty"`

	// expiresAt is creationTimestamp + spec.ttl. The environment is deleted
	// on the first reconcile at or after this time.
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// namespace is the namespace created for this environment.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// url is the in-cluster address of the workload.
	// +optional
	URL string `json:"url,omitempty"`

	// externalURL is the public address. It is set only once the Gateway has
	// accepted the route, so an address shown here works.
	// +optional
	ExternalURL string `json:"externalURL,omitempty"`

	// addons reports each backing service.
	// +listType=map
	// +listMapKey=name
	// +optional
	Addons []AddonStatus `json:"addons,omitempty"`

	// observedGeneration is the spec generation the status was computed from.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions holds the Ready condition.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=env
// +kubebuilder:printcolumn:name="Template",type=string,JSONPath=`.spec.template`
// +kubebuilder:printcolumn:name="Owner",type=string,JSONPath=`.spec.owner`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Expires",type=string,JSONPath=`.status.expiresAt`
// +kubebuilder:printcolumn:name="URL",type=string,JSONPath=`.status.externalURL`,priority=1

// Environment is the Schema for the environments API
type Environment struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Environment
	// +required
	Spec EnvironmentSpec `json:"spec"`

	// status defines the observed state of Environment
	// +optional
	Status EnvironmentStatus `json:"status,omitzero"`
}

// NamespaceName returns the name of the namespace this Environment owns.
func (e *Environment) NamespaceName() string {
	return NamespacePrefix + e.Name
}

// +kubebuilder:object:root=true

// EnvironmentList contains a list of Environment
type EnvironmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Environment `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Environment{}, &EnvironmentList{})
		return nil
	})
}
