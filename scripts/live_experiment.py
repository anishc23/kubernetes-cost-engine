"""Run the live experiment of research/live_protocol.md on a temporary kind cluster.

Writes experiments/results/live/{latency,memory}.csv and environment.json. Takes about
half an hour; needs Docker with at least 4 CPUs. `--pilot` runs a few seconds of each
condition to check the machinery and writes nothing.
"""

from __future__ import annotations

import csv
import json
import pathlib
import random
import subprocess
import sys
import time

ROOT = pathlib.Path(__file__).resolve().parents[1]
OUT = ROOT / "experiments" / "results" / "live"
CLUSTER, CTX, IMAGE = "live-experiment", "kind-live-experiment", "live-experiment:dev"
NODE_CPUS = 2
DEMAND = 400  # millicores: 80 requests/s of 5 ms
RATIOS = [0.5, 0.8, 1.0, 1.1, 1.25, 1.5, 2.0]
MEMORY_LEVELS = [0.8, 0.9, 0.95, 1.0, 1.05, 1.1, 1.25]
REPS = 3

KIND = """kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes: [{role: control-plane}, {role: worker}]
"""


def sh(*args, stdin=None, check=True):
    r = subprocess.run(args, input=stdin, capture_output=True, text=True, cwd=ROOT)
    if check and r.returncode:
        raise SystemExit(f"{' '.join(args)[:200]}\n{r.stdout}\n{r.stderr}")
    return r.stdout.strip()


def kubectl(*args, stdin=None, check=True):
    return sh("kubectl", "--context", CTX, *args, stdin=stdin, check=check)


