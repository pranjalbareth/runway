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
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// line is one entry of the page that shows everything: a log entry of some
// environment, or a change of a connection.
type line struct {
	// Record is the log the entry is from. Empty for connections.
	Record      string `json:"record,omitempty"`
	Environment string `json:"environment,omitempty"`
	Ended       bool   `json:"ended,omitempty"`
	runwayv1alpha1.LogEntry
}

// everything merges all logs, newest first.
func everything(records []runwayv1alpha1.EnvironmentRecord, connections *runwayv1alpha1.Connections) []line {
	lines := []line{}
	for _, r := range records {
		for _, e := range r.Spec.Entries {
			lines = append(lines, line{Record: r.Name, Environment: r.Spec.Environment, Ended: r.Spec.Ended != nil, LogEntry: e})
		}
	}
	for i, ch := range connections.Status.Changes {
		lines = append(lines, line{LogEntry: runwayv1alpha1.LogEntry{
			ID: int64(i + 1), Time: ch.Time, Actor: cmp.Or(ch.User, runwayv1alpha1.ActorRunway), Action: runwayv1alpha1.ActionChanged,
			Object: runwayv1alpha1.ObjectReference{Kind: "Connection", Name: ch.What}, Message: ch.Message,
			Changes: []runwayv1alpha1.Change{{Field: ch.What, From: ch.From, To: ch.To}},
		}})
	}
	slices.SortStableFunc(lines, func(a, b line) int {
		if a.Record == b.Record {
			return cmp.Compare(b.ID, a.ID)
		}
		return b.Time.Compare(a.Time.Time)
	})
	return lines
}

// filter keeps what the query asks for. Dates are days, in UTC like the log.
func filter(lines []line, q url.Values) ([]line, error) {
	var from, to time.Time
	for field, at := range map[string]*time.Time{"from": &from, "to": &to} {
		if v := q.Get(field); v != "" {
			day, err := time.Parse(time.DateOnly, v)
			if err != nil {
				return nil, refuse("The date %q must look like 2026-12-31.", v)
			}
			*at = day
		}
	}
	is := func(field, value string) bool {
		want := q.Get(field)
		return want == "" || strings.Contains(strings.ToLower(value), strings.ToLower(want))
	}
	return slices.DeleteFunc(lines, func(l line) bool {
		return !is("environment", l.Environment) || !is("user", l.Actor) || !is("action", string(l.Action)) ||
			!from.IsZero() && l.Time.Time.Before(from) || !to.IsZero() && !l.Time.Time.Before(to.AddDate(0, 0, 1))
	}), nil
}

// activity answers with JSON for the page, or with a file for ?download=csv
// and ?download=json.
func (s *Server) activity(c call) error {
	var records runwayv1alpha1.EnvironmentRecordList
	if err := c.kube.List(c.r.Context(), &records); err != nil {
		return err
	}
	connections, err := c.connections()
	if err != nil {
		return err
	}
	q := c.r.URL.Query()
	lines, err := filter(everything(records.Items, connections), q)
	if err != nil {
		return err
	}
	switch q.Get("download") {
	case "":
		return c.reply(lines)
	case "json":
		c.w.Header().Set("Content-Type", "application/json")
		c.w.Header().Set("Content-Disposition", `attachment; filename="runway-activity.json"`)
		enc := json.NewEncoder(c.w)
		enc.SetIndent("", "  ")
		return enc.Encode(lines)
	case "csv":
		c.w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		c.w.Header().Set("Content-Disposition", `attachment; filename="runway-activity.csv"`)
		return writeCSV(csv.NewWriter(c.w), lines)
	default:
		return refuse("The activity log can be downloaded as csv or json.")
	}
}

const columns = "time,environment,actor,action,kind,name,namespace,backend,result," +
	"reason,message,started,finished,duration,configuration,changes"

func writeCSV(w *csv.Writer, lines []line) error {
	stamp := func(at *metav1.Time) string {
		if at == nil {
			return ""
		}
		return at.UTC().Format(time.RFC3339)
	}
	_ = w.Write(strings.Split(columns, ","))
	for _, l := range lines {
		settings := make([]string, 0, len(l.Config))
		for _, k := range slices.Sorted(maps.Keys(l.Config)) {
			settings = append(settings, k+"="+l.Config[k])
		}
		changes := make([]string, 0, len(l.Changes))
		for _, ch := range l.Changes {
			changes = append(changes, fmt.Sprintf("%s: %s -> %s", ch.Field, ch.From, ch.To))
		}
		row := []string{
			l.Time.UTC().Format(time.RFC3339), l.Environment, l.Actor, string(l.Action), l.Object.Kind, l.Object.Name,
			l.Object.Namespace, string(l.Backend), l.Result, l.Reason, l.Message,
			stamp(l.Started), stamp(l.Finished),
			l.Duration, strings.Join(settings, "; "), strings.Join(changes, "; "),
		}
		for i := range row {
			row[i] = harmless(row[i])
		}
		_ = w.Write(row)
	}
	w.Flush()
	return w.Error()
}

// harmless stops a spreadsheet from running a cell as a formula. Image names
// and the like come from users.
func harmless(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		return "'" + cell
	}
	return cell
}

// records lists the logs without their entries, newest first.
func (s *Server) records(c call) error {
	var records runwayv1alpha1.EnvironmentRecordList
	if err := c.kube.List(c.r.Context(), &records); err != nil {
		return err
	}
	for i := range records.Items {
		r := &records.Items[i]
		r.ManagedFields = nil
		r.Spec.Entries, r.Spec.Objects, r.Spec.LastSpec = nil, nil, nil
	}
	slices.SortFunc(records.Items, func(a, b runwayv1alpha1.EnvironmentRecord) int {
		return b.Spec.Created.Compare(a.Spec.Created.Time)
	})
	return c.reply(records.Items)
}

func (s *Server) record(c call) error {
	rec := &runwayv1alpha1.EnvironmentRecord{}
	if err := c.kube.Get(c.r.Context(), types.NamespacedName{Name: c.r.PathValue("name")}, rec); err != nil {
		return err
	}
	rec.ManagedFields = nil
	return c.reply(rec)
}

func (s *Server) connections(c call) error {
	connections, err := c.connections()
	if err != nil {
		return err
	}
	connections.ManagedFields = nil
	return c.reply(connections)
}
