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

package activity

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

const (
	alice   = "dev:alice"
	webName = "web"
	region  = "us-east-1"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func environment() *runwayv1alpha1.Environment {
	return &runwayv1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{
			Name: "pr-1423", UID: "0a1b2c3d-4444", CreationTimestamp: metav1.NewTime(t0),
			Annotations: map[string]string{runwayv1alpha1.AnnotationChangedBy: alice},
		},
		Spec: runwayv1alpha1.EnvironmentSpec{
			Template: "cargo", Owner: alice, Size: "small", TTL: metav1.Duration{Duration: 8 * time.Hour},
		},
	}
}

func web(uid string, ready bool) Observed {
	return Observed{
		ObjectReference: runwayv1alpha1.ObjectReference{Kind: "Deployment", Name: webName, Namespace: "env-pr-1423"},
		UID:             uid, Backend: runwayv1alpha1.BackendCluster, Via: runwayv1alpha1.ViaRunway, Created: t0,
		Config: map[string]string{SettingImage: "nginx:1.27", SettingReplicas: "2"}, Starts: true, Ready: ready,
	}
}

// messages lists the new entries as "Action: sentence".
func messages(l *Log) []string {
	out := make([]string, 0, len(l.New))
	for _, e := range l.New {
		out = append(out, string(e.Action)+": "+e.Message)
	}
	return out
}

func expect(t *testing.T, l *Log, want ...string) {
	t.Helper()
	got := messages(l)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	l.New = nil
}

func TestTheStoryOfOneEnvironment(t *testing.T) {
	env := environment()
	l := Start(env, t0)
	expect(t, l, `Requested: dev:alice asked for "pr-1423" from template cargo, size small, for 8h`)
	if l.Record.Name != "pr-1423-0a1b2c3d" {
		t.Errorf("record name = %s", l.Record.Name)
	}
	key := Fingerprinter{Key: []byte("k")}
	l.Edits(env, key)
	expect(t, l) // the first look at the spec is not an edit

	bucket := Observed{
		ObjectReference: runwayv1alpha1.ObjectReference{Kind: "S3 bucket", Name: "rw-pr-1423-x7k2"},
		UID:             "1", Backend: runwayv1alpha1.BackendMockCloud, Via: runwayv1alpha1.ViaCrossplane, Created: t0,
		Config: map[string]string{SettingAddon: "bucket"},
	}
	l = Open(l.Record, t0.Add(5*time.Second))
	l.Objects([]Observed{web("a", false), bucket})
	l.State(false, "")
	expect(t, l, `Created: Created Deployment "web" running nginx:1.27 with 2 replicas`,
		`Created: Created S3 bucket "rw-pr-1423-x7k2" on MockCloud for add-on "bucket"`)

	l = Open(l.Record, t0.Add(41*time.Second))
	l.Objects([]Observed{web("a", true), bucket})
	l.State(true, "")
	ready := l.New[1]
	expect(t, l, `Ready: Deployment "web" is up after 41 seconds`, "Ready: Everything is up after 41 seconds")
	if ready.Duration != "41s" || !ready.Started.Time.Equal(t0) || !ready.Finished.Time.Equal(t0.Add(41*time.Second)) {
		t.Errorf("timing = %v %v %s", ready.Started, ready.Finished, ready.Duration)
	}

	// Looking again, any number of times, adds nothing.
	for range 3 {
		l.Edits(env, key)
		l.Objects([]Observed{web("a", true), bucket})
		l.State(true, "")
	}
	expect(t, l)

	three := int32(3)
	env.Spec.Components = []runwayv1alpha1.ComponentOverride{{Name: webName, Replicas: &three}}
	env.Spec.TTL.Duration = 12 * time.Hour
	l.Edits(env, key)
	expect(t, l, "Extended: dev:alice extended the lifetime from 8h to 12h; it now ends at 22:00 UTC",
		"Edited: dev:alice changed web replicas from 2 to 3")

	l.Objects([]Observed{web("b", true), bucket}) // same name, new UID
	expect(t, l, `Repaired: Deployment "web" was missing, so Runway created it again`,
		`Ready: Deployment "web" is up after 41 seconds`)

	l.Ending(runwayv1alpha1.OutcomeExpired, runwayv1alpha1.ActorRunway, env.Spec.TTL.Duration)
	l.Ending(runwayv1alpha1.OutcomeDeleted, "someone", 0) // the first answer stands
	expect(t, l, "Expired: The 12h lifetime ran out")
	bucket.Gone = true
	gone := web("", false)
	gone.Gone = true
	l.Objects([]Observed{bucket, gone, bucket})
	l = Open(l.Record, t0.Add(50*time.Second))
	l.Close(t0.Add(41 * time.Second))
	l.Close(t0)
	expect(t, l, "Closed: Everything is gone after 9 seconds")
	last := l.Record.Spec.Entries[len(l.Record.Spec.Entries)-2]
	if last.Message != `Removed Deployment "web"` || len(l.Record.Spec.Objects) != 0 {
		t.Errorf("last removal = %q, left = %v", last.Message, l.Record.Spec.Objects)
	}
	for i, e := range l.Record.Spec.Entries {
		if e.ID != int64(i+1) || e.Reason == "" {
			t.Errorf("entry %d has id %d and reason %q", i, e.ID, e.Reason)
		}
	}
}

