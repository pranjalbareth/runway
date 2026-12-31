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
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
)

const (
	alice = "alice"
	pr    = "pr-1423"

	missing = "not found"
)

// session is a fake cluster and the output of the commands run against it.
type session struct {
	t    *testing.T
	kube client.WithWatch
	out  bytes.Buffer
	as   string
}

func newSession(t *testing.T, objects ...client.Object) *session {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(runwayv1alpha1.AddToScheme(scheme))
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if review, ok := obj.(*authenticationv1.SelfSubjectReview); ok {
				review.Status.UserInfo.Username = alice
				return nil
			}
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	return &session{t: t, kube: kube}
}

func (s *session) try(ctx context.Context, line string) error {
	s.out.Reset()
	app := &App{Out: &s.out, Now: func() time.Time { return now }, Connect: func(as string) (client.Client, error) {
		s.as = as
		return s.kube, nil
	}}
	return app.Run(ctx, strings.Fields(line))
}

// run runs a command and checks that the output has every wanted part.
func (s *session) run(line string, wants ...string) {
	s.t.Helper()
	if err := s.try(s.t.Context(), line); err != nil {
		s.t.Fatalf("%s: %v", line, err)
	}
	for _, want := range wants {
		if !strings.Contains(s.out.String(), want) {
			s.t.Errorf("%s: output has no %q:\n%s", line, want, s.out.String())
		}
	}
}

func (s *session) env() *runwayv1alpha1.Environment {
	s.t.Helper()
	e := &runwayv1alpha1.Environment{}
	if err := s.kube.Get(s.t.Context(), types.NamespacedName{Name: pr}, e); err != nil {
		s.t.Fatal(err)
	}
	return e
}

func template() *runwayv1alpha1.EnvironmentTemplate {
	return &runwayv1alpha1.EnvironmentTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: "cargo"},
		Spec: runwayv1alpha1.EnvironmentTemplateSpec{
			Description: "A web app with a bucket", AllowPublicURL: true, MaxReplicas: 3,
			Components: []runwayv1alpha1.TemplateComponent{{Name: "web", Image: "nginx:1.27", Port: 80, Replicas: 1}},
			Sizes:      []runwayv1alpha1.TemplateSize{{Name: "small", CPU: resource.MustParse("1"), Memory: resource.MustParse("1Gi"), Pods: 5}},
			Addons:     []runwayv1alpha1.TemplateAddon{{Name: runwayv1alpha1.AddonBucket, Always: true}, {Name: runwayv1alpha1.AddonQueue}},
			MaxTTL:     metav1.Duration{Duration: 72 * time.Hour}, MaxLifetime: metav1.Duration{Duration: 168 * time.Hour},
		},
	}
}

func record(name, uid string, ended bool, messages ...string) *runwayv1alpha1.EnvironmentRecord {
	r := &runwayv1alpha1.EnvironmentRecord{}
	r.Name = name + "-" + uid
	r.Spec.Environment, r.Spec.Owner, r.Spec.Created = name, alice, metav1.NewTime(now)
	for i, m := range messages {
		at := metav1.NewTime(now.Add(time.Duration(i) * time.Minute))
		r.Spec.Entries = append(r.Spec.Entries, runwayv1alpha1.LogEntry{
			ID: int64(i + 1), Time: at, Action: runwayv1alpha1.ActionCreated, Message: m,
			Started: &r.Spec.Created, Finished: &at, Duration: "1m", Config: map[string]string{"image": "nginx:1.27"},
		})
	}
	if ended {
		r.Spec.Ended = new(metav1.NewTime(now.Add(time.Hour)))
		r.Spec.Outcome, r.Spec.EndedBy = runwayv1alpha1.OutcomeDeleted, alice
	}
	return r
}