def pod(name, args, cpu, node="worker", memory=None, labels=None):
    spec = {
        "nodeSelector": {"kubernetes.io/hostname": f"{CLUSTER}-{node}"},
        "tolerations": [{"operator": "Exists"}],
        "terminationGracePeriodSeconds": 0,
        "containers": [{
            "name": "c", "image": IMAGE, "imagePullPolicy": "Never", "args": args,
            "env": [{"name": "GOMAXPROCS", "value": "4"}],
            "resources": {"requests": {"cpu": f"{cpu}m", "memory": memory or "64Mi"}, **({"limits": {"memory": memory}} if memory else {})},
        }],
    }
    if memory:
        spec["restartPolicy"] = "Never"
    return {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": name, "labels": {"app": name, **(labels or {})}}, "spec": spec}


def apply(*objects):
    kubectl("apply", "-f", "-", stdin=json.dumps({"apiVersion": "v1", "kind": "List", "items": list(objects)}))


def resize(name, cpu):
    patch = {"spec": {"containers": [{"name": "c", "resources": {"requests": {"cpu": f"{cpu}m"}}}]}}
    kubectl("patch", "pod", name, "--subresource", "resize", "--patch", json.dumps(patch))
    for _ in range(100):
        got = kubectl("get", "pod", name, "-o", "jsonpath={.status.containerStatuses[0].resources.requests.cpu}")
        if got in (f"{cpu}m", str(cpu // 1000) if cpu % 1000 == 0 else None):
            return
        time.sleep(0.2)
    raise SystemExit(f"{name} was not resized to {cpu}m, it is at {got}")


def setup():
    sh("docker", "build", "-q", "-f", "test/live/Dockerfile", "-t", IMAGE, ".")
    sh("kind", "create", "cluster", "--name", CLUSTER, "--wait", "120s", "--config", "-", stdin=KIND)
    sh("kind", "load", "docker-image", IMAGE, "--name", CLUSTER)
    # Pinned, not limited by quota: under a quota the subject would run on cores the
    # neighbour is not using, and requests would never compete.
    sh("docker", "update", "--cpuset-cpus", f"0-{NODE_CPUS - 1}", f"{CLUSTER}-worker")
    kubectl("taint", "node", f"{CLUSTER}-worker", "experiment=only:NoSchedule")
    apply(pod("subject", ["serve"], DEMAND),
          {"apiVersion": "v1", "kind": "Service", "metadata": {"name": "subject"}, "spec": {"selector": {"app": "subject"}, "ports": [{"port": 8080}]}})
    kubectl("wait", "--for=condition=Ready", "pod/subject", "--timeout=60s")


def load(bursty, seed, seconds, warmup):
    """One run from a fresh pod on the other node; its log is the result."""
    name = f"load-{seed}"
    args = ["load", f"-for={seconds}s", f"-warmup={warmup}s", f"-seed={seed}"] + (["-bursty"] if bursty else [])
    p = pod(name, args, 10, node="control-plane")
    p["spec"]["restartPolicy"] = "Never"
    apply(p)
    for _ in range(int((seconds + warmup + 40) / 0.5)):
        phase = kubectl("get", "pod", name, "-o", "jsonpath={.status.phase}")
        if phase in ("Succeeded", "Failed"):
            break
        time.sleep(0.5)
    log = kubectl("logs", name)
    kubectl("delete", "pod", name, "--wait=false")
    if phase != "Succeeded":
        raise SystemExit(f"{name}: {phase}\n{log}")
    return json.loads(log.splitlines()[-1])


def neighbour(on, subject_cpu):
    present = kubectl("get", "pod", "neighbour", "--ignore-not-found", "-o", "name")
    if not on:
        if present:
            kubectl("delete", "pod", "neighbour", "--wait")
        return
    # Requests on the worker add up to its CPUs; kindnet has 100m of them.
    cpu = NODE_CPUS * 1000 - 100 - subject_cpu
    if present:
        resize("neighbour", cpu)
    else:
        apply(pod("neighbour", ["burn"], cpu))
        kubectl("wait", "--for=condition=Ready", "pod/neighbour", "--timeout=60s")


def latency(seconds, warmup, reps, ratios):
    runs = [(c, r, k) for c in ("steady, contended", "bursty, contended", "steady, idle node") for r in ratios for k in range(reps)]
    random.Random(20261224).shuffle(runs)
    rows = []
    for i, (condition, ratio, rep) in enumerate(runs):
        cpu = round(DEMAND * ratio)
        contended = "contended" in condition
        # Shrink before growing, so that both always fit.
        if contended and kubectl("get", "pod", "neighbour", "--ignore-not-found", "-o", "name"):
            resize("neighbour", 100)
        resize("subject", cpu)
        neighbour(contended, cpu)
        r = load(condition.startswith("bursty"), 1000 + i, seconds, warmup)
        rows.append({"condition": condition, "ratio": ratio, "rep": rep, "order": i, "request_milli": cpu, **r})
        print(f"{i + 1:3}/{len(runs)} {condition:18} x{ratio:<4} p50 {r['p50_ms']:8.1f}  p99 {r['p99_ms']:9.1f} ms  within {100 * r['within_100ms']:5.1f}%  cpu {r['cpu_milli']:4.0f}m", flush=True)
    return rows


def memory(count):
    """Peak working set without a limit that matters, then kills at limits around it."""
    kubectl("delete", "pod", "neighbour", "--ignore-not-found", "--wait")
    apply(pod("probe", ["alloc", "-mib", "200"], 50, memory="1Gi"))
    kubectl("wait", "--for=condition=Ready", "pod/probe", "--timeout=60s")
    time.sleep(4)
    cid = kubectl("get", "pod", "probe", "-o", "jsonpath={.status.containerStatuses[0].containerID}").split("//")[1]
    path = sh("docker", "exec", f"{CLUSTER}-worker", "sh", "-c", f"find /sys/fs/cgroup -type d -name '*{cid}*' | head -1")
    working_set = int(sh("docker", "exec", f"{CLUSTER}-worker", "cat", f"{path}/memory.peak"))
    print(f"working set {working_set / 2**20:.1f} MiB")
    rows = []
    for level in MEMORY_LEVELS:
        limit = round(working_set * level / 2**20)
        names = [f"mem-{int(level * 100)}-{i}" for i in range(count)]
        apply(*[pod(n, ["alloc", "-mib", "200"], 50, memory=f"{limit}Mi") for n in names])
        time.sleep(26)
        killed = 0
        for n in names:
            reason = kubectl("get", "pod", n, "-o", "jsonpath={.status.containerStatuses[0].state.terminated.reason}")
            assert reason in ("OOMKilled", "Completed"), (n, reason)
            killed += reason == "OOMKilled"
        kubectl("delete", "pod", *names, "--wait=false")
        rows.append({"level": level, "limit_mib": limit, "working_set_mib": round(working_set / 2**20, 1), "containers": count, "killed": killed})
        print(rows[-1], flush=True)
    return rows


def write(name, rows):
    with open(OUT / name, "w", newline="") as f:
        w = csv.DictWriter(f, rows[0].keys(), lineterminator="\n")
        w.writeheader()
        w.writerows(rows)


def main():
    pilot = "--pilot" in sys.argv
    try:
        setup()
        if pilot:
            latency(4, 1, 1, [0.5, 1.5])
            return
        OUT.mkdir(parents=True, exist_ok=True)
        lat = latency(20, 3, REPS, RATIOS)
        write("latency.csv", lat)
        write("memory.csv", memory(5))
        node = json.loads(kubectl("get", "node", f"{CLUSTER}-worker", "-o", "json"))["status"]["nodeInfo"]
        (OUT / "environment.json").write_text(json.dumps({
            "kubelet": node["kubeletVersion"], "kernel": node["kernelVersion"], "runtime": node["containerRuntimeVersion"],
            "architecture": node["architecture"], "host": sh("uname", "-srm"), "worker_cpus": NODE_CPUS,
            "demand_milli": DEMAND, "date": time.strftime("%Y-%m-%d"),
        }, indent=2) + "\n")
    finally:
        sh("kind", "delete", "cluster", "--name", CLUSTER, check=False)


if __name__ == "__main__":
    main()