func TestDriftAndChangesAreToldApart(t *testing.T) {
	l := Start(environment(), t0)
	l.Objects([]Observed{web("a", true)})
	l.New = nil

	// Somebody scaled it by hand and Runway put it back: the settings are the
	// recorded ones again.
	o := web("a", true)
	o.Drift = []runwayv1alpha1.Change{{Field: SettingReplicas, From: "9", To: "2"}}
	l.Objects([]Observed{o})
	expect(t, l, `Repaired: Deployment "web" had been altered, so Runway put it back: replicas from 9 to 2`)

	// Now the request itself asks for something else.
	o = web("a", true)
	o.Config[SettingReplicas] = "3"
	o.Drift = []runwayv1alpha1.Change{{Field: SettingReplicas, From: "2", To: "3"}}
	l.Objects([]Observed{o})
	expect(t, l, `Changed: Updated Deployment "web": replicas from 2 to 3`)

	o.Config[SettingEnv], o.Drift = "A (plain), B (plain)", nil
	l.Objects([]Observed{o})
	next := o
	next.Config = maps.Clone(o.Config)
	next.Config[SettingEnv] = "B (plain), C (from Secret bucket)"
	l.Objects([]Observed{next})
	if got := l.Record.Spec.Entries[len(l.Record.Spec.Entries)-1].Message; got != `Updated Deployment "web": `+SettingEnv+` (added C (from Secret bucket), removed A (plain))` {
		t.Errorf("got %q", got)
	}
}

func TestWhatTheCloudAddsLaterIsNotAChange(t *testing.T) {
	l := Start(environment(), t0)
	l.New = nil
	queue := Observed{
		ObjectReference: runwayv1alpha1.ObjectReference{Kind: "SQS queue", Name: "rw-1"}, UID: "q", Created: t0,
		Backend: runwayv1alpha1.BackendMockCloud, Via: runwayv1alpha1.ViaCrossplane, Starts: true,
		Config: map[string]string{SettingRegion: region},
	}
	l.Objects([]Observed{queue})
	l.New = nil
	queue.Config, queue.Ready = map[string]string{SettingRegion: region, "arn": "arn:1"}, true
	l.Objects([]Observed{queue})
	if got := l.New[0].Config["arn"]; got != "arn:1" {
		t.Errorf("the Ready entry has arn %q", got)
	}
	expect(t, l, `Ready: SQS queue "rw-1" on MockCloud is up after less than a second`)

	queue.Config = map[string]string{SettingRegion: region, "arn": "arn:2"}
	l.Objects([]Observed{queue})
	expect(t, l, `Changed: Updated SQS queue "rw-1" on MockCloud: arn from arn:1 to arn:2`)
}

