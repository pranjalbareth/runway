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
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

var usageKind = schema.GroupVersionKind{Group: "aws.m.upbound.io", Version: providerVersion, Kind: "ProviderConfigUsage"}

const usageFinalizer = "finalizer.providerconfigusage.crossplane.io"

// +kubebuilder:rbac:groups=aws.m.upbound.io,resources=providerconfigusages,verbs=get;list;patch
// +kubebuilder:rbac:groups=iam.aws.m.upbound.io,resources=userpolicyattachments,verbs=get

// releaseUsages finishes a step that the AWS provider sometimes leaves undone.
//
// For each cloud resource the provider keeps a small note, a
// ProviderConfigUsage, that says which credentials the resource needs. When a
// resource is gone, the provider first lets go of the resource and then of the
// note. If the second step fails, nothing tries it again, and the note keeps
// its namespace from ever being removed.
//
// Taking away somebody else's finalizer needs a good reason. Here it is this:
// the note is already being deleted, and the resource it belongs to does not
// exist any more. The provider removes a resource only after the cloud has
// confirmed the deletion, so nothing can be left running.
func releaseUsages(ctx context.Context, c client.Client, live client.Reader, namespace string) error {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(usageKind)
	if err := live.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return err
	}
	for i := range list.Items {
		usage := &list.Items[i]
		if usage.GetDeletionTimestamp() == nil || !slices.Contains(usage.GetFinalizers(), usageFinalizer) || !ownerGone(ctx, live, usage) {
			continue
		}
		before := usage.DeepCopy()
		usage.SetFinalizers(slices.DeleteFunc(usage.GetFinalizers(), func(f string) bool { return f == usageFinalizer }))
		if err := c.Patch(ctx, usage, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); client.IgnoreNotFound(err) != nil {
			return err
		}
		logf.FromContext(ctx).Info("Released a ProviderConfigUsage whose cloud resource is gone", "namespace", namespace, "usage", usage.GetName())
	}
	return nil
}

// ownerGone is true only if the API server says so. Any doubt means no.
func ownerGone(ctx context.Context, live client.Reader, usage *unstructured.Unstructured) bool {
	ref := metav1.GetControllerOf(usage)
	if ref == nil {
		return false
	}
	owner := &unstructured.Unstructured{}
	owner.SetAPIVersion(ref.APIVersion)
	owner.SetKind(ref.Kind)
	err := live.Get(ctx, types.NamespacedName{Namespace: usage.GetNamespace(), Name: ref.Name}, owner)
	return apierrors.IsNotFound(err) || (err == nil && owner.GetUID() != ref.UID)
}
