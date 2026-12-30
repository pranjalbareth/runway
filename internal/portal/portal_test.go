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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing/fstest"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

const webComponent = "web"

var nameCounter int

func uniqueName(prefix string) string {
	nameCounter++
	return fmt.Sprintf("%s-%d", prefix, nameCounter)
}

func newTemplate(name string) *runwayv1alpha1.EnvironmentTemplate {
	return &runwayv1alpha1.EnvironmentTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: runwayv1alpha1.EnvironmentTemplateSpec{
			Components: []runwayv1alpha1.TemplateComponent{{Name: webComponent, Image: "nginx:1.27", Port: 80, Replicas: 1}},
			Sizes: []runwayv1alpha1.TemplateSize{{
				Name: "small", CPU: resource.MustParse("1"), Memory: resource.MustParse("1Gi"), Pods: 5,
			}},
			MaxTTL:      metav1.Duration{Duration: 8 * time.Hour},
			MaxLifetime: metav1.Duration{Duration: 12 * time.Hour},
		},
	}
}

// startPortal runs a portal the way cmd/portal does, with the minimal
// identity from the suite, and returns its address.
func startPortal(auth Authenticator) string {
	GinkgoHelper()
	clients, err := NewClients(portalCfg, scheme.Scheme)
	Expect(err).NotTo(HaveOccurred())
	handler, err := (&Server{Clients: clients, Auth: auth, Log: logr.Discard()}).Handler()
	Expect(err).NotTo(HaveOccurred())
	srv := httptest.NewServer(handler)
	DeferCleanup(srv.Close)
	return srv.URL
}

// browser is one person's session against a dev-login portal.
type browser struct {
	base string
	name string
	// header is an extra request header, for the proxy tests.
	header [2]string
}

// send makes one request as the page's own script would, and returns the
// status and the body.
func (b browser) send(method, path string, body any) (int, string) {
	GinkgoHelper()
	return b.request(method, path, body, true)
}

func (b browser) request(method, path string, body any, fromPage bool) (int, string) {
	GinkgoHelper()
	sent, err := json.Marshal(body)
	Expect(err).NotTo(HaveOccurred())
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, bytes.NewReader(sent))
	Expect(err).NotTo(HaveOccurred())
	if fromPage {
		req.Header.Set(csrfHeader, "1")
	}
	if b.header[0] != "" {
		req.Header.Set(b.header[0], b.header[1])
	}
	if b.name != "" {
		req.AddCookie(&http.Cookie{Name: devCookie, Value: b.name})
	}
	resp, err := http.DefaultClient.Do(req)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	Expect(err).NotTo(HaveOccurred())
	return resp.StatusCode, string(got)
}

// get reads one address into a value.
func get[T any](b browser, path string) T {
	GinkgoHelper()
	code, body := b.send(http.MethodGet, path, nil)
	Expect(code).To(Equal(http.StatusOK), body)
	var out T
	Expect(json.Unmarshal([]byte(body), &out)).To(Succeed())
	return out
}

func wanted(name, template string, ttl time.Duration) request {
	return request{Name: name, Spec: runwayv1alpha1.EnvironmentSpec{Template: template, TTL: metav1.Duration{Duration: ttl}}}
}

// start asks for an environment that the cluster has to accept.
func (b browser) start(name, template string, ttl time.Duration) {
	GinkgoHelper()
	code, body := b.send(http.MethodPost, "/api/environments", wanted(name, template, ttl))
	Expect(code).To(Equal(http.StatusOK), body)
}

// mine lists the names of the environments this person sees.
func (b browser) mine() []string {
	GinkgoHelper()
	envs := get[[]runwayv1alpha1.Environment](b, "/api/environments")
	names := make([]string, 0, len(envs))
	for _, e := range envs {
		names = append(names, e.Name)
	}
	return names
}

func getEnv(name string) *runwayv1alpha1.Environment {
	GinkgoHelper()
	env := &runwayv1alpha1.Environment{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, env)).To(Succeed())
	return env
}

func builtNamespace(name string) string {
	GinkgoHelper()
	Eventually(func() string { return getEnv(name).Status.Namespace }).ShouldNot(BeEmpty())
	return getEnv(name).Status.Namespace
}

