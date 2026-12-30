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
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	testingclock "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
	"github.com/pranjalbareth/runway/internal/plan"
)

// fakeLogs stands in for the kubelet, which envtest does not run.
type fakeLogs struct {
	text string
	err  error
}

func (f *fakeLogs) Tail(context.Context, string, string, int64) ([]byte, error) {
	return []byte(f.text), f.err
}

func recordOf(env *runwayv1alpha1.Environment) *runwayv1alpha1.EnvironmentRecord {
	GinkgoHelper()
	rec := &runwayv1alpha1.EnvironmentRecord{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: activity.RecordName(env)}, rec)).To(Succeed())
	return rec
}

// entries lists the log as "Action Kind/name".
func entries(rec *runwayv1alpha1.EnvironmentRecord) []string {
	out := make([]string, 0, len(rec.Spec.Entries))
	for _, e := range rec.Spec.Entries {
		out = append(out, fmt.Sprintf("%s %s/%s", e.Action, e.Object.Kind, e.Object.Name))
	}
	return out
}

func lastEntry(rec *runwayv1alpha1.EnvironmentRecord) runwayv1alpha1.LogEntry {
	return rec.Spec.Entries[len(rec.Spec.Entries)-1]
}

var _ = Describe("Activity log", func() {
	var (
		tmplName, envName string
		env               *runwayv1alpha1.Environment
		h                 *harness
	)

	BeforeEach(func() {
		tmplName, envName = uniqueName("web"), uniqueName("pr")
		Expect(k8sClient.Create(ctx, newTemplate(tmplName))).To(Succeed())
		env = newEnvironment(envName, tmplName, time.Hour)
		env.Annotations = map[string]string{runwayv1alpha1.AnnotationChangedBy: alice}
		Expect(k8sClient.Create(ctx, env)).To(Succeed())
		h = newHarness(env.CreationTimestamp.Time)
	})

	allCreated := func() []string {
		return []string{
			"Requested Environment/" + envName, "Created Namespace/env-" + envName, "Created ResourceQuota/runway",
			"Created LimitRange/runway", "Created NetworkPolicy/runway", "Created RoleBinding/runway-owner",
			"Created Deployment/web", "Created Service/web",
		}
	}
	remove := func() {
		GinkgoHelper()
		Expect(k8sClient.Delete(ctx, getEnv(envName))).To(Succeed())
		h.reconcile(envName)
		finishNamespaceDeletion("env-" + envName)
		h.reconcile(envName)
	}

	It("has a record before anything is provisioned", func() {
		h.reconcile(envName) // takes the finalizer
		refuse := interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, isNamespace := obj.(*corev1.Namespace); isNamespace {
				return errors.New("stopped here")
			}
			return c.Create(ctx, obj, opts...)
		}}
		watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		h.reconciler.Client = interceptor.NewClient(watching, refuse)
		_, err = h.reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: envName}})
		Expect(err).To(MatchError(ContainSubstring("stopped here")))

		rec := recordOf(env)
		Expect(entries(rec)).To(Equal([]string{"Requested Environment/" + envName}))
		Expect(rec.Spec.Owner).To(Equal(alice))
		Expect(rec.Spec.UID).To(Equal(env.UID))
	})

	It("has one entry with its settings for every object, and none twice", func() {
		h.provision(envName)
		rec := recordOf(env)
		Expect(entries(rec)).To(Equal(allCreated()))
		deployment := rec.Spec.Entries[6]
		Expect(deployment.Message).To(Equal(`Created Deployment "web" running nginx:1.27 with 1 replica`))
		Expect(deployment.Config).To(And(HaveKeyWithValue("image", "nginx:1.27"), HaveKeyWithValue("cpu", "250m"), HaveKeyWithValue("port", "8080")))
		Expect(h.drainEvents()).To(HaveLen(len(allCreated())), "the same entries as events")

		h.reconcile(envName)
		h.reconcile(envName)
		Expect(recordOf(env).ResourceVersion).To(Equal(rec.ResourceVersion), "nothing happened, so nothing is written")
		Expect(h.drainEvents()).To(BeEmpty())
	})

	It("creates exactly what the preview promised", func() {
		h.provision(envName)
		tmpl := &runwayv1alpha1.EnvironmentTemplate{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: tmplName}, tmpl)).To(Succeed())
		p, err := plan.Resolve(env, tmpl)
		Expect(err).NotTo(HaveOccurred())
		items := p.Preview(envName)
		promised := make([]string, 0, len(items)+1)
		promised = append(promised, "Requested Environment/"+envName)
		for _, item := range items {
			promised = append(promised, "Created "+item.Kind+"/"+item.Name)
		}
		Expect(entries(recordOf(env))).To(ConsistOf(promised))
	})

	It("loses nothing when the controller stops between creating and recording", func() {
		h.reconcile(envName)
		watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		h.reconciler.Client = interceptor.NewClient(watching, interceptor.Funcs{
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if _, isRecord := obj.(*runwayv1alpha1.EnvironmentRecord); isRecord {
					return errors.New("killed before recording")
				}
				return c.Update(ctx, obj, opts...)
			},
		})
		_, err = h.reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: envName}})
		Expect(err).To(MatchError(ContainSubstring("killed before recording")))
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: "env-" + envName, Name: webComponent}, &appsv1.Deployment{})).To(Succeed())
		Expect(entries(recordOf(env))).To(HaveLen(1))

		By("a new controller finding the objects and writing the entries then")
		newHarness(env.CreationTimestamp.Time).reconcile(envName)
		Expect(entries(recordOf(env))).To(Equal(allCreated()))
	})

	It("tells who edited what, with old and new values but never a variable's value", func() {
		const secret = "s3cr3t-value"
		h.provision(envName)
		live := getEnv(envName)
		live.Annotations[runwayv1alpha1.AnnotationChangedBy] = "bob"
		live.Spec.Components = []runwayv1alpha1.ComponentOverride{{
			Name: webComponent, Replicas: new(int32(3)), Env: []runwayv1alpha1.EnvVar{{Name: "TOKEN", Value: secret}},
		}}
		Expect(k8sClient.Update(ctx, live)).To(Succeed())
		h.reconcile(envName)

		rec := recordOf(env)
		got := rec.Spec.Entries[len(allCreated()):]
		Expect(got[0].Actor).To(Equal("bob"))
		Expect(got[0].Message).To(Equal("bob changed web replicas from 1 to 3, web variables (set TOKEN)"))
		Expect(got[1].Actor).To(Equal("runway"))
		Expect(got[1].Message).To(ContainSubstring(`Updated Deployment "web": replicas from 1 to 3`))
		Expect(got[1].Message).To(ContainSubstring("TOKEN (plain)"))

		raw, err := json.Marshal(rec)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(raw)).NotTo(ContainSubstring(secret))
		Expect(strings.Join(h.drainEvents(), " ")).NotTo(ContainSubstring(secret))
	})

	It("records repairs: a deleted object and an altered one", func() {
		h.provision(envName)
		key := types.NamespacedName{Namespace: "env-" + envName, Name: webComponent}
		Expect(k8sClient.Delete(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name}})).To(Succeed())
		h.reconcile(envName)
		Expect(lastEntry(recordOf(env)).Message).To(Equal(`Service "web" was missing, so Runway created it again`))

		d := &appsv1.Deployment{}
		Expect(k8sClient.Get(ctx, key, d)).To(Succeed())
		d.Spec.Replicas = new(int32(7))
		Expect(k8sClient.Update(ctx, d)).To(Succeed())
		h.reconcile(envName)
		Expect(lastEntry(recordOf(env)).Message).To(Equal(`Deployment "web" had been altered, so Runway put it back: replicas from 7 to 1`))
	})

	It("explains why a component does not start", func() {
		h.provision(envName)
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "web-1", Namespace: "env-" + envName, Labels: componentLabels(env, webComponent)},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: containerName, Image: "nginx:nope"}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name: containerName, Image: "nginx:nope",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
		}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		h.reconcile(envName)
		h.reconcile(envName)
		last := lastEntry(recordOf(env))
		Expect(last.Action).To(Equal(runwayv1alpha1.ActionFailed))
		Expect(last.Reason).To(Equal(`the image "nginx:nope" could not be downloaded`))
	})

	It("is complete after the environment is gone, and says how long it took", func() {
		h.provision(envName)
		markDeploymentAvailable("env-"+envName, webComponent)
		h.clock.SetTime(env.CreationTimestamp.Add(41 * time.Second))
		h.reconcile(envName)
		live := getEnv(envName)
		live.Annotations[runwayv1alpha1.AnnotationDeleteRequestedBy] = time.Now().UTC().Format(time.RFC3339) + " alice"
		Expect(k8sClient.Update(ctx, live)).To(Succeed())
		remove()

		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, types.NamespacedName{Name: envName}, &runwayv1alpha1.Environment{}))).To(BeTrue())
		rec := recordOf(env)
		Expect(entries(rec)).To(Equal(append(allCreated(),
			"Ready Deployment/web", "Ready Environment/"+envName, "Deleted Environment/"+envName,
			"Deleted Namespace/env-"+envName, "Deleted ResourceQuota/runway", "Deleted LimitRange/runway", "Deleted NetworkPolicy/runway",
			"Deleted RoleBinding/runway-owner", "Deleted Deployment/web", "Deleted Service/web", "Closed Environment/"+envName)))
		Expect(rec.Spec.Entries[9].Message).To(Equal("Everything is up after 41 seconds"))
		Expect(rec.Spec.Entries[9].Duration).To(Equal("41s"))
		Expect(rec.Spec.Outcome).To(Equal(runwayv1alpha1.OutcomeDeleted))
		Expect(rec.Spec.EndedBy).To(Equal(alice))
		Expect(rec.Spec.Ended).NotTo(BeNil())
		Expect(lastEntry(rec).Finished).NotTo(BeNil())
	})

	It("does not guess who deleted it", func() {
		h.provision(envName)
		live := getEnv(envName)
		// An old request belongs to a delete that never happened.
		live.Annotations[runwayv1alpha1.AnnotationDeleteRequestedBy] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + " alice"
		Expect(k8sClient.Update(ctx, live)).To(Succeed())
		remove()
		Expect(recordOf(env).Spec.EndedBy).To(Equal(runwayv1alpha1.ActorUnknown))
	})

	It("says it expired, even for a controller that was down at the time", func() {
		h.provision(envName)
		h = newHarness(env.CreationTimestamp.Add(5 * time.Hour))
		h.reconcile(envName)
		h.reconcile(envName)
		finishNamespaceDeletion("env-" + envName)
		h.reconcile(envName)
		rec := recordOf(env)
		Expect(rec.Spec.Outcome).To(Equal(runwayv1alpha1.OutcomeExpired))
		Expect(rec.Spec.EndedBy).To(Equal(runwayv1alpha1.ActorRunway))
		Expect(entries(rec)).To(ContainElement("Expired Environment/" + envName))
		Expect(lastEntry(rec).Action).To(Equal(runwayv1alpha1.ActionClosed))
	})

	Context("container logs", func() {
		private := func() *corev1.Secret {
			GinkgoHelper()
			s := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: DefaultSystemNamespace, Name: activity.RecordName(env)}, s)).To(Succeed())
			return s
		}
		BeforeEach(func() {
			h.provision(envName)
			Expect(k8sClient.Create(ctx, &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "web-1", Namespace: "env-" + envName, Labels: componentLabels(env, webComponent)},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: containerName, Image: "x"}}},
			})).To(Succeed())
		})

		It("are kept for the owner only, with generated passwords masked", func() {
			Expect(k8sClient.Create(ctx, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "env-" + envName, Labels: map[string]string{managedByLabel: managedByRunway}},
				Data:       map[string][]byte{"password": []byte("generated-pw"), "host": []byte("postgres")},
			})).To(Succeed())
			h.logs.text = strings.Repeat("filler line\n", 10000) + "connecting to postgres with generated-pw\n"
			remove()

			rec := recordOf(env)
			Expect(rec.Spec.LogsSecret).To(Equal(rec.Name))
			text := string(private().Data["web.log"])
			Expect(len(text)).To(BeNumerically("<=", savedLogBytes))
			Expect(text).To(HaveSuffix("connecting to postgres with [hidden]\n"))

			binding := &rbacv1.RoleBinding{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: DefaultSystemNamespace, Name: rec.Name}, binding)).To(Succeed())
			Expect(binding.Subjects).To(ConsistOf(HaveField("Name", alice)))
			role := &rbacv1.Role{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: DefaultSystemNamespace, Name: rec.Name}, role)).To(Succeed())
			Expect(role.Rules).To(ConsistOf(rbacv1.PolicyRule{
				APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{rec.Name}, Verbs: []string{"get"},
			}))
		})

		It("that cannot be read are noted and never block deletion", func() {
			h.logs.err = errors.New("kubelet is away")
			remove()
			rec := recordOf(env)
			Expect(rec.Spec.Ended).NotTo(BeNil())
			Expect(rec.Spec.Entries).To(ContainElement(HaveField("Message", `The container log of "web" could not be saved`)))
		})

		It("come from the newest pod that has started", func() {
			made := metav1.Now()
			pod := func(name string, age time.Duration, started bool) corev1.Pod {
				p := corev1.Pod{ObjectMeta: metav1.ObjectMeta{
					Name: name, CreationTimestamp: metav1.NewTime(made.Add(-age)), Labels: componentLabels(env, webComponent),
				}}
				state := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}
				if started {
					state = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
				}
				p.Status.ContainerStatuses = []corev1.ContainerStatus{{State: state}}
				return p
			}
			oldest, running, starting := pod("oldest", time.Hour, true), pod("running", time.Minute, true), pod("starting", time.Second, false)
			for _, pods := range [][]corev1.Pod{{oldest, running, starting}, {starting, running, oldest}} {
				Expect(podPerComponent(pods)[webComponent].Name).To(Equal("running"))
			}
		})
	})

	Context("clean-up", func() {
		reconcileRecord := func(at time.Time) reconcile.Result {
			GinkgoHelper()
			r := &EnvironmentRecordReconciler{Client: k8sClient, Live: k8sClient, Clock: testingclock.NewFakeClock(at), Retention: DefaultRetention}
			res, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: activity.RecordName(env)}})
			Expect(err).NotTo(HaveOccurred())
			return res
		}

		It("keeps the record for 30 days and then deletes it", func() {
			h.provision(envName)
			Expect(reconcileRecord(time.Now()).RequeueAfter).To(Equal(orphanCheck), "the environment still exists")
			remove()
			ended := recordOf(env).Spec.Ended.Time
			Expect(reconcileRecord(ended.Add(29 * 24 * time.Hour)).RequeueAfter).To(Equal(24 * time.Hour))
			recordOf(env)
			reconcileRecord(ended.Add(30 * 24 * time.Hour))
			err := k8sClient.Get(ctx, types.NamespacedName{Name: activity.RecordName(env)}, &runwayv1alpha1.EnvironmentRecord{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue())
		})

		It("closes the record of an environment that vanished behind Runway's back", func() {
			h.provision(envName)
			live := getEnv(envName)
			live.Finalizers = nil
			Expect(k8sClient.Update(ctx, live)).To(Succeed())
			Expect(k8sClient.Delete(ctx, live)).To(Succeed())
			reconcileRecord(time.Now())
			rec := recordOf(env)
			Expect(rec.Spec.Ended).NotTo(BeNil())
			Expect(rec.Spec.EndedBy).To(Equal(runwayv1alpha1.ActorUnknown))
		})
	})
})

func asJSON(obj any) string {
	GinkgoHelper()
	out, err := json.Marshal(obj)
	Expect(err).NotTo(HaveOccurred())
	return string(out)
}

func messages(rec *runwayv1alpha1.EnvironmentRecord) []string {
	out := make([]string, 0, len(rec.Spec.Entries))
	for _, e := range rec.Spec.Entries {
		out = append(out, e.Message)
	}
	return out
}
