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

// Package activity writes the log of what Runway did to an Environment.
//
// It is level-triggered, like the controller. Nothing here is told "I just
// created a Service". Instead each function is given what exists now, compares
// it with what the record says exists, and adds the entries that are missing:
//
//   - an object whose UID the record does not know was created
//   - a known name with a new UID went missing and was put back
//   - a known object that no longer exists was removed
//   - a spec that differs from the last recorded spec was edited
//
// So if the controller dies after creating an object and before recording it,
// the next reconcile finds the object, sees the record does not know it, and
// writes the entry then. And because a recorded object is known, reconciling
// again adds nothing.
//
// The price is that things which came and went between two looks are not seen:
// two quick edits may be recorded as one, with the first old value and the
// last new value.
//
// The package is pure: no client and no clock of its own.
package activity

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

const (
	// MaxEntries is how many entries one record keeps.
	MaxEntries = 300
	// reserved is how many of them edits may not fill.
	reserved = 60
	// maxText is the longest value kept for one setting.
	maxText = 300

	succeeded = "Succeeded"
	failed    = "Failed"

	kindEnvironment = "Environment"
)

// RecordName is made from the name and the UID, so creating the record twice
// is harmless and a reused environment name gets a record of its own.
func RecordName(env *runwayv1alpha1.Environment) string {
	uid := string(env.UID)
	return env.Name + "-" + uid[:min(8, len(uid))]
}

// Observed is one object that belongs to the environment, as it is right now.
type Observed struct {
	runwayv1alpha1.ObjectReference
	// UID changes when the object is made again.
	UID     string
	Backend runwayv1alpha1.Backend
	Via     string
	Config  map[string]string
	Created time.Time
	// Starts is true for objects that take time to come up; Ready then says
	// whether they are.
	Starts bool
	Ready  bool
	// Problem is what is wrong right now, if anything.
	Problem string
	// Drift holds settings somebody else changed and Runway just put back.
	Drift []runwayv1alpha1.Change
	// Gone means the object was looked for and does not exist.
	Gone bool
}

// Log adds entries to a record. New collects what was added, so the caller
// can publish the same entries once the record is safely stored.
type Log struct {
	Record *runwayv1alpha1.EnvironmentRecord
	New    []runwayv1alpha1.LogEntry
	now    metav1.Time
}

// Open starts adding to an existing record.
func Open(rec *runwayv1alpha1.EnvironmentRecord, now time.Time) *Log {
	return &Log{Record: rec, now: metav1.NewTime(now.UTC().Truncate(time.Second))}
}

// Start makes the record of a new Environment with its first entry.
func Start(env *runwayv1alpha1.Environment, now time.Time) *Log {
	created := env.CreationTimestamp
	rec := &runwayv1alpha1.EnvironmentRecord{
		ObjectMeta: metav1.ObjectMeta{Name: RecordName(env)},
		Spec: runwayv1alpha1.EnvironmentRecordSpec{
			Environment: env.Name, UID: env.UID, Template: env.Spec.Template, Owner: env.Spec.Owner,
			Size: env.Spec.Size, PublicURL: env.Spec.PublicURL, Created: created, PendingSince: &created,
		},
	}
	l := Open(rec, now)
	actor := env.Annotations[runwayv1alpha1.AnnotationChangedBy]
	if actor == "" {
		actor = orUnknown(env.Spec.Owner)
	}
	config := map[string]string{"template": env.Spec.Template, "lifetime": Short(env.Spec.TTL.Duration)}
	size := ""
	if env.Spec.Size != "" {
		config["size"] = env.Spec.Size
		size = ", size " + env.Spec.Size
	}
	if env.Spec.PublicURL {
		config["public URL"] = "yes"
	}
	if len(env.Spec.Addons) > 0 {
		config["add-ons"] = joinAddons(env.Spec.Addons)
	}
	l.add(runwayv1alpha1.LogEntry{
		Actor: actor, Action: runwayv1alpha1.ActionRequested, Object: l.environment(), Config: config,
		Reason: "A new environment was requested",
		Message: fmt.Sprintf("%s asked for %q from template %s%s, for %s",
			actor, env.Name, env.Spec.Template, size, Short(env.Spec.TTL.Duration)),
	})
	return l
}

func (l *Log) environment() runwayv1alpha1.ObjectReference {
	return runwayv1alpha1.ObjectReference{Kind: kindEnvironment, Name: l.Record.Spec.Environment}
}

// Objects compares what exists with what the record knows.
func (l *Log) Objects(observed []Observed) {
	for _, o := range observed {
		o.Config = clip(o.Config)
		i := slices.IndexFunc(l.Record.Spec.Objects, func(r runwayv1alpha1.RecordedObject) bool {
			return r.ObjectReference == o.ObjectReference
		})
		switch {
		case o.Gone && i >= 0:
			l.removed(i)
		case o.Gone:
			// Neither here nor in the record: nothing to say.
		case i < 0:
			l.created(o)
		case l.Record.Spec.Objects[i].UID != o.UID:
			l.recreated(i, o)
		default:
			l.compared(i, o)
		}
	}
}

