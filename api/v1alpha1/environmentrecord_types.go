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
	"k8s.io/apimachinery/pkg/types"
)

// Action says what kind of thing happened.
// +kubebuilder:validation:Enum=Requested;Created;Changed;Ready;Edited;Extended;Repaired;Failed;Expired;Deleted;Closed
type Action string

const (
	// ActionRequested is the first entry: somebody asked for the environment.
	ActionRequested Action = "Requested"
	// ActionCreated means Runway made an object.
	ActionCreated Action = "Created"
	// ActionChanged means Runway updated an object to match a new request or template.
	ActionChanged Action = "Changed"
	// ActionReady means something that takes time to start is up.
	ActionReady Action = "Ready"
	// ActionEdited means a person changed the request.
	ActionEdited Action = "Edited"
	// ActionExtended means a person gave the environment more time.
	ActionExtended Action = "Extended"
	// ActionRepaired means an object was missing or altered and Runway put it back.
	ActionRepaired Action = "Repaired"
	// ActionFailed means something could not be done. Runway keeps trying.
	ActionFailed Action = "Failed"
	// ActionExpired means the lifetime ran out.
	ActionExpired Action = "Expired"
	// ActionDeleted means a person deleted the environment, or Runway removed an object.
	ActionDeleted Action = "Deleted"
	// ActionClosed is the last entry: nothing is left.
	ActionClosed Action = "Closed"
)

const (
	// ActorRunway is the actor of everything Runway does by itself.
	ActorRunway = "runway"
	// ActorUnknown is used when Kubernetes does not tell us who did it.
	ActorUnknown = "unknown"

	// OutcomeExpired means the environment's lifetime ran out.
	OutcomeExpired = "Expired"
	// OutcomeDeleted means the environment was deleted before that.
	OutcomeDeleted = "Deleted"

	// ViaRunway means Runway created the object directly.
	ViaRunway = "runway"
	// ViaCrossplane means Crossplane created it on Runway's behalf.
	ViaCrossplane = "crossplane"
)

const (
	// AnnotationChangedBy holds the user who last changed the spec. The
	// mutating webhook writes it from the authenticated request and discards
	// whatever the client sent, so it cannot be forged.
	AnnotationChangedBy = "runway.pranjalbareth.github.io/changed-by"
	// AnnotationDeleteRequested is set by the portal and the CLI just before
	// they delete an Environment, because a DELETE carries no name with it.
	AnnotationDeleteRequested = "runway.pranjalbareth.github.io/delete-requested"
	// AnnotationDeleteRequestedBy is what the webhook turns it into:
	// "<time> <user>".
	AnnotationDeleteRequestedBy = "runway.pranjalbareth.github.io/delete-requested-by"
	// LabelRecord links the private objects of a record to it.
	LabelRecord = "runway.pranjalbareth.github.io/record"
)

