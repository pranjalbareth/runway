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
	"slices"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// Names of the objects that every environment has.
const (
	NamespacePrefix   = "env-"
	QuotaName         = "runway"
	LimitsName        = "runway"
	NetworkPolicyName = "runway"
	OwnerBindingName  = "runway-owner"
	PublicPolicyName  = "runway-public"
	PublicRouteName   = "public"
	// PostgresName is fixed: the connection details point at it.
	PostgresName    = "postgres"
	BucketName      = "bucket"
	QueueName       = "queue"
	TableName       = "table"
	TopicName       = "topic"
	CloudAccessName = "cloud"
)

const kindSecret = "Secret"

// Item is one thing Runway will create.
type Item struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Why says in plain words what it is for.
	Why string `json:"why"`
}

// Preview lists everything that will be created for the environment called
// name. It is what the portal and the CLI show before you confirm. A test in
// internal/controller compares it with what is really created.
func (p *Plan) Preview(name string) []Item {
	items := []Item{
		{"Namespace", NamespacePrefix + name, "A private space for everything below"},
		{"ResourceQuota", QuotaName, fmt.Sprintf("Limits it to %s CPU, %s memory and %d pods", p.Size.CPU.String(), p.Size.Memory.String(), p.Size.Pods)},
		{"LimitRange", LimitsName, "Gives each container its share of that"},
		{"NetworkPolicy", NetworkPolicyName, "Keeps other environments out"},
		{"RoleBinding", OwnerBindingName, "Lets you look inside and edit"},
	}
	if p.Has(runwayv1alpha1.AddonPostgres) {
		items = append(items,
			Item{kindSecret, PostgresName, "The generated database password"},
			Item{"Postgres", PostgresName, "Asks Crossplane for a throwaway database"},
			Item{"Deployment", PostgresName, "Runs the database"},
			Item{"Service", PostgresName, "The database's address"},
		)
	}
	if p.HasCloud() {
		items = append(items,
			Item{"CloudAccess", CloudAccessName, "Asks Crossplane for a cloud user that can reach only this environment's resources"},
			Item{"IAM user", "", "What the programs log in to the cloud as"},
			Item{"IAM policy", "", "Limits that user to the resources below"},
			Item{"Access key", "", "That user's key"},
			Item{kindSecret, CloudAccessName, "Hands the key to the programs"},
		)
	}
	if p.Has(runwayv1alpha1.AddonBucket) {
		items = append(items,
			Item{"Bucket", BucketName, "Asks Crossplane for the bucket"},
			Item{"S3 bucket", "", "Stores files"},
			Item{kindSecret, BucketName, "Tells the programs its name"},
		)
	}
	if p.Has(runwayv1alpha1.AddonQueue) {
		items = append(items,
			Item{"Queue", QueueName, "Asks Crossplane for the queues"},
			Item{"SQS queue", "", "Holds messages"},
			Item{"SQS queue", "", "Holds messages that failed too often"},
			Item{kindSecret, QueueName, "Tells the programs its address"},
		)
	}
	if p.Has(runwayv1alpha1.AddonTable) {
		items = append(items,
			Item{"Table", TableName, "Asks Crossplane for the table"},
			Item{"DynamoDB table", "", "Stores items under the keys pk and sk"},
			Item{kindSecret, TableName, "Tells the programs its name"},
		)
	}
	if p.Has(runwayv1alpha1.AddonTopic) {
		items = append(items,
			Item{"Topic", TopicName, "Asks Crossplane for the topic"},
			Item{"SNS topic", "", "Announces messages to whoever listens"},
		)
		if p.Has(runwayv1alpha1.AddonQueue) {
			items = append(items, Item{"SNS subscription", "", "Puts every message of the topic into the queue"})
		}
		items = append(items, Item{kindSecret, TopicName, "Tells the programs its address"})
	}
	for _, c := range p.Components {
		items = append(items,
			Item{"Deployment", c.Name, fmt.Sprintf("Runs %s, %d at a time", c.Image, c.Replicas)},
			Item{"Service", c.Name, fmt.Sprintf("The address http://%s:%d inside the environment", c.Name, c.Port)},
		)
	}
	if p.PublicURL {
		items = append(items,
			Item{"NetworkPolicy", PublicPolicyName, fmt.Sprintf("Lets the public gateway reach %s, and nothing else", p.Entry)},
			Item{"HTTPRoute", PublicRouteName, "Sends the public address to " + p.Entry},
		)
	}
	return items
}

// HasCloud says whether the plan needs anything from a cloud.
func (p *Plan) HasCloud() bool {
	return slices.ContainsFunc(p.Addons, func(a runwayv1alpha1.AddonName) bool { return a != runwayv1alpha1.AddonPostgres })
}
