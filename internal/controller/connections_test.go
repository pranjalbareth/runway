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
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes/scheme"
	testingclock "k8s.io/utils/clock/testing"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

const coreName = "crossplane"

var _ = Describe("Connections", Ordered, func() {
	var (
		r      *ConnectionsReconciler
		clk    *testingclock.FakeClock
		t0     time.Time
		alive  bool
		server *httptest.Server
	)
	req := reconcile.Request{NamespacedName: types.NamespacedName{Name: runwayv1alpha1.ConnectionsName}}
	look := func() *runwayv1alpha1.Connections {
		GinkgoHelper()
		_, err := r.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())
		conns := &runwayv1alpha1.Connections{}
		Expect(k8sClient.Get(ctx, req.NamespacedName, conns)).To(Succeed())
		return conns
	}
	state := func(c *runwayv1alpha1.Connections, name runwayv1alpha1.ConnectionName) runwayv1alpha1.ConnectionStatus {
		GinkgoHelper()
		s, ok := c.Get(name)
		Expect(ok).To(BeTrue(), "no entry for %s", name)
		return s
	}
	probe := func(cloud string) *unstructured.Unstructured {
		GinkgoHelper()
		u := newUnstructured(iamUserKind, DefaultSystemNamespace, "probe-"+cloud)
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(u), u)).To(Succeed())
		return u
	}
	// answer plays the provider: it has read the user, or failed to.
	answer := func(cloud, status, message string) {
		GinkgoHelper()
		u := probe(cloud)
		Expect(unstructured.SetNestedField(u.Object, "arn:aws:iam::123456789012:user/someone", "status", "atProvider", "arn")).To(Succeed())
		Expect(k8sClient.Status().Update(ctx, u)).To(Succeed())
		setCondition(u, "Synced", status, message)
	}

	BeforeAll(func() {
		alive = true
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if !alive {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}))
		DeferCleanup(server.Close)
		t0 = time.Now().Truncate(time.Second)
		clk = testingclock.NewFakeClock(t0)
		d, err := discovery.NewDiscoveryClientForConfig(cfg)
		Expect(err).NotTo(HaveOccurred())
		r = &ConnectionsReconciler{
			Client: k8sClient, Scheme: k8sClient.Scheme(), Clock: clk, Discovery: d,
			SystemNamespace: DefaultSystemNamespace, ClusterName: "test", MockCloudHealth: server.URL,
		}
		_, err = r.Reconcile(ctx, req) // makes the object
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() {
			Expect(k8sClient.Delete(ctx, &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName}})).To(Succeed())
		})
	})

	It("starts on MockCloud, with only Kubernetes connected in a bare cluster", func() {
		conns := look()
		Expect(conns.Spec.CloudBackend).To(Equal(runwayv1alpha1.CloudMockCloud))
		kube := state(conns, runwayv1alpha1.ConnectionKubernetes)
		Expect(kube.State).To(Equal(runwayv1alpha1.StateConnected))
		Expect(kube.Details).To(HaveKeyWithValue("cluster", "test"))
		Expect(kube.Details["version"]).To(HavePrefix("v1."))
		for _, name := range []runwayv1alpha1.ConnectionName{runwayv1alpha1.ConnectionPublicURLs, runwayv1alpha1.ConnectionCrossplane, runwayv1alpha1.ConnectionMockCloud, runwayv1alpha1.ConnectionAWS} {
			Expect(state(conns, name).State).To(Equal(runwayv1alpha1.StateNotSetUp), string(name))
		}
		Expect(conns.Status.Changes).To(BeEmpty(), "the first look is not a change")
	})

	It("refuses a second Connections object", func() {
		err := k8sClient.Create(ctx, &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: "other"}})
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
	})

	It("follows the Gateway", func() {
		r.Have = Capabilities{Gateway: true, Addons: true, Cloud: true}
		Expect(state(look(), runwayv1alpha1.ConnectionPublicURLs).Message).To(ContainSubstring("does not exist"))
		gw := newUnstructured(gatewayKind, DefaultSystemNamespace, GatewayName)
		Expect(k8sClient.Create(ctx, gw)).To(Succeed())
		Expect(state(look(), runwayv1alpha1.ConnectionPublicURLs).State).To(Equal(runwayv1alpha1.StateOffline))
		setCondition(gw, "Programmed", "True", "")
		Expect(state(look(), runwayv1alpha1.ConnectionPublicURLs).State).To(Equal(runwayv1alpha1.StateConnected))
	})

	It("follows Crossplane, its parts and its pods", func() {
		provider := newUnstructured(providerKind, "", "provider-aws-s3")
		provider.Object["spec"] = map[string]any{"package": "example.org/provider-aws-s3:v2.0.0"}
		Expect(k8sClient.Create(ctx, provider)).To(Succeed())
		Expect(state(look(), runwayv1alpha1.ConnectionCrossplane).Message).To(ContainSubstring(`Provider "provider-aws-s3" is not healthy`))
		setCondition(provider, "Healthy", "True", "")
		ok := state(look(), runwayv1alpha1.ConnectionCrossplane)
		Expect(ok.State).To(Equal(runwayv1alpha1.StateConnected))
		Expect(ok.Details).To(HaveKeyWithValue("provider-aws-s3", "v2.0.0"))

		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: crossplaneNamespace}})).To(Succeed())
		labels := map[string]string{"app": coreName}
		core := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: coreName, Namespace: crossplaneNamespace},
			Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels}, Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: coreName}}},
			}},
		}
		By("ignoring the helper that is only needed while packages are installed")
		helper := core.DeepCopy()
		helper.Name = packagePermissions
		Expect(k8sClient.Create(ctx, helper)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, helper) })
		Expect(state(look(), runwayv1alpha1.ConnectionCrossplane).State).To(Equal(runwayv1alpha1.StateConnected))

		Expect(k8sClient.Create(ctx, core)).To(Succeed())
		Expect(state(look(), runwayv1alpha1.ConnectionCrossplane).Message).To(Equal(`Its program "crossplane" is not running`))
		Expect(k8sClient.Delete(ctx, core)).To(Succeed())
	})

	It("calls a cloud connected only after a real, recent read", func() {
		mock := providerConfig("mockcloud", mockEndpoint)
		Expect(k8sClient.Create(ctx, mock)).To(Succeed())
		Expect(state(look(), runwayv1alpha1.ConnectionMockCloud).State).To(Equal(runwayv1alpha1.StateNotSetUp), "asked, but not answered yet")
		policies, _, _ := unstructured.NestedStringSlice(probe("mockcloud").Object, "spec", "managementPolicies")
		Expect(policies).To(Equal([]string{"Observe"}), "the check must never change anything in the cloud")

		answer("mockcloud", "True", "")
		clk.Step(connectionCheck)
		s := state(look(), runwayv1alpha1.ConnectionMockCloud)
		Expect(s.State).To(Equal(runwayv1alpha1.StateConnected))
		Expect(s.Details).To(Equal(map[string]string{"region": testRegion, "account": "123456789012"}))
		worked := clk.Now()
		Expect(s.LastWorked.Time).To(BeTemporally("==", worked))

		By("not trusting an old answer: each look asks again")
		clk.Step(connectionCheck)
		Expect(state(look(), runwayv1alpha1.ConnectionMockCloud).State).To(Equal(runwayv1alpha1.StateConnected))
		status, _, _, _ := condition(probe("mockcloud"), "Synced")
		Expect(status).To(BeEmpty(), "a new probe knows no answer")
		clk.Step(connectionCheck)
		clk.Step(connectionCheck + time.Second)
		s = state(look(), runwayv1alpha1.ConnectionMockCloud)
		Expect(s.State).To(Equal(runwayv1alpha1.StateOffline))
		Expect(s.Message).To(Equal("MockCloud did not answer"))
		Expect(s.LastWorked.Time).To(BeTemporally("==", worked), "it still says when it last worked")
		By("not blaming the cloud for the provider's own bookkeeping")
		answer("mockcloud", "False", "cannot track ProviderConfig usage: cannot create object: already exists")
		Expect(state(look(), runwayv1alpha1.ConnectionMockCloud).Message).To(Equal("MockCloud did not answer"))

		By("naming refused credentials")
		answer("mockcloud", "False", "api error InvalidClientTokenId: The security token included in the request is invalid")
		Expect(state(look(), runwayv1alpha1.ConnectionMockCloud).Message).To(Equal("MockCloud refused Runway's credentials"))

		By("noticing that it recovered, on the same probe")
		answer("mockcloud", "True", "")
		Expect(state(look(), runwayv1alpha1.ConnectionMockCloud).State).To(Equal(runwayv1alpha1.StateConnected))

		By("noticing a dead health endpoint at once")
		look()
		answer("mockcloud", "True", "")
		alive = false
		conns := look()
		Expect(state(conns, runwayv1alpha1.ConnectionMockCloud).State).To(Equal(runwayv1alpha1.StateOffline))

		By("keeping the history")
		said := make([]string, 0, len(conns.Status.Changes))
		for _, c := range conns.Status.Changes {
			said = append(said, c.Message)
		}
		Expect(said).To(ContainElement("MockCloud is connected: MockCloud answered"))
		Expect(said[len(said)-1]).To(HavePrefix("MockCloud went offline: MockCloud does not answer at"))

		By("finishing the provider's cleanup, but only for resources that are gone")
		usage := func(owner string, uid types.UID) *unstructured.Unstructured {
			u := newUnstructured(usageKind, DefaultSystemNamespace, owner)
			u.SetFinalizers([]string{usageFinalizer})
			yes := true
			u.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: iamUserKind.GroupVersion().String(), Kind: iamUserKind.Kind, Name: owner, UID: uid, Controller: &yes}})
			Expect(k8sClient.Create(ctx, u)).To(Succeed())
			return u
		}
		kept := newUnstructured(iamUserKind, DefaultSystemNamespace, "kept")
		Expect(k8sClient.Create(ctx, kept)).To(Succeed())
		needed, orphan, unasked := usage("kept", kept.GetUID()), usage("gone", "1"), usage("gone-too", "2")
		Expect(k8sClient.Delete(ctx, needed)).To(Succeed())
		Expect(k8sClient.Delete(ctx, orphan)).To(Succeed())
		look()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(orphan), orphan))).To(BeTrue())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(needed), needed)).To(Succeed(), "its resource still exists")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(unasked), unasked)).To(Succeed(), "nobody is deleting it")

		By("letting go of the config when it is removed")
		Expect(k8sClient.Delete(ctx, mock)).To(Succeed())
		Expect(state(look(), runwayv1alpha1.ConnectionMockCloud).State).To(Equal(runwayv1alpha1.StateNotSetUp))
		u := newUnstructured(iamUserKind, DefaultSystemNamespace, "probe-mockcloud")
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(u), u))).To(BeTrue())
	})

	It("remembers who chose another cloud, and only the last 50 changes", func() {
		conns := look()
		conns.Annotations = map[string]string{runwayv1alpha1.AnnotationChangedBy: "root"}
		conns.Spec.CloudBackend = runwayv1alpha1.CloudAWS
		Expect(k8sClient.Update(ctx, conns)).To(Succeed())
		changes := look().Status.Changes
		last := changes[len(changes)-1]
		Expect(last.User).To(Equal("root"))
		Expect(last.Message).To(Equal("root switched new environments from MockCloud to AWS"))

		for i := range 60 {
			addChange(conns, runwayv1alpha1.ConnectionChange{What: "x", To: strings.Repeat("i", i)})
		}
		Expect(conns.Status.Changes).To(HaveLen(maxChanges))
		Expect(conns.Status.Changes[maxChanges-1].To).To(HaveLen(59))
	})
})

