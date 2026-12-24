#!/usr/bin/env bash
# Download the public production traces used by the external-validation study.
#
#   scripts/fetch-traces.sh google     # ~22 GB: 14 days of Google ClusterData 2011-2
#   scripts/fetch-traces.sh alibaba    # ~5 GB:  prefix of Alibaba cluster-trace-v2018
#
# Only the amount the study uses is fetched, not the full releases (41 GB and
# 29 GB). What the partial downloads mean statistically is documented in
# research/datasets.md. Re-running resumes: complete files are skipped.
#
# Licences: Google ClusterData is CC-BY 4.0. The Alibaba trace is released for
# research and study purposes. Neither is redistributed by this repository.
set -euo pipefail

DATA_DIR="${DATA_DIR:-data/raw}"
JOBS="${JOBS:-8}"
# 242 parts x ~83.4 minutes is 14 days.
GOOGLE_PARTS="${GOOGLE_PARTS:-242}"
# Each ~0.49 GB of the Alibaba file is one pass over every container holding a
# random ~1/60 of its rows, so the prefix length sets the sampling rate.
ALIBABA_CHUNKS="${ALIBABA_CHUNKS:-80}"
CHUNK=$((64 * 1024 * 1024))

G=https://storage.googleapis.com/clusterdata-2011-2
A=http://aliopentrace.oss-cn-beijing.aliyuncs.com/v2018Traces

fetch() { # url dest
  [ -s "$2" ] && return 0
  curl -fsS --speed-limit 100000 --speed-time 20 --retry 20 --retry-delay 2 --retry-all-errors -o "$2.tmp" "$1" && mv "$2.tmp" "$2"
}
fetch_range() { # url dest index
  local lo=$(($3 * CHUNK)); local hi=$((lo + CHUNK - 1))
  [ -s "$2" ] && [ "$(wc -c <"$2" | tr -d ' ')" = "$CHUNK" ] && return 0
  curl -fsS --speed-limit 100000 --speed-time 20 --retry 20 --retry-delay 2 --retry-all-errors -r "$lo-$hi" -o "$2.tmp" "$1" && mv "$2.tmp" "$2"
}
export -f fetch fetch_range; export CHUNK

google() {
  local d="$DATA_DIR/google-2011"; mkdir -p "$d/task_usage" "$d/task_events" "$d/machine_events"
  fetch "$G/SHA256SUM" "$d/SHA256SUM"
  fetch "$G/machine_events/part-00000-of-00001.csv.gz" "$d/machine_events/part-00000-of-00001.csv.gz"
  for t in task_events task_usage; do
    seq 0 $((GOOGLE_PARTS - 1)) | xargs -P "$JOBS" -I{} bash -c \
      'f=$(printf "part-%05d-of-00500.csv.gz" {}); fetch "'"$G/$t"'/$f" "'"$d/$t"'/$f"'
  done
  echo "verifying against Google's published SHA256SUM"
  (cd "$d" && find task_usage task_events machine_events -name '*.gz' | sort >.have &&
    awk 'NR==FNR{h[$1]=1;next} {f=$2; sub(/^\*/,"",f); if (f in h) print $1"  "f}' .have SHA256SUM >.sums &&
    [ "$(wc -l <.have)" -eq "$(wc -l <.sums)" ] &&
    xargs -P "$JOBS" -L 1 sh -c 'echo "$0  $1" | shasum -a 256 -c - >/dev/null || { echo "BAD $1"; exit 255; }' <.sums)
  echo "google: verified"
}

alibaba() {
  local d="$DATA_DIR/alibaba-2018"; mkdir -p "$d/chunks"
  fetch "$A/container_meta.tar.gz" "$d/container_meta.tar.gz"
  echo "febd75e693d1f208a8941395e7faa7e466e50d21c256eff12a815b7e2fa2053f  $d/container_meta.tar.gz" | shasum -a 256 -c -
  seq 0 $((ALIBABA_CHUNKS - 1)) | xargs -P "$JOBS" -I{} bash -c \
    'fetch_range "'"$A/container_usage.tar.gz"'" "'"$d"'/chunks/$(printf %04d {})" {}'
  # A prefix cannot be checked against the published whole-file checksum, so its
  # own digest is recorded for comparison between runs.
  cat "$d"/chunks/* | shasum -a 256 | tee "$d/container_usage.prefix.sha256"
}

case "${1:-}" in
  google | alibaba) "$1" ;;
  *) echo "usage: $0 google|alibaba" >&2; exit 2 ;;
esac
