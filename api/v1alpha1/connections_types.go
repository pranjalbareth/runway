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

const (
	// ConnectionsName is the only name a Connections object may have.
	ConnectionsName = "default"

	// AnnotationRegion on a cloud's provider config is the region for new
	// resources.
	AnnotationRegion = "runway.pranjalbareth.github.io/region"
	// AnnotationProbeUser on a cloud's provider config names an IAM user that
	// exists there. Reading it is how the connection is checked.
	AnnotationProbeUser = "runway.pranjalbareth.github.io/probe-user"

	// LabelPublic is set on the namespace of an environment with a public URL.
	// The Gateway accepts routes only from namespaces that carry it.
	LabelPublic = "runway.pranjalbareth.github.io/public"
)

// CloudBackend is where new buckets and queues are created.
// +kubebuilder:validation:Enum=mockcloud;aws;none
type CloudBackend string

const (
	CloudMockCloud CloudBackend = "mockcloud"
	CloudAWS       CloudBackend = "aws"
	// CloudNone turns buckets and queues off for new environments.
	CloudNone CloudBackend = "none"
)

// ConnectionName is one thing Runway depends on.
type ConnectionName string

const (
	ConnectionKubernetes ConnectionName = "kubernetes"
	ConnectionPublicURLs ConnectionName = "public-urls"
	ConnectionCrossplane ConnectionName = "crossplane"
	ConnectionMockCloud  ConnectionName = "mockcloud"
	ConnectionAWS        ConnectionName = "aws"
)

// ConnectionState says whether a connection can be used.
// +kubebuilder:validation:Enum=Connected;Offline;NotSetUp
type ConnectionState string

const (
	// StateConnected means a real call succeeded a short while ago.
	StateConnected ConnectionState = "Connected"
	// StateOffline means it is set up but does not answer.
	StateOffline ConnectionState = "Offline"
	// StateNotSetUp means nobody installed it. That is normal, not an error.
	StateNotSetUp ConnectionState = "NotSetUp"
)

// ConnectionsSpec is what an admin decides.
type ConnectionsSpec struct {
	// cloudBackend is where the buckets and queues of new environments are
	// created. Environments that exist already stay where they are.
	// +optional
	// +kubebuilder:default=mockcloud
	CloudBackend CloudBackend `json:"cloudBackend,omitempty"`
}

// ConnectionStatus is what is known about one connection.
type ConnectionStatus struct {
	// name of the connection.
	Name ConnectionName `json:"name"`

	// state is Connected, Offline or NotSetUp.
	State ConnectionState `json:"state"`

	// message explains the state in one sentence.
	// +optional
	Message string `json:"message,omitempty"`

	// details are facts worth showing, such as a version or an account ID.
	// +optional
	Details map[string]string `json:"details,omitempty"`

	// lastChecked is when this was last looked at.
	LastChecked metav1.Time `json:"lastChecked"`

	// lastWorked is when a check last succeeded.
	// +optional
	LastWorked *metav1.Time `json:"lastWorked,omitempty"`
}

// ConnectionChange is one line of history.
type ConnectionChange struct {
	// time it was noticed.
	Time metav1.Time `json:"time"`

	// what changed: "cloudBackend" or the name of a connection.
	What string `json:"what"`

	// from is the old value.
	// +optional
	From string `json:"from,omitempty"`

	// to is the new value.
	To string `json:"to"`

	// user who changed it. Empty for states, which nobody changes by hand.
	// +optional
	User string `json:"user,omitempty"`

	// message is the sentence shown in the activity list.
	Message string `json:"message"`
}

// ConnectionsStatus is written by the controller.
type ConnectionsStatus struct {
	// connections holds one entry per connection.
	// +listType=map
	// +listMapKey=name
	// +optional
	Connections []ConnectionStatus `json:"connections,omitempty"`

	// changes are the last 50 changes, oldest first.
	// +optional
	// +kubebuilder:validation:MaxItems=50
	Changes []ConnectionChange `json:"changes,omitempty"`

	// cloudBackend is the last value the controller saw, to notice a change.
	// +optional
	CloudBackend CloudBackend `json:"cloudBackend,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=connections,scope=Cluster
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'default'",message="there is only one Connections object and its name is default"
// +kubebuilder:printcolumn:name="Cloud",type=string,JSONPath=`.spec.cloudBackend`

// Connections says what Runway is connected to, and which cloud new
// environments use. There is exactly one, called "default".
type Connections struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is what an admin decides.
	// +optional
	Spec ConnectionsSpec `json:"spec,omitzero"`

	// status is written by the controller.
	// +optional
	Status ConnectionsStatus `json:"status,omitzero"`
}

// Get returns what is known about one connection.
func (c *Connections) Get(name ConnectionName) (ConnectionStatus, bool) {
	for _, s := range c.Status.Connections {
		if s.Name == name {
			return s, true
		}
	}
	return ConnectionStatus{Name: name, State: StateNotSetUp}, false
}

// +kubebuilder:object:root=true

// ConnectionsList contains a list of Connections
type ConnectionsList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Connections `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Connections{}, &ConnectionsList{})
		return nil
	})
}