func (l *Log) created(o Observed) {
	since := metav1.NewTime(o.Created.UTC())
	rec := runwayv1alpha1.RecordedObject{
		ObjectReference: o.ObjectReference, UID: o.UID, Backend: o.Backend, Via: o.Via, Config: o.Config,
	}
	if o.Starts {
		rec.PendingSince = &since
	}
	l.Record.Spec.Objects = append(l.Record.Spec.Objects, rec)
	l.add(runwayv1alpha1.LogEntry{
		Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionCreated, Object: o.ObjectReference,
		Backend: o.Backend, Via: o.Via, Config: o.Config, Started: startedIf(o.Starts, since),
		Reason:  "The environment needs it",
		Message: "Created " + describe(o.ObjectReference, o.Backend, o.Config),
	})
	l.readiness(len(l.Record.Spec.Objects)-1, o)
}

func (l *Log) recreated(i int, o Observed) {
	r := &l.Record.Spec.Objects[i]
	since := metav1.NewTime(o.Created.UTC())
	changes := Diff(r.Config, o.Config)
	r.UID, r.Config, r.Problem, r.PendingSince = o.UID, o.Config, "", startedIf(o.Starts, since)
	l.add(runwayv1alpha1.LogEntry{
		Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionRepaired, Object: o.ObjectReference,
		Backend: o.Backend, Via: o.Via, Changes: changes, Started: startedIf(o.Starts, since),
		Reason:  "It was removed by something other than Runway",
		Message: fmt.Sprintf("%s was missing, so Runway created it again", capitalize(title(o.ObjectReference, o.Backend))),
	})
	l.readiness(i, o)
}

func (l *Log) compared(i int, o Observed) {
	r := &l.Record.Spec.Objects[i]
	changes := Diff(r.Config, o.Config)
	if r.PendingSince != nil && learned(changes) {
		r.Config, changes = o.Config, nil
	}
	if len(changes) > 0 {
		r.Config = o.Config
		l.add(runwayv1alpha1.LogEntry{
			Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionChanged, Object: o.ObjectReference,
			Backend: o.Backend, Via: o.Via, Changes: changes,
			Reason:  "The request or its template changed",
			Message: fmt.Sprintf("Updated %s: %s", title(o.ObjectReference, o.Backend), sentence(changes)),
		})
	} else if len(o.Drift) > 0 {
		l.add(runwayv1alpha1.LogEntry{
			Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionRepaired, Object: o.ObjectReference,
			Backend: o.Backend, Via: o.Via, Changes: o.Drift,
			Reason: "It was changed by something other than Runway",
			Message: fmt.Sprintf("%s had been altered, so Runway put it back: %s",
				capitalize(title(o.ObjectReference, o.Backend)), sentence(o.Drift)),
		})
	}
	l.readiness(i, o)
}

// learned reports whether the only news is something that was not known
// before, like the ARN a cloud gives to a new queue. While the object is still
// starting that is not a change. The Ready entry shows it.
func learned(changes []runwayv1alpha1.Change) bool {
	return !slices.ContainsFunc(changes, func(c runwayv1alpha1.Change) bool { return c.From != "" })
}

// readiness writes Ready when something came up, and Failed when a new
// problem appeared. The same problem is written once, however often it is seen.
func (l *Log) readiness(i int, o Observed) {
	r := &l.Record.Spec.Objects[i]
	what := title(o.ObjectReference, o.Backend)
	o.Problem = clipText(o.Problem)
	if o.Problem != "" && o.Problem != r.Problem {
		l.add(runwayv1alpha1.LogEntry{
			Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionFailed, Object: o.ObjectReference,
			Backend: o.Backend, Via: o.Via, Result: failed, Reason: o.Problem,
			Message: failure(o, what, r.PendingSince != nil),
		})
	}
	// A crashing program looks fine for a moment each time it is restarted.
	// Only being ready ends a problem, or the log would repeat it for ever.
	if o.Problem != "" || o.Ready || !o.Starts {
		r.Problem = o.Problem
	}
	if !o.Starts {
		return
	}
	if !o.Ready {
		if r.PendingSince == nil {
			r.PendingSince = &l.now
		}
		return
	}
	if r.PendingSince == nil {
		return
	}
	started := *r.PendingSince
	r.PendingSince = nil
	l.add(l.timed(runwayv1alpha1.LogEntry{
		Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionReady, Object: o.ObjectReference,
		Backend: o.Backend, Via: o.Via, Config: whenFromCloud(o), Reason: "It started",
		Message: fmt.Sprintf("%s is up after %s", capitalize(what), Words(l.now.Sub(started.Time))),
	}, started))
}