func TestAProblemIsWrittenOnce(t *testing.T) {
	l := Start(environment(), t0)
	l.New = nil
	broken := web("a", false)
	broken.Problem = "MockCloud did not answer"
	calm := web("a", false)
	l.Objects([]Observed{broken})
	l.New = nil
	l.Objects([]Observed{calm}) // a crash loop looks fine between crashes
	l.Objects([]Observed{broken})
	expect(t, l)
	l.Objects([]Observed{web("a", true)})
	l.New = nil
	l.Objects([]Observed{broken})
	expect(t, l, `Failed: There is a problem with Deployment "web": MockCloud did not answer`)

	l.State(false, "no template")
	l.State(false, "no template")
	expect(t, l, `Failed: "pr-1423" cannot continue: no template`)
}

func TestWhoEndedIt(t *testing.T) {
	for by, want := range map[string]string{
		alice:                       `Deleted: dev:alice deleted "pr-1423"`,
		runwayv1alpha1.ActorUnknown: `Deleted: "pr-1423" was deleted; who did it is not known`,
	} {
		l := Start(environment(), t0)
		l.New = nil
		l.Ending(runwayv1alpha1.OutcomeDeleted, by, 0)
		expect(t, l, want)
	}
}

func TestEditsNameVariablesButNeverShowThem(t *testing.T) {
	const secret = "hunter2-very-secret"
	env := environment()
	env.Spec.Components = []runwayv1alpha1.ComponentOverride{{Name: webName, Env: []runwayv1alpha1.EnvVar{
		{Name: "KEEP", Value: "same"}, {Name: "TOKEN", Value: "old-" + secret}, {Name: "OLD", Value: secret},
	}}}
	l := Start(env, t0)
	key := Fingerprinter{Key: []byte("0123456789abcdef")}
	l.Edits(env, key)
	l.New = nil

	env.Spec.Components[0].Env = []runwayv1alpha1.EnvVar{
		{Name: "KEEP", Value: "same"}, {Name: "TOKEN", Value: "new-" + secret}, {Name: "ADDED", Value: secret},
	}
	env.Spec.PublicURL, env.Spec.Size = true, ""
	env.Spec.Addons = []runwayv1alpha1.AddonName{"queue", "bucket"}
	env.Annotations[runwayv1alpha1.AnnotationChangedBy] = "dev:bob"
	env.Spec.TTL.Duration = time.Hour
	l.Edits(env, key)
	expect(t, l,
		"Edited: dev:bob shortened the lifetime from 8h to 1h; it now ends at 11:00 UTC",
		"Edited: dev:bob changed size from small to template default, public URL from no to yes, "+
			"add-ons from none to bucket, queue, web variables (set ADDED; changed TOKEN; removed OLD)")

	raw, _ := json.Marshal(l.Record)
	if strings.Contains(string(raw), secret) {
		t.Error("a variable's value is in the record")
	}

	// A new key makes old fingerprints useless. That is not an edit.
	l.Edits(env, Fingerprinter{Key: []byte("another key entirely")})
	expect(t, l)
}

func TestAFullLogDropsRepairsFirstAndNeverTheStory(t *testing.T) {
	l := Start(environment(), t0)
	l.Objects([]Observed{web("0", true)})
	for i := range 2 * MaxEntries {
		l.Objects([]Observed{web(fmt.Sprint(i+1), true)})
	}
	spec := l.Record.Spec
	if len(spec.Entries) != MaxEntries || spec.DroppedEntries == 0 {
		t.Fatalf("%d entries, %d dropped", len(spec.Entries), spec.DroppedEntries)
	}
	if spec.Entries[0].Action != runwayv1alpha1.ActionRequested || spec.Entries[1].Action != runwayv1alpha1.ActionCreated {
		t.Errorf("the beginning was dropped: %v, %v", spec.Entries[0].Message, spec.Entries[1].Message)
	}
}

