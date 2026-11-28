# Findings

A finding is one result of a rule. It tells you what the tool saw, why it may matter, and what to do next. Each claim links to the records that make it.

![A finding](../assets/screens/finding-light.png#only-light)
![A finding](../assets/screens/finding-dark.png#only-dark)

## Rules

A rule is a deterministic function. The same data and the same settings always give the same findings, on any day. The tool runs all enabled rules after each import, each deletion, each fetch that imports data, and each change of the rule settings. Run them yourself with `ccd analyze` or **Run analysis again**.

### Anomaly rules

Anomaly rules find cost increases. They use effective cost and only `usage` rows. They do not read allocated cost.

| Rule | Name in the UI | It finds |
|---|---|---|
| `anomaly.spike` | Spikes | A sudden increase in the daily cost of an account or a service |
| `anomaly.new_cost` | New costs | A new service or resource with significant cost |
| `anomaly.sustained_growth` | Sustained growth | Steady weekly growth, for example of storage or logs |
| `anomaly.period_change` | Period changes | A large change of the daily average in the last full month or week |
| `anomaly.usage_change` | Usage changes | A day with much more usage of a SKU than usual |
| `anomaly.unit_rate_change` | Unit price changes | An increase of the cost for each unit of a SKU |
| `anomaly.off_schedule` | Spending outside working hours | Cost outside working hours. It needs hourly cost data and a schedule. |

### Optimization rules

Optimization rules find potential savings. They need metrics or inventory with a link to the bill. See [Metrics and inventory](../guides/metrics-and-inventory.md).

| Rule | Name in the UI | It finds |
|---|---|---|
| `optimize.idle_compute` | Idle compute | Servers with almost no CPU use for 30 days |
| `optimize.oversized` | Oversized instances | Instances that may be too large |
| `optimize.unattached_storage` | Unattached storage | Volumes with no attachment |
| `optimize.log_retention` | Log retention | Log storage that keeps logs longer than needed |
| `optimize.gpu_utilization` | Idle GPUs | GPUs that are idle for many hours |
| `optimize.inference_unit_cost` | Inference unit cost | AI inference whose cost for each request or token rose |
| `optimize.k8s_requests` | Kubernetes requests | Workloads that request much more CPU or memory than they use |

Plugins can add more rules. A rule plugin runs in a sandbox.

### Limits

Each rule has limits that prevent findings for small, normal changes. For example, Spikes needs a z-score of 3.5 or more, an increase of 20 % or more, and 14 days of history. Change the limits in **Settings**, **Rules**, or from the command line:

```bash
ccd rules list
ccd rules set anomaly.spike min_increase_percent 30
ccd rules set anomaly.spike min_increase_percent default
ccd rules set anomaly.off_schedule enabled false
```

Each change starts an analysis run. A finding shows the limits that its rule used.

### Rules that did not run

A rule can need data that the workspace does not have. The Findings screen then shows a line such as "3 rules did not run" at the bottom, and lists each rule with the data that would let it run. For example: "Idle compute: needs CPU metrics. [Import a metrics file]". `ccd analyze` prints the same lines.

## The parts of a finding

| Part | Content |
|---|---|
| Title | One plain sentence, for example "Instance i-web-2 may be oversized". |
| What we saw | The observed value, the baseline or the limit, the period, and the method. |
| Why it may matter | A fixed text for the rule, with the numbers. |
| Evidence | Facts with numbers E1, E2, .... Each fact links to the records or the samples that make it. |
| Impact | The money effect over one month, or the savings range. |
| Confidence | `high`, `medium`, or `low`, with the reasons. |
| Risk | The risk of the change: `low`, `medium`, or `high`, with the trade-offs. |
| Missing data | Data that would increase the confidence. |
| Next steps | Steps to investigate, then steps to make the change. The tool does not change your infrastructure. |
| History | Each analysis run, each change of the estimate, and each review action. |

### Impact

The impact is always money over one month, so the tool can compare anomalies with savings. A month is 30.44 days. The label tells you what the number means:

| Label | Meaning |
|---|---|
| a month if it continues | The extra cost each month if the condition continues. |
| one-time | The total extra cost of an event that ended. |
| more each month than 6 weeks ago | The growth of the monthly cost of a sustained growth. |
| potential savings | The savings range of an optimization finding. See [Savings](savings.md). |

The tool never adds cost increases and savings into one total.

### Confidence

A rule starts at `high`. Each item of missing data or each short history lowers the confidence one level. For example, an idle server with no memory metrics gets one level lower, and "Memory metrics of i-web-2" shows under "Missing data". Low utilization alone never makes a high-confidence finding.

### Risk

Each rule has a base risk. A rule that suggests a deletion has a base risk of `medium` or higher. A production tag raises the risk one level. A production tag has the key `env` or `environment` and the value `prod` or `production`.

## Priority

The Findings list sorts open findings by a public formula:

```text
priority = impact × confidence factor × risk factor
confidence factor: high 1.0, medium 0.6, low 0.3
risk factor:       low 1.0,  medium 0.9, high 0.8
```

The list has two groups. First come the costs that continue and the events that ended in the last 30 days. Then come the events that ended more than 30 days ago. Inside each group, the priority sorts the findings. A finding with no impact value has a priority of 0. Each currency has its own table. The main currency comes first.

The risk lowers the priority less than a low confidence, because it is the risk of the change, not of the cost.

## Lifecycle

A finding has two states. The review status belongs to you. The detection state belongs to the tool.

| Review status | Meaning |
|---|---|
| Open | Not reviewed yet. |
| Acknowledged | You saw it and work on it. |
| Dismissed | Not a problem, with a reason. |
| Resolved | You made the change. Measured savings start from this date. |

| Detection state | Meaning |
|---|---|
| Active | The latest analysis run found the condition. |
| No longer detected | A later run examined the data and did not find the condition. The finding moves to the **Ended** tab. |

If a later run finds the condition again, the finding returns to **Open**. A rule that did not run, for example because of missing data, examined nothing. Thus its findings keep their detection state.

An event, for example a spike, gets a new finding for each new event. A continuing condition, for example an idle server, keeps one finding. Thus your review stays with the finding.

## Review

In the browser, use the actions on the finding page: **Acknowledge**, **Dismiss...**, **Mark resolved**, and **Reopen**. Each action has **Undo** for 10 seconds. From the command line:

```bash
ccd review KEY ack
ccd review KEY dismiss expected
ccd review KEY dismiss not_relevant
ccd review KEY dismiss false_positive
ccd review KEY dismiss other --note "A planned migration"
ccd review KEY resolve
ccd review KEY undo
```

The dismiss reasons in the UI are "Expected cost", "Not relevant", "Wrong finding", and "Other...". The key of a finding is in the KEY column of `ccd findings`.

## Suppression

A dismissal with the reason "Expected cost" also hides future findings of the same rule for the same costs. Select the duration: 30 days, 90 days (default), or no expiry.

```bash
ccd review KEY dismiss expected
```

```text
Future findings of this rule for these costs stay hidden until 2027-02-26. You can still see them in the dismissed list.
```

`--suppress` sets the duration: `30_days`, `90_days` (default), `no_expiry`, or `none`.

A hidden finding gets the status Dismissed with the note "Hidden by suppression". It stays in the **Dismissed** tab. Delete a suppression in **Settings**, **Suppressions**. The findings that it hid then become open.
