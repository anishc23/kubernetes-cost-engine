#!/usr/bin/env bash
# Measure the optimizer's queries against a real Prometheus holding 7 days of
# one-minute data for 100 workloads of 3 pods. Needs Docker. About 2 minutes.
set -euo pipefail
IMAGE="${PROMETHEUS_IMAGE:-prom/prometheus:v3.7.3}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="$(mktemp -d)"
NAME=cost-optimizer-prombench
trap 'docker rm -f $NAME >/dev/null 2>&1 || true; rm -rf "$WORK"' EXIT

cd "$ROOT"
go build -o "$WORK/prombench" ./test/prombench
end=$(($(date +%s) / 60 * 60))
"$WORK/prombench" generate >"$WORK/data.om"
mkdir -p "$WORK/tsdb" && chmod 777 "$WORK/tsdb"
docker run --rm -v "$WORK:/work" --entrypoint promtool "$IMAGE" \
  tsdb create-blocks-from openmetrics --max-block-duration=168h /work/data.om /work/tsdb >/dev/null
docker run -d --name $NAME --cpus=4 -p 19090:9090 -v "$WORK/tsdb:/prometheus" "$IMAGE" \
  --config.file=/etc/prometheus/prometheus.yml --storage.tsdb.path=/prometheus \
  --storage.tsdb.retention.time=30d >/dev/null
for _ in $(seq 60); do curl -fs localhost:19090/-/ready >/dev/null 2>&1 && break; sleep 1; done
"$WORK/prombench" run -url http://localhost:19090 -end "$end"