func TestCreateSetExtendDelete(t *testing.T) {
	s := newSession(t, template())
	s.run("templates", "cargo", "bucket,queue?", "A web app with a bucket", "72h")
	s.run("create pr-1423 --template cargo --ttl 8h --size small --public-url --addons queue --replicas web=2 --env web:DEBUG=1 --as bob",
		"pr-1423 was accepted and will live for 8h", "kubectl runway activity pr-1423 -f")
	if s.as != "bob" {
		t.Errorf("acted as %q", s.as)
	}
	spec := s.env().Spec
	if !spec.PublicURL || spec.Size != "small" || spec.Addons[0] != "queue" || *spec.Components[0].Replicas != 2 || spec.Components[0].Env[0].Value != "1" {
		t.Errorf("spec = %+v", spec)
	}

	s.run("set pr-1423 --image web=nginx:1.28 --env web:DEBUG- --env web:A=b=c --public-url=false", "was changed")
	spec = s.env().Spec
	c := spec.Components[0]
	if spec.PublicURL || c.Image != "nginx:1.28" || *c.Replicas != 2 || len(c.Env) != 1 || c.Env[0].Value != "b=c" {
		t.Errorf("spec after set = %+v", spec)
	}
	s.run("extend pr-1423 4h", "now lives 12h0m0s")
	s.run("list --all", pr, "cargo")

	s.run("extend pr-1423 4h --dry-run", "Dry run, nothing changed")
	if got := s.env().Spec.TTL.Duration; got != 12*time.Hour {
		t.Errorf("a dry run changed the lifetime to %s", got)
	}

	e := s.env()
	e.Finalizers = []string{runwayv1alpha1.Finalizer}
	if err := s.kube.Update(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	s.run("delete pr-1423", "is being deleted")
	if e = s.env(); e.DeletionTimestamp == nil || e.Annotations[runwayv1alpha1.AnnotationDeleteRequested] == "" {
		t.Errorf("deleted at %v with annotations %v", e.DeletionTimestamp, e.Annotations)
	}
}

func TestDryRunCreateListsEverything(t *testing.T) {
	s := newSession(t, template())
	s.run("create pr-1423 --template cargo --ttl 8h --public-url --dry-run",
		"Dry run", "env-pr-1423", "S3 bucket", "IAM user", "HTTPRoute", "Runs nginx:1.27")
	var envs runwayv1alpha1.EnvironmentList
	if err := s.kube.List(t.Context(), &envs); err != nil || len(envs.Items) != 0 {
		t.Errorf("%d environments, %v", len(envs.Items), err)
	}
}

func TestCreateWaitPrintsActivityUntilReady(t *testing.T) {
	s := newSession(t, template())
	// The fake API server sets no UID, so the record's name is known.
	rec := record(pr, "", false, "Created something")
	rec.Name = activity.RecordName(&runwayv1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Name: pr}})
	rec.Spec.Entries = append(rec.Spec.Entries, runwayv1alpha1.LogEntry{
		ID: 2, Action: runwayv1alpha1.ActionReady, Message: "Everything is up", Object: runwayv1alpha1.ObjectReference{Kind: "Environment"},
	})
	time.AfterFunc(200*time.Millisecond, func() { _ = s.kube.Create(context.Background(), rec) })
	s.run("create pr-1423 --template cargo --ttl 8h --wait", "Created something", "Everything is up", "Name:       pr-1423")

	s = newSession(t, template())
	if err := s.try(t.Context(), "create pr-1423 --template cargo --wait --timeout 50ms"); err == nil || !strings.Contains(err.Error(), "gave up waiting") {
		t.Errorf("err = %v", err)
	}
}

func TestDescribe(t *testing.T) {
	e := env(pr, alice, time.Hour)
	e.Spec.Template = "cargo"
	e.Status.Namespace, e.Status.URL, e.Status.ExternalURL = "env-pr-1423", "http://web", "http://pr-1423.runway.localhost:8080"
	e.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Message: "fine"}}
	e.Status.Addons = []runwayv1alpha1.AddonStatus{{Name: runwayv1alpha1.AddonBucket, Backend: "mockcloud", Message: "starting", SecretName: "bucket"}}
	s := newSession(t, template(), &e)
	s.run("describe pr-1423", "Ready:      True (fine)", "1h0m left", "http://pr-1423.runway.localhost:8080",
		"bucket on mockcloud, not ready: starting", "kubectl port-forward -n env-pr-1423 service/web 8080:80")
	s.run("list", pr, "1h0m")
}

