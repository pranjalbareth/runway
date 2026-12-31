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

package cli

import (
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// request holds the flags that `create` and `set` share. Each one is a
// function that changes the spec, kept until the Environment is known.
type request []func(*runwayv1alpha1.EnvironmentSpec) error

func (r *request) register(fs *flag.FlagSet) {
	add := func(name, help string, apply func(spec *runwayv1alpha1.EnvironmentSpec, value string) error) {
		fs.Func(name, help, func(value string) error {
			*r = append(*r, func(spec *runwayv1alpha1.EnvironmentSpec) error { return apply(spec, value) })
			return nil
		})
	}
	add("size", "size from the template", func(spec *runwayv1alpha1.EnvironmentSpec, v string) error {
		spec.Size = v
		return nil
	})
	add("addons", "comma-separated add-ons, replacing the ones chosen before", func(spec *runwayv1alpha1.EnvironmentSpec, v string) error {
		spec.Addons = nil
		for name := range strings.SplitSeq(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				spec.Addons = append(spec.Addons, runwayv1alpha1.AddonName(name))
			}
		}
		return nil
	})
	add("image", "COMPONENT=IMAGE", func(spec *runwayv1alpha1.EnvironmentSpec, v string) error {
		name, image, ok := strings.Cut(v, "=")
		if !ok {
			return fmt.Errorf("--image wants COMPONENT=IMAGE, for example web=nginx:1.28")
		}
		component(spec, name).Image = image
		return nil
	})
	add("port", "COMPONENT=NUMBER, for the components of a custom template", func(spec *runwayv1alpha1.EnvironmentSpec, v string) error {
		name, number, _ := strings.Cut(v, "=")
		n, err := strconv.ParseInt(number, 10, 32)
		if err != nil {
			return fmt.Errorf("--port wants COMPONENT=NUMBER, for example web=8080")
		}
		component(spec, name).Port = int32(n)
		return nil
	})
	add("replicas", "COMPONENT=NUMBER", func(spec *runwayv1alpha1.EnvironmentSpec, v string) error {
		name, number, _ := strings.Cut(v, "=")
		n, err := strconv.ParseInt(number, 10, 32)
		if err != nil {
			return fmt.Errorf("--replicas wants COMPONENT=NUMBER, for example web=2")
		}
		component(spec, name).Replicas = new(int32(n))
		return nil
	})
	add("env", "COMPONENT:NAME=VALUE, or COMPONENT:NAME- to remove it", func(spec *runwayv1alpha1.EnvironmentSpec, v string) error {
		name, pair, ok := strings.Cut(v, ":")
		variable, value, set := strings.Cut(pair, "=")
		if !ok || (!set && !strings.HasSuffix(variable, "-")) {
			return fmt.Errorf("--env wants COMPONENT:NAME=VALUE, for example web:DEBUG=1")
		}
		c := component(spec, name)
		if !set {
			variable = strings.TrimSuffix(variable, "-")
		}
		c.Env = slices.DeleteFunc(c.Env, func(e runwayv1alpha1.EnvVar) bool { return e.Name == variable })
		if set {
			c.Env = append(c.Env, runwayv1alpha1.EnvVar{Name: variable, Value: value})
		}
		return nil
	})
	fs.BoolFunc("public-url", "give it a public address; --public-url=false takes it away", func(v string) error {
		on, err := strconv.ParseBool(v)
		*r = append(*r, func(spec *runwayv1alpha1.EnvironmentSpec) error {
			spec.PublicURL = on
			return nil
		})
		return err
	})
}

func (r *request) apply(spec *runwayv1alpha1.EnvironmentSpec) error {
	for _, change := range *r {
		if err := change(spec); err != nil {
			return err
		}
	}
	return nil
}

// component finds the override for a component, or adds an empty one.
func component(spec *runwayv1alpha1.EnvironmentSpec, name string) *runwayv1alpha1.ComponentOverride {
	for i := range spec.Components {
		if spec.Components[i].Name == name {
			return &spec.Components[i]
		}
	}
	spec.Components = append(spec.Components, runwayv1alpha1.ComponentOverride{Name: name})
	return &spec.Components[len(spec.Components)-1]
}
