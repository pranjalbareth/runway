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

package plan

import (
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

const (
	serve = "serve"
	shop  = "shop"
)

const (
	webComponent = "web"
	modeVar      = "MODE"
	largeSize    = "large"
	sizeField    = "spec.size"
)

func template() *runwayv1alpha1.EnvironmentTemplate {
	t := &runwayv1alpha1.EnvironmentTemplate{Spec: runwayv1alpha1.EnvironmentTemplateSpec{
		Components: []runwayv1alpha1.TemplateComponent{
			{Name: webComponent, Image: "nginx:1.27", Port: 80, Replicas: 1, Env: []runwayv1alpha1.EnvVar{{Name: modeVar, Value: "a"}}},
			{Name: "api", Image: "api:1", Port: 8080, Args: []string{serve}},
		},
		Sizes: []runwayv1alpha1.TemplateSize{
			{Name: "small", CPU: resource.MustParse("1"), Memory: resource.MustParse("1Gi"), Pods: 4},
			{Name: largeSize, CPU: resource.MustParse("2"), Memory: resource.MustParse("2Gi"), Pods: 8},
		},
		MaxReplicas:    3,
		AllowPublicURL: true,
		Addons: []runwayv1alpha1.TemplateAddon{
			{Name: runwayv1alpha1.AddonQueue},
			{Name: runwayv1alpha1.AddonPostgres, Always: true},
		},
	}}
	t.Name = shop
	return t
}

func TestResolve(t *testing.T) {
	type spec = runwayv1alpha1.EnvironmentSpec
	type override = runwayv1alpha1.ComponentOverride
	three, four := int32(3), int32(4)

	tests := []struct {
		name  string
		tmpl  func(*runwayv1alpha1.EnvironmentTemplate)
		spec  spec
		want  func(*testing.T, *Plan)
		field string // where the error must point
		err   string // what it must say
	}{
		{name: "defaults come from the template", want: func(t *testing.T, p *Plan) {
			if p.Size.Name != "small" || p.Entry != webComponent || p.PublicURL || p.Pods != 3 {
				t.Errorf("got %+v", p)
			}
			if !reflect.DeepEqual(p.Addons, []runwayv1alpha1.AddonName{"postgres"}) {
				t.Errorf("addons = %v", p.Addons)
			}
			if p.Components[1].Replicas != 1 || p.Components[1].Args[0] != serve {
				t.Errorf("api = %+v", p.Components[1])
			}
			if !p.Components[0].MustListen || p.Components[1].MustListen {
				t.Error("only the entry of a template with public URLs must listen")
			}
		}},
		{name: "overrides replace image, replicas and env", spec: spec{
			Size: largeSize, PublicURL: true, Addons: []runwayv1alpha1.AddonName{"queue"},
			Components: []override{{Name: webComponent, Image: "nginx:1.28", Replicas: &three,
				Env: []runwayv1alpha1.EnvVar{{Name: modeVar, Value: "b"}, {Name: "NEW", Value: "c"}}}},
		}, want: func(t *testing.T, p *Plan) {
			web := p.EntryComponent()
			if web.Image != "nginx:1.28" || web.Replicas != 3 || p.Pods != 5 || !p.PublicURL {
				t.Errorf("got %+v", p)
			}
			if !reflect.DeepEqual(web.Env, []runwayv1alpha1.EnvVar{{Name: modeVar, Value: "b"}, {Name: "NEW", Value: "c"}}) {
				t.Errorf("env = %v", web.Env)
			}
			if !p.Has("postgres") || !p.Has("queue") || p.Has("bucket") {
				t.Errorf("addons = %v", p.Addons)
			}
		}},
		{name: "exactly full is allowed", spec: spec{Components: []override{{Name: webComponent, Replicas: &[]int32{2}[0]}}},
			want: func(t *testing.T, p *Plan) {
				if p.Pods != 4 {
					t.Errorf("pods = %d", p.Pods)
				}
			}},
		{name: "unknown component", spec: spec{Components: []override{{Name: "cache"}}},
			field: "spec.components[0].name", err: "it has: web, api"},
		{name: "unknown size", spec: spec{Size: "huge"}, field: sizeField, err: "choose one of: small, large"},
		{name: "too many replicas", spec: spec{Size: largeSize, Components: []override{{Name: "api", Replicas: &four}}},
			field: "spec.components[0].replicas", err: "at most 3 replicas"},
		{name: "public URL not allowed", tmpl: func(t *runwayv1alpha1.EnvironmentTemplate) { t.Spec.AllowPublicURL = false },
			spec: spec{PublicURL: true}, field: "spec.publicURL", err: "does not allow a public URL"},
		{name: "add-on not allowed", spec: spec{Addons: []runwayv1alpha1.AddonName{"bucket"}},
			field: "spec.addons[0]", err: `does not allow the add-on "bucket"`},
		// 3 web + 1 api = 4 pods fit in "small"; the database is the fifth.
		{name: "add-on pods count against the size", spec: spec{Components: []override{{Name: webComponent, Replicas: &three}}},
			field: sizeField, err: "needs 5 pods, add-ons included"},
		{name: "variable owned by an add-on", spec: spec{Components: []override{{Name: webComponent,
			Env: []runwayv1alpha1.EnvVar{{Name: "POSTGRES_PASSWORD", Value: "x"}}}}},
			field: "spec.components[0].env[0].name", err: `set by the add-on "postgres"`},
		{name: "template without sizes", tmpl: func(t *runwayv1alpha1.EnvironmentTemplate) { t.Spec.Sizes = nil },
			field: sizeField, err: "has no sizes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := template()
			if tc.tmpl != nil {
				tc.tmpl(tmpl)
			}
			before := tmpl.DeepCopy()
			p, err := Resolve(&runwayv1alpha1.Environment{Spec: tc.spec}, tmpl)
			if !reflect.DeepEqual(before, tmpl) {
				t.Error("Resolve changed the template")
			}
			if tc.err == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				tc.want(t, p)
				return
			}
			list := FieldErrors(err)
			if len(list) != 1 {
				t.Fatalf("want one field error, got %v", err)
			}
			if list[0].Field != tc.field || !strings.Contains(list[0].Error(), tc.err) {
				t.Errorf("got %v, want %s: ...%s...", list[0], tc.field, tc.err)
			}
		})
	}
}

