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
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// Fingerprinter turns the value of an environment variable into something
// that shows whether it changed without showing what it is.
//
// Everyone can read a record, and people do put passwords in plain variables.
// A normal hash would not help: a short value can be guessed and checked. So
// the hash is keyed, and the key is kept in a Secret that others cannot read.
type Fingerprinter struct {
	Key []byte
}

// Of returns "<key id>.<hash>". The key id lets a later comparison notice
// that the key was replaced, instead of reporting every variable as changed.
func (f Fingerprinter) Of(value string) string {
	id := sha256.Sum256(f.Key)
	mac := hmac.New(sha256.New, f.Key)
	mac.Write([]byte(value))
	return hex.EncodeToString(id[:3]) + "." + hex.EncodeToString(mac.Sum(nil)[:8])
}

func sameValue(a, b string) bool {
	idA, _, _ := strings.Cut(a, ".")
	idB, _, _ := strings.Cut(b, ".")
	return a == b || idA != idB
}

// hide copies a spec with every variable's value replaced by its fingerprint.
func (f Fingerprinter) hide(spec *runwayv1alpha1.EnvironmentSpec) *runwayv1alpha1.EnvironmentSpec {
	out := spec.DeepCopy()
	for i := range out.Components {
		for j := range out.Components[i].Env {
			out.Components[i].Env[j].Value = f.Of(out.Components[i].Env[j].Value)
		}
	}
	return out
}

// Edits compares the spec with the last one recorded and writes what a person
// changed. The mutating webhook tells us who: it stamps the name of the last
// user who changed the spec.
func (l *Log) Edits(env *runwayv1alpha1.Environment, f Fingerprinter) {
	rec := &l.Record.Spec
	now := f.hide(&env.Spec)
	old := rec.LastSpec
	rec.LastSpec = now
	rec.PublicURL = now.PublicURL
	// Runway may have written down the end and stopped before deleting, and
	// the user added time meanwhile. The environment lives on.
	rec.Outcome, rec.EndedBy = "", ""
	if old == nil {
		return
	}
	actor := orUnknown(env.Annotations[runwayv1alpha1.AnnotationChangedBy])

	if from, to := old.TTL.Duration, now.TTL.Duration; from != to {
		ends := env.CreationTimestamp.Add(to).UTC()
		when := ends.Format("15:04 UTC")
		if y, d := ends.Year(), ends.YearDay(); y != l.now.UTC().Year() || d != l.now.UTC().YearDay() {
			when = ends.Format("15:04 UTC on 2 January")
		}
		e := runwayv1alpha1.LogEntry{
			Actor: actor, Action: runwayv1alpha1.ActionExtended, Object: l.environment(), Reason: "The user asked for more time",
			Changes: []runwayv1alpha1.Change{{Field: "lifetime", From: Short(from), To: Short(to)}},
			Message: fmt.Sprintf("%s extended the lifetime from %s to %s; it now ends at %s", actor, Short(from), Short(to), when),
		}
		if to < from {
			e.Action, e.Reason = runwayv1alpha1.ActionEdited, "The user asked for less time"
			e.Message = fmt.Sprintf("%s shortened the lifetime from %s to %s; it now ends at %s", actor, Short(from), Short(to), when)
		}
		l.add(e)
	}

	changes := l.nameDefaults(specChanges(old, now))
	rec.Size = now.Size
	if len(changes) == 0 {
		return
	}
	l.add(runwayv1alpha1.LogEntry{
		Actor: actor, Action: runwayv1alpha1.ActionEdited, Object: l.environment(),
		Reason: "The user changed the request", Changes: changes,
		Message: actor + " changed " + sentence(changes),
	})
}