// The largest record the API allows: four components, each with the longest
// image name and 60 variables, edited over and over, with failures in between.
// Kubernetes stores at most about 1.5 MB per object.
func TestTheWorstCaseFitsInOneObject(t *testing.T) {
	env := environment()
	key := Fingerprinter{Key: []byte("k")}
	edit := func(round int) []Observed {
		seen := make([]Observed, 0, 4)
		env.Spec.Components = nil
		for c := range 4 {
			name := fmt.Sprintf("component-%d-%s", c, strings.Repeat("x", 18))
			o := runwayv1alpha1.ComponentOverride{Name: name, Image: fmt.Sprintf("%03d%s", round, strings.Repeat("i", 252))}
			names := make([]string, 0, 60)
			for v := range 30 {
				o.Env = append(o.Env, runwayv1alpha1.EnvVar{Name: fmt.Sprintf("V%02d%s", v, strings.Repeat("N", 125)), Value: fmt.Sprint(round)})
				names = append(names, o.Env[v].Name, o.Env[v].Name)
			}
			env.Spec.Components = append(env.Spec.Components, o)
			seen = append(seen, Observed{
				ObjectReference: runwayv1alpha1.ObjectReference{Kind: "Deployment", Name: name, Namespace: "env-pr-1423"},
				UID:             "u", Created: t0, Starts: true, Ready: round%2 == 0, Problem: strings.Repeat("p", 1000),
				Config: map[string]string{SettingImage: o.Image, SettingReplicas: fmt.Sprint(round), SettingEnv: strings.Join(names, ", ")},
			})
		}
		env.Spec.TTL.Duration = time.Duration(round+1) * time.Hour
		return seen
	}
	l := Start(env, t0)
	for round := range 2 * MaxEntries {
		seen := edit(round)
		l.Edits(env, key)
		l.Objects(seen)
	}
	l.Ending(runwayv1alpha1.OutcomeDeleted, alice, 0)
	seen := edit(0)
	for i := range seen {
		seen[i].Gone = true
	}
	l.Objects(seen)
	l.Close(t0)

	entries := l.Record.Spec.Entries
	if n := len(entries); n > MaxEntries {
		t.Errorf("%d entries", n)
	}
	if entries[len(entries)-1].Action != runwayv1alpha1.ActionClosed || entries[0].Action != runwayv1alpha1.ActionRequested {
		t.Error("the first or the last entry is missing")
	}
	raw, _ := json.Marshal(l.Record)
	t.Logf("%d entries, %d bytes", len(entries), len(raw))
	if len(raw) > 1200*1024 {
		t.Errorf("the record is %d bytes", len(raw))
	}
}

func TestSentences(t *testing.T) {
	ref := func(kind string) runwayv1alpha1.ObjectReference {
		return runwayv1alpha1.ObjectReference{Kind: kind, Name: "x"}
	}
	for _, tc := range []struct{ kind, want string }{
		{"Namespace", `Namespace "x", a private space for everything in this environment`},
		{"ResourceQuota", `ResourceQuota "x", which limits it to 1 CPU, 1Gi memory and 4 pods`},
		{"LimitRange", `LimitRange "x", which gives each container 1 CPU and 1Gi memory`},
		{"NetworkPolicy", `NetworkPolicy "x", which only lets in friends`},
		{"RoleBinding", `RoleBinding "x", which lets alice edit what is inside`},
		{"Service", `Service "x", an address inside the cluster on port 80`},
		{"HTTPRoute", `HTTPRoute "x", which sends a.localhost to web`},
		{"Secret", `Secret "x", which holds connection details`},
		{"Other", `Other "x"`},
	} {
		got := describe(ref(tc.kind), runwayv1alpha1.BackendCluster, map[string]string{
			SettingCPU: "1", SettingMemory: "1Gi", SettingPods: "4", SettingAllows: "friends", SettingUser: "alice",
			SettingRole: "edit", SettingPort: "80", SettingHostname: "a.localhost", SettingTo: "web",
		})
		if got != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
	for d, want := range map[time.Duration]string{
		0: "less than a second", time.Second: "1 second", 125 * time.Second: "2 minutes 5 seconds",
		time.Hour + time.Second: "1 hour 1 second", 26*time.Hour + time.Minute: "26 hours 1 minute", -time.Second: "less than a second",
	} {
		if got := Words(d); got != want {
			t.Errorf("Words(%s) = %q, want %q", d, got, want)
		}
	}
	if titleFrom(ref("S3 bucket"), runwayv1alpha1.BackendAWS) != `S3 bucket "x" from AWS` {
		t.Error("cloud name missing")
	}
}
