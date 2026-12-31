#!/usr/bin/env bash
# Connects the runway-dev cluster to a real AWS account. It creates nothing in
# the account. New environments use AWS only after an admin switches the cloud
# on the Connections page. See docs/aws.md.
#
#   make cloud-aws CREDENTIALS=~/runway-aws-credentials REGION=eu-central-1
#
# CREDENTIALS is a file in the format of ~/.aws/credentials with a [default]
# profile. It has to be named: your own AWS setup is never read by itself.
# DRY_RUN=yes prints the provider config and changes nothing.
set -euo pipefail
cd "$(dirname "$0")/../.."
REGION=${REGION:-us-east-1}
if [ -z "${CREDENTIALS:-}" ] || [ ! -r "$CREDENTIALS" ]; then
  echo "Usage: make cloud-aws CREDENTIALS=file [REGION=us-east-1]" >&2
  exit 2
fi
command -v aws >/dev/null || { echo "This needs the AWS command line tool, to find out whose account it is." >&2; exit 2; }

# Only the file that was named counts, whatever else is set up here.
ask() {
  env -u AWS_ACCESS_KEY_ID -u AWS_SECRET_ACCESS_KEY -u AWS_SESSION_TOKEN -u AWS_PROFILE \
    AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE="$CREDENTIALS" AWS_REGION="$REGION" \
    aws sts get-caller-identity --output text --query "$1"
}
ACCOUNT=$(ask Account)
ARN=$(ask Arn)
case $ARN in
*:user/*) PROBE_USER=${ARN##*/} ;;
*) echo "Use the access key of an IAM user. $ARN is not one, and its key would expire." >&2; exit 2 ;;
esac

cat <<TEXT
Account  $ACCOUNT
Region   $REGION
User     $PROBE_USER

This connects Runway to a real AWS account. Buckets, queues and requests cost
money once environments use them. Runway deletes what it creates, but only
while this cluster runs: deleting the cluster first leaves things behind.
TEXT

config() {
  cat <<YAML
apiVersion: aws.m.upbound.io/v1beta1
kind: ClusterProviderConfig
metadata:
  name: aws
  annotations:
    runway.pranjalbareth.github.io/region: $REGION
    runway.pranjalbareth.github.io/probe-user: $PROBE_USER
spec:
  credentials:
    source: Secret
    secretRef: {name: runway-aws, namespace: crossplane-system, key: credentials}
YAML
}
if [ "${DRY_RUN:-}" = yes ]; then config; exit 0; fi

read -r -p "Type the account number to connect it: " answer
[ "$answer" = "$ACCOUNT" ] || { echo "Nothing was changed."; exit 1; }

export KUBECONFIG=$PWD/.kube/config
PATH=$PWD/bin:$PATH
kubectl -n crossplane-system create secret generic runway-aws --from-file=credentials="$CREDENTIALS" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null
# This program keeps the config from being deleted while something uses it.
kubectl patch deploymentruntimeconfig runway-provider-family --type merge -p '{"spec":{"deploymentTemplate":{"spec":{"replicas":1}}}}'
config | kubectl apply -f -
echo
echo "Connected. New environments still use what is chosen on the Connections page."
