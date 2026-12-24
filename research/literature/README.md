# Literature search

How the papers in [related_work.md](../related_work.md) were found, so that the search can
be repeated and its gaps seen.

**Question.** What published work sizes container or VM resources from past usage, or
evaluates such sizing?

**Source.** [OpenAlex](https://openalex.org), title and abstract, English, from 2010,
searched on 24 December 2026 by `analysis/scripts/literature.py`, which contains the six
queries.

| Step | Papers |
|---|---:|
| Distinct results, at most the 200 most cited per query ([candidates.csv](candidates.csv)) | 652 |
| Title names both the topic and a computing system, in a systems, cloud or performance venue or on arXiv | 36 |
| Dropped by that filter but published at SOSP, OSDI, EuroSys, SoCC, SIGMETRICS, USENIX ATC, ASPLOS or Middleware | 10 |
| Of these 46, read by title and abstract and found to be about sizing from usage or its evaluation ([screened.csv](screened.csv)) | 12 |

The twelve join works known beforehand or found through Crossref, Semantic Scholar
and arXiv: Resource Central, the trace studies, the two 2026 preprints and the
statistical references.

**What this search can miss**

- Two queries had more than 200 results, "right-sizing" about 5,000, mostly from other
  fields. Ranking by citations favours older papers.
- The second step is a keyword filter. It dropped Autopilot,
  the most relevant paper of all, whose title names no computing system, and a study of
  learned usage forecasts that bears directly on this project. That is why its rejects from
  the core venues were read as well. Its rejects from other venues were not.
- One person screened, from abstracts. No paper was followed through its references.
- Work inside companies is mostly unpublished.

It is a documented search, not a systematic review in the formal sense, which needs at
least two independent reviewers.
