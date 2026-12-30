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
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
)

const (
	// DefaultRetention is how long a record is kept after its Environment ended.
	DefaultRetention = 30 * 24 * time.Hour
	// orphanCheck is how often an open record makes sure its Environment is
	// still there.
	orphanCheck = time.Hour
)

// EnvironmentRecordReconciler deletes records some time after their
// Environment ended. Like an Environment's own expiry, "too old" is computed
// from the object each time, so nothing is forgotten by a restart.
type EnvironmentRecordReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// Live reads past the cache. Defaults to Client.
	Live      client.Reader
	Clock     clock.PassiveClock
	Retention time.Duration
}

// +kubebuilder:rbac:groups=runway.pranjalbareth.github.io,resources=environmentrecords,verbs=get;list;watch;create;update;patch;delete

// Reconcile looks at one record.
func (r *EnvironmentRecordReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	rec := &runwayv1alpha1.EnvironmentRecord{}
	if err := r.Get(ctx, req.NamespacedName, rec); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	now := r.Clock.Now()

	if rec.Spec.Ended == nil {
		return r.closeOrphan(ctx, rec, now)
	}
	if left := rec.Spec.Ended.Add(r.Retention).Sub(now); left > 0 {
		return ctrl.Result{RequeueAfter: left}, nil
	}
	// The private Secret, with the saved logs, is owned by the record and is
	// garbage collected with it.
	return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, rec))
}

// closeOrphan ends a record whose Environment vanished without passing
// through the finalizer, for example because an admin removed it by hand.
// Otherwise the record would stay open, and be kept, forever.
func (r *EnvironmentRecordReconciler) closeOrphan(ctx context.Context, rec *runwayv1alpha1.EnvironmentRecord, now time.Time) (ctrl.Result, error) {
	env := &runwayv1alpha1.Environment{}
	err := r.Live.Get(ctx, types.NamespacedName{Name: rec.Spec.Environment}, env)
	if client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, err
	}
	if !apierrors.IsNotFound(err) && env.UID == rec.Spec.UID {
		return ctrl.Result{RequeueAfter: orphanCheck}, nil
	}
	log := activity.Open(rec.DeepCopy(), now)
	log.Ending(runwayv1alpha1.OutcomeDeleted, runwayv1alpha1.ActorUnknown, 0)
	log.Note("The environment disappeared without Runway's clean-up, so some of it may be left",
		"Its finalizer was removed by something other than Runway")
	log.Close(now)
	if err := r.Update(ctx, log.Record); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	return ctrl.Result{RequeueAfter: r.Retention}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *EnvironmentRecordReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Clock == nil {
		r.Clock = clock.RealClock{}
	}
	if r.Retention == 0 {
		r.Retention = DefaultRetention
	}
	if r.Live == nil {
		r.Live = mgr.GetAPIReader()
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&runwayv1alpha1.EnvironmentRecord{}).
		Named("environmentrecord").
		Complete(r)
}
