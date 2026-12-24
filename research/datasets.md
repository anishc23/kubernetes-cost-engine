# Datasets

Which public traces were considered, which were used, and what each can and cannot
show. The first question for each was whether it records usage *and* requests, for
CPU *and* memory, over enough days to fit on some and evaluate on others.

## Selection

| Dataset | CPU | Memory | Request | Span | Step | Outcome |
|---|---|---|---|---|---|---|
| [Google ClusterData 2011-2](https://github.com/google/cluster-data) | mean and max per period | mean and max | yes | 29 days | 5 min | **Used** (14 days) |
| [Alibaba cluster-trace-v2018](https://github.com/alibaba/clusterdata) | yes | yes | yes | 8 days | 10 s | **Used** (sampled) |
| Google ClusterData 2019 | yes | yes | yes | 31 days | 5 min | Not used: distributed through BigQuery, which needs a billing account to query at this size |
| Alibaba microservices 2021 | yes | yes | no, percentages only | 12 hours | 60 s | Not used: too short to hold out a day |
| Alibaba microservices 2022 | normalised | normalised | no | 13 days | 60 s | Not used: min-max normalisation removes the relation to the request |
| Azure VM traces 2017/2019 | yes | no | VM size | 30 days | 5 min | Not used: no memory usage |

| | Population | Workload identity | Demand recoverable? | Licence |
|---|---|---|---|---|
| Google 2011 | 12,500 machines, 133,000 tasks running at the start | job and task | mostly: usage may exceed the request | CC-BY 4.0 |
| Alibaba 2018 | 4,000 machines, 71,000 containers | application and container | not where usage touched the limit | research and study |
| Google 2019 | eight cells | job and task | as 2011 | CC-BY 4.0 |
| Alibaba microservices | 28,000 services (2022) | service and container | no, absolute size is missing | research and study |
| Azure VMs | 2.7 million VMs (2019) | VM and deployment | CPU only | CC-BY 4.0 |

No public trace of a production Kubernetes cluster with requests, both resources and
several days of history was found.

The two that were used complement each other on the property that matters most
here:

- **Google:** Borg let tasks exceed their request, so usage above it is visible and
  failures are observed directly.
- **Alibaba:** usage stops at 100% of the container's size. Whatever a container
  wanted beyond that is unknown.

## Google ClusterData 2011-2

One Borg cell of about 12,500 machines, May 2011. CC-BY 4.0. Values are fractions of
the largest machine.

**Used:** the first 242 of 500 usage files, which cover 14 days, and the matching
task events. All were verified against Google's checksums.

**Selection:** tasks already running at the start, with a constant non-zero request,
observed in at least 95% of 5-minute periods for 14 days. Up to four per job were
kept, chosen by a hash of the identifier. One per job enters the main analysis.

**Limitations**

- It is from 2011. Hardware, software and habits have changed. It was chosen because
  usage can exceed requests and because it is freely downloadable.
- Requiring 14 days of life selects long-running services and excludes batch work.
  That matches what right-sizing tools act on, but the results say nothing about
  short jobs.
- "Canonical memory usage" excludes most page cache and is close to, not the same
  as, the working set Kubernetes uses.
- Tasks could exceed their memory request on a machine with room to spare. A
  "failure" here means the request was exceeded, not that a kill was recorded.

## Alibaba cluster-trace-v2018

About 4,000 machines, 8 days in 2018, long-running containers. Released for research
and study.

**Used:** the container metadata and the first 5 GB of the 29 GB usage file. The file
turned out to be a series of passes over all containers, each pass holding a small
sample of every container's rows. A prefix is therefore a sparser sample of every
container, not a complete record of a few.

**Selection:** as for Google, over 8 days, with the added requirement that request
equals limit. Usage is given as a percentage and the schema does not say of which.

**Limitations**

- **Memory usage is censored for much of the population.** 42% of the applications
  touched their limit while being fitted and 38% while being evaluated. Over 90% of latency-critical applications in this trace are Java (Guo et
  al., IWQoS 2019), and a Java heap tends to fill what it is given. High usage is
  therefore weak evidence of need, in either direction.
- Percentages are whole numbers, so nothing finer than 1% of a request is visible.
- About five of each 5-minute period's thirty samples are present. Peaks are
  underestimated, and more so than in Google's data.
- Machine memory is not published in bytes, so only ratios are meaningful.

## From raw rows to study population

| | Google | Alibaba |
|---|---:|---:|
| Usage rows read | 686,171,393 | 738,104,825 |
| Malformed or out of range | 0 | 13 |
| Excluded: no request | 478 | 2 |
| Excluded: request changed | 2,211 | 0 |
| Excluded: request differs from limit | 0 | 6,569 |
| Not followed: beyond four per job or app | 134,010 | 45,747 |
| Excluded: observed in <95% of periods | 2,648 | 13,585 |
| Containers kept | 4,992 | 5,573 |
| **Independent services (jobs or apps)** | **2,558** | **4,146** |

## What neither trace offers

Latency, errors, OOM kills linked to containers, or demand. No result here is a
statement about user-visible performance.
