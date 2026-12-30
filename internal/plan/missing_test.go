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
	"strings"
	"testing"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

func TestMissing(t *testing.T) {
	const (
		k8s  = runwayv1alpha1.ConnectionKubernetes
		gw   = runwayv1alpha1.ConnectionPublicURLs
		xp   = runwayv1alpha1.ConnectionCrossplane
		mock = runwayv1alpha1.ConnectionMockCloud
		aws  = runwayv1alpha1.ConnectionAWS
	)
	postgres := []runwayv1alpha1.AddonName{runwayv1alpha1.AddonPostgres}
	bucket := []runwayv1alpha1.AddonName{runwayv1alpha1.AddonBucket}
	for name, tc := range map[string]struct {
		cloud  runwayv1alpha1.CloudBackend
		up     []runwayv1alpha1.ConnectionName
		addons []runwayv1alpha1.AddonName
		public bool
		want   string
	}{
		"nothing checked yet":         {addons: bucket, public: true},
		"needs nothing":               {up: []runwayv1alpha1.ConnectionName{k8s}},
		"public URL, no gateway":      {up: []runwayv1alpha1.ConnectionName{k8s}, public: true, want: "Gateway API"},
		"public URL":                  {up: []runwayv1alpha1.ConnectionName{gw}, public: true},
		"postgres, no Crossplane":     {up: []runwayv1alpha1.ConnectionName{k8s}, addons: postgres, want: "needs Crossplane"},
		"postgres needs no cloud":     {up: []runwayv1alpha1.ConnectionName{xp}, addons: postgres, cloud: "none"},
		"bucket, cloud switched off":  {up: []runwayv1alpha1.ConnectionName{xp, mock}, addons: bucket, cloud: "none", want: "switched the cloud off"},
		"bucket, MockCloud down":      {up: []runwayv1alpha1.ConnectionName{xp}, addons: bucket, cloud: "mockcloud", want: "needs MockCloud"},
		"bucket on MockCloud":         {up: []runwayv1alpha1.ConnectionName{xp, mock}, addons: bucket, cloud: "mockcloud"},
		"bucket, AWS not set up":      {up: []runwayv1alpha1.ConnectionName{xp, mock}, addons: bucket, cloud: "aws", want: "needs AWS"},
		"bucket on AWS, no MockCloud": {up: []runwayv1alpha1.ConnectionName{xp, aws}, addons: bucket, cloud: "aws"},
	} {
		t.Run(name, func(t *testing.T) {
			c := &runwayv1alpha1.Connections{}
			c.Spec.CloudBackend = tc.cloud
			for _, n := range tc.up {
				c.Status.Connections = append(c.Status.Connections, runwayv1alpha1.ConnectionStatus{Name: n, State: runwayv1alpha1.StateConnected})
			}
			got := Missing(c, tc.addons, tc.public)
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Errorf("Missing() = %q, want %q", got, tc.want)
			}
		})
	}
}
