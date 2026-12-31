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
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
	"github.com/pranjalbareth/runway/internal/activity"
	"github.com/pranjalbareth/runway/internal/plan"
)

// PrintTemplates writes the table for `kubectl runway templates`.
func PrintTemplates(w io.Writer, templates []runwayv1alpha1.EnvironmentTemplate) error {
	if len(templates) == 0 {
		_, err := fmt.Fprintln(w, "No templates. An administrator can add one with: kubectl apply -f template.yaml")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tSIZES\tADD-ONS\tPUBLIC URL\tMAX\tDESCRIPTION")
	for _, t := range templates {
		sizes := make([]string, 0, len(t.Spec.Sizes))
		for _, s := range t.Spec.Sizes {
			sizes = append(sizes, s.Name)
		}
		addons := make([]string, 0, len(t.Spec.Addons))
		for _, a := range t.Spec.Addons {
			if a.Always {
				addons = append(addons, string(a.Name))
			} else {
				addons = append(addons, string(a.Name)+"?")
			}
		}
		public := "no"
		if t.Spec.AllowPublicURL {
			public = "yes"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", t.Name, strings.Join(sizes, ","),
			cmp.Or(strings.Join(addons, ","), "-"), public, activity.Short(t.Spec.MaxTTL.Duration), t.Spec.Description)
	}
	return tw.Flush()
}

// PrintPreview lists what a request will create.
func PrintPreview(w io.Writer, items []plan.Item) error {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "KIND\tNAME\tWHY")
	for _, i := range items {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", i.Kind, cmp.Or(i.Name, "(generated)"), i.Why)
	}
	return tw.Flush()
}

// PrintEntry writes one line of the activity log. The widths are fixed
// because entries are also printed one by one while following.
func PrintEntry(w io.Writer, e runwayv1alpha1.LogEntry, environment string) {
	if environment != "" {
		environment = fmt.Sprintf("%-20s  ", environment)
	}
	_, _ = fmt.Fprintf(w, "%s  %s%-9s  %s\n", e.Time.Local().Format("Jan 02 15:04:05"), environment, e.Action, e.Message)
}

// PrintAll merges the logs of many environments, oldest entry first.
func PrintAll(w io.Writer, records []runwayv1alpha1.EnvironmentRecord) {
	type line struct {
		environment string
		entry       runwayv1alpha1.LogEntry
	}
	var lines []line
	for _, r := range records {
		for _, e := range r.Spec.Entries {
			lines = append(lines, line{r.Spec.Environment, e})
		}
	}
	if len(lines) == 0 {
		_, _ = fmt.Fprintln(w, "Nothing has happened yet.")
	}
	slices.SortStableFunc(lines, func(a, b line) int { return a.entry.Time.Compare(b.entry.Time.Time) })
	for _, l := range lines {
		PrintEntry(w, l.entry, l.environment)
	}
}

// PrintArchive writes the table of environments that have ended, newest first.
func PrintArchive(w io.Writer, records []runwayv1alpha1.EnvironmentRecord) error {
	ended := slices.DeleteFunc(slices.Clone(records), func(r runwayv1alpha1.EnvironmentRecord) bool { return r.Spec.Ended == nil })
	if len(ended) == 0 {
		_, err := fmt.Fprintln(w, "No environment has ended in the last 30 days.")
		return err
	}
	slices.SortFunc(ended, func(a, b runwayv1alpha1.EnvironmentRecord) int { return b.Spec.Ended.Compare(a.Spec.Ended.Time) })
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "RECORD\tENVIRONMENT\tTEMPLATE\tOWNER\tENDED\tHOW\tBY\tLIVED")
	for _, r := range ended {
		s := r.Spec
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, s.Environment, s.Template, s.Owner,
			s.Ended.Local().Format("Jan 02 15:04"), s.Outcome, s.EndedBy, activity.Short(s.Ended.Sub(s.Created.Time)))
	}
	return tw.Flush()
}

// PrintRecord writes one ended environment in full: its log, and under each
// entry the settings that matter.
func PrintRecord(w io.Writer, r *runwayv1alpha1.EnvironmentRecord) {
	_, _ = fmt.Fprintf(w, "Environment: %s\nTemplate:    %s\nOwner:       %s\nCreated:     %s\n",
		r.Spec.Environment, r.Spec.Template, r.Spec.Owner, r.Spec.Created.Local().Format(time.RFC1123))
	if r.Spec.Ended != nil {
		_, _ = fmt.Fprintf(w, "Ended:       %s (%s by %s)\n", r.Spec.Ended.Local().Format(time.RFC1123), r.Spec.Outcome, r.Spec.EndedBy)
	}
	_, _ = fmt.Fprintln(w)
	for _, e := range r.Spec.Entries {
		PrintEntry(w, e, "")
		if e.Started != nil && e.Finished != nil {
			_, _ = fmt.Fprintf(w, "    started %s, finished %s, took %s\n",
				e.Started.Local().Format(time.TimeOnly), e.Finished.Local().Format(time.TimeOnly), e.Duration)
		}
		for _, k := range slices.Sorted(maps.Keys(e.Config)) {
			_, _ = fmt.Fprintf(w, "    %s: %s\n", k, e.Config[k])
		}
	}
	if r.Spec.DroppedEntries > 0 {
		_, _ = fmt.Fprintf(w, "%d older entries were dropped to make room.\n", r.Spec.DroppedEntries)
	}
}

// PrintConnections writes the table for `kubectl runway connections`.
func PrintConnections(w io.Writer, c *runwayv1alpha1.Connections, now time.Time) error {
	if len(c.Status.Connections) == 0 {
		_, err := fmt.Fprintln(w, "Nothing has been checked yet. Is the Runway controller running?")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "CONNECTION\tSTATE\tCHECKED\tMESSAGE")
	for _, s := range c.Status.Connections {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s ago\t%s\n", s.Name, s.State, activity.Short(now.Sub(s.LastChecked.Time)), s.Message)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "\nNew buckets, queues, tables and topics are created on: %s\n", c.Spec.CloudBackend)
	return err
}
