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

// Package plan decides what a request means.
//
// Resolve is the only place where a template and an Environment are merged.
// The validating webhook calls it to accept or refuse, and the controller
// calls it to build, so the two can never disagree about what is allowed.
package plan

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation/field"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// Component is one Deployment and one Service, fully decided.
type Component struct {
	Name     string                  `json:"name"`
	Image    string                  `json:"image"`
	Port     int32                   `json:"port"`
	Replicas int32                   `json:"replicas"`
	Command  []string                `json:"command,omitempty"`
	Args     []string                `json:"args,omitempty"`
	Env      []runwayv1alpha1.EnvVar `json:"env,omitempty"`
	// MustListen says that the component is not ready before it answers on its
	// port. Only the component that may get public traffic is held to that; a
	// worker often has nothing listening. It follows the template and not
	// spec.publicURL, so switching the URL on or off restarts nothing.
	MustListen bool `json:"-"`
}

// Plan is exactly what will be built for one Environment.
type Plan struct {
	Components []Component
	// Entry is the component that receives public traffic.
	Entry     string
	Size      runwayv1alpha1.TemplateSize
	PublicURL bool
	// Addons are in a fixed order, whatever order they were asked for in.
	Addons []runwayv1alpha1.AddonName
	// Pods is how many pods the plan needs, add-ons included.
	Pods int32
}

// addonOrder is also the list of add-ons that exist.
var addonOrder = []runwayv1alpha1.AddonName{
	runwayv1alpha1.AddonPostgres, runwayv1alpha1.AddonBucket, runwayv1alpha1.AddonQueue,
	runwayv1alpha1.AddonTable, runwayv1alpha1.AddonTopic,
}

// addonPods is how many pods an add-on runs in the environment's own
// namespace, where they count against its quota.
var addonPods = map[runwayv1alpha1.AddonName]int32{runwayv1alpha1.AddonPostgres: 1}