var _ = DescribeTable("a provider's error in plain words",
	func(message, want string) { Expect(cloudProblem("AWS", message)).To(Equal(want)) },
	Entry("network", "observe failed: Post \"http://x\": dial tcp: lookup x: no such host", "AWS did not answer"),
	Entry("credentials", "api error SignatureDoesNotMatch: ...", "AWS refused Runway's credentials"),
	Entry("rights", "User is not authorized to perform iam:GetUser", "AWS does not allow Runway to do this"),
	Entry("nothing yet", "", "AWS has not finished yet"),
	Entry("a request ID, which differs each time", "StatusCode: 409, RequestID: 56033b44-10, DeleteConflict: in use", "StatusCode: 409, DeleteConflict: in use"),
	Entry("anything else", "BucketAlreadyExists", "BucketAlreadyExists"),
	Entry("a very long one", strings.Repeat("a", 300)+" the end", "..."+strings.Repeat("a", 192)+" the end"),
)

// A second API server, without any of the optional APIs.
var _ = Describe("A cluster without Gateway API, Crossplane or MockCloud", Ordered, func() {
	It("runs the manager and ordinary environments, and restarts it when an API appears", func() {
		bare := &envtest.Environment{
			CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
			BinaryAssetsDirectory: testEnv.BinaryAssetsDirectory,
		}
		bareCfg, err := bare.Start()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(bare.Stop)
		c, err := client.New(bareCfg, client.Options{Scheme: scheme.Scheme})
		Expect(err).NotTo(HaveOccurred())
		Expect(c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: DefaultSystemNamespace}})).To(Succeed())

		d, err := discovery.NewDiscoveryClientForConfig(bareCfg)
		Expect(err).NotTo(HaveOccurred())
		have, err := Detect(d)
		Expect(err).NotTo(HaveOccurred())
		Expect(have).To(Equal(Capabilities{}))

		skip := true
		mgr, err := ctrl.NewManager(bareCfg, ctrl.Options{
			Scheme: scheme.Scheme, Cache: CacheOptions(), Metrics: metricsserver.Options{BindAddress: "0"},
			Controller: config.Controller{SkipNameValidation: &skip},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect((&EnvironmentReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Have: have}).SetupWithManager(mgr)).To(Succeed())
		Expect((&ConnectionsReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Have: have, Discovery: d, SystemNamespace: DefaultSystemNamespace}).SetupWithManager(mgr)).To(Succeed())
		running, stop := context.WithCancel(ctx)
		defer stop()
		Expect(mgr.Add(&CapabilityWatcher{Discovery: d, Have: have, Every: 200 * time.Millisecond, Stop: stop})).To(Succeed())
		stopped := make(chan error, 1)
		go func() { stopped <- mgr.Start(running) }()

		tmpl := newTemplate("plain")
		tmpl.Spec.AllowPublicURL = true
		Expect(c.Create(ctx, tmpl)).To(Succeed())
		Expect(c.Create(ctx, newEnvironment("plain", "plain", time.Hour))).To(Succeed())
		wantsMore := newEnvironment("public", "plain", time.Hour)
		wantsMore.Spec.PublicURL = true
		Expect(c.Create(ctx, wantsMore)).To(Succeed())

		Eventually(func() error {
			return c.Get(ctx, types.NamespacedName{Namespace: "env-plain", Name: webComponent}, &appsv1.Deployment{})
		}, 20*time.Second, 100*time.Millisecond).Should(Succeed())
		Eventually(func() string {
			env := &runwayv1alpha1.Environment{}
			_ = c.Get(ctx, types.NamespacedName{Name: "public"}, env)
			return readyReason(env)
		}, 10*time.Second, 100*time.Millisecond).Should(Equal(runwayv1alpha1.ReasonConnectionMissing))
		Eventually(func() int {
			conns := &runwayv1alpha1.Connections{}
			_ = c.Get(ctx, types.NamespacedName{Name: runwayv1alpha1.ConnectionsName}, conns)
			return len(conns.Status.Connections)
		}, 10*time.Second, 100*time.Millisecond).Should(Equal(5))
		Consistently(stopped, time.Second).ShouldNot(Receive())

		_, err = envtest.InstallCRDs(bareCfg, envtest.CRDInstallOptions{CRDs: optionalAPIs()[:2]})
		Expect(err).NotTo(HaveOccurred())
		var result error
		Eventually(stopped, 20*time.Second).Should(Receive(&result))
		Expect(result).NotTo(HaveOccurred(), "an orderly stop, not a crash")
		have, err = Detect(d)
		Expect(err).NotTo(HaveOccurred())
		Expect(have).To(Equal(Capabilities{Gateway: true}))
	})
})