func TestActivityAndArchive(t *testing.T) {
	old := record(pr, "old", true, "The old one")
	old.Spec.Created = metav1.NewTime(now.Add(-time.Hour))
	old.Spec.LogsSecret, old.Spec.LogsNamespace = old.Name, "runway-system"
	logs := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: old.Name, Namespace: "runway-system"},
		Data:       map[string][]byte{"web.log": []byte("hello from web"), "fingerprint": []byte("key-material")},
	}
	s := newSession(t, old, logs, record(pr, "new", false, "The new one", "Second"), record("other", "x", true, "Elsewhere"))

	s.run("activity pr-1423", "The new one", "Second")
	if strings.Contains(s.out.String(), "The old one") {
		t.Error("a reused name shows the earlier environment's log")
	}
	s.run("activity", "The old one", "Elsewhere", "other")
	s.run("activity other -f", "Elsewhere") // ends by itself, because the log is closed
	s.run("archive", old.Name, "Deleted", "2h")
	s.run("archive "+old.Name, "The old one", "image: nginx:1.27", "took 1m", "Deleted by alice")
	s.run("archive --logs "+old.Name, "==> web <==", "hello from web")
	if strings.Contains(s.out.String(), "key-material") {
		t.Error("the fingerprint key was printed")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := s.try(ctx, "activity pr-1423 -f"); err == nil {
		t.Error("following a live environment should run until stopped")
	}
}

func TestConnections(t *testing.T) {
	c := &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName}}
	c.Spec.CloudBackend = runwayv1alpha1.CloudMockCloud
	s := newSession(t, c)
	s.run("connections", "Nothing has been checked yet")

	c = &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName}}
	c.Spec.CloudBackend = runwayv1alpha1.CloudMockCloud
	c.Status.Connections = []runwayv1alpha1.ConnectionStatus{{
		Name: runwayv1alpha1.ConnectionMockCloud, State: runwayv1alpha1.StateOffline,
		Message: "MockCloud did not answer.", LastChecked: metav1.NewTime(now.Add(-20 * time.Second)),
	}}
	s = newSession(t, c)
	s.run("connections", "mockcloud", "Offline", "20s ago", "MockCloud did not answer.", "created on: mockcloud")
	s.run("connections --cloud none --dry-run", "Dry run, nothing changed")
	s.run("connections", "created on: mockcloud")
	s.run("connections --cloud aws", "New environments use aws", "costs money")
	s.run("connections", "created on: aws")
}

func TestEmptyCluster(t *testing.T) {
	s := newSession(t)
	s.run("templates", "No templates.")
	s.run("activity", "Nothing has happened yet.")
	s.run("archive", "No environment has ended")
	s.run("help", "Manage Runway environments.")
}

func TestMistakesAreExplained(t *testing.T) {
	e := env(pr, alice, time.Hour)
	s := newSession(t, template(), &e, record("other", "x", true))
	for line, want := range map[string]string{
		"fly":                                    "unknown command",
		"create":                                 "usage: kubectl runway create",
		"create x":                               "--template is missing",
		"create x --template cargo --image web":  "COMPONENT=IMAGE",
		"create x --template cargo --env web":    "COMPONENT:NAME=VALUE",
		"create x --template t --replicas web=a": "COMPONENT=NUMBER",
		"create x --template t --nonsense":       "not defined",
		"set pr-1423":                            "nothing to change",
		"set nope --size small":                  missing,
		"extend pr-1423":                         "usage",
		"extend pr-1423 soon":                    "not a duration",
		"delete nope":                            missing,
		"describe nope":                          missing,
		"activity nope":                          "no activity log",
		"activity -f":                            "name it",
		"archive nope":                           "no activity log",
		"archive other --logs":                   "no container logs",
	} {
		if err := s.try(t.Context(), line); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", line, err, want)
		}
	}
	broken := &App{Out: &s.out, Connect: func(string) (client.Client, error) { return nil, errors.New("no cluster") }}
	for _, command := range []string{"templates", "list", "set", "delete", "describe", "activity", "archive", "connections"} {
		if err := broken.Run(t.Context(), []string{command, "x"}); err == nil {
			t.Errorf("%s worked without a cluster", command)
		}
	}
}
