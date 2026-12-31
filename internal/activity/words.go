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
	"fmt"
	"slices"
	"strings"
	"time"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// This file turns entries into sentences for people who do not know Kubernetes.

// Setting names shared by the controller, which fills them in, and the
// sentences below, which read them.
const (
	SettingImage    = "image"
	SettingReplicas = "replicas"
	SettingPort     = "port"
	SettingCPU      = "cpu"
	SettingMemory   = "memory"
	SettingPods     = "pods"
	SettingEnv      = "variables"
	SettingRole     = "role"
	SettingUser     = "user"
	SettingAllows   = "allows"
	SettingHostname = "hostname"
	SettingTo       = "sends traffic to"
	SettingKeys     = "holds"
	SettingAddon    = "add-on"
	SettingPublic   = "public address"
	SettingRegion   = "region"
)

// describe names an object and the one or two settings that matter most.
func describe(ref runwayv1alpha1.ObjectReference, backend runwayv1alpha1.Backend, c map[string]string) string {
	s := title(ref, backend)
	switch ref.Kind {
	case "Namespace":
		return s + ", a private space for everything in this environment"
	case "ResourceQuota":
		return fmt.Sprintf("%s, which limits it to %s CPU, %s memory and %s pods", s, c[SettingCPU], c[SettingMemory], c[SettingPods])
	case "LimitRange":
		return fmt.Sprintf("%s, which gives each container %s CPU and %s memory", s, c[SettingCPU], c[SettingMemory])
	case "NetworkPolicy":
		return s + ", which only lets in " + c[SettingAllows]
	case "RoleBinding":
		return fmt.Sprintf("%s, which lets %s %s what is inside", s, c[SettingUser], c[SettingRole])
	case "Deployment":
		return fmt.Sprintf("%s running %s with %s", s, c[SettingImage], plural(c[SettingReplicas], "replica"))
	case "Service":
		return fmt.Sprintf("%s, an address inside the cluster on port %s", s, c[SettingPort])
	case "HTTPRoute":
		return fmt.Sprintf("%s, which sends %s to %s", s, c[SettingHostname], c[SettingTo])
	case "Secret":
		return s + ", which holds connection details"
	case "IAM user":
		return s + ", which the programs log in as"
	case "IAM policy":
		return s + ", which limits them to this environment's own resources"
	case "Access key":
		return s + ", the programs' key"
	case "Postgres", "Bucket", "Queue", "Table", "Topic":
		return fmt.Sprintf("%s, the request to Crossplane for add-on %q", s, c[SettingAddon])
	case "CloudAccess":
		return s + ", the request to Crossplane for a cloud user of its own"
	}
	if addon := c[SettingAddon]; addon != "" {
		return fmt.Sprintf("%s for add-on %q", s, addon)
	}
	return s
}

// title is the object's kind and name, and the cloud it is on.
func title(ref runwayv1alpha1.ObjectReference, backend runwayv1alpha1.Backend) string {
	return located(ref, backend, " on ")
}

func titleFrom(ref runwayv1alpha1.ObjectReference, backend runwayv1alpha1.Backend) string {
	return located(ref, backend, " from ")
}

func located(ref runwayv1alpha1.ObjectReference, backend runwayv1alpha1.Backend, joiner string) string {
	s := fmt.Sprintf("%s %q", ref.Kind, ref.Name)
	if cloud := CloudName(backend); cloud != "" {
		s += joiner + cloud
	}
	return s
}

// CloudName is how people write the name of a cloud backend.
func CloudName(b runwayv1alpha1.Backend) string {
	switch b {
	case runwayv1alpha1.BackendMockCloud:
		return "MockCloud"
	case runwayv1alpha1.BackendAWS:
		return "AWS"
	}
	return ""
}

func plural(n, noun string) string {
	if n == "1" {
		return "1 " + noun
	}
	return n + " " + noun + "s"
}

// sentence lists changes as "web replicas from 1 to 3, size from small to large".
func sentence(changes []runwayv1alpha1.Change) string {
	parts := make([]string, 0, len(changes))
	for _, c := range changes {
		switch {
		case c.From == hiddenValue:
			parts = append(parts, fmt.Sprintf("%s (%s)", c.Field, c.To))
		case c.From == "":
			parts = append(parts, fmt.Sprintf("%s to %s", c.Field, c.To))
		case c.To == "":
			parts = append(parts, fmt.Sprintf("%s from %s to nothing", c.Field, c.From))
		case c.Field == SettingEnv:
			parts = append(parts, c.Field+" ("+listChange(c.From, c.To)+")")
		default:
			parts = append(parts, fmt.Sprintf("%s from %s to %s", c.Field, c.From, c.To))
		}
	}
	return strings.Join(parts, ", ")
}

// listChange says only what is new in a long list and what left it. The entry's
// changes still hold both lists in full.
func listChange(from, to string) string {
	before, after := strings.Split(from, ", "), strings.Split(to, ", ")
	var parts []string
	for _, item := range after {
		if !slices.Contains(before, item) {
			parts = append(parts, "added "+item)
		}
	}
	for _, item := range before {
		if !slices.Contains(after, item) {
			parts = append(parts, "removed "+item)
		}
	}
	if len(parts) == 0 {
		return "in another order"
	}
	return strings.Join(parts, ", ")
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Short prints a duration the way people write it: "8h", "1h30m", "45s".
func Short(d time.Duration) string {
	s := d.Round(time.Second).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// Words prints a duration in full: "41 seconds", "2 minutes 5 seconds".
func Words(d time.Duration) string {
	d = max(d, 0).Round(time.Second)
	hours, minutes, seconds := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	var parts []string
	for _, p := range []struct {
		n    int
		noun string
	}{{hours, "hour"}, {minutes, "minute"}, {seconds, "second"}} {
		if p.n > 0 {
			parts = append(parts, plural(fmt.Sprint(p.n), p.noun))
		}
	}
	if len(parts) == 0 {
		return "less than a second"
	}
	return strings.Join(parts[:min(2, len(parts))], " ")
}
