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

package portal

import (
	"errors"
	"net/http"
	"strings"
	"sync"

	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// UserClient acts as one signed-in user.
type UserClient struct {
	client.WithWatch
	// Pods reads container logs, which the generic client cannot do.
	Pods corev1client.PodsGetter
}

// Clients hands out one Kubernetes client per signed-in user. Each client
// impersonates that user, so the API server applies the user's own RBAC, the
// admission policies and the webhooks to every call. The portal's own
// service account can do one thing: impersonate.
//
// This is why the portal needs no authorization code and no database. It
// cannot do anything a user could not do with kubectl, and everything it
// shows is read from the cluster at the moment of the request.
type Clients struct {
	cfg    *rest.Config
	scheme *runtime.Scheme
	mapper meta.RESTMapper
	http   *http.Client

	mu     sync.Mutex
	byUser map[string]*UserClient
}

// NewClients prepares the shared parts: one HTTP transport and one REST
// mapper, so signing in does not trigger API discovery again.
func NewClients(cfg *rest.Config, scheme *runtime.Scheme) (*Clients, error) {
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	mapper, err := apiutil.NewDynamicRESTMapper(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	return &Clients{cfg: cfg, scheme: scheme, mapper: mapper, http: httpClient, byUser: map[string]*UserClient{}}, nil
}

// For returns the client that acts as the given user.
func (c *Clients) For(user string) (*UserClient, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cl, ok := c.byUser[user]; ok {
		return cl, nil
	}
	cfg := rest.CopyConfig(c.cfg)
	cfg.Impersonate = rest.ImpersonationConfig{UserName: user}
	cl, err := client.NewWithWatch(cfg, client.Options{Scheme: c.scheme, Mapper: c.mapper})
	if err != nil {
		return nil, err
	}
	core, err := corev1client.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	c.byUser[user] = &UserClient{WithWatch: cl, Pods: core}
	return c.byUser[user], nil
}

// may asks Kubernetes whether the user could do something. It only decides
// what the page offers; the real answer comes when they try.
func (c call) may(verb, resource string) (bool, error) {
	review := &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{
		ResourceAttributes: &authorizationv1.ResourceAttributes{
			Group: runwayv1alpha1.SchemeGroupVersion.Group, Verb: verb, Resource: resource,
		},
	}}
	err := c.kube.Create(c.r.Context(), review)
	return review.Status.Allowed, err
}

// fieldMessages maps each field a refusal names to its own message.
func fieldMessages(err error) map[string]string {
	status := apierrors.APIStatus(nil)
	if !errors.As(err, &status) || status.Status().Details == nil {
		return nil
	}
	out := map[string]string{}
	for _, cause := range status.Status().Details.Causes {
		if cause.Field != "" && out[cause.Field] == "" {
			out[cause.Field] = plain(cause.Field + ": " + cause.Message)
		}
	}
	return out
}

// friendly turns an API error into the sentence a person needs. Admission
// errors arrive wrapped in several layers of "who denied what"; the useful
// part is the rule's own message at the end.
func friendly(err error) string {
	msg := err.Error()
	if status, ok := err.(apierrors.APIStatus); ok && status.Status().Message != "" {
		msg = status.Status().Message
	}
	for _, marker := range []string{"denied the request: ", "denied request: "} {
		if _, after, ok := strings.Cut(msg, marker); ok {
			msg = after
		}
	}
	// `Environment.runway… "x" is invalid: spec.owner: Forbidden: reason`
	if _, after, ok := strings.Cut(msg, " is invalid: "); ok {
		msg = plain(after)
	}
	if msg == "" {
		return "The cluster refused the request."
	}
	return strings.ToUpper(msg[:1]) + msg[1:]
}

// plain drops the parts of a field error that are for programs.
func plain(msg string) string {
	for _, kind := range []string{": Forbidden: ", ": Invalid value: ", ": Not found: "} {
		if field, reason, ok := strings.Cut(msg, kind); ok {
			switch kind {
			case ": Not found: ":
				msg = field + " " + reason + " does not exist"
			case ": Invalid value: ":
				// `"100h0m0s": template … allows at most …`
				if _, why, ok := strings.Cut(reason, ": "); ok {
					reason = why
				}
				msg = reason
			default:
				msg = reason
			}
			break
		}
	}
	return msg
}