// whenFromCloud repeats the settings of a cloud resource once it is up, because
// its ARN and URL were not known when it was created.
func whenFromCloud(o Observed) map[string]string {
	if o.Via == runwayv1alpha1.ViaCrossplane {
		return o.Config
	}
	return nil
}

// failure is the sentence for something that does not work.
func failure(o Observed, what string, starting bool) string {
	if addon := o.Config[SettingAddon]; addon != "" && starting {
		return fmt.Sprintf("Could not create %s: %s", addon, o.Problem)
	}
	return fmt.Sprintf("There is a problem with %s: %s", what, o.Problem)
}

func (l *Log) removed(i int) {
	r := l.Record.Spec.Objects[i]
	l.Record.Spec.Objects = slices.Delete(l.Record.Spec.Objects, i, i+1)
	reason := "The environment no longer needs it"
	if l.Record.Spec.Outcome != "" {
		reason = "The environment is being removed"
	}
	l.add(runwayv1alpha1.LogEntry{
		Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionDeleted, Object: r.ObjectReference,
		Backend: r.Backend, Via: r.Via, Reason: reason,
		Message: fmt.Sprintf("Removed %s", titleFrom(r.ObjectReference, r.Backend)),
	})
}

// State records whether the environment as a whole works.
func (l *Log) State(ready bool, problem string) {
	spec := &l.Record.Spec
	problem = clipText(problem)
	if problem != "" && problem != spec.Problem {
		l.add(runwayv1alpha1.LogEntry{
			Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionFailed, Object: l.environment(),
			Result: failed, Reason: problem, Message: fmt.Sprintf("%q cannot continue: %s", spec.Environment, problem),
		})
	}
	spec.Problem = problem
	if !ready {
		if spec.PendingSince == nil {
			spec.PendingSince = &l.now
		}
		return
	}
	if spec.PendingSince == nil {
		return
	}
	started := *spec.PendingSince
	spec.PendingSince = nil
	l.add(l.timed(runwayv1alpha1.LogEntry{
		Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionReady, Object: l.environment(),
		Reason: "Every part of it is ready", Message: "Everything is up after " + Words(l.now.Sub(started.Time)),
	}, started))
}

// Ending records, once, why the environment is going away and who asked.
func (l *Log) Ending(outcome, by string, ttl time.Duration) {
	spec := &l.Record.Spec
	if spec.Outcome != "" {
		return
	}
	spec.Outcome, spec.EndedBy = outcome, by
	e := runwayv1alpha1.LogEntry{Actor: by, Action: runwayv1alpha1.ActionDeleted, Object: l.environment(), Started: &l.now}
	switch {
	case outcome == runwayv1alpha1.OutcomeExpired:
		e.Action = runwayv1alpha1.ActionExpired
		e.Reason = "Every environment has an end"
		e.Message = fmt.Sprintf("The %s lifetime ran out", Short(ttl))
	case by == runwayv1alpha1.ActorUnknown:
		e.Reason = "It was deleted directly in Kubernetes, which does not say who did it"
		e.Message = fmt.Sprintf("%q was deleted; who did it is not known", spec.Environment)
	default:
		e.Reason = "The user asked for it"
		e.Message = fmt.Sprintf("%s deleted %q", by, spec.Environment)
	}
	l.add(e)
}

// Stuck records what keeps the deletion from finishing. The same problem is
// written once.
func (l *Log) Stuck(problem string) {
	spec := &l.Record.Spec
	problem = clipText(problem)
	if problem != "" && problem != spec.Problem {
		l.add(runwayv1alpha1.LogEntry{
			Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionFailed, Object: l.environment(),
			Result: failed, Reason: problem, Message: fmt.Sprintf("%q cannot be removed completely yet: %s", spec.Environment, problem),
		})
	}
	spec.Problem = problem
}

// Close writes the last entry. started is when deletion began.
func (l *Log) Close(started time.Time) {
	spec := &l.Record.Spec
	if spec.Ended != nil {
		return
	}
	spec.Ended = &l.now
	spec.PendingSince = nil
	l.add(l.timed(runwayv1alpha1.LogEntry{
		Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionClosed, Object: l.environment(),
		Reason:  "Nothing of it is left",
		Message: "Everything is gone after " + Words(l.now.Sub(started)),
	}, metav1.NewTime(started.UTC())))
}

// Note adds an entry about the environment that did not go as planned but
// does not stop anything.
func (l *Log) Note(message, reason string) {
	l.add(runwayv1alpha1.LogEntry{
		Actor: runwayv1alpha1.ActorRunway, Action: runwayv1alpha1.ActionFailed, Object: l.environment(),
		Result: failed, Reason: reason, Message: message,
	})
}

