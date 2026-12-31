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
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/cli"
	"github.com/pranjalbareth/runway/internal/plan"
)

// catalogItem is one template and what the page cannot work out by itself.
type catalogItem struct {
	Template *runwayv1alpha1.EnvironmentTemplate `json:"template"`
	// Creates lists everything an environment gets with the default choices.
	Creates []plan.Item `json:"creates"`
	// Missing says why the template cannot be used right now.
	Missing string `json:"missing,omitempty"`
	YAML    string `json:"yaml"`
}

func (s *Server) catalog(c call) error {
	var templates runwayv1alpha1.EnvironmentTemplateList
	if err := c.kube.List(c.r.Context(), &templates); err != nil {
		return err
	}
	connections, err := c.connections()
	if err != nil {
		return err
	}
	items := []catalogItem{}
	for i := range templates.Items {
		t := &templates.Items[i]
		item := catalogItem{Template: t, YAML: manifest(t, "EnvironmentTemplate")}
		p, err := plan.Resolve(&runwayv1alpha1.Environment{}, t)
		if err != nil {
			item.Missing = "This template has a mistake in it: " + friendly(err)
		} else {
			item.Creates = p.Preview("NAME")
			item.Missing = plan.Missing(connections, p.Addons, false)
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b catalogItem) int { return cmp.Compare(a.Template.Name, b.Template.Name) })
	return c.reply(items)
}

// connections reads the one Connections object. Without it (the controller
// has not started yet) nothing is known, which is not an error.
func (c call) connections() (*runwayv1alpha1.Connections, error) {
	out := &runwayv1alpha1.Connections{}
	err := c.kube.Get(c.r.Context(), types.NamespacedName{Name: runwayv1alpha1.ConnectionsName}, out)
	return out, client.IgnoreNotFound(err)
}

// manifest is the object as somebody would write it.
func manifest(obj client.Object, kind string) string {
	clean := obj.DeepCopyObject().(client.Object)
	clean.SetManagedFields(nil)
	// kubectl apply keeps a second copy of the whole object in here.
	notes := clean.GetAnnotations()
	delete(notes, "kubectl.kubernetes.io/last-applied-configuration")
	clean.SetAnnotations(notes)
	clean.GetObjectKind().SetGroupVersionKind(runwayv1alpha1.SchemeGroupVersion.WithKind(kind))
	out, err := yaml.Marshal(clean)
	if err != nil {
		return err.Error()
	}
	return string(out)
}

// environments lists the caller's own.
func (s *Server) environments(c call) error {
	var envs runwayv1alpha1.EnvironmentList
	if err := c.kube.List(c.r.Context(), &envs); err != nil {
		return err
	}
	// Everyone may list every Environment (RBAC cannot filter a list by a
	// field), so "mine" is decided here. Writes are different: the ownership
	// policy in the API server enforces those.
	mine := []runwayv1alpha1.Environment{}
	for _, e := range envs.Items {
		if e.Spec.Owner == c.user {
			e.ManagedFields = nil
			mine = append(mine, e)
		}
	}
	// Newest first; names break ties so the order never jumps on refresh.
	slices.SortFunc(mine, func(a, b runwayv1alpha1.Environment) int {
		return cmp.Or(b.CreationTimestamp.Compare(a.CreationTimestamp.Time), cmp.Compare(a.Name, b.Name))
	})
	return c.reply(mine)
}

// request is what the provision and the customize form send.
type request struct {
	Name string                         `json:"name"`
	Spec runwayv1alpha1.EnvironmentSpec `json:"spec"`
}

// checked is the answer to a dry run: what the cluster would accept, and what
// would be built from it.
type checked struct {
	Environment *runwayv1alpha1.Environment `json:"environment"`
	Creates     []plan.Item                 `json:"creates"`
	Missing     string                      `json:"missing,omitempty"`
	YAML        string                      `json:"yaml"`
	// Problem is why the cluster would refuse it. The rest is empty then.
	Problem *problem `json:"problem,omitempty"`
}

