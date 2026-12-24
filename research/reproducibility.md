# Reproducibility

## Synthetic study

```bash
make experiments   # 49,800 conditions, about 1 minute on 10 cores
make analysis      # figures 1-11 and their tables
```

Results are deterministic: traces are generated from seeds, and parallelism does not
affect them. Re-running every configuration on 24 December 2026 gave files
identical, byte for byte, to the committed ones. Each run writes a provenance file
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

Go 1.27.5; Python 3.14 with the versions pinned in `analysis/requirements.txt`.
