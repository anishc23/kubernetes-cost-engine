#!/usr/bin/env bash
# Install a second release with namespace-scoped RBAC next to an existing one and check
# that it can do its job inside its namespace and nothing outside it.
# Expects the cluster from scripts/kind-up.sh and an optimizer image loaded into it.
set -euo pipefail
IMAGE="${IMAGE:?set IMAGE}" TAG="${TAG:?set TAG}"
NS=cost-optimizer-scoped
SA="system:serviceaccount:$NS:scoped-k8s-cost-optimizer"

helm upgrade --install scoped helm/k8s-cost-optimizer -n $NS --create-namespace \
  --set image.repository="$IMAGE" --set image.tag="$TAG" \
  --set rbac.scope=namespace --set 'kubernetes.namespaces={demo}' \
  --set prometheus.address=http://prometheus.monitoring.svc.cluster.local:9090 \
  --set analysis.interval=20s --wait --timeout 3m # --wait means /readyz answered 200

expect() { # verdict, then arguments for can-i
  local want=$1 got; shift
  got=$(kubectl auth can-i "$@" --as="$SA" 2>/dev/null || true)
  [ "$got" = "$want" ] || { echo "FAIL: can-i $* is '$got', want '$want'"; exit 1; }
  echo "ok: $* -> $got"
}
expect yes list pods -n demo
expect no list pods -n monitoring
expect no list namespaces
expect no patch deployments -n demo
expect no get secrets -n demo

found=$(kubectl get --raw "/api/v1/namespaces/$NS/services/scoped-k8s-cost-optimizer:8080/proxy/api/v1/workloads")
grep -q '"stable-cpu"' <<<"$found" || { echo "FAIL: demo workloads not found: $found"; exit 1; }
if kubectl -n $NS logs deploy/scoped-k8s-cost-optimizer | grep -i forbidden; then
  echo "FAIL: the optimizer asked for something it may not have"; exit 1
fi
echo "ok: namespace-scoped install works"
helm uninstall scoped -n $NS >/dev/null