// ObjectReference names an object an entry is about.
type ObjectReference struct {
	// kind of the object, for example "Deployment" or "S3 bucket".
	Kind string `json:"kind"`
	// name of the object.
	Name string `json:"name"`
	// namespace of the object, when it has one.
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// Change is one setting that went from one value to another.
type Change struct {
	// field that changed.
	Field string `json:"field"`
	// from is the old value. Empty when there was none.
	// +optional
	From string `json:"from,omitempty"`
	// to is the new value. Empty when it was removed.
	// +optional
	To string `json:"to,omitempty"`
}

// LogEntry is one line of the activity log.
type LogEntry struct {
	// id counts up from 1 and never repeats within a record.
	ID int64 `json:"id"`
	// time the entry was written.
	Time metav1.Time `json:"time"`
	// actor is a username, "runway" or "unknown".
	Actor string `json:"actor"`
	// action says what kind of thing happened.
	Action Action `json:"action"`
	// object the entry is about.
	Object ObjectReference `json:"object"`
	// backend the object lives on: cluster, mockcloud or aws.
	// +optional
	Backend Backend `json:"backend,omitempty"`
	// via says who created the object: runway directly, or crossplane.
	// +optional
	Via string `json:"via,omitempty"`
	// result is Succeeded or Failed.
	Result string `json:"result"`
	// reason says why it happened.
	// +optional
	Reason string `json:"reason,omitempty"`
	// message is the whole entry as one plain sentence.
	Message string `json:"message"`
	// started is when something that takes time began.
	// +optional
	Started *metav1.Time `json:"started,omitempty"`
	// finished is when it was done.
	// +optional
	Finished *metav1.Time `json:"finished,omitempty"`
	// duration is finished minus started, for example "41s".
	// +optional
	Duration string `json:"duration,omitempty"`
	// config holds the settings of a new object. Never values of variables.
	// +optional
	Config map[string]string `json:"config,omitempty"`
	// changes lists old and new values.
	// +optional
	Changes []Change `json:"changes,omitempty"`
}

// RecordedObject is an object the record knows about. Comparing this list
// with the cluster is how Runway finds out what is not in the log yet.
type RecordedObject struct {
	ObjectReference `json:",inline"`

	// uid tells this object from an earlier one with the same name.
	UID string `json:"uid"`
	// backend the object lives on.
	// +optional
	Backend Backend `json:"backend,omitempty"`
	// via says who created the object.
	// +optional
	Via string `json:"via,omitempty"`
	// config is the object's settings as last recorded.
	// +optional
	Config map[string]string `json:"config,omitempty"`
	// pendingSince is set while the object is starting or not working.
	// +optional
	PendingSince *metav1.Time `json:"pendingSince,omitempty"`
	// problem is the last problem written to the log.
	// +optional
	Problem string `json:"problem,omitempty"`
}

// RecordedAddon is an add-on and where it ran.
type RecordedAddon struct {
	// name of the add-on.
	Name AddonName `json:"name"`
	// backend it ran on.
	// +optional
	Backend Backend `json:"backend,omitempty"`
}

// EnvironmentRecordSpec is the activity log of one Environment. Only the
// controller writes it. Everything is in one place, instead of split between
// spec and status, so that every update is a single atomic write.
type EnvironmentRecordSpec struct {
	// environment is the name of the Environment.
	Environment string `json:"environment"`
	// uid of the Environment. A reused name gets its own record.
	UID types.UID `json:"uid"`
	// template it was built from.
	Template string `json:"template"`
	// owner of the Environment.
	// +optional
	Owner string `json:"owner,omitempty"`
	// size it last had.
	// +optional
	Size string `json:"size,omitempty"`
	// publicURL says whether it last had a public address.
	// +optional
	PublicURL bool `json:"publicURL,omitempty"`
	// addons it last had.
	// +optional
	Addons []RecordedAddon `json:"addons,omitempty"`
	// created is when the Environment was created.
	Created metav1.Time `json:"created"`
	// ended is when everything was gone. Empty while the Environment exists.
	// +optional
	Ended *metav1.Time `json:"ended,omitempty"`
	// outcome is how it ended: Expired or Deleted.
	// +optional
	Outcome string `json:"outcome,omitempty"`
	// endedBy is who ended it: a username, "runway" or "unknown".
	// +optional
	EndedBy string `json:"endedBy,omitempty"`

	// lastSpec is the last spec Runway saw, so that edits can be worked out by
	// comparing. Values of variables are replaced by keyed fingerprints.
	// +optional
	LastSpec *EnvironmentSpec `json:"lastSpec,omitempty"`
	// objects is what the log says exists right now.
	// +optional
	Objects []RecordedObject `json:"objects,omitempty"`
	// pendingSince is set while the environment as a whole is not ready.
	// +optional
	PendingSince *metav1.Time `json:"pendingSince,omitempty"`
	// problem is the last problem of the environment as a whole.
	// +optional
	Problem string `json:"problem,omitempty"`

	// entries is the log, oldest first.
	// +optional
	Entries []LogEntry `json:"entries,omitempty"`
	// droppedEntries counts entries removed to make room.
	// +optional
	DroppedEntries int64 `json:"droppedEntries,omitempty"`
	// lastID is the id of the newest entry.
	// +optional
	LastID int64 `json:"lastID,omitempty"`
	// logsSecret names the Secret that holds the saved container logs. Only
	// the owner and administrators may read it.
	// +optional
	LogsSecret string `json:"logsSecret,omitempty"`
	// logsNamespace is where that Secret is: the namespace Runway runs in.
	// +optional
	LogsNamespace string `json:"logsNamespace,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=envrec
// +kubebuilder:printcolumn:name="Environment",type=string,JSONPath=`.spec.environment`
// +kubebuilder:printcolumn:name="Template",type=string,JSONPath=`.spec.template`
// +kubebuilder:printcolumn:name="Owner",type=string,JSONPath=`.spec.owner`
// +kubebuilder:printcolumn:name="Created",type=string,JSONPath=`.spec.created`
// +kubebuilder:printcolumn:name="Ended",type=string,JSONPath=`.spec.ended`
// +kubebuilder:printcolumn:name="Outcome",type=string,JSONPath=`.spec.outcome`

// EnvironmentRecord is the Schema for the environmentrecords API
type EnvironmentRecord struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec holds the log.
	// +required
	Spec EnvironmentRecordSpec `json:"spec"`
}

// +kubebuilder:object:root=true

// EnvironmentRecordList contains a list of EnvironmentRecord
type EnvironmentRecordList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []EnvironmentRecord `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &EnvironmentRecord{}, &EnvironmentRecordList{})
		return nil
	})
}