// create makes an Environment. With ?dryRun=true the cluster checks the
// request, with every webhook and policy, and changes nothing.
func (s *Server) create(c call) error {
	var body request
	if err := c.read(&body); err != nil {
		return err
	}
	env := &runwayv1alpha1.Environment{Spec: body.Spec}
	env.Name = body.Name
	// The webhook fills in the owner from the impersonated user, exactly as it
	// does for kubectl.
	env.Spec.Owner = ""
	if err := c.writer().Create(c.r.Context(), env); err != nil {
		if apierrors.IsAlreadyExists(err) {
			message := fmt.Sprintf("The name %q is taken. Pick another.", body.Name)
			return problem{Status: http.StatusConflict, Message: message, Fields: map[string]string{"metadata.name": message}}
		}
		return err
	}
	return s.answer(c, env)
}

// update replaces the parts of the spec that a person may change.
func (s *Server) update(c call) error {
	var body request
	if err := c.read(&body); err != nil {
		return err
	}
	env, err := c.environment()
	if err != nil {
		return err
	}
	// A merge patch sends only what is different, so an extension made
	// elsewhere at the same time is not undone.
	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.Size, env.Spec.PublicURL = body.Spec.Size, body.Spec.PublicURL
	env.Spec.Addons, env.Spec.Components = body.Spec.Addons, body.Spec.Components
	if err := c.writer().Patch(c.r.Context(), env, patch); err != nil {
		return err
	}
	return s.answer(c, env)
}

// answer says what will be built for an environment the cluster accepted.
func (s *Server) answer(c call, env *runwayv1alpha1.Environment) error {
	tmpl := &runwayv1alpha1.EnvironmentTemplate{}
	if err := c.kube.Get(c.r.Context(), types.NamespacedName{Name: env.Spec.Template}, tmpl); err != nil {
		return err
	}
	p, err := plan.Resolve(env, tmpl)
	if err != nil {
		return err
	}
	connections, err := c.connections()
	if err != nil {
		return err
	}
	env.ManagedFields = nil
	// What to put into a file for kubectl: the request, not what the cluster added.
	asked := &runwayv1alpha1.Environment{Spec: env.Spec}
	asked.Name = env.Name
	return c.reply(checked{
		Environment: env, Creates: p.Preview(env.Name), Missing: plan.Missing(connections, p.Addons, p.PublicURL),
		YAML: manifest(asked, "Environment"),
	})
}

func (c call) dryRun() bool { return c.r.URL.Query().Get("dryRun") == "true" }

// writer is the user's client, or one that only asks when ?dryRun=true.
func (c call) writer() client.Client {
	if c.dryRun() {
		return client.NewDryRunClient(c.kube)
	}
	return c.kube
}

func (c call) environment() (*runwayv1alpha1.Environment, error) {
	env := &runwayv1alpha1.Environment{}
	return env, c.kube.Get(c.r.Context(), types.NamespacedName{Name: c.r.PathValue("name")}, env)
}

func (s *Server) extend(c call) error {
	var body struct{ By string }
	if err := c.read(&body); err != nil {
		return err
	}
	env, err := c.environment()
	if err != nil {
		return err
	}
	// Extending is a change to desired state: raise spec.ttl and let the
	// controller move expiresAt.
	patch := client.MergeFrom(env.DeepCopy())
	ttl, err := cli.Extended(env.Spec.TTL.Duration, body.By)
	if err != nil {
		return refuse("%v", err)
	}
	env.Spec.TTL.Duration = ttl
	if err := c.kube.Patch(c.r.Context(), env, patch); err != nil {
		return err
	}
	return c.reply(map[string]string{"ttl": ttl.Round(time.Second).String()})
}

func (s *Server) remove(c call) error {
	env, err := c.environment()
	if err != nil {
		return err
	}
	if err := cli.RequestDelete(c.r.Context(), c.kube, env); client.IgnoreNotFound(err) != nil {
		return err
	}
	return c.reply(map[string]string{})
}

// setCloud chooses where new buckets and queues go. RBAC decides who may.
func (s *Server) setCloud(c call) error {
	var body struct {
		CloudBackend runwayv1alpha1.CloudBackend `json:"cloudBackend"`
	}
	if err := c.read(&body); err != nil {
		return err
	}
	connections, err := c.connections()
	if err != nil {
		return err
	}
	patch := client.MergeFrom(connections.DeepCopy())
	connections.Spec.CloudBackend = body.CloudBackend
	if err := c.kube.Patch(c.r.Context(), connections, patch); err != nil {
		return err
	}
	return c.reply(connections)
}
