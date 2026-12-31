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
package plan

import (
	"fmt"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// Missing says, in one sentence, which connection an environment with these
// choices needs and does not have, or "". The portal uses it to switch off a
// template before anybody fills in a form. The controller makes its own check
// before it builds, because a connection can go away in between.
func Missing(c *runwayv1alpha1.Connections, addons []runwayv1alpha1.AddonName, publicURL bool) string {
	if len(c.Status.Connections) == 0 {
		return "" // nothing has been checked yet; the controller will say
	}
	down := func(name runwayv1alpha1.ConnectionName) bool {
		s, _ := c.Get(name)
		return s.State != runwayv1alpha1.StateConnected
	}
	if publicURL && down(runwayv1alpha1.ConnectionPublicURLs) {
		return "Public URLs need the Gateway API, which is not available."
	}
	for _, a := range addons {
		if down(runwayv1alpha1.ConnectionCrossplane) {
			return fmt.Sprintf("The add-on %q needs Crossplane, which is not available.", a)
		}
		if a == runwayv1alpha1.AddonPostgres {
			continue
		}
		switch c.Spec.CloudBackend {
		case runwayv1alpha1.CloudNone:
			return fmt.Sprintf("The add-on %q needs a cloud. An admin has switched the cloud off.", a)
		case runwayv1alpha1.CloudAWS:
			if down(runwayv1alpha1.ConnectionAWS) {
				return fmt.Sprintf("The add-on %q needs AWS, which is not available.", a)
			}
		default:
			if down(runwayv1alpha1.ConnectionMockCloud) {
				return fmt.Sprintf("The add-on %q needs MockCloud, which is not available.", a)
			}
		}
	}
	return ""
}