var _ = Describe("Portal", func() {
	var (
		base  string
		tmpl  string
		alice browser
		bob   browser
	)

	BeforeEach(func() {
		base = startPortal(DevAuth{})
		tmpl = uniqueName(webComponent)
		Expect(k8sClient.Create(ctx, newTemplate(tmpl))).To(Succeed())
		alice = browser{base: base, name: uniqueName("alice")}
		bob = browser{base: base, name: uniqueName("bob")}
	})

	It("tells a visitor who is not signed in to do so", func() {
		code, body := browser{base: base}.send(http.MethodGet, "/api/session", nil)
		Expect(code).To(Equal(http.StatusOK))
		Expect(strings.TrimSpace(body)).To(Equal("null"), "asking who you are is not an error")
		code, body = browser{base: base}.send(http.MethodGet, "/api/environments", nil)
		Expect(code).To(Equal(http.StatusUnauthorized))
		Expect(body).To(ContainSubstring("You are not signed in."))
	})

	It("signs in, says who it is, signs out, and rejects names that cannot be users", func() {
		login := func(name string) *http.Response {
			req, err := http.NewRequest(http.MethodPost, base+"/api/login", strings.NewReader(`{"name":"`+name+`"}`))
			Expect(err).NotTo(HaveOccurred())
			req.Header.Set(csrfHeader, "1")
			resp, err := http.DefaultClient.Do(req)
			Expect(err).NotTo(HaveOccurred())
			_ = resp.Body.Close()
			return resp
		}
		resp := login("Carol")
		Expect(resp.StatusCode).To(Equal(http.StatusOK))
		Expect(resp.Cookies()).To(HaveLen(1))
		Expect(resp.Cookies()[0].Value).To(Equal("carol"))
		Expect(resp.Cookies()[0].HttpOnly).To(BeTrue())
		Expect(get[map[string]any](browser{base: base, name: "carol"}, "/api/session")).To(And(
			HaveKeyWithValue("user", "dev:carol"), HaveKeyWithValue("name", "carol"), HaveKeyWithValue("admin", false)))

		Expect(login("system:admin").StatusCode).To(Equal(http.StatusBadRequest))
		code, _ := browser{base: base, name: "system:admin"}.send(http.MethodGet, "/api/environments", nil)
		Expect(code).To(Equal(http.StatusUnauthorized))
		code, _ = alice.send(http.MethodPost, "/api/logout", nil)
		Expect(code).To(Equal(http.StatusOK))
	})

	It("sends strict security headers and serves the page for every address of its own", func() {
		resp, err := http.Get(base + "/environments/pr-1")
		Expect(err).NotTo(HaveOccurred())
		_ = resp.Body.Close()
		Expect(resp.Header.Get("Content-Security-Policy")).To(And(ContainSubstring("default-src 'none'"), ContainSubstring("script-src 'self';")))
		code, _ := alice.send(http.MethodGet, "/api/nope", nil)
		Expect(code).To(Equal(http.StatusNotFound))

		built := page(fstest.MapFS{"index.html": {Data: []byte("the page")}, "assets/a.js": {Data: []byte("script")}})
		for path, want := range map[string]string{"/": "the page", "/environments/pr-1": "the page", "/assets/a.js": "script"} {
			rec := httptest.NewRecorder()
			built(rec, httptest.NewRequest(http.MethodGet, path, nil))
			Expect(rec.Body.String()).To(Equal(want), path)
		}
	})

	It("shows the catalog with everything a template will create", func() {
		var item catalogItem
		for _, i := range get[[]catalogItem](alice, "/api/catalog") {
			if i.Template.Name == tmpl {
				item = i
			}
		}
		Expect(item.Missing).To(BeEmpty())
		Expect(item.YAML).To(And(ContainSubstring("kind: EnvironmentTemplate"), Not(ContainSubstring("managedFields"))))
		kinds := make([]string, 0, len(item.Creates))
		for _, c := range item.Creates {
			kinds = append(kinds, c.Kind)
		}
		Expect(kinds).To(ContainElements("Namespace", "ResourceQuota", "NetworkPolicy", "Deployment", "Service"))
	})

	It("starts an environment owned by the signed-in user, through the real webhook", func() {
		name := uniqueName("pr")
		alice.start(name, tmpl, 2*time.Hour)

		env := getEnv(name)
		Expect(env.Spec.Owner).To(Equal("dev:"+alice.name), "the webhook must see the impersonated user, not the portal")
		Expect(env.Spec.TTL.Duration).To(Equal(2 * time.Hour))

		By("showing what was built, with its log")
		Eventually(func(g Gomega) {
			d := get[detail](alice, "/api/environments/"+name)
			g.Expect(d.Environment.Status.Phase).To(Equal(runwayv1alpha1.PhaseProvisioning))
			g.Expect(d.Components).To(HaveLen(1))
			g.Expect(d.Record).NotTo(BeNil())
			g.Expect(d.Record.Spec.Entries).NotTo(BeEmpty())
			g.Expect(d.Record.Spec.Entries[0].Message).To(ContainSubstring("dev:" + alice.name + " asked for"))
		}, 10*time.Second, 200*time.Millisecond).Should(Succeed())
	})

	It("ignores an owner sent by the browser", func() {
		name := uniqueName("pr")
		body := wanted(name, tmpl, time.Hour)
		body.Spec.Owner = "dev:" + bob.name
		code, _ := alice.send(http.MethodPost, "/api/environments", body)
		Expect(code).To(Equal(http.StatusOK))
		Expect(getEnv(name).Spec.Owner).To(Equal("dev:" + alice.name))
	})

	It("checks a request against the cluster without creating anything", func() {
		name := uniqueName("pr")
		code, body := alice.send(http.MethodPost, "/api/environments?dryRun=true", wanted(name, tmpl, time.Hour))
		Expect(code).To(Equal(http.StatusOK), body)
		var got checked
		Expect(json.Unmarshal([]byte(body), &got)).To(Succeed())
		Expect(got.Environment.Spec.Owner).To(Equal("dev:" + alice.name))
		Expect(got.Creates).To(ContainElement(HaveField("Name", "env-"+name)))
		Expect(got.YAML).To(ContainSubstring("name: " + name))
		Expect(alice.mine()).NotTo(ContainElement(name))

		By("naming the field that is wrong")
		wrong := wanted(name, tmpl, time.Hour)
		wrong.Spec.Size = "huge"
		code, body = alice.send(http.MethodPost, "/api/environments?dryRun=true", wrong)
		Expect(code).To(Equal(http.StatusOK), "the question was answered")
		got = checked{}
		Expect(json.Unmarshal([]byte(body), &got)).To(Succeed())
		Expect(got.Problem).To(HaveOccurred())
		Expect(got.Environment).To(BeNil())
		Expect(got.Problem.Fields).To(HaveKeyWithValue("spec.size", ContainSubstring("no such size; choose one of: small")))
	})

	It("customizes an environment without touching its lifetime", func() {
		name := uniqueName("pr")
		alice.start(name, tmpl, time.Hour)
		change := request{Spec: runwayv1alpha1.EnvironmentSpec{
			Components: []runwayv1alpha1.ComponentOverride{{Name: webComponent, Image: "nginx:1.28"}},
		}}
		code, body := alice.send(http.MethodPut, "/api/environments/"+name, change)
		Expect(code).To(Equal(http.StatusOK), body)
		Expect(getEnv(name).Spec.Components[0].Image).To(Equal("nginx:1.28"))
		Expect(getEnv(name).Spec.TTL.Duration).To(Equal(time.Hour))

		code, body = bob.send(http.MethodPut, "/api/environments/"+name, request{})
		Expect(code).To(BeNumerically(">=", 400))
		Expect(body).To(ContainSubstring("Only the owner"))
	})

	It("shows each user only their own environments", func() {
		hers, his := uniqueName("hers"), uniqueName("his")
		alice.start(hers, tmpl, time.Hour)
		bob.start(his, tmpl, time.Hour)

		Expect(alice.mine()).To(ConsistOf(hers))
		Expect(bob.mine()).To(ConsistOf(his))
	})

	It("lets only the owner extend or delete, and shows the cluster's reason otherwise", func() {
		name := uniqueName("pr")
		alice.start(name, tmpl, time.Hour)
		extend := func(b browser, by string) (int, string) {
			return b.send(http.MethodPost, "/api/environments/"+name+"/extend", map[string]string{"by": by})
		}

		By("bob trying to extend alice's environment")
		code, body := extend(bob, "1h")
		Expect(code).NotTo(Equal(http.StatusOK))
		Expect(body).To(ContainSubstring("Only the owner (dev:" + alice.name + ") can change or delete this environment"))
		Expect(getEnv(name).Spec.TTL.Duration).To(Equal(time.Hour))

		By("bob trying to delete it")
		code, body = bob.send(http.MethodDelete, "/api/environments/"+name, nil)
		Expect(code).NotTo(Equal(http.StatusOK))
		Expect(body).To(ContainSubstring("Only the owner"))
		Expect(getEnv(name).DeletionTimestamp.IsZero()).To(BeTrue())

		By("alice extending it")
		code, _ = extend(alice, "4h")
		Expect(code).To(Equal(http.StatusOK))
		Expect(getEnv(name).Spec.TTL.Duration).To(Equal(5 * time.Hour))

		By("alice extending past the template's 12h lifetime")
		_, body = extend(alice, "8h")
		Expect(body).To(ContainSubstring("allows a total lifetime of at most 12h0m0s"))
		_, body = extend(alice, "soon")
		Expect(body).To(ContainSubstring("not a duration"))
		Expect(getEnv(name).Spec.TTL.Duration).To(Equal(5 * time.Hour))

		By("alice deleting it")
		// Deleting it before anything was built would be over too soon to see.
		builtNamespace(name)
		code, _ = alice.send(http.MethodDelete, "/api/environments/"+name, nil)
		Expect(code).To(Equal(http.StatusOK))
		Eventually(func() bool { return !getEnv(name).DeletionTimestamp.IsZero() }).Should(BeTrue())
		Expect(getEnv(name).Annotations).To(HaveKeyWithValue(runwayv1alpha1.AnnotationDeleteRequestedBy, HaveSuffix(" dev:"+alice.name)))
	})

	It("refuses a fourth environment with the webhook's own message", func() {
		for range MaxEnvironments {
			alice.start(uniqueName("pr"), tmpl, time.Hour)
		}
		code, body := alice.send(http.MethodPost, "/api/environments", wanted(uniqueName("pr"), tmpl, time.Hour))
		Expect(code).To(BeNumerically(">=", 400))
		Expect(body).To(ContainSubstring("already has 3 environments (limit 3); delete one first"))
		Expect(alice.mine()).To(HaveLen(3))
	})

	DescribeTable("turns refusals into one plain sentence",
		func(name, template string, ttl time.Duration, want string) {
			if template == "" {
				template = tmpl
			}
			code, body := alice.send(http.MethodPost, "/api/environments", wanted(name, template, ttl))
			Expect(code).To(BeNumerically(">=", 400))
			Expect(body).To(HavePrefix(`{"message":"` + want))
		},
		Entry("lifetime above the template's maximum", "pr-good", "", 9*time.Hour, "Template "),
		Entry("lifetime under a minute (CEL policy)", "pr-good", "", 30*time.Second, "Spec.ttl must be between 1m and 168h"),
		Entry("a name with a dot (CEL policy)", "pr.1", "", time.Hour, "Metadata.name must be 3-40 lowercase letters"),
		Entry("a template that does not exist", "pr-good", "nope", time.Hour, "Spec.template"),
	)

	It("explains a request that is not JSON, or has a lifetime that is not one", func() {
		req, err := http.NewRequest(http.MethodPost, base+"/api/environments", strings.NewReader(`{"name":"pr-good","spec":{"ttl":"soon"}}`))
		Expect(err).NotTo(HaveOccurred())
		req.Header.Set(csrfHeader, "1")
		req.AddCookie(&http.Cookie{Name: devCookie, Value: alice.name})
		resp, err := http.DefaultClient.Do(req)
		Expect(err).NotTo(HaveOccurred())
		_ = resp.Body.Close()
		Expect(resp.StatusCode).To(Equal(http.StatusBadRequest))
	})

	It("names a taken name", func() {
		name := uniqueName("pr")
		alice.start(name, tmpl, time.Hour)
		code, body := bob.send(http.MethodPost, "/api/environments", wanted(name, tmpl, time.Hour))
		Expect(code).To(Equal(http.StatusConflict))
		Expect(body).To(ContainSubstring("is taken. Pick another."))
	})

	It("refuses state-changing requests that do not come from the page (CSRF)", func() {
		name := uniqueName("pr")
		code, _ := alice.request(http.MethodPost, "/api/environments", wanted(name, tmpl, time.Hour), false)
		Expect(code).To(Equal(http.StatusForbidden))
		code, _ = alice.request(http.MethodDelete, "/api/environments/"+name, nil, false)
		Expect(code).To(Equal(http.StatusForbidden))
		code, _ = alice.request(http.MethodPost, "/api/login", nil, false)
		Expect(code).To(Equal(http.StatusForbidden))
	})

	It("keeps no state of its own: a new portal process shows the same environments", func() {
		name := uniqueName("pr")
		alice.start(name, tmpl, time.Hour)
		restarted := browser{base: startPortal(DevAuth{}), name: alice.name}
		Expect(restarted.mine()).To(ContainElement(name))
	})

	It("lets the owner look inside, and nobody else", func() {
		name := uniqueName("pr")
		alice.start(name, tmpl, time.Hour)
		ns := builtNamespace(name)

		By("playing the controller manager, which fills the built-in role")
		edit := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "edit"}}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(edit), edit)).To(Succeed())
		edit.Rules = []rbacv1.PolicyRule{{
			APIGroups: []string{""}, Verbs: []string{"get", "list", "watch"},
			Resources: []string{"pods", "pods/log", "secrets", "events", "resourcequotas"},
		}}
		Expect(k8sClient.Update(ctx, edit)).To(Succeed())

		By("playing the kubelet and Crossplane")
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "web-1", Namespace: ns, Labels: map[string]string{runwayv1alpha1.LabelComponent: webComponent}},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: webComponent, Image: "nginx"}}},
		}
		Eventually(func() error { return k8sClient.Create(ctx, pod) }, 10*time.Second, 200*time.Millisecond).Should(Succeed())
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name: webComponent, RestartCount: 2, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
		}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "bucket", Namespace: ns}, StringData: map[string]string{"BUCKET_NAME": "rw-x"},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &corev1.Event{
			ObjectMeta: metav1.ObjectMeta{Name: "e1", Namespace: ns}, InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "web-1", Namespace: ns},
			Reason: "BackOff", Message: "cannot pull", Type: "Warning",
		})).To(Succeed())

		// The binding that lets her in is made by the controller.
		Eventually(func(g Gomega) {
			d := get[detail](alice, "/api/environments/"+name)
			g.Expect(d.Private).To(BeEmpty())
			g.Expect(d.Pods).To(ConsistOf(And(
				HaveField("Component", webComponent), HaveField("Restarts", int32(2)), HaveField("Problem", "ImagePullBackOff"))))
		}, 10*time.Second, 200*time.Millisecond).Should(Succeed())
		path := "/api/environments/" + name
		Expect(get[map[string]string](alice, path+"/credentials/bucket")).To(HaveKeyWithValue("BUCKET_NAME", "rw-x"))
		Expect(get[[]eventView](alice, path+"/events")).To(ContainElement(HaveField("Message", "cannot pull")))
		code, _ := alice.send(http.MethodGet, path+"/credentials/something-else", nil)
		Expect(code).To(Equal(http.StatusNotFound))
		code, log := alice.send(http.MethodGet, path+"/logs/web-1", nil)
		Expect(code).To(Equal(http.StatusOK))
		Expect(log).To(BeEmpty(), "the pod is on no node yet, so it has written nothing")

		By("bob asking for the same things")
		d := get[detail](bob, path)
		Expect(d.Private).To(ContainSubstring("Only the owner"))
		Expect(d.Pods).To(BeEmpty())
		for _, private := range []string{"/credentials/bucket", "/events", "/logs/web-1"} {
			code, _ := bob.send(http.MethodGet, path+private, nil)
			Expect(code).To(Equal(http.StatusForbidden), private)
		}
	})

	It("shows, filters and exports the activity of everybody, and keeps what has ended", func() {
		name := uniqueName("pr")
		alice.start(name, tmpl, time.Hour)
		builtNamespace(name)

		mine := "/api/activity?environment=" + name
		Eventually(func() []line { return get[[]line](bob, mine) }).Should(ContainElement(HaveField("Object.Kind", "Namespace")))
		Expect(get[[]line](bob, mine+"&action=Requested")).To(HaveLen(1))
		Expect(get[[]line](bob, mine+"&user="+alice.name)).To(HaveLen(1))
		Expect(get[[]line](bob, mine+"&to=2020-01-01")).To(BeEmpty())
		Expect(get[[]line](bob, mine+"&from=2020-01-01")).NotTo(BeEmpty())
		code, body := bob.send(http.MethodGet, mine+"&from=yesterday", nil)
		Expect(code).To(Equal(http.StatusBadRequest))
		Expect(body).To(ContainSubstring("must look like"))

		_, body = bob.send(http.MethodGet, mine+"&download=csv", nil)
		Expect(body).To(And(HavePrefix("time,environment,actor"), ContainSubstring("asked for")))
		_, body = bob.send(http.MethodGet, mine+"&download=json", nil)
		Expect(body).To(ContainSubstring(`"action": "Requested"`))
		code, _ = bob.send(http.MethodGet, mine+"&download=pdf", nil)
		Expect(code).To(Equal(http.StatusBadRequest))

		var rec string
		for _, r := range get[[]runwayv1alpha1.EnvironmentRecord](bob, "/api/records") {
			Expect(r.Spec.Entries).To(BeEmpty(), "the list is short")
			if r.Spec.Environment == name {
				rec = r.Name
			}
		}
		Expect(get[runwayv1alpha1.EnvironmentRecord](bob, "/api/records/"+rec).Spec.Entries).NotTo(BeEmpty())
		code, _ = bob.send(http.MethodGet, "/api/records/"+rec+"/logs", nil)
		Expect(code).To(BeElementOf(http.StatusOK, http.StatusForbidden), "nothing saved yet, or not his")
	})

	It("lets only an admin choose the cloud", func() {
		conn := &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName}}
		Expect(k8sClient.Create(ctx, conn)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, conn) })

		code, _ := alice.send(http.MethodPut, "/api/connections", map[string]string{"cloudBackend": "none"})
		Expect(code).To(Equal(http.StatusForbidden))
		Expect(k8sClient.Create(ctx, &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: bob.name}, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "cluster-admin"},
			Subjects: []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "User", Name: "dev:" + bob.name}},
		})).To(Succeed())
		Eventually(func() any { return get[map[string]any](bob, "/api/session")["admin"] }).Should(BeTrue())
		code, body := bob.send(http.MethodPut, "/api/connections", map[string]string{"cloudBackend": "none"})
		Expect(code).To(Equal(http.StatusOK), body)
		Expect(get[runwayv1alpha1.Connections](alice, "/api/connections").Spec.CloudBackend).To(Equal(runwayv1alpha1.CloudNone))
	})

	It("streams each log entry to the browser as it is written", func() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/events", nil)
		Expect(err).NotTo(HaveOccurred())
		req.AddCookie(&http.Cookie{Name: devCookie, Value: alice.name})
		resp, err := http.DefaultClient.Do(req)
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = resp.Body.Close() }()
		Expect(resp.Header.Get("Content-Type")).To(Equal("text/event-stream"))

		lines := make(chan string, 1000)
		go func() {
			scanner := bufio.NewScanner(resp.Body)
			scanner.Buffer(nil, 1<<20)
			for scanner.Scan() {
				lines <- scanner.Text()
			}
		}()
		Eventually(lines, 5*time.Second).Should(Receive(Equal("event: resync")), "the stream opens with one catch-up event")

		name := uniqueName("pr")
		bob.start(name, tmpl, time.Hour)
		// The entries arrive in the order of the log, each of them once.
		ids := []int64{}
		Eventually(func(g Gomega) {
			for {
				select {
				case text := <-lines:
					var e newEntry
					if data, ok := strings.CutPrefix(text, "data: "); ok && json.Unmarshal([]byte(data), &e) == nil && e.Environment == name {
						ids = append(ids, e.Entry.ID)
					}
					continue
				default:
				}
				break
			}
			g.Expect(len(ids)).To(BeNumerically(">", 5))
		}, 10*time.Second, 200*time.Millisecond).Should(Succeed())
		for i, id := range ids {
			Expect(id).To(Equal(int64(i + 1)))
		}
	})

	It("ends the stream when the browser goes away", func() {
		leaving, leave := context.WithCancel(ctx)
		req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(leaving)
		clients, err := NewClients(portalCfg, scheme.Scheme)
		Expect(err).NotTo(HaveOccurred())
		kube, err := clients.For("dev:" + alice.name)
		Expect(err).NotTo(HaveOccurred())
		done := make(chan error)
		go func() {
			done <- (&Server{Log: logr.Discard()}).events(call{w: httptest.NewRecorder(), r: req, user: "dev:" + alice.name, kube: kube})
		}()
		leave()
		Eventually(done, 5*time.Second).Should(Receive(BeNil()))
	})

	Context("behind oauth2-proxy", func() {
		It("takes the user from the proxy's header, prefixed, and refuses requests without one", func() {
			proxied := startPortal(ProxyAuth{Headers: DefaultProxyHeaders, Prefix: "github:"})

			code, _ := browser{base: proxied}.send(http.MethodGet, "/api/environments", nil)
			Expect(code).To(Equal(http.StatusUnauthorized), "no header means no access, and no dev login either")
			code, _ = browser{base: proxied}.send(http.MethodPost, "/api/login", map[string]string{"name": "eve"})
			Expect(code).To(BeElementOf(http.StatusNotFound, http.StatusMethodNotAllowed))

			name := uniqueName("pr")
			// A GitHub login that happens to match a cluster user's name.
			browser{base: proxied, header: [2]string{"X-Forwarded-User", "kubernetes-admin"}}.start(name, tmpl, time.Hour)
			Expect(getEnv(name).Spec.Owner).To(Equal("github:kubernetes-admin"),
				"the prefix keeps a login name from ever being a cluster user")
		})
	})

	Context("kubectl plugin", func() {
		It("lists, extends and describes as an ordinary user of the same cluster", func() {
			By("building the plugin and giving it a kubeconfig for a real user")
			dir := GinkgoT().TempDir()
			bin := filepath.Join(dir, "kubectl-runway")
			out, err := exec.Command("go", "build", "-o", bin, "../../cmd/kubectl-runway").CombinedOutput()
			Expect(err).NotTo(HaveOccurred(), string(out))

			user := uniqueName("dana")
			authed, err := testEnv.AddUser(envtest.User{Name: user}, nil)
			Expect(err).NotTo(HaveOccurred())
			kubeconfig, err := authed.KubeConfig()
			Expect(err).NotTo(HaveOccurred())
			kubeconfigPath := filepath.Join(dir, "kubeconfig")
			Expect(os.WriteFile(kubeconfigPath, kubeconfig, 0o600)).To(Succeed())
			plugin := func(args ...string) (string, error) {
				cmd := exec.Command(bin, args...)
				cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfigPath)
				out, err := cmd.CombinedOutput()
				return string(out), err
			}

			name := uniqueName("pr")
			dana := impersonate(user)
			Expect(dana.Create(ctx, &runwayv1alpha1.Environment{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec:       runwayv1alpha1.EnvironmentSpec{Template: tmpl, TTL: metav1.Duration{Duration: time.Hour}},
			})).To(Succeed())
			alice.start(uniqueName("not-danas"), tmpl, time.Hour)
			Eventually(func() *metav1.Time { return getEnv(name).Status.ExpiresAt }, 10*time.Second, 100*time.Millisecond).ShouldNot(BeNil())

			By("list showing only the caller's environments")
			listed, err := plugin("list")
			Expect(err).NotTo(HaveOccurred(), listed)
			Expect(listed).To(And(ContainSubstring(name), Not(ContainSubstring("not-danas"))))
			everyone, err := plugin("list", "--all")
			Expect(err).NotTo(HaveOccurred(), everyone)
			Expect(everyone).To(And(ContainSubstring("not-danas"), ContainSubstring("OWNER")))

			By("extend raising spec.ttl")
			extended, err := plugin("extend", name, "2h")
			Expect(err).NotTo(HaveOccurred(), extended)
			Expect(getEnv(name).Spec.TTL.Duration).To(Equal(3 * time.Hour))

			By("extend past the template's lifetime failing with the webhook's reason")
			refused, err := plugin("extend", name, "20h")
			Expect(err).To(HaveOccurred())
			Expect(refused).To(ContainSubstring("total lifetime of at most 12h0m0s"))

			described, err := plugin("describe", name)
			Expect(err).NotTo(HaveOccurred(), described)
			Expect(described).To(And(ContainSubstring("Owner:      "+user), ContainSubstring("Namespace:  env-"+name)))
		})
	})

	// Not a test: set RUNWAY_PORTAL_HOLD=127.0.0.1:18080 to keep a seeded
	// portal running for a look in a browser.
	It("serves a seeded portal for manual inspection", func() {
		addr := os.Getenv("RUNWAY_PORTAL_HOLD")
		if addr == "" {
			Skip("set RUNWAY_PORTAL_HOLD to use")
		}
		seedAndHold(addr, tmpl)
	})
})
