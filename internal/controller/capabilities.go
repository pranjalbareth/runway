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
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// This file names the APIs that Runway uses but does not bring along, and
// finds out which of them this cluster has.
//
// They are used as unstructured objects. That avoids three large libraries
// for the few fields Runway touches, and such objects are read straight from
// the API server, so asking for one never starts a watch by accident.

// providerVersion is the version of all of the AWS provider's APIs.
const providerVersion = "v1beta1"

var (
	httpRouteKind = schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"}
	gatewayKind   = schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "Gateway"}

	addonGroup      = schema.GroupVersion{Group: "addons.runway.pranjalbareth.github.io", Version: "v1alpha1"}
	postgresKind    = addonGroup.WithKind("Postgres")
	bucketKind      = addonGroup.WithKind("Bucket")
	queueKind       = addonGroup.WithKind("Queue")
	tableKind       = addonGroup.WithKind("Table")
	topicKind       = addonGroup.WithKind("Topic")
	cloudAccessKind = addonGroup.WithKind("CloudAccess")
	addonKinds      = []schema.GroupVersionKind{postgresKind, cloudAccessKind, bucketKind, queueKind, tableKind, topicKind}

	iamGroup = schema.GroupVersion{Group: "iam.aws.m.upbound.io", Version: providerVersion}

	// The provider's resources, one object for each thing in the cloud.
	s3BucketKind       = schema.GroupVersionKind{Group: "s3.aws.m.upbound.io", Version: providerVersion, Kind: "Bucket"}
	sqsQueueKind       = schema.GroupVersionKind{Group: "sqs.aws.m.upbound.io", Version: providerVersion, Kind: "Queue"}
	dynamoTableKind    = schema.GroupVersionKind{Group: "dynamodb.aws.m.upbound.io", Version: providerVersion, Kind: "Table"}
	snsTopicKind       = schema.GroupVersionKind{Group: "sns.aws.m.upbound.io", Version: providerVersion, Kind: "Topic"}
	snsSubscribeKind   = schema.GroupVersionKind{Group: "sns.aws.m.upbound.io", Version: providerVersion, Kind: "TopicSubscription"}
	iamUserKind        = iamGroup.WithKind("User")
	iamPolicyKind      = iamGroup.WithKind("Policy")
	iamAccessKeyKind   = iamGroup.WithKind("AccessKey")
	providerConfigKind = schema.GroupVersionKind{Group: "aws.m.upbound.io", Version: providerVersion, Kind: "ClusterProviderConfig"}
)

// cloudKinds are the cloud resources that get their own lines in the
// activity log, by the name people know them under.
var cloudKinds = []struct {
	gvk  schema.GroupVersionKind
	name string
}{
	{iamUserKind, "IAM user"},
	{iamPolicyKind, "IAM policy"},
	{iamAccessKeyKind, "Access key"},
	{s3BucketKind, "S3 bucket"},
	{sqsQueueKind, "SQS queue"},
	{dynamoTableKind, "DynamoDB table"},
	{snsTopicKind, "SNS topic"},
	{snsSubscribeKind, "SNS subscription"},
}

func isCloudKind(name string) bool {
	for _, k := range cloudKinds {
		if k.name == name {
			return true
		}
	}
	return false
}

// Capabilities says which optional APIs the cluster serves.
type Capabilities struct {
	// Gateway: the Gateway API, for public URLs.
	Gateway bool
	// Addons: Crossplane, with Runway's add-on APIs.
	Addons bool
	// Cloud: Crossplane's AWS provider, for everything in a cloud.
	Cloud bool
}

// Detect asks the API server which optional APIs it serves.
func Detect(d discovery.ServerResourcesInterface) (Capabilities, error) {
	var c Capabilities
	var err error
	if c.Gateway, err = serves(d, httpRouteKind, gatewayKind); err != nil {
		return c, err
	}
	if c.Addons, err = serves(d, addonKinds...); err != nil {
		return c, err
	}
	kinds := []schema.GroupVersionKind{providerConfigKind}
	for _, k := range cloudKinds {
		kinds = append(kinds, k.gvk)
	}
	c.Cloud, err = serves(d, kinds...)
	return c, err
}

func serves(d discovery.ServerResourcesInterface, kinds ...schema.GroupVersionKind) (bool, error) {
	for _, gvk := range kinds {
		list, err := d.ServerResourcesForGroupVersion(gvk.GroupVersion().String())
		if client.IgnoreNotFound(err) != nil {
			return false, err
		}
		found := false
		if err == nil {
			for _, r := range list.APIResources {
				found = found || r.Kind == gvk.Kind
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// CapabilityWatcher stops the manager when the set of optional APIs changes.
//
// A watch on an API that does not exist fails for ever, so watches are chosen
// once, at startup. When Crossplane or the Gateway API is installed later,
// the simplest correct way to begin watching is to begin again: the manager
// shuts down in order, Kubernetes restarts it, and it finds the new API.
// Nothing is lost, because the controller keeps nothing in memory.
type CapabilityWatcher struct {
	Discovery discovery.ServerResourcesInterface
	Have      Capabilities
	Every     time.Duration
	// Stop ends the manager.
	Stop func()
}

// NeedLeaderElection implements manager.LeaderElectionRunnable: a replica
// that waits to become leader needs the right watches as well.
func (w *CapabilityWatcher) NeedLeaderElection() bool { return false }

// Start implements manager.Runnable.
func (w *CapabilityWatcher) Start(ctx context.Context) error {
	log := logf.FromContext(ctx).WithName("capabilities")
	ticker := time.NewTicker(w.Every)
	defer ticker.Stop()
	last := w.Have
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		now, err := Detect(w.Discovery)
		if err != nil {
			log.Error(err, "Could not ask which APIs exist; trying again later")
			continue
		}
		// Seen twice in a row: an installer that is half way through adding
		// its APIs causes one restart and not five.
		if now != w.Have && now == last {
			log.Info("The optional APIs changed; restarting to watch the right ones", "before", w.Have, "now", now)
			w.Stop()
			return nil
		}
		last = now
	}
}

func newUnstructured(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

func (r *EnvironmentReconciler) listUnstructured(ctx context.Context, gvk schema.GroupVersionKind, namespace string) ([]unstructured.Unstructured, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	err := r.live().List(ctx, list, client.InNamespace(namespace))
	return list.Items, err
}

// condition reads one status condition of an unstructured object.
func condition(u *unstructured.Unstructured, kind string) (status, reason, message string, generation int64) {
	list, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	return findCondition(list, kind)
}

func findCondition(list []any, kind string) (status, reason, message string, generation int64) {
	for _, item := range list {
		c, ok := item.(map[string]any)
		if !ok || c["type"] != kind {
			continue
		}
		status, _ = c["status"].(string)
		reason, _ = c["reason"].(string)
		message, _ = c["message"].(string)
		generation, _ = c["observedGeneration"].(int64)
		return status, reason, message, generation
	}
	return "", "", "", 0
}

func nested(u *unstructured.Unstructured, path ...string) string {
	s, _, _ := unstructured.NestedString(u.Object, path...)
	return s
}