func (l *Log) timed(e runwayv1alpha1.LogEntry, started metav1.Time) runwayv1alpha1.LogEntry {
	e.Started, e.Finished = &started, &l.now
	e.Duration = Short(max(l.now.Sub(started.Time), 0))
	return e
}

// add numbers an entry and makes room for it.
func (l *Log) add(e runwayv1alpha1.LogEntry) {
	spec := &l.Record.Spec
	if l.crowded() && l.merge(e) {
		return
	}
	if len(spec.Entries) >= MaxEntries {
		l.makeRoom()
	}
	spec.LastID++
	e.ID, e.Time = spec.LastID, l.now
	if e.Result == "" {
		e.Result = succeeded
	}
	e.Reason, e.Message = clipText(e.Reason), clipText(e.Message)
	spec.Entries = append(spec.Entries, e)
	l.New = append(l.New, e)
}

// spares lists the entries that can be dropped, the least useful first. The
// rest are requests, creations, edits and deletions, which are always kept.
var spares = [][]runwayv1alpha1.Action{
	{runwayv1alpha1.ActionRepaired},
	{runwayv1alpha1.ActionReady, runwayv1alpha1.ActionFailed, runwayv1alpha1.ActionChanged},
}

// makeRoom drops the oldest entry that can be spared.
func (l *Log) makeRoom() {
	spec := &l.Record.Spec
	for _, spare := range spares {
		i := slices.IndexFunc(spec.Entries, func(e runwayv1alpha1.LogEntry) bool { return slices.Contains(spare, e.Action) })
		if i >= 0 {
			spec.Entries = slices.Delete(spec.Entries, i, i+1)
			spec.DroppedEntries++
			return
		}
	}
}

// crowded says that entries which are always kept have nearly filled the log.
// The last places are for the ending.
func (l *Log) crowded() bool {
	kept := 0
	for _, e := range l.Record.Spec.Entries {
		if !slices.Contains(spares[0], e.Action) && !slices.Contains(spares[1], e.Action) {
			kept++
		}
	}
	return kept >= MaxEntries-reserved
}

// merge is the last resort for a record full of entries that may not be
// dropped, which takes hundreds of edits. A new edit then joins the same
// person's newest one: it keeps the first old value and takes the last new
// one. Anything else is still added; there are only as many of those as there
// are objects.
func (l *Log) merge(e runwayv1alpha1.LogEntry) bool {
	if e.Action != runwayv1alpha1.ActionEdited && e.Action != runwayv1alpha1.ActionExtended {
		return false
	}
	entries := l.Record.Spec.Entries
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Action != e.Action || entries[i].Actor != e.Actor {
			continue
		}
		last := &entries[i]
		for _, c := range e.Changes {
			j := slices.IndexFunc(last.Changes, func(o runwayv1alpha1.Change) bool { return o.Field == c.Field })
			if j < 0 {
				last.Changes = append(last.Changes, c)
			} else {
				last.Changes[j].To = c.To
			}
		}
		last.Time = l.now
		last.Message = clipText(fmt.Sprintf("%s changed %s (several edits, recorded as one)", e.Actor, sentence(last.Changes)))
		l.Record.Spec.DroppedEntries++
		return true
	}
	return false
}

const logSuffix = ".log"

// LogKey is where the saved container log of a component is in the private Secret.
func LogKey(component string) string { return component + logSuffix }

// ComponentOfLog reverses LogKey. The Secret also holds the fingerprint key,
// which is not a log.
func ComponentOfLog(key string) (component string, isLog bool) {
	return strings.CutSuffix(key, logSuffix)
}

func startedIf(yes bool, t metav1.Time) *metav1.Time {
	if !yes {
		return nil
	}
	return &t
}

// Diff lists the settings that differ, in a stable order.
func Diff(old, now map[string]string) []runwayv1alpha1.Change {
	keys := slices.Sorted(maps.Keys(now))
	for _, k := range slices.Sorted(maps.Keys(old)) {
		if _, ok := now[k]; !ok {
			keys = append(keys, k)
		}
	}
	var out []runwayv1alpha1.Change
	for _, k := range keys {
		if old[k] != now[k] {
			out = append(out, runwayv1alpha1.Change{Field: k, From: old[k], To: now[k]})
		}
	}
	return out
}

func clip(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		if v != "" {
			out[k] = clipText(v)
		}
	}
	return out
}

func clipText(s string) string {
	if len(s) <= maxText {
		return s
	}
	return strings.ToValidUTF8(s[:maxText-3], "") + "..."
}

func orUnknown(user string) string {
	if user == "" {
		return runwayv1alpha1.ActorUnknown
	}
	return user
}