func TestCustomTemplate(t *testing.T) {
	custom := template()
	custom.Spec.Custom = true
	two := int32(2)
	own := []runwayv1alpha1.ComponentOverride{
		{Name: shop, Image: "acme/shop:1", Port: 3000, Command: []string{serve}, Replicas: &two},
		{Name: "cache", Image: "redis:8", Port: 6379},
	}
	p, err := Resolve(&runwayv1alpha1.Environment{Spec: runwayv1alpha1.EnvironmentSpec{Components: own, Size: largeSize}}, custom)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Components) != 2 || p.Entry != shop || !p.Components[0].MustListen || p.Components[1].MustListen {
		t.Errorf("the environment's own components must replace the template's, and the first be the entry: %+v", p)
	}
	if c := p.Components[0]; c.Image != "acme/shop:1" || c.Port != 3000 || c.Replicas != 2 || c.Command[0] != serve || p.Components[1].Replicas != 1 {
		t.Errorf("got %+v", p.Components)
	}
	if p, err = Resolve(&runwayv1alpha1.Environment{}, custom); err != nil || p.Entry != webComponent {
		t.Errorf("without its own components it starts from the template's: %+v %v", p, err)
	}

	bad := []runwayv1alpha1.ComponentOverride{{Name: "postgres"}, {Name: "Shop", Image: "x", Port: 1}}
	_, err = Resolve(&runwayv1alpha1.Environment{Spec: runwayv1alpha1.EnvironmentSpec{Components: bad, Size: largeSize}}, custom)
	fields := make([]string, 0, 4)
	for _, e := range FieldErrors(err) {
		fields = append(fields, e.Field)
	}
	want := []string{"spec.components[0].name", "spec.components[0].image", "spec.components[0].port", "spec.components[1].name"}
	if !reflect.DeepEqual(fields, want) {
		t.Errorf("errors at %v, want %v", fields, want)
	}

	_, err = Resolve(&runwayv1alpha1.Environment{Spec: runwayv1alpha1.EnvironmentSpec{
		Components: []runwayv1alpha1.ComponentOverride{{Name: webComponent, Port: 81, Command: []string{"sh"}}},
	}}, template())
	if n := len(FieldErrors(err)); n != 2 {
		t.Errorf("an ordinary template decides port and command itself: %v", err)
	}
}

func TestResolveReportsEveryProblemAtOnce(t *testing.T) {
	_, err := Resolve(&runwayv1alpha1.Environment{Spec: runwayv1alpha1.EnvironmentSpec{
		Size: "huge", Addons: []runwayv1alpha1.AddonName{"bucket"},
		Components: []runwayv1alpha1.ComponentOverride{{Name: "nope"}},
	}}, template())
	if n := len(FieldErrors(err)); n != 3 {
		t.Errorf("want 3 errors, got %d: %v", n, err)
	}
	if FieldErrors(nil) != nil {
		t.Error("no error must unpack to nothing")
	}
}

// internal/controller checks the preview against a real environment. This
// covers what an ordinary one does not have.
func TestPreviewListsAddonsAndThePublicAddress(t *testing.T) {
	env := &runwayv1alpha1.Environment{Spec: runwayv1alpha1.EnvironmentSpec{
		PublicURL: true, Addons: []runwayv1alpha1.AddonName{runwayv1alpha1.AddonPostgres, runwayv1alpha1.AddonBucket, runwayv1alpha1.AddonQueue,
			runwayv1alpha1.AddonTable, runwayv1alpha1.AddonTopic},
	}}
	tmpl := template()
	tmpl.Spec.AllowPublicURL = true
	tmpl.Spec.Addons = nil
	for _, a := range env.Spec.Addons {
		tmpl.Spec.Addons = append(tmpl.Spec.Addons, runwayv1alpha1.TemplateAddon{Name: a})
	}
	p, err := Resolve(env, tmpl)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, item := range p.Preview("pr-1") {
		seen[item.Kind]++
		if item.Why == "" {
			t.Errorf("%s has no explanation", item.Kind)
		}
	}
	for kind, want := range map[string]int{
		"Namespace": 1, "NetworkPolicy": 2, "HTTPRoute": 1, "Deployment": len(p.Components) + 1, "S3 bucket": 1, "SQS queue": 2,
		"DynamoDB table": 1, "SNS topic": 1, "SNS subscription": 1, "IAM user": 1,
	} {
		if seen[kind] != want {
			t.Errorf("%d %s, want %d", seen[kind], kind, want)
		}
	}
}