// AddonEnv lists the variables each add-on gives to every component. A user
// may not set these by hand while the add-on is on: one of the two values
// would silently win.
func AddonEnv(addon runwayv1alpha1.AddonName) []string {
	aws := []string{"AWS_REGION", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_ENDPOINT_URL"}
	switch addon {
	case runwayv1alpha1.AddonPostgres:
		return []string{"POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_DB", "POSTGRES_USER", "POSTGRES_PASSWORD"}
	case runwayv1alpha1.AddonBucket:
		return append([]string{"BUCKET_NAME"}, aws...)
	case runwayv1alpha1.AddonQueue:
		return append([]string{"QUEUE_URL"}, aws...)
	case runwayv1alpha1.AddonTable:
		return append([]string{"TABLE_NAME"}, aws...)
	case runwayv1alpha1.AddonTopic:
		return append([]string{"TOPIC_ARN"}, aws...)
	}
	return nil
}

// Has reports whether the plan includes an add-on.
func (p *Plan) Has(addon runwayv1alpha1.AddonName) bool {
	return slices.Contains(p.Addons, addon)
}

// EntryComponent is the component that receives public traffic.
func (p *Plan) EntryComponent() Component {
	for _, c := range p.Components {
		if c.Name == p.Entry {
			return c
		}
	}
	return Component{}
}

// FieldErrors unpacks an error returned by Resolve.
func FieldErrors(err error) field.ErrorList {
	var list field.ErrorList
	var agg interface{ Errors() []error }
	if errors.As(err, &agg) {
		for _, e := range agg.Errors() {
			if fe, ok := errors.AsType[*field.Error](e); ok {
				list = append(list, fe)
			}
		}
	}
	return list
}

// Resolve merges a template and an Environment's choices into a Plan, or says
// which fields are wrong. It is pure: no client, no clock, and it changes
// neither argument.
func Resolve(env *runwayv1alpha1.Environment, tmpl *runwayv1alpha1.EnvironmentTemplate) (*Plan, error) {
	spec := field.NewPath("spec")
	var errs field.ErrorList
	p := &Plan{Entry: tmpl.Spec.EntryName(), PublicURL: env.Spec.PublicURL}

	size, err := pickSize(env, tmpl, spec.Child("size"))
	errs = appendErr(errs, err)
	p.Size = size

	if env.Spec.PublicURL && !tmpl.Spec.AllowPublicURL {
		errs = append(errs, field.Forbidden(spec.Child("publicURL"),
			fmt.Sprintf("template %q does not allow a public URL", tmpl.Name)))
	}

	addons, addonErrs := pickAddons(env, tmpl, spec.Child("addons"))
	errs = append(errs, addonErrs...)
	p.Addons = addons

	components, componentErrs := mergeComponents(env, tmpl, p, spec.Child("components"))
	errs = append(errs, componentErrs...)
	p.Components = components
	if tmpl.Spec.Custom && len(components) > 0 {
		p.Entry = components[0].Name
	}

	for i, c := range p.Components {
		p.Pods += c.Replicas
		p.Components[i].MustListen = tmpl.Spec.AllowPublicURL && c.Name == p.Entry
	}
	for _, a := range p.Addons {
		p.Pods += addonPods[a]
	}
	if size.Name != "" && p.Pods > size.Pods {
		errs = append(errs, field.Invalid(spec.Child("size"), size.Name,
			fmt.Sprintf("this needs %d pods, add-ons included, but size %q allows %d; choose a larger size or fewer replicas",
				p.Pods, size.Name, size.Pods)))
	}

	if len(errs) > 0 {
		return nil, errs.ToAggregate()
	}
	return p, nil
}

func pickSize(env *runwayv1alpha1.Environment, tmpl *runwayv1alpha1.EnvironmentTemplate, path *field.Path) (runwayv1alpha1.TemplateSize, *field.Error) {
	if len(tmpl.Spec.Sizes) == 0 {
		return runwayv1alpha1.TemplateSize{}, field.Invalid(path, env.Spec.Size, fmt.Sprintf("template %q has no sizes", tmpl.Name))
	}
	if env.Spec.Size == "" {
		return tmpl.Spec.Sizes[0], nil
	}
	names := make([]string, 0, len(tmpl.Spec.Sizes))
	for _, s := range tmpl.Spec.Sizes {
		if s.Name == env.Spec.Size {
			return s, nil
		}
		names = append(names, s.Name)
	}
	return runwayv1alpha1.TemplateSize{}, field.Invalid(path, env.Spec.Size,
		fmt.Sprintf("template %q has no such size; choose one of: %s", tmpl.Name, strings.Join(names, ", ")))
}

func pickAddons(env *runwayv1alpha1.Environment, tmpl *runwayv1alpha1.EnvironmentTemplate, path *field.Path) ([]runwayv1alpha1.AddonName, field.ErrorList) {
	var errs field.ErrorList
	wanted := map[runwayv1alpha1.AddonName]bool{}
	allowed := map[runwayv1alpha1.AddonName]bool{}
	for _, a := range tmpl.Spec.Addons {
		allowed[a.Name] = true
		wanted[a.Name] = a.Always
	}
	for i, a := range env.Spec.Addons {
		if !allowed[a] {
			errs = append(errs, field.Forbidden(path.Index(i), fmt.Sprintf("template %q does not allow the add-on %q", tmpl.Name, a)))
			continue
		}
		wanted[a] = true
	}
	var out []runwayv1alpha1.AddonName
	for _, a := range addonOrder {
		if wanted[a] {
			out = append(out, a)
		}
	}
	return out, errs
}

func mergeComponents(env *runwayv1alpha1.Environment, tmpl *runwayv1alpha1.EnvironmentTemplate, p *Plan, path *field.Path) ([]Component, field.ErrorList) {
	var errs field.ErrorList
	parts, own := tmpl.Spec.Components, tmpl.Spec.Custom && len(env.Spec.Components) > 0
	if own {
		parts, errs = ownComponents(env, path)
	}
	names := make([]string, 0, len(parts))
	out := make([]Component, 0, len(parts))
	for _, c := range parts {
		names = append(names, c.Name)
		out = append(out, Component{
			Name: c.Name, Image: c.Image, Port: c.Port, Replicas: max(c.Replicas, 1),
			Command: slices.Clone(c.Command), Args: slices.Clone(c.Args), Env: slices.Clone(c.Env),
		})
	}

	provided := map[string]runwayv1alpha1.AddonName{}
	for _, a := range p.Addons {
		for _, name := range AddonEnv(a) {
			provided[name] = a
		}
	}

	limit := max(tmpl.Spec.MaxReplicas, 1)
	for i, o := range env.Spec.Components {
		at := path.Index(i)
		idx := slices.Index(names, o.Name)
		if idx < 0 {
			errs = append(errs, field.Invalid(at.Child("name"), o.Name,
				fmt.Sprintf("template %q has no such component; it has: %s", tmpl.Name, strings.Join(names, ", "))))
			continue
		}
		c := &out[idx]
		if !own && o.Port != 0 {
			errs = append(errs, field.Forbidden(at.Child("port"), fmt.Sprintf("template %q decides the port", tmpl.Name)))
		}
		if !own && len(o.Command) > 0 {
			errs = append(errs, field.Forbidden(at.Child("command"), fmt.Sprintf("template %q decides the command", tmpl.Name)))
		}
		if o.Image != "" {
			c.Image = o.Image
		}
		if o.Replicas != nil {
			c.Replicas = *o.Replicas
			if c.Replicas > limit {
				errs = append(errs, field.Invalid(at.Child("replicas"), c.Replicas,
					fmt.Sprintf("template %q allows at most %d replicas per component", tmpl.Name, limit)))
			}
		}
		for j, v := range o.Env {
			if a, taken := provided[v.Name]; taken {
				errs = append(errs, field.Forbidden(at.Child("env").Index(j).Child("name"),
					fmt.Sprintf("%s is set by the add-on %q", v.Name, a)))
				continue
			}
			c.Env = setEnv(c.Env, v)
		}
	}
	return out, errs
}

// componentName is the pattern the API has for the components of a template.
var componentName = regexp.MustCompile(`^[a-z]([-a-z0-9]*[a-z0-9])?$`)

// ownComponents reads whole components out of an environment that uses a
// custom template. The API cannot demand these fields: in every other
// environment they are optional.
func ownComponents(env *runwayv1alpha1.Environment, path *field.Path) ([]runwayv1alpha1.TemplateComponent, field.ErrorList) {
	var errs field.ErrorList
	out := make([]runwayv1alpha1.TemplateComponent, 0, len(env.Spec.Components))
	for i, o := range env.Spec.Components {
		at := path.Index(i)
		switch {
		case !componentName.MatchString(o.Name):
			errs = append(errs, field.Invalid(at.Child("name"), o.Name, "use lowercase letters, digits and hyphens, and start with a letter"))
		case o.Name == string(runwayv1alpha1.AddonPostgres):
			errs = append(errs, field.Invalid(at.Child("name"), o.Name, "is reserved for the postgres add-on"))
		}
		if o.Image == "" {
			errs = append(errs, field.Required(at.Child("image"), "say which container image to run"))
		}
		if o.Port == 0 {
			errs = append(errs, field.Required(at.Child("port"), "say which port the program listens on"))
		}
		out = append(out, runwayv1alpha1.TemplateComponent{Name: o.Name, Image: o.Image, Port: o.Port, Command: o.Command})
	}
	return out, errs
}

// setEnv replaces a variable in place, or adds it at the end.
func setEnv(vars []runwayv1alpha1.EnvVar, v runwayv1alpha1.EnvVar) []runwayv1alpha1.EnvVar {
	for i := range vars {
		if vars[i].Name == v.Name {
			vars[i].Value = v.Value
			return vars
		}
	}
	return append(vars, v)
}

func appendErr(errs field.ErrorList, err *field.Error) field.ErrorList {
	if err != nil {
		return append(errs, err)
	}
	return errs
}
