# Using real AWS

> **Not tested against real AWS.** Everything here was built without an AWS
> account. What was checked is listed at the end. Read this page before you
> connect an account, and start with a budget alert.

Runway uses the same Crossplane Compositions for MockCloud and for AWS. Only
the provider config they point to is different.

## What it costs

An idle bucket and an idle queue cost nothing or almost nothing. Requests,
stored data and traffic cost money. The real risk is something left behind.

**Never delete the cluster while environments still use AWS.** Crossplane runs
in the cluster, and it is what deletes the resources. `make dev-down` refuses
to run while it finds such environments.

## 1. Set a budget alert

In the AWS console: Billing and Cost Management, Budgets, Create budget,
"Zero spend budget". Enter your email address. AWS updates costs a few times a
day, so an alert can be hours late. It does not stop anything.

## 2. Create an IAM user for Runway

Create a user named `runway-provider` with one access key and this policy.
Replace `ACCOUNT` with your account number.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "Buckets",
      "Effect": "Allow",
      "Action": [
        "s3:CreateBucket", "s3:DeleteBucket", "s3:ListBucket", "s3:ListBucketVersions",
        "s3:DeleteObject", "s3:DeleteObjectVersion", "s3:PutBucketTagging",
        "s3:GetBucket*", "s3:GetAccelerateConfiguration", "s3:GetEncryptionConfiguration",
        "s3:GetLifecycleConfiguration", "s3:GetReplicationConfiguration"
      ],
      "Resource": ["arn:aws:s3:::rw-*", "arn:aws:s3:::rw-*/*"]
    },
    {
      "Sid": "Queues",
      "Effect": "Allow",
      "Action": [
        "sqs:CreateQueue", "sqs:DeleteQueue", "sqs:GetQueueUrl", "sqs:GetQueueAttributes",
        "sqs:SetQueueAttributes", "sqs:ListQueueTags", "sqs:TagQueue", "sqs:UntagQueue"
      ],
      "Resource": "arn:aws:sqs:*:ACCOUNT:rw-*"
    },
    {
      "Sid": "Tables",
      "Effect": "Allow",
      "Action": [
        "dynamodb:CreateTable", "dynamodb:DeleteTable", "dynamodb:DescribeTable", "dynamodb:UpdateTable",
        "dynamodb:DescribeTimeToLive", "dynamodb:UpdateTimeToLive", "dynamodb:DescribeContinuousBackups",
        "dynamodb:DescribeKinesisStreamingDestination", "dynamodb:DescribeContributorInsights",
        "dynamodb:ListTagsOfResource", "dynamodb:TagResource", "dynamodb:UntagResource"
      ],
      "Resource": "arn:aws:dynamodb:*:ACCOUNT:table/rw-*"
    },
    {
      "Sid": "Topics",
      "Effect": "Allow",
      "Action": [
        "sns:CreateTopic", "sns:DeleteTopic", "sns:GetTopicAttributes", "sns:SetTopicAttributes",
        "sns:Subscribe", "sns:Unsubscribe", "sns:GetSubscriptionAttributes", "sns:SetSubscriptionAttributes",
        "sns:ListTagsForResource", "sns:TagResource", "sns:UntagResource"
      ],
      "Resource": "arn:aws:sns:*:ACCOUNT:rw-*"
    },
    {
      "Sid": "EnvironmentUsers",
      "Effect": "Allow",
      "Action": [
        "iam:CreateUser", "iam:DeleteUser", "iam:GetUser", "iam:UpdateUser",
        "iam:TagUser", "iam:UntagUser", "iam:ListUserTags", "iam:ListGroupsForUser",
        "iam:CreateAccessKey", "iam:DeleteAccessKey", "iam:UpdateAccessKey", "iam:ListAccessKeys",
        "iam:GetAccessKeyLastUsed", "iam:ListAttachedUserPolicies", "iam:ListUserPolicies",
        "iam:GetLoginProfile", "iam:DeleteLoginProfile", "iam:ListMFADevices",
        "iam:ListVirtualMFADevices", "iam:ListSigningCertificates", "iam:ListSSHPublicKeys",
        "iam:ListServiceSpecificCredentials"
      ],
      "Resource": "arn:aws:iam::ACCOUNT:user/runway/rw-*"
    },
    {
      "Sid": "AttachOnlyRunwayPolicies",
      "Effect": "Allow",
      "Action": ["iam:AttachUserPolicy", "iam:DetachUserPolicy"],
      "Resource": "arn:aws:iam::ACCOUNT:user/runway/rw-*",
      "Condition": {"ArnLike": {"iam:PolicyARN": "arn:aws:iam::ACCOUNT:policy/runway/rw-*"}}
    },
    {
      "Sid": "EnvironmentPolicies",
      "Effect": "Allow",
      "Action": [
        "iam:CreatePolicy", "iam:DeletePolicy", "iam:GetPolicy", "iam:GetPolicyVersion",
        "iam:ListPolicyVersions", "iam:CreatePolicyVersion", "iam:DeletePolicyVersion",
        "iam:TagPolicy", "iam:UntagPolicy", "iam:ListPolicyTags"
      ],
      "Resource": "arn:aws:iam::ACCOUNT:policy/runway/rw-*"
    },
    {
      "Sid": "ConnectionCheck",
      "Effect": "Allow",
      "Action": "iam:GetUser",
      "Resource": "arn:aws:iam::ACCOUNT:user/runway-provider"
    }
  ]
}
```

This is the smallest policy we could write from the provider's calls. It has
not been tried. If something is missing, the Connections page or the activity
log names the action that was refused.

**What this policy does not prevent.** Whoever holds this key can write a
policy with any content under `/runway/rw-*` and attach it to a user there.
That is a way to get more rights in the account. Use a separate AWS account
with nothing else in it. To close the gap, add a permissions boundary.

## 3. Connect it

Put the key into a file of its own, not into `~/.aws`:

```ini
[default]
aws_access_key_id = ...
aws_secret_access_key = ...
```

```
make cloud-aws CREDENTIALS=~/runway-aws-credentials REGION=eu-central-1
```

It prints the account, the region and the user, warns about costs and asks for
the account number. It creates nothing in the account. `DRY_RUN=yes` in front
prints the provider config and changes nothing. It needs the `aws` command.

The key is stored in the Secret `runway-aws` in `crossplane-system`. Delete the
file afterwards. Workloads never see this key: each environment gets an IAM
user of its own.

## 4. Use it

An admin switches the cloud on the Connections page, or with

```
kubectl patch connections default --type merge -p '{"spec":{"cloudBackend":"aws"}}'
```

This is for new environments. Existing ones stay where they are.

## 5. Check that nothing was left behind

Everything Runway creates carries the tag `managed-by=runway`, and its name starts with
`rw-`.

```
aws s3 ls | grep rw-
aws sqs list-queues --queue-name-prefix rw-
aws dynamodb list-tables --query "TableNames[?starts_with(@, 'rw-')]"
aws sns list-topics --query "Topics[?contains(TopicArn, ':rw-')]"
aws iam list-users --path-prefix /runway/
aws iam list-policies --scope Local --path-prefix /runway/
```

## 6. Remove it

1. Switch the cloud back to `mockcloud`.
2. Delete every environment that uses AWS and wait until it is gone.
   `kubectl get buckets.s3.aws.m.upbound.io,queues.sqs.aws.m.upbound.io,tables.dynamodb.aws.m.upbound.io,topics.sns.aws.m.upbound.io -A` must
   show none that uses the provider config `aws`.
3. `kubectl delete clusterproviderconfig.aws.m.upbound.io aws`
4. `kubectl -n crossplane-system delete secret runway-aws`
5. Run the checks of step 5, then delete the IAM user `runway-provider`.

## What was checked, and what was not

See [TESTING.md](TESTING.md) for the results.

- Checked: the resources rendered for `aws` and for `mockcloud` differ only in
  the provider config, the region and the endpoint.
- Checked: the same Compositions with the real AWS provider, against MockCloud.
- Not checked: any call to AWS, the IAM policy above, `make cloud-aws` with a
  real key, the time AWS takes, and what it costs.