// nameDefaults replaces "template default" on the old side by the value that
// was really in use. The record still describes the objects as they were before
// this edit. Asking for exactly what was there already is not a change.
func (l *Log) nameDefaults(changes []runwayv1alpha1.Change) []runwayv1alpha1.Change {
	was := map[string]string{"size": l.Record.Spec.Size}
	for _, o := range l.Record.Spec.Objects {
		if o.Kind == "Deployment" {
			was[o.Name+" image"], was[o.Name+" replicas"] = o.Config[SettingImage], o.Config[SettingReplicas]
		}
	}
	for i, c := range changes {
		if c.From == defaultValue && was[c.Field] != "" {
			changes[i].From = was[c.Field]
		}
	}
	return slices.DeleteFunc(changes, func(c runwayv1alpha1.Change) bool { return c.From == c.To })
}

const (
	defaultValue = "template default"
	hiddenValue  = "(hidden)"
)

// specChanges lists what differs, apart from the lifetime. A variable is
// named, never shown.
func specChanges(old, now *runwayv1alpha1.EnvironmentSpec) []runwayv1alpha1.Change {
	var out []runwayv1alpha1.Change
	add := func(field, from, to string) {
		if from != to {
			out = append(out, runwayv1alpha1.Change{Field: clipText(field), From: clipText(from), To: clipText(to)})
		}
	}
	or := func(s string) string {
		if s == "" {
			return defaultValue
		}
		return s
	}
	add("size", or(old.Size), or(now.Size))
	add("public URL", yesNo(old.PublicURL), yesNo(now.PublicURL))
	add("add-ons", joinAddons(old.Addons), joinAddons(now.Addons))

	var names []string
	for _, c := range slices.Concat(old.Components, now.Components) {
		if !slices.Contains(names, c.Name) {
			names = append(names, c.Name)
		}
	}
	for _, name := range names {
		a, b := override(old, name), override(now, name)
		add(name+" image", or(a.Image), or(b.Image))
		add(name+" port", portText(a.Port), portText(b.Port))
		add(name+" command", or(strings.Join(a.Command, " ")), or(strings.Join(b.Command, " ")))
		add(name+" replicas", count(a.Replicas), count(b.Replicas))
		// All variables of a component share one change, so an edit cannot
		// grow with their number.
		if added, changed, removed := envChanges(a.Env, b.Env); len(added)+len(changed)+len(removed) > 0 {
			var parts []string
			for _, p := range []struct {
				verb  string
				names []string
			}{{"set", added}, {"changed", changed}, {"removed", removed}} {
				if len(p.names) > 0 {
					parts = append(parts, p.verb+" "+strings.Join(p.names, ", "))
				}
			}
			out = append(out, runwayv1alpha1.Change{Field: name + " variables", From: hiddenValue, To: clipText(strings.Join(parts, "; "))})
		}
	}
	return out
}

func override(spec *runwayv1alpha1.EnvironmentSpec, name string) runwayv1alpha1.ComponentOverride {
	for _, c := range spec.Components {
		if c.Name == name {
			return c
		}
	}
	return runwayv1alpha1.ComponentOverride{}
}

func envChanges(old, now []runwayv1alpha1.EnvVar) (added, changed, removed []string) {
	before := map[string]string{}
	for _, v := range old {
		before[v.Name] = v.Value
	}
	for _, v := range now {
		value, known := before[v.Name]
		switch {
		case !known:
			added = append(added, v.Name)
		case !sameValue(value, v.Value):
			changed = append(changed, v.Name)
		}
		delete(before, v.Name)
	}
	for _, v := range old {
		if _, left := before[v.Name]; left {
			removed = append(removed, v.Name)
		}
	}
	return added, changed, removed
}

func count(n *int32) string {
	if n == nil {
		return defaultValue
	}
	return fmt.Sprint(*n)
}

// portText is empty for a component that is not there. Only the components of
// a custom environment have a port of their own.
func portText(port int32) string {
	if port == 0 {
		return defaultValue
	}
	return fmt.Sprint(port)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func joinAddons(addons []runwayv1alpha1.AddonName) string {
	if len(addons) == 0 {
		return "none"
	}
	names := make([]string, 0, len(addons))
	for _, a := range addons {
		names = append(names, string(a))
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}
