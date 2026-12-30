#!/usr/bin/env bash
# Builds the runway-dev cluster with everything Phase 3 needs. It is safe to
# run again: every step either applies the same thing or does nothing.
set -euo pipefail
cd "$(dirname "$0")/../.."
set -a; . hack/versions.env; set +a

CLUSTER=runway-dev
export PORTAL_PORT=${PORTAL_PORT:-8090} PUBLIC_PORT=${PUBLIC_PORT:-8080} CONSOLE_PORT=${CONSOLE_PORT:-4567}
# A kubeconfig of its own, so your current context is never touched.
export KUBECONFIG=$PWD/.kube/config
mkdir -p .kube
PATH=$PWD/bin:$PATH

step() { printf '\n==> %s\n' "$*"; }
# fill replaces ${NAME} by its value, for the names given only.
fill() { local text; text=$(cat "$1"); shift; for n in "$@"; do text=${text//\$\{$n\}/${!n}}; done; printf '%s\n' "$text"; }

step "kind $KIND_VERSION"
if [ "$(kind version 2>/dev/null | cut -d' ' -f2)" != "$KIND_VERSION" ]; then
  mkdir -p bin
  file=kind-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
  url=https://github.com/kubernetes-sigs/kind/releases/download/$KIND_VERSION/$file
  curl -fsSL -o "bin/$file" "$url"
  (cd bin && curl -fsSL "$url.sha256sum" | sha256sum -c - && mv "$file" kind && chmod +x kind)
fi

step "Cluster $CLUSTER"
if ! kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  fill hack/dev/kind.yaml PORTAL_PORT PUBLIC_PORT CONSOLE_PORT |
    kind create cluster --name "$CLUSTER" --image "$KIND_NODE_IMAGE" --config -
fi
kind export kubeconfig --name "$CLUSTER"
kubectl create namespace runway-system --dry-run=client -o yaml | kubectl apply -f -

step "cert-manager, Envoy Gateway and Crossplane"
kubectl apply --server-side -f "https://github.com/cert-manager/cert-manager/releases/download/$CERT_MANAGER_VERSION/cert-manager.yaml" >/dev/null &
helm upgrade --install envoy-gateway oci://docker.io/envoyproxy/gateway-helm --version "$ENVOY_GATEWAY_VERSION" \
  -n envoy-gateway-system --create-namespace >/dev/null &
# No kind of cloud resource is switched on by default; packages.yaml picks them.
helm upgrade --install crossplane crossplane --repo https://charts.crossplane.io/stable --version "$CROSSPLANE_VERSION" \
  -n crossplane-system --create-namespace --set 'provider.defaultActivations=null' >/dev/null &
for job in $(jobs -p); do wait "$job"; done
kubectl -n envoy-gateway-system rollout status deployment/envoy-gateway --timeout=5m
kubectl apply -f hack/dev/gateway.yaml
kubectl -n crossplane-system rollout status deployment/crossplane --timeout=5m
fill config/crossplane/packages.yaml PROVIDER_AWS_VERSION FUNCTION_GO_TEMPLATING_VERSION FUNCTION_AUTO_READY_VERSION | kubectl apply -f -
kubectl wait --for=condition=Healthy provider.pkg.crossplane.io,function.pkg.crossplane.io --all --timeout=10m
