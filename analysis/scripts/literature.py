"""Run the literature search of research/literature/README.md against OpenAlex.

Writes research/literature/candidates.csv: every hit, before any judgement. Screening
decisions are recorded separately in screened.csv.
"""

import csv
import json
import pathlib
import time
import urllib.error
import urllib.parse
import urllib.request

OUT = pathlib.Path(__file__).resolve().parents[2] / "research" / "literature" / "candidates.csv"
# Each query is matched against titles and abstracts.
QUERIES = {
    "vertical autoscaling": '("vertical autoscaling" OR "vertical scaling" OR "vertical elasticity" OR "vertical pod autoscaler") AND (container OR kubernetes OR cloud)',
    "right-sizing": '("right-sizing" OR rightsizing) AND (container OR kubernetes OR "virtual machine" OR cloud)',
    "overcommitment": '(overcommitment OR oversubscription) AND (datacenter OR cloud OR cluster) AND (usage OR prediction)',
    "requests and usage": '("resource request" OR "resource requests" OR "resource limits") AND (kubernetes OR container OR cluster) AND (usage OR utilization)',
    "calibrated provisioning": '("conformal prediction" OR "prediction interval" OR "quantile regression") AND (autoscaling OR "resource provisioning" OR "cloud workload")',
    "censored demand": '("censored" OR "latent demand") AND (cloud OR datacenter OR container) AND (demand OR usage) AND resource',
}
FIELDS = "id,doi,title,publication_year,primary_location,authorships,cited_by_count,type"


def search(expression, pages=2):
    for page in range(1, pages + 1):
        params = {"filter": f"title_and_abstract.search:{expression},from_publication_date:2010-01-01,language:en",
                  "sort": "cited_by_count:desc", "per-page": 100, "page": page, "select": FIELDS}
        url = "https://api.openalex.org/works?" + urllib.parse.urlencode(params)
        for attempt in range(12):
            try:
                with urllib.request.urlopen(urllib.request.Request(url, headers={"User-Agent": "literature-search"}), timeout=30) as f:
                    d = json.load(f)
                break
            except urllib.error.HTTPError as e:
                # Anonymous search is throttled; the server says for how long.
                time.sleep(int(e.headers.get("Retry-After") or 30) + 1)
            except OSError:
                time.sleep(5)
        else:
            raise SystemExit(f"OpenAlex did not answer: {url}")
        yield d["meta"]["count"], d["results"]
        if page * 100 >= d["meta"]["count"]:
            return


def main():
    rows, totals = {}, {}
    for name, q in QUERIES.items():
        for count, results in search(q):
            totals[name] = count
            for w in results:
                r = rows.setdefault(w["id"].rsplit("/", 1)[1], {
                    "openalex": w["id"].rsplit("/", 1)[1], "doi": (w["doi"] or "").removeprefix("https://doi.org/"),
                    "year": w["publication_year"], "title": " ".join((w["title"] or "").split()),
                    "first_author": (w["authorships"] or [{"author": {"display_name": ""}}])[0]["author"]["display_name"],
                    "venue": ((w["primary_location"] or {}).get("source") or {}).get("display_name", ""),
                    "cited_by": w["cited_by_count"], "queries": []})
                r["queries"].append(name)
    with open(OUT, "w", newline="") as f:
        w = csv.DictWriter(f, ["openalex", "doi", "year", "title", "first_author", "venue", "cited_by", "queries"], lineterminator="\n")
        w.writeheader()
        for r in sorted(rows.values(), key=lambda r: (-r["cited_by"], r["openalex"])):
            w.writerow({**r, "queries": "; ".join(r["queries"])})
    print(totals, len(rows), "distinct")


if __name__ == "__main__":
    main()
