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
# load brings an image into the cluster, unless this tag is there already. Every
# tag here names one build and is never reused.
load() {
  docker exec "$CLUSTER-control-plane" crictl inspecti -q "docker.io/library/$1" >/dev/null 2>&1 || kind load docker-image "$1" --name "$CLUSTER"
}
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

# Before the cluster, because both need a lot of memory.
step "Images of Runway and of MockCloud ${MOCKCLOUD_COMMIT:0:12}"
docker build -q --provenance=false -t runway:dev . >/dev/null
# The tag is the image's own ID, so a new build is always rolled out and an
# unchanged one never restarts anything.
RUNWAY_TAG=$(docker image inspect runway:dev --format '{{.Id}}' | cut -c8-19)
docker tag runway:dev "runway:$RUNWAY_TAG"
# Dockerfile.node, because the small image has no Node to run Lambda functions.
export MOCKCLOUD_TAG=${MOCKCLOUD_COMMIT:0:12}-node
if ! docker image inspect "mockcloud:$MOCKCLOUD_TAG" >/dev/null 2>&1; then
  # A checkout next to this one is used if it has the commit; otherwise GitHub.
  if git -C "${MOCKCLOUD_DIR:-../mockcloud-runway}" cat-file -e "$MOCKCLOUD_COMMIT" 2>/dev/null; then
    git -C "${MOCKCLOUD_DIR:-../mockcloud-runway}" archive "$MOCKCLOUD_COMMIT" | docker build -q -f Dockerfile.node -t "mockcloud:$MOCKCLOUD_TAG" -
  else
    docker build -q -f Dockerfile.node -t "mockcloud:$MOCKCLOUD_TAG" "$MOCKCLOUD_REPO.git#$MOCKCLOUD_COMMIT"
  fi
fi

step "Cluster $CLUSTER"
if ! kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  fill hack/dev/kind.yaml PORTAL_PORT PUBLIC_PORT CONSOLE_PORT |
    kind create cluster --name "$CLUSTER" --image "$KIND_NODE_IMAGE" --config -
fi
docker start "$CLUSTER-control-plane" >/dev/null # it stays off after a reboot
kind export kubeconfig --name "$CLUSTER"
# Only where the disk reads far ahead, which is WSL2. See the script.
if [ "$(docker exec "$CLUSTER-control-plane" sh -c 'cat /sys/block/sd*/queue/read_ahead_kb 2>/dev/null | sort -n | tail -1')" -gt 1024 ] 2>/dev/null; then
  docker exec -i "$CLUSTER-control-plane" bash -s < hack/dev/slow-disk.sh
fi
until kubectl get --raw /readyz >/dev/null 2>&1; do sleep 1; done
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
export PROVIDER_FAMILY_REPLICAS=0
# Keep the program that protects provider configs running if AWS is connected.
if kubectl get clusterproviderconfig.aws.m.upbound.io aws >/dev/null 2>&1; then PROVIDER_FAMILY_REPLICAS=1; fi
fill config/crossplane/packages.yaml PROVIDER_AWS_VERSION PROVIDER_FAMILY_REPLICAS FUNCTION_GO_TEMPLATING_VERSION FUNCTION_AUTO_READY_VERSION | kubectl apply -f -
kubectl apply -f config/crossplane/rbac.yaml -f config/crossplane/definitions.yaml -f config/crossplane/compositions.yaml

step "MockCloud"
load "mockcloud:$MOCKCLOUD_TAG"
fill hack/dev/mockcloud.yaml MOCKCLOUD_TAG CONSOLE_PORT | kubectl apply -f -

step "Runway"
load "runway:$RUNWAY_TAG"
make -s kustomize
kubectl -n cert-manager rollout status deployment/cert-manager-webhook --timeout=5m
# Whatever name is there: "make deploy" and "make test-e2e" write their own. Only
# in Deployments: the templates below them name images too.
runway=$(bin/kustomize build hack/dev/runway | sed "/^kind: Deployment/,/^---/s#image: ..*#image: runway:$RUNWAY_TAG#")
runway=${runway//'${PUBLIC_PORT}'/$PUBLIC_PORT}
# The templates need Runway's webhook, which needs a moment. Everything else is
# applied on the first try, so this only repeats the end.
for attempt in $(seq 30); do
  if kubectl apply -f - <<<"$runway" >.kube/apply.log 2>&1; then break; fi
  [ "$attempt" = 30 ] && { cat .kube/apply.log; exit 1; }
  sleep 4
done
kubectl -n runway-system rollout status deployment/runway-controller-manager --timeout=5m
kubectl -n runway-system rollout status deployment/runway-portal-server --timeout=5m

step "Waiting for Crossplane's packages (the first time this downloads about 1 GB)"
kubectl wait --for=condition=Healthy provider.pkg.crossplane.io,function.pkg.crossplane.io --all --timeout=20m
# The provider's APIs exist only now, so this comes last.
for attempt in $(seq 30); do
  kubectl apply -f config/crossplane/mockcloud-config.yaml && break
  sleep 4
done
kubectl wait --for=condition=Established xrd --all --timeout=2m >/dev/null

cat <<DONE

Ready.
  Portal             http://localhost:$PORTAL_PORT
  Public URLs        http://<environment>.runway.localhost:$PUBLIC_PORT
  MockCloud console  http://localhost:$CONSOLE_PORT

To use kubectl with this cluster:  export KUBECONFIG=$PWD/.kube/config
MockCloud needs up to a minute more before it shows as connected.
DONE
