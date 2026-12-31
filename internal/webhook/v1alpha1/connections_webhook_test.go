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

package v1alpha1

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

var _ = Describe("Connections webhook", func() {
	It("stamps who chose the cloud, whatever the client claims, and ordinary users may only look", func() {
		conns := &runwayv1alpha1.Connections{ObjectMeta: metav1.ObjectMeta{
			Name:        runwayv1alpha1.ConnectionsName,
			Annotations: map[string]string{runwayv1alpha1.AnnotationChangedBy: mallory},
		}}
		Expect(k8sClient.Create(ctx, conns)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, conns)).To(Succeed()) })
		Expect(conns.Spec.CloudBackend).To(Equal(runwayv1alpha1.CloudMockCloud))
		admin := conns.Annotations[runwayv1alpha1.AnnotationChangedBy]
		Expect(admin).NotTo(BeEmpty())
		Expect(admin).NotTo(Equal(mallory))

		By("leaving the stamp alone when the choice does not change")
		conns.Annotations[runwayv1alpha1.AnnotationChangedBy] = mallory
		conns.Labels = map[string]string{"a": "b"}
		Expect(k8sClient.Update(ctx, conns)).To(Succeed())
		Expect(conns.Annotations).To(HaveKeyWithValue(runwayv1alpha1.AnnotationChangedBy, admin))

		By("letting an ordinary user read it and not change it")
		user := clientAs("connections-reader")
		Eventually(func() error {
			return user.Get(ctx, types.NamespacedName{Name: conns.Name}, &runwayv1alpha1.Connections{})
		}).Should(Succeed())
		change := conns.DeepCopy()
		change.Spec.CloudBackend = runwayv1alpha1.CloudAWS
		err := user.Patch(ctx, change, client.MergeFrom(conns))
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "%v", err)
	})
})
