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
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/plan"
)

// The envtest API server has no Crossplane and no Gateway. These stand-ins
// accept any field, and the tests play the part of the programs behind them.
// The real ones are tested on a kind cluster (docs/TESTING.md).

func standIn(gvk schema.GroupVersionKind, plural string, scope apiextensionsv1.ResourceScope) *apiextensionsv1.CustomResourceDefinition {
	anything := true
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{
			Name:        plural + "." + gvk.Group,
			Annotations: map[string]string{"api-approved.kubernetes.io": "unapproved, for a test"},
		},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: gvk.Group, Scope: scope,
			Names: apiextensionsv1.CustomResourceDefinitionNames{Kind: gvk.Kind, Plural: plural, ListKind: gvk.Kind + "List", Singular: strings.ToLower(gvk.Kind)},
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
				Name: gvk.Version, Served: true, Storage: true,
				Subresources: &apiextensionsv1.CustomResourceSubresources{Status: &apiextensionsv1.CustomResourceSubresourceStatus{}},
				Schema: &apiextensionsv1.CustomResourceValidation{
					OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{Type: "object", XPreserveUnknownFields: &anything},
				},
			}},
		},
	}
}

func optionalAPIs() []*apiextensionsv1.CustomResourceDefinition {
	ns, cluster := apiextensionsv1.NamespaceScoped, apiextensionsv1.ClusterScoped
	return []*apiextensionsv1.CustomResourceDefinition{
		standIn(httpRouteKind, "httproutes", ns), standIn(gatewayKind, "gateways", ns),
		standIn(postgresKind, "postgreses", ns), standIn(bucketKind, "buckets", ns),
		standIn(queueKind, "queues", ns), standIn(cloudAccessKind, "cloudaccesses", ns),
		standIn(s3BucketKind, "buckets", ns), standIn(sqsQueueKind, "queues", ns), standIn(iamUserKind, "users", ns),
		standIn(tableKind, "tables", ns), standIn(topicKind, "topics", ns),
		standIn(dynamoTableKind, "tables", ns), standIn(snsTopicKind, "topics", ns), standIn(snsSubscribeKind, "topicsubscriptions", ns),
		standIn(iamPolicyKind, "policies", ns), standIn(iamAccessKeyKind, "accesskeys", ns),
		standIn(providerConfigKind, "clusterproviderconfigs", cluster), standIn(usageKind, "providerconfigusages", ns),
		standIn(providerKind, "providers", cluster), standIn(functionKind, "functions", cluster),
	}
}

func setCondition(u *unstructured.Unstructured, kind, status, message string) {
	GinkgoHelper()
	Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(u), u)).To(Succeed())
	list, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	kept := []any{}
	for _, c := range list {
		if c.(map[string]any)["type"] != kind {
			kept = append(kept, c)
		}
	}
	kept = append(kept, map[string]any{"type": kind, "status": status, "message": message, "observedGeneration": u.GetGeneration()})
	Expect(unstructured.SetNestedSlice(u.Object, kept, "status", "conditions")).To(Succeed())
	Expect(k8sClient.Status().Update(ctx, u)).To(Succeed())
}

func createSecret(namespace, name string, data map[string]string) {
	GinkgoHelper()
	Expect(k8sClient.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{managedByLabel: managedByRunway}},
		StringData: data,
	})).To(Succeed())
}

// cloudResource plays Crossplane creating one thing in the cloud.
func cloudResource(gvk schema.GroupVersionKind, namespace, name, backend string, made time.Time, forProvider map[string]any) *unstructured.Unstructured {
	GinkgoHelper()
	u := newUnstructured(gvk, namespace, name)
	if !made.IsZero() {
		u.SetAnnotations(map[string]string{createdAnnotation: made.Format(time.RFC3339)})
	}
	u.Object["spec"] = map[string]any{"providerConfigRef": map[string]any{fieldName: backend}, "forProvider": forProvider}
	Expect(k8sClient.Create(ctx, u)).To(Succeed())
	return u
}

func providerConfig(name, endpoint string) *unstructured.Unstructured {
	u := newUnstructured(providerConfigKind, "", name)
	u.SetAnnotations(map[string]string{runwayv1alpha1.AnnotationRegion: testRegion, runwayv1alpha1.AnnotationProbeUser: "someone"})
	spec := map[string]any{}
	if endpoint != "" {
		spec["endpoint"] = map[string]any{"url": map[string]any{"static": endpoint}}
	}
	u.Object["spec"] = spec
	return u
}

