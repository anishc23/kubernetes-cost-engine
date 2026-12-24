# Reproducibility

```bash
make reproduce
```

re-runs every synthetic experiment, recomputes every trace and live table from the committed
per-service results, compares both with what is published, and checks the headline figures in
the documents against the data. It takes about a minute and also runs in CI.

## Synthetic study

```bash
make experiments   # 49,800 conditions, about 1 minute on 10 cores
make analysis      # figures 1-11 and their tables
```

Results are deterministic: traces are generated from seeds, and parallelism does not
affect them. On arm64, where they were produced, re-running gives identical files. On x86 the
numbers differ from the 14th significant digit on, because the two round multiply-adds
differently; every decision and count is the same. The comparison allows for 1 part in 10^9. Each run writes a provenance file
with the configuration hash, code version and parameters.

## External validation

```bash
make traces-fetch      # 27 GB from Google and Alibaba
make traces            # normalise, evaluate, analyse: about 5 minutes
```

`make traces-analysis` alone regenerates every table, verdict and figure from the
committed per-container results, without downloading anything.

What is checked:

- Google files are verified against the SHA-256 sums Google publishes.
- The Alibaba download is a prefix of a larger file, which no published checksum
  covers. The digest of the prefix used is in
  `experiments/results/traces/alibaba-2018.provenance.json`.
- Provenance files record every input digest, rows read, kept and rejected, and how
  many candidates each selection rule excluded.
- Conformal margins are computed twice, in Go (the code the optimizer runs) and in
  Python. The analysis stops if they disagree.
- The VPA baseline is compared with the upstream module by
  `cd test/vpacompat && go test ./...`.

The raw traces are not redistributed. The per-container results are derived ratios
keyed by the anonymised identifiers of the originals.

## Order of events

The hypotheses and their rejection rules are in
[external_validation_protocol.md](external_validation_protocol.md), and the code
that applies them is in `analysis/scripts/traces.py`. Both were committed before
the study was run. `git log --follow` on either shows it.

## Environment

Go 1.27.5; Python 3.14 with the versions pinned in `analysis/requirements.txt`. The cluster
demo and the live experiment need Docker, kind 0.33, kubectl and Helm. Base images are pinned
by digest.

The live experiment (`make live-experiment`) measures latency and will not give the same
numbers twice, on the same machine or another. Its shape should hold.
