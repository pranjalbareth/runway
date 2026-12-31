#!/usr/bin/env bash
# Shows that MockCloud and AWS get the same resources. It renders the
# cloud Compositions once for each, with Crossplane's own command line tool,
# and compares the results. No cluster and no cloud is involved: Docker runs
# the Composition functions, and nothing is created.
#
# It fails if anything differs besides the provider config, the region and the
# endpoint.
set -euo pipefail
cd "$(dirname "$0")/../.."
set -a; . hack/versions.env; set +a
PATH=$PWD/bin:$PATH
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT

if [ "$(crossplane version --client 2>/dev/null | grep -o 'v[0-9.]*' | head -1)" != "$CROSSPLANE_CLI_VERSION" ]; then
  url=https://cli.crossplane.io/stable/$CROSSPLANE_CLI_VERSION/bin/$(uname -s | tr '[:upper:]' '[:lower:]')_$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')/crossplane
  curl -fsSL -o bin/crossplane "$url"
  echo "$(curl -fsSL "$url.sha256" | cut -d' ' -f1)  bin/crossplane" | sha256sum -c -
  chmod +x bin/crossplane
fi

cat > "$work/functions.yaml" <<YAML
apiVersion: pkg.crossplane.io/v1
kind: Function
metadata: {name: function-go-templating}
spec: {package: "xpkg.crossplane.io/crossplane-contrib/function-go-templating:$FUNCTION_GO_TEMPLATING_VERSION"}
---
apiVersion: pkg.crossplane.io/v1
kind: Function
metadata: {name: function-auto-ready}
spec: {package: "xpkg.crossplane.io/crossplane-contrib/function-auto-ready:$FUNCTION_AUTO_READY_VERSION"}
YAML
# One Composition per file, as the tool wants it.
awk -v dir="$work" '/^---$/{n++; next} {print > (dir "/composition-" n+0 ".yaml")}' config/crossplane/compositions.yaml

render() { # backend region endpoint
  for kind in Bucket Queue Table Topic CloudAccess; do
    name=$(tr '[:upper:]' '[:lower:]' <<<"$kind")
    cat > "$work/xr.yaml" <<YAML
apiVersion: addons.runway.pranjalbareth.github.io/v1alpha1
kind: $kind
metadata: {name: $name, namespace: env-demo}
spec:
  backend: $1
  region: $2
  cloudName: rw-demo-0123456789
  tags: {environment: demo}
$(if [ "$kind" = CloudAccess ]; then for part in bucket queue table topic; do echo "  $part: true"; done; [ -z "$3" ] || echo "  endpointURL: $3"; fi)
$([ "$kind" != Topic ] || printf '  toQueue: true\n  queueARN: arn:queue\n  queueURL: https://queue\n')
YAML
    # What the cloud would have answered, so that the second half of each
    # Composition is rendered too.
    cat > "$work/observed.yaml" <<YAML
apiVersion: sqs.aws.m.upbound.io/v1beta1
kind: Queue
metadata: {name: dead-letter, namespace: env-demo, annotations: {crossplane.io/composition-resource-name: dead-letter}}
status: {atProvider: {arn: "arn:dead", url: "https://dead"}}
---
apiVersion: sqs.aws.m.upbound.io/v1beta1
kind: Queue
metadata: {name: queue, namespace: env-demo, annotations: {crossplane.io/composition-resource-name: queue}}
status: {atProvider: {arn: "arn:queue", url: "https://queue"}}
YAML
    [ "$kind" != Table ] || cat > "$work/observed.yaml" <<YAML
apiVersion: dynamodb.aws.m.upbound.io/v1beta1
kind: Table
metadata: {name: table, namespace: env-demo, annotations: {crossplane.io/composition-resource-name: table}}
status: {atProvider: {arn: "arn:table"}}
YAML
    [ "$kind" != Topic ] || cat > "$work/observed.yaml" <<YAML
apiVersion: sns.aws.m.upbound.io/v1beta1
kind: Topic
metadata: {name: topic, namespace: env-demo, annotations: {crossplane.io/composition-resource-name: topic}}
status: {atProvider: {arn: "arn:topic"}}
---
apiVersion: sns.aws.m.upbound.io/v1beta1
kind: TopicSubscription
metadata: {name: topic, namespace: env-demo, annotations: {crossplane.io/composition-resource-name: subscription}}
status: {atProvider: {arn: "arn:topic:1"}}
YAML
    extra=(); [ "$kind" = Bucket ] || [ "$kind" = CloudAccess ] || extra=(--observed-resources "$work/observed.yaml")
    crossplane render --crossplane-version="v$CROSSPLANE_VERSION" --timeout=10m "$work/xr.yaml" "$(grep -l "^  name: $name\$" "$work"/composition-*.yaml)" "$work/functions.yaml" "${extra[@]}"
  done
}
render mockcloud us-east-1 http://mockcloud.mockcloud-system.svc.cluster.local:4566 > "$work/mockcloud"
render aws eu-central-1 "" > "$work/aws"
for f in mockcloud aws; do echo "$f: $(grep -c '^kind:' "$work/$f") resources"; done
diff "$work/mockcloud" "$work/aws" > "$work/diff" || true
cat "$work/diff"

unexpected=$(grep '^[<>]' "$work/diff" | grep -vE '(name|backend): (mockcloud|aws)$|region: |us-east-1|eu-central-1|endpointURL: ' || true)
if [ -n "$unexpected" ]; then
  echo "These differences are not expected:"; echo "$unexpected"; exit 1
fi
echo "Only the provider config, the region and the endpoint differ."