const (
	mockEndpoint = "http://mockcloud:4566"
	testRegion   = "us-east-1"
	workloadKey  = "workload-secret-access-key"
)

// The specs share the one Connections object and the provider configs.
var _ = Describe("Add-ons and public URLs", Ordered, func() {
	var (
		h       *harness
		t0      time.Time
		tmpl    *runwayv1alpha1.EnvironmentTemplate
		envName string
		ns      string
	)

	BeforeAll(func() {
		Expect(k8sClient.Create(ctx, providerConfig("mockcloud", mockEndpoint))).To(Succeed())
		Expect(k8sClient.Create(ctx, providerConfig("aws", ""))).To(Succeed())
		Expect(k8sClient.Create(ctx, &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName}})).To(Succeed())
	})
	AfterAll(func() {
		for _, name := range []string{"mockcloud", "aws"} {
			Expect(k8sClient.Delete(ctx, newUnstructured(providerConfigKind, "", name))).To(Succeed())
		}
		Expect(k8sClient.Delete(ctx, &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName}})).To(Succeed())
	})

	BeforeEach(func() {
		t0 = time.Now().Truncate(time.Second)
		h = newHarness(t0)
		h.reconciler.Have = Capabilities{Gateway: true, Addons: true, Cloud: true}
		tmpl = newTemplate(uniqueName("addons"))
		tmpl.Spec.AllowPublicURL = true
		tmpl.Spec.Addons = []runwayv1alpha1.TemplateAddon{
			{Name: runwayv1alpha1.AddonPostgres}, {Name: runwayv1alpha1.AddonBucket}, {Name: runwayv1alpha1.AddonQueue},
			{Name: runwayv1alpha1.AddonTable}, {Name: runwayv1alpha1.AddonTopic},
		}
		Expect(k8sClient.Create(ctx, tmpl)).To(Succeed())
		envName = uniqueName("addon-env")
		ns = "env-" + envName
	})

	create := func(change func(*runwayv1alpha1.EnvironmentSpec)) {
		GinkgoHelper()
		env := newEnvironment(envName, tmpl.Name, 8*time.Hour)
		change(&env.Spec)
		Expect(k8sClient.Create(ctx, env)).To(Succeed())
		h.provision(envName)
	}
	edit := func(change func(*runwayv1alpha1.EnvironmentSpec)) {
		GinkgoHelper()
		env := getEnv(envName)
		change(&env.Spec)
		Expect(k8sClient.Update(ctx, env)).To(Succeed())
		h.reconcile(envName)
	}
	get := func(obj client.Object) error { return k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), obj) }
	deployment := func(name string) *appsv1.Deployment {
		return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	}
	withBucket := func(s *runwayv1alpha1.EnvironmentSpec) {
		s.Addons = []runwayv1alpha1.AddonName{runwayv1alpha1.AddonBucket}
	}

	// crossplaneMakesBucket is what happens in a real cluster after Runway
	// has written the Bucket and CloudAccess objects.
	crossplaneMakesBucket := func(backend string, made time.Time) *unstructured.Unstructured {
		GinkgoHelper()
		cloudResource(iamUserKind, ns, plan.CloudAccessName, backend, made, map[string]any{})
		b := cloudResource(s3BucketKind, ns, "bucket", backend, made, map[string]any{"region": testRegion})
		setCondition(b, "Ready", "True", "")
		access := map[string]string{"AWS_REGION": testRegion, "AWS_ACCESS_KEY_ID": "AKIAWORKLOAD", "AWS_SECRET_ACCESS_KEY": workloadKey}
		if backend == "mockcloud" {
			access[endpointKey] = mockEndpoint
		}
		createSecret(ns, plan.CloudAccessName, access)
		createSecret(ns, "bucket", map[string]string{"BUCKET_NAME": cloudName(getEnv(envName))})
		setCondition(newUnstructured(bucketKind, ns, "bucket"), "Ready", "True", "")
		setCondition(newUnstructured(cloudAccessKind, ns, plan.CloudAccessName), "Ready", "True", "")
		return b
	}

	Describe("postgres", func() {
		withPostgres := func(s *runwayv1alpha1.EnvironmentSpec) {
			s.Addons = []runwayv1alpha1.AddonName{runwayv1alpha1.AddonPostgres}
		}

		It("generates the password once and hands it over by reference only", func() {
			create(withPostgres)
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: plan.PostgresName, Namespace: ns}}
			Expect(get(secret)).To(Succeed())
			password := string(secret.Data[passwordKey])
			Expect(password).To(HaveLen(48))

			for range 3 {
				h.reconcile(envName)
			}
			Expect(get(secret)).To(Succeed())
			Expect(string(secret.Data[passwordKey])).To(Equal(password), "the credentials never change")

			d := deployment(webComponent)
			Expect(get(d)).To(Succeed())
			for _, v := range d.Spec.Template.Spec.Containers[0].Env {
				Expect(v.Value).To(BeEmpty(), "%s must come from the Secret", v.Name)
				Expect(v.ValueFrom.SecretKeyRef.Name).To(Equal(plan.PostgresName))
			}

			By("keeping it out of the status, the record and the events")
			env := getEnv(envName)
			Expect(env.Status.Addons).To(HaveLen(1))
			Expect(env.Status.Addons[0].SecretName).To(Equal(plan.PostgresName))
			Expect(env.Status.Addons[0].Backend).To(Equal(runwayv1alpha1.BackendCluster))
			for _, text := range append(h.drainEvents(), asJSON(env), asJSON(recordOf(env))) {
				Expect(text).NotTo(ContainSubstring(password))
			}
		})

		It("puts back a deleted request, and does not touch the password", func() {
			create(withPostgres)
			Expect(k8sClient.Delete(ctx, newUnstructured(postgresKind, ns, plan.PostgresName))).To(Succeed())
			h.reconcile(envName)
			Expect(get(newUnstructured(postgresKind, ns, plan.PostgresName))).To(Succeed())
			Expect(messages(recordOf(getEnv(envName)))).To(ContainElement(ContainSubstring(`Postgres "postgres" was missing, so Runway created it again`)))
		})

		It("is Ready only when the database is", func() {
			create(withPostgres)
			markDeploymentAvailable(ns, webComponent)
			h.reconcile(envName)
			Expect(getEnv(envName).Status.Phase).To(Equal(runwayv1alpha1.PhaseProvisioning))
			setCondition(newUnstructured(postgresKind, ns, plan.PostgresName), "Ready", "True", "")
			h.reconcile(envName)
			Expect(getEnv(envName).Status.Phase).To(Equal(runwayv1alpha1.PhaseReady))
		})
	})

	Describe("a bucket", func() {
		It("is made before the programs start, and ends up in their variables", func() {
			create(withBucket)
			Expect(apierrors.IsNotFound(get(deployment(webComponent)))).To(BeTrue(), "it could not start without its key")
			Expect(readyCondition(getEnv(envName)).Message).To(ContainSubstring(`Waiting for the add-on "bucket"`))

			request := newUnstructured(bucketKind, ns, "bucket")
			Expect(get(request)).To(Succeed())
			Expect(nested(request, "spec", "cloudName")).To(HavePrefix("rw-" + envName + "-"))
			tags, _, _ := unstructured.NestedStringMap(request.Object, "spec", "tags")
			Expect(tags).To(HaveKeyWithValue("owner", alice))
			Expect(tags).To(HaveKeyWithValue("environment", envName))
			Expect(tags).To(HaveKeyWithValue("template", tmpl.Name))
			Expect(tags).To(HaveKey("expires"))

			crossplaneMakesBucket("mockcloud", t0)
			h.reconcile(envName)
			d := deployment(webComponent)
			Expect(get(d)).To(Succeed())
			from := map[string]string{}
			for _, v := range d.Spec.Template.Spec.Containers[0].Env {
				from[v.Name] = v.ValueFrom.SecretKeyRef.Name
			}
			Expect(from).To(Equal(map[string]string{
				"BUCKET_NAME": "bucket", "AWS_REGION": plan.CloudAccessName, "AWS_ACCESS_KEY_ID": plan.CloudAccessName, "AWS_SECRET_ACCESS_KEY": plan.CloudAccessName, endpointKey: plan.CloudAccessName,
			}))

			markDeploymentAvailable(ns, webComponent)
			h.reconcile(envName)
			env := getEnv(envName)
			Expect(env.Status.Phase).To(Equal(runwayv1alpha1.PhaseReady))
			Expect(env.Status.Addons[0].Backend).To(Equal(runwayv1alpha1.BackendMockCloud))
			rec := recordOf(env)
			Expect(messages(rec)).To(ContainElement(ContainSubstring(`Created S3 bucket "` + cloudName(env) + `" on MockCloud for add-on "bucket"`)))
			Expect(asJSON(rec)).NotTo(ContainSubstring(workloadKey))
			Expect(asJSON(env)).NotTo(ContainSubstring(workloadKey))
		})

		It("records a bucket that was lost and made again as a repair", func() {
			create(withBucket)
			b := crossplaneMakesBucket("mockcloud", t0)
			h.reconcile(envName)
			b.SetAnnotations(map[string]string{createdAnnotation: t0.Add(time.Minute).Format(time.RFC3339)})
			Expect(k8sClient.Update(ctx, b)).To(Succeed())
			h.reconcile(envName)
			h.reconcile(envName)
			found := 0
			for _, e := range messages(recordOf(getEnv(envName))) {
				if strings.Contains(e, "S3 bucket") && strings.Contains(e, "was missing, so Runway created it again") {
					found++
				}
			}
			Expect(found).To(Equal(1))
		})

		It("restarts the programs when their key changes", func() {
			create(withBucket)
			crossplaneMakesBucket("mockcloud", t0)
			h.reconcile(envName)
			d := deployment(webComponent)
			Expect(get(d)).To(Succeed())
			before := d.Spec.Template.Annotations[AnnotationCredentials]
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: plan.CloudAccessName, Namespace: ns}}
			Expect(get(secret)).To(Succeed())
			secret.Data["AWS_SECRET_ACCESS_KEY"] = []byte("another-key-entirely")
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			h.reconcile(envName)
			Expect(get(d)).To(Succeed())
			Expect(d.Spec.Template.Annotations[AnnotationCredentials]).NotTo(Equal(before))
		})

		It("stays on its cloud when an admin chooses another one", func() {
			choose := func(b runwayv1alpha1.CloudBackend) {
				conns := &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{Name: runwayv1alpha1.ConnectionsName}}
				Expect(get(conns)).To(Succeed())
				conns.Spec.CloudBackend = b
				Expect(k8sClient.Update(ctx, conns)).To(Succeed())
			}
			create(withBucket)
			choose(runwayv1alpha1.CloudAWS)
			DeferCleanup(choose, runwayv1alpha1.CloudMockCloud)
			h.reconcile(envName)
			request := newUnstructured(bucketKind, ns, "bucket")
			Expect(get(request)).To(Succeed())
			Expect(nested(request, "spec", "backend")).To(Equal("mockcloud"))

			By("even for an add-on that is added later")
			edit(func(s *runwayv1alpha1.EnvironmentSpec) {
				s.Addons = append(s.Addons, runwayv1alpha1.AddonQueue)
			})
			request = newUnstructured(queueKind, ns, "queue")
			Expect(get(request)).To(Succeed())
			Expect(nested(request, "spec", "backend")).To(Equal("mockcloud"))

			By("while a new environment follows the choice, without an endpoint address")
			envName = uniqueName("addon-env")
			ns = "env-" + envName
			create(withBucket)
			access := newUnstructured(cloudAccessKind, ns, plan.CloudAccessName)
			Expect(get(access)).To(Succeed())
			Expect(nested(access, "spec", "backend")).To(Equal("aws"))
			Expect(nested(access, "spec", "endpointURL")).To(BeEmpty())
			crossplaneMakesBucket("aws", t0)
			h.reconcile(envName)
			d := deployment(webComponent)
			Expect(get(d)).To(Succeed(), "AWS needs no endpoint, so nothing is missing")
			for _, v := range d.Spec.Template.Spec.Containers[0].Env {
				Expect(v.Name).NotTo(Equal(endpointKey))
			}
		})

		It("keeps the environment until the cloud says the bucket is gone", func() {
			create(withBucket)
			b := crossplaneMakesBucket("mockcloud", t0)
			user := newUnstructured(iamUserKind, ns, plan.CloudAccessName)
			h.reconcile(envName)
			env := getEnv(envName)
			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
			h.reconcile(envName)

			By("asking Crossplane to remove it before anything else")
			for _, request := range []*unstructured.Unstructured{newUnstructured(bucketKind, ns, "bucket"), newUnstructured(cloudAccessKind, ns, plan.CloudAccessName)} {
				Expect(get(request)).To(Succeed())
				Expect(request.GetDeletionTimestamp()).NotTo(BeNil())
				Expect(request.GetFinalizers()).To(ContainElement(metav1.FinalizerDeleteDependents))
			}
			namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}
			Expect(get(namespace)).To(Succeed())
			Expect(namespace.DeletionTimestamp).To(BeNil())

			By("saying which resource is in the way, and why")
			setCondition(b, "Synced", "False", "dial tcp 10.0.0.1:4566: connect: connection refused")
			h.reconcile(envName)
			h.reconcile(envName)
			Expect(readyCondition(getEnv(envName)).Message).To(Equal(
				`S3 bucket "` + cloudName(env) + `" cannot be removed yet: MockCloud did not answer`))
			Expect(messages(recordOf(env))).To(ContainElement(ContainSubstring("cannot be removed completely yet")))

			By("going on once it is gone")
			Expect(k8sClient.Delete(ctx, b)).To(Succeed())
			Expect(k8sClient.Delete(ctx, user)).To(Succeed())
			for _, request := range []*unstructured.Unstructured{newUnstructured(bucketKind, ns, "bucket"), newUnstructured(cloudAccessKind, ns, plan.CloudAccessName)} {
				Expect(get(request)).To(Succeed())
				request.SetFinalizers(nil) // the garbage collector's job
				Expect(k8sClient.Update(ctx, request)).To(Succeed())
			}
			h.reconcile(envName)
			Expect(get(namespace)).To(Succeed())
			Expect(namespace.DeletionTimestamp).NotTo(BeNil())
			finishNamespaceDeletion(ns)
			h.reconcile(envName)
			Expect(apierrors.IsNotFound(get(env))).To(BeTrue())
			log := messages(recordOf(env))
			Expect(log).To(ContainElement(ContainSubstring(`Removed S3 bucket "` + cloudName(env) + `" from MockCloud`)))
			Expect(log[len(log)-1]).To(ContainSubstring("Everything is gone"))
		})

		It("is never abandoned because Crossplane disappeared", func() {
			create(withBucket)
			crossplaneMakesBucket("mockcloud", t0)
			h.reconcile(envName)
			Expect(k8sClient.Delete(ctx, getEnv(envName))).To(Succeed())
			h.reconciler.Have = Capabilities{}
			h.reconcile(envName)
			env := getEnv(envName)
			Expect(env.Finalizers).NotTo(BeEmpty())
			Expect(readyCondition(env).Message).To(ContainSubstring("is not installed any more"))
		})

		It("goes away when the environment no longer asks for it", func() {
			create(withBucket)
			edit(func(s *runwayv1alpha1.EnvironmentSpec) { s.Addons = nil })
			request := newUnstructured(bucketKind, ns, "bucket")
			Expect(get(request)).To(Succeed())
			Expect(request.GetDeletionTimestamp()).NotTo(BeNil())
			Expect(getEnv(envName).Status.Addons).To(BeEmpty())
			Expect(get(deployment(webComponent))).To(Succeed())
		})
	})

	DescribeTable("names what is missing and builds nothing",
		func(have Capabilities, change func(*runwayv1alpha1.EnvironmentSpec), message string) {
			h.reconciler.Have = have
			create(change)
			env := getEnv(envName)
			Expect(readyCondition(env).Reason).To(Equal(runwayv1alpha1.ReasonConnectionMissing))
			Expect(readyCondition(env).Message).To(ContainSubstring(message))
			Expect(h.reconcile(envName).RequeueAfter).To(Equal(blockedRetry), "it has to notice when the connection is there")
			Expect(apierrors.IsNotFound(get(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))).To(BeTrue())
		},
		Entry("no Gateway API", Capabilities{Addons: true, Cloud: true},
			func(s *runwayv1alpha1.EnvironmentSpec) { s.PublicURL = true }, "needs the Gateway API"),
		Entry("no Crossplane", Capabilities{Gateway: true},
			func(s *runwayv1alpha1.EnvironmentSpec) {
				s.Addons = []runwayv1alpha1.AddonName{runwayv1alpha1.AddonPostgres}
			}, `"postgres" needs Crossplane`),
		Entry("no AWS provider", Capabilities{Addons: true},
			func(s *runwayv1alpha1.EnvironmentSpec) {
				s.Addons = []runwayv1alpha1.AddonName{runwayv1alpha1.AddonBucket}
			}, "AWS provider"),
	)

	Describe("a public URL", func() {
		public := func(s *runwayv1alpha1.EnvironmentSpec) { s.PublicURL = true }

		accept := func(status string) {
			GinkgoHelper()
			route := newUnstructured(httpRouteKind, ns, plan.PublicRouteName)
			Expect(get(route)).To(Succeed())
			Expect(unstructured.SetNestedSlice(route.Object, []any{map[string]any{
				"conditions": []any{map[string]any{"type": "Accepted", "status": status, "message": "no such luck", "observedGeneration": route.GetGeneration()}},
			}}, "status", "parents")).To(Succeed())
			Expect(k8sClient.Status().Update(ctx, route)).To(Succeed())
			h.reconcile(envName)
		}

		It("is shown only once the gateway has accepted the route", func() {
			create(public)
			markDeploymentAvailable(ns, webComponent)
			h.reconcile(envName)
			env := getEnv(envName)
			Expect(env.Status.ExternalURL).To(BeEmpty())
			Expect(env.Status.Phase).To(Equal(runwayv1alpha1.PhaseProvisioning))

			accept("True")
			env = getEnv(envName)
			Expect(env.Status.ExternalURL).To(Equal("http://" + envName + ".runway.localhost:8080"))
			Expect(env.Status.Phase).To(Equal(runwayv1alpha1.PhaseReady))
			Expect(messages(recordOf(env))).To(ContainElement(ContainSubstring("sends " + envName + ".runway.localhost to web on port 8080")))

			By("letting in the gateway's pods on one port and nothing else")
			policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: plan.PublicPolicyName, Namespace: ns}}
			Expect(get(policy)).To(Succeed())
			Expect(policy.Spec.PodSelector.MatchLabels).To(HaveKeyWithValue(runwayv1alpha1.LabelComponent, webComponent))
			Expect(policy.Spec.Ingress).To(HaveLen(1))
			Expect(policy.Spec.Ingress[0].Ports).To(HaveLen(1))
			Expect(policy.Spec.Ingress[0].From).To(HaveLen(1))
			Expect(policy.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels).To(HaveKeyWithValue(corev1.LabelMetadataName, "envoy-gateway-system"))
			namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}
			Expect(get(namespace)).To(Succeed())
			Expect(namespace.Labels).To(HaveKeyWithValue(runwayv1alpha1.LabelPublic, "true"))

			By("closing all of it again")
			edit(func(s *runwayv1alpha1.EnvironmentSpec) { s.PublicURL = false })
			Expect(apierrors.IsNotFound(get(policy))).To(BeTrue())
			Expect(apierrors.IsNotFound(get(newUnstructured(httpRouteKind, ns, plan.PublicRouteName)))).To(BeTrue())
			Expect(get(namespace)).To(Succeed())
			Expect(namespace.Labels).NotTo(HaveKey(runwayv1alpha1.LabelPublic))
			Expect(getEnv(envName).Status.ExternalURL).To(BeEmpty())
			Expect(messages(recordOf(getEnv(envName)))).To(ContainElement(ContainSubstring(`Removed HTTPRoute "public"`)))
		})

		It("comes back when the route is deleted by hand, and says why it was refused", func() {
			create(public)
			Expect(k8sClient.Delete(ctx, newUnstructured(httpRouteKind, ns, plan.PublicRouteName))).To(Succeed())
			h.reconcile(envName)
			accept("False")
			env := getEnv(envName)
			Expect(env.Status.ExternalURL).To(BeEmpty())
			Expect(messages(recordOf(env))).To(ContainElements(
				ContainSubstring(`HTTPRoute "public" was missing`), ContainSubstring("the gateway refused it: no such luck")))
		})
	})

	It("tells the topic about the queue once it has an address, and keeps it", func() {
		create(func(s *runwayv1alpha1.EnvironmentSpec) {
			s.Addons = []runwayv1alpha1.AddonName{runwayv1alpha1.AddonTopic, runwayv1alpha1.AddonQueue, runwayv1alpha1.AddonTable}
		})
		topic, queue := newUnstructured(topicKind, ns, plan.TopicName), newUnstructured(queueKind, ns, plan.QueueName)
		Expect(get(topic)).To(Succeed())
		wants, _, _ := unstructured.NestedBool(topic.Object, "spec", "toQueue")
		Expect(wants).To(BeTrue())
		Expect(nested(topic, "spec", "queueARN")).To(BeEmpty())
		access := newUnstructured(cloudAccessKind, ns, plan.CloudAccessName)
		Expect(get(access)).To(Succeed())
		for field, want := range map[string]bool{"bucket": false, "queue": true, "table": true, "topic": true} {
			got, _, _ := unstructured.NestedBool(access.Object, "spec", field)
			Expect(got).To(Equal(want), field)
		}

		setStatus := func(arn, url string) {
			Expect(get(queue)).To(Succeed())
			Expect(unstructured.SetNestedMap(queue.Object, map[string]any{"arn": arn, "url": url}, "status")).To(Succeed())
			Expect(k8sClient.Status().Update(ctx, queue)).To(Succeed())
			h.reconcile(envName)
			Expect(get(topic)).To(Succeed())
		}
		setStatus("arn:queue", "http://queue")
		Expect(nested(topic, "spec", "queueARN")).To(Equal("arn:queue"))
		Expect(nested(topic, "spec", "queueURL")).To(Equal("http://queue"))
		setStatus("", "")
		Expect(nested(topic, "spec", "queueARN")).To(Equal("arn:queue"), "a moment without an answer must not end the subscription")
	})

	It("creates exactly what the preview promised, add-ons and public address included", func() {
		create(func(s *runwayv1alpha1.EnvironmentSpec) {
			s.PublicURL = true
			s.Addons = []runwayv1alpha1.AddonName{
				runwayv1alpha1.AddonPostgres, runwayv1alpha1.AddonBucket, runwayv1alpha1.AddonQueue,
				runwayv1alpha1.AddonTable, runwayv1alpha1.AddonTopic,
			}
		})
		crossplaneMakesBucket("mockcloud", t0)
		name := cloudName(getEnv(envName))
		cloudResource(iamPolicyKind, ns, plan.CloudAccessName, "mockcloud", t0, map[string]any{})
		cloudResource(iamAccessKeyKind, ns, plan.CloudAccessName, "mockcloud", t0, map[string]any{})
		cloudResource(sqsQueueKind, ns, "queue", "mockcloud", t0, map[string]any{"name": name})
		cloudResource(sqsQueueKind, ns, "dead-letter", "mockcloud", t0, map[string]any{"name": name + "-dead"})
		cloudResource(dynamoTableKind, ns, "table", "mockcloud", t0, map[string]any{})
		cloudResource(snsTopicKind, ns, "topic", "mockcloud", t0, map[string]any{})
		cloudResource(snsSubscribeKind, ns, "topic", "mockcloud", t0, map[string]any{})
		createSecret(ns, "table", map[string]string{"TABLE_NAME": name})
		createSecret(ns, "topic", map[string]string{"TOPIC_ARN": "arn:aws:sns:us-east-1:000000000000:" + name})
		createSecret(ns, "queue", map[string]string{"QUEUE_URL": "http://mockcloud:4566/000000000000/" + name})
		labels := map[string]string{"addon": plan.PostgresName}
		Expect(k8sClient.Create(ctx, &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: plan.PostgresName, Namespace: ns},
			Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels}, Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: plan.PostgresName, Image: "postgres:17-alpine"}}},
			}},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: plan.PostgresName, Namespace: ns}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 5432}}},
		})).To(Succeed())
		h.reconcile(envName)

		env := getEnv(envName)
		p, err := plan.Resolve(env, tmpl)
		Expect(err).NotTo(HaveOccurred())
		items, objects := p.Preview(envName), recordOf(env).Spec.Objects
		promised, made := make([]string, 0, len(items)), make([]string, 0, len(objects))
		for _, item := range items {
			line := item.Kind + "/" + item.Name
			if isCloudKind(item.Kind) {
				line = item.Kind
			}
			promised = append(promised, line)
		}
		for _, o := range objects {
			line := o.Kind + "/" + o.Name
			if isCloudKind(o.Kind) {
				line = o.Kind
			}
			made = append(made, line)
		}
		Expect(made).To(ConsistOf(promised))

		By("needing nothing more on the next look")
		before := len(recordOf(env).Spec.Entries)
		h.reconcile(envName)
		h.reconcile(envName)
		Expect(recordOf(env).Spec.Entries).To(HaveLen(before))
	})
})
