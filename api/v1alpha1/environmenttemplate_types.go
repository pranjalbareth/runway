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
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// AddonName is a backing service an environment can ask for.
// +kubebuilder:validation:Enum=postgres;bucket;queue;table;topic
type AddonName string

const (
	// AddonPostgres is a throwaway database that runs in the environment's namespace.
	AddonPostgres AddonName = "postgres"
	// AddonBucket is an S3 bucket.
	AddonBucket AddonName = "bucket"
	// AddonQueue is an SQS queue with a dead-letter queue.
	AddonQueue AddonName = "queue"
	// AddonTable is a DynamoDB table with the keys pk and sk.
	AddonTable AddonName = "table"
	// AddonTopic is an SNS topic. With a queue in the same environment, that
	// queue gets every message.
	AddonTopic AddonName = "topic"
)

// EnvVar is one plain environment variable. It is not a place for secrets:
// anyone who may read the template or the Environment can read the value.
type EnvVar struct {
	// name of the variable.
	// +required
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	// +kubebuilder:validation:MaxLength=128
	Name string `json:"name"`

	// value of the variable. $(OTHER) refers to a variable an add-on provides.
	// +optional
	// +kubebuilder:validation:MaxLength=4096
	Value string `json:"value,omitempty"`
}

// TemplateComponent is one part of the application. It becomes one
// Deployment and one Service, both named after the component, so components
// reach each other at http://<name>:<port>.
type TemplateComponent struct {
	// name of the component.
	// +required
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=30
	Name string `json:"name"`

	// image is the default container image.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	Image string `json:"image"`

	// port is the container port the Service exposes.
	// +required
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`

	// replicas is the default number of pods. Defaults to 1.
	// +optional
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10
	Replicas int32 `json:"replicas,omitempty"`

	// command replaces the image's entrypoint.
	// +optional
	// +kubebuilder:validation:MaxItems=20
	Command []string `json:"command,omitempty"`

	// args replaces the image's arguments. It lets a template run a small
	// program on a stock public image instead of publishing its own.
	// +optional
	// +kubebuilder:validation:MaxItems=20
	Args []string `json:"args,omitempty"`

	// env holds plain environment variables.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=30
	Env []EnvVar `json:"env,omitempty"`
}

// TemplateSize is one choice of how much an environment may use.
type TemplateSize struct {
	// name of the size, for example "small".
	// +required
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9-]*$`
	// +kubebuilder:validation:MaxLength=20
	Name string `json:"name"`

	// cpu is the total CPU for the namespace, for example "1".
	// +required
	CPU resource.Quantity `json:"cpu"`

	// memory is the total memory for the namespace, for example "1Gi".
	// +required
	Memory resource.Quantity `json:"memory"`

	// pods is the largest number of pods in the namespace.
	// +required
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=50
	Pods int32 `json:"pods"`
}

// TemplateAddon allows one add-on in environments built from the template.
type TemplateAddon struct {
	// name of the add-on.
	// +required
	Name AddonName `json:"name"`

	// always adds it to every environment. Otherwise it is only offered.
	// +optional
	Always bool `json:"always,omitempty"`
}

// EnvironmentTemplateSpec defines the desired state of EnvironmentTemplate
type EnvironmentTemplateSpec struct {
	// title is the name people see in the catalog. Defaults to the object's name.
	// +optional
	// +kubebuilder:validation:MaxLength=60
	Title string `json:"title,omitempty"`

	// description says in a sentence or two what the template is for.
	// +optional
	// +kubebuilder:validation:MaxLength=500
	Description string `json:"description,omitempty"`

	// icon is the name of a catalog icon.
	// +optional
	// +kubebuilder:validation:MaxLength=30
	Icon string `json:"icon,omitempty"`

	// category is the heading the catalog puts the template under.
	// +optional
	// +kubebuilder:validation:MaxLength=40
	Category string `json:"category,omitempty"`

	// custom lets an environment bring its own components. The ones it lists
	// then replace those of the template, which are only a starting point.
	// +optional
	Custom bool `json:"custom,omitempty"`

	// tags help people find the template.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=10
	Tags []string `json:"tags,omitempty"`

	// components are the parts of the application.
	// +required
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=4
	Components []TemplateComponent `json:"components"`

	// entry is the component that receives public traffic. Defaults to the first.
	// +optional
	Entry string `json:"entry,omitempty"`

	// sizes a user can choose from. The first is the default.
	// +required
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=5
	Sizes []TemplateSize `json:"sizes"`

	// maxReplicas is the most pods one component may be raised to. Defaults to 3.
	// +optional
	// +kubebuilder:default=3
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10
	MaxReplicas int32 `json:"maxReplicas,omitempty"`

	// allowPublicURL lets an environment ask for a public address.
	// If it is on, the entry component counts as ready only once it accepts
	// connections on its port.
	// +optional
	AllowPublicURL bool `json:"allowPublicURL,omitempty"`

	// addons lists the add-ons that are allowed, and which are always included.
	// +optional
	// +listType=map
	// +listMapKey=name
	Addons []TemplateAddon `json:"addons,omitempty"`

	// maxTTL is the longest TTL allowed when an environment is created.
	// +required
	MaxTTL metav1.Duration `json:"maxTTL"`

	// maxLifetime is the longest total TTL an environment can be extended to.
	// +required
	MaxLifetime metav1.Duration `json:"maxLifetime"`
}

// EntryName is the component that receives public traffic.
func (s *EnvironmentTemplateSpec) EntryName() string {
	if s.Entry != "" || len(s.Components) == 0 {
		return s.Entry
	}
	return s.Components[0].Name
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=envtmpl
// +kubebuilder:printcolumn:name="Title",type=string,JSONPath=`.spec.title`
// +kubebuilder:printcolumn:name="MaxTTL",type=string,JSONPath=`.spec.maxTTL`
// +kubebuilder:printcolumn:name="MaxLifetime",type=string,JSONPath=`.spec.maxLifetime`

// EnvironmentTemplate is the Schema for the environmenttemplates API
type EnvironmentTemplate struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of EnvironmentTemplate
	// +required
	Spec EnvironmentTemplateSpec `json:"spec"`
}

// +kubebuilder:object:root=true

// EnvironmentTemplateList contains a list of EnvironmentTemplate
type EnvironmentTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []EnvironmentTemplate `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &EnvironmentTemplate{}, &EnvironmentTemplateList{})
		return nil
	})
}
