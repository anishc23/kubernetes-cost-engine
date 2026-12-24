"""Refresh internal/cost/prices.json from the providers' public price feeds.

Azure: the Retail Prices API. AWS: the feed behind its on-demand pricing page. Neither
needs an account. Google publishes no equivalent, so its entries are kept as they are,
with the date they were captured. Prices are on-demand, Linux, in USD.
"""

import datetime
import gzip
import json
import pathlib
import urllib.parse
import urllib.request

OUT = pathlib.Path(__file__).resolve().parents[1] / "internal" / "cost" / "prices.json"
# Name: vCPU, GiB. The first region of each provider is its default.
AWS = {"m5.large": (2, 8), "m5.xlarge": (4, 16), "m5.2xlarge": (8, 32), "c5.2xlarge": (8, 16), "r5.2xlarge": (8, 64)}
AWS_REGIONS = {"us-east-1": "US East (N. Virginia)", "us-west-2": "US West (Oregon)", "eu-west-1": "EU (Ireland)",
               "eu-central-1": "EU (Frankfurt)", "eu-central-2": "EU (Zurich)", "ap-south-1": "Asia Pacific (Mumbai)"}
AZURE = {"Standard_D4s_v5": (4, 16), "Standard_D8s_v5": (8, 32), "Standard_E8s_v5": (8, 64)}
AZURE_REGIONS = ["eastus", "westeurope", "germanywestcentral", "switzerlandnorth", "centralindia"]


def get(url):
    request = urllib.request.Request(url, headers={"User-Agent": "k8s-cost-optimizer price update"})
    with urllib.request.urlopen(request, timeout=30) as f:
        body = f.read()
    return json.loads(gzip.decompress(body) if body[:2] == b"\x1f\x8b" else body)


def aws(today):
    for region, location in AWS_REGIONS.items():
        feed = get("https://b0.p.awsstatic.com/pricing/2.0/meteredUnitMaps/ec2/USD/current/ec2-ondemand-without-sec-sel/"
                   f"{urllib.parse.quote(location)}/Linux/index.json")
        prices = {v["Instance Type"]: float(v["price"]) for v in next(iter(feed["regions"].values())).values()}
        for name, (vcpu, gib) in AWS.items():
            if name in prices:  # not every type is offered everywhere
                yield {"name": name, "vcpu": vcpu, "memory_gib": gib, "hourly_usd": prices[name], "provider": "aws",
                       "region": region, "source": f"AWS on-demand price feed, captured {today}"}


def azure(today):
    for region in AZURE_REGIONS:
        for name, (vcpu, gib) in AZURE.items():
            query = f"serviceName eq 'Virtual Machines' and armSkuName eq '{name}' and priceType eq 'Consumption' and armRegionName eq '{region}'"
            items = get("https://prices.azure.com/api/retail/prices?$filter=" + urllib.parse.quote(query))["Items"]
            linux = [i["retailPrice"] for i in items if "Windows" not in i["productName"] and not {"Spot", "Low"} & set(i["meterName"].split())]
            if len(set(linux)) == 1:
                yield {"name": name, "vcpu": vcpu, "memory_gib": gib, "hourly_usd": linux[0], "provider": "azure",
                       "region": region, "source": f"Azure Retail Prices API, captured {today}"}


def main():
    today = datetime.date.today().isoformat()
    kept = [p for p in json.loads(OUT.read_text()) if p["provider"] == "gcp"] if OUT.exists() else []
    prices = [*aws(today), *kept, *azure(today)]
    OUT.write_text("[\n" + ",\n".join("  " + json.dumps(p) for p in prices) + "\n]\n")
    print(f"{len(prices)} prices in {OUT.name}")


if __name__ == "__main__":
    main()
