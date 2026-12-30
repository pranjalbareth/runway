#!/usr/bin/env bash
# Deletes the runway-dev cluster. Everything is in it, MockCloud's buckets too.
set -euo pipefail
cd "$(dirname "$0")/../.."
export KUBECONFIG=$PWD/.kube/config
PATH=$PWD/bin:$PATH
if ! kind get clusters 2>/dev/null | grep -qx runway-dev; then
  echo "There is no runway-dev cluster."
  exit 0
fi
# Real AWS is different: what is there costs money after the cluster is gone.
left=$(kubectl get buckets.s3.aws.m.upbound.io,queues.sqs.aws.m.upbound.io,users.iam.aws.m.upbound.io -A \
  -o jsonpath='{range .items[?(@.spec.providerConfigRef.name=="aws")]}{.metadata.namespace}{"\n"}{end}' 2>/dev/null | grep '^env-' | sort -u || true)
if [ -n "$left" ] && [ "${FORCE:-}" != yes ]; then
  echo "These environments still have resources in your AWS account:"
  echo "$left" | sed 's/^env-/  /'
  echo "Delete them first (kubectl runway delete NAME), or run again with FORCE=yes to leave them behind."
  exit 1
fi
kind delete cluster --name runway-dev
