# Metrics and inventory

The bill tells you what you pay. It does not tell you if a server is idle or a volume is not attached. The optimization rules need usage metrics or inventory records for this. You can import files, or let a connection fetch the data. See [Kubernetes and Prometheus](kubernetes.md) and [Docker](docker.md).

| Rule | Needs |
|---|---|
| Idle compute | CPU metrics, and memory metrics for high confidence |
| Oversized instances | CPU metrics, memory metrics, and the instance type from the inventory |
| Unattached storage | An inventory with volumes |
| Log retention | An inventory with log storage, and storage size metrics |
| Idle GPUs | GPU metrics |
| Inference unit cost | Request or token metrics |
| Kubernetes requests | Kubernetes requests, usage, and allocated cost, for example from OpenCost |

All rules need billing data with resource IDs, and a link from the metrics or the inventory to the bill.

## Import a metrics file

The tool finds the type of a file from its header row. A header with `MetricName` and `Value` is a metrics file. A header with `ObservedAt` is an inventory file. A header with `ResourceType` is an inventory file only when it has no `BilledCost` and no `ChargePeriodStart` column. FOCUS billing files also have a `ResourceType` column. Each other header is a billing file. You can also give the type:

```bash
ccd import metrics-sep.csv --kind metrics
```

| Column | Required | Notes |
|---|---|---|
| `ResourceId` | Yes | The name of the resource in this file, for example `i-web-2:9100`. |
| `Timestamp` | Yes | An ISO 8601 date-time, for example `2026-09-01T10:00:00Z`. A date with no time is an error. |
| `MetricName` | Yes | A name from the list below. The tool also keeps other names. |
| `Value` | Yes | A decimal number. |
| `Unit` | No | A value must be the unit of the metric name. The tool does not convert units. |
| `Labels` | No | `key=value;key=value` or JSON. Labels never go to the AI provider or in reports. |

### Metric names

| Metric name | Unit | Type |
|---|---|---|
| `cpu_utilization_pct` | percent, 0 to 100 | gauge |
| `memory_utilization_pct` | percent, 0 to 100 | gauge |
| `gpu_utilization_pct` | percent, 0 to 100 | gauge |
| `storage_used_bytes` | bytes | gauge |
| `log_ingested_bytes` | bytes | count |
| `inference_requests` | requests | count |
| `inference_tokens` | tokens | count |
| `k8s_cpu_request_cores` | cores | gauge |
| `k8s_cpu_usage_cores` | cores | gauge |
| `k8s_memory_request_bytes` | bytes | gauge |
| `k8s_memory_usage_bytes` | bytes | gauge |

- A **gauge** sample is the level at its time.
- A **count** sample is the number of new events since the previous sample of the same series. A Prometheus counter only increases, so export `increase(...)` for each step, not the raw counter.
- An export with a step of 5 minutes or 1 hour is enough for all rules.

```text title="metrics-sep.csv"
ResourceId,Timestamp,MetricName,Value,Unit
i-web-2:9100,2026-09-01T10:00:00Z,cpu_utilization_pct,17.5,percent
i-web-2:9100,2026-09-01T10:00:00Z,memory_utilization_pct,28.0,percent
```

## Import an inventory file

| Column | Required | Notes |
|---|---|---|
| `ResourceId` | Yes | The name of the resource in this file. |
| `ResourceType` | Yes | `instance`, `volume`, `bucket`, `log_group`, `gpu_node`, or `other`. |
| `ObservedAt` | Yes | An ISO 8601 date or date-time. |
| `State` | No | Free text. |
| `AttachedTo` | No | The resource that uses the volume. Empty means "not attached". |
| `Size`, `SizeUnit` | No | A number and `B`, `KB`, `MB`, `GB`, `TB`, `KiB`, `MiB`, `GiB`, or `TiB`. |
| `InstanceType` | No | For example `vm-standard-4`. |
| `RetentionDays` | No | A whole number. 0 means "never expires". Empty means "not known". |
| `Labels` | No | A bucket with the label `purpose=logs` is log storage. |

```text title="inventory-oct.csv"
ResourceId,ResourceType,ObservedAt,State,AttachedTo,Size,SizeUnit,InstanceType
vol-orphan-1,volume,2026-10-03,available,,100,GiB,
i-web-2,instance,2026-10-03,running,,,,vm-standard-4
```

The rules use the newest record of each resource. For a volume, two records at least 7 days apart give high confidence.

## Resource matching

Metrics and inventory often use other names than the bill. For example, Prometheus uses `10.0.3.4:9100`, and the bill uses an ARN. The tool links each name to one billing resource ID. It tries these methods in order:

1. **Same ID.** The name equals a billing resource ID.
2. **End of ID.** A billing resource ID ends with `/name` or `:name`. For example, `chat-prod` matches `arn:...:endpoint/chat-prod`.
3. **Name.** The name equals a billing resource name.
4. **Pattern.** A pattern that you add changes the name into a billing resource ID.

A method that finds 2 or more billing resources gives no link. Your own decision always wins.

### On the Resource matching screen

On the Data screen, select **Match resources**.

- The tab **No link** lists the names with no link, with the reason: "No match", "Matches 2", or "Not linked by you".
- Select a billing resource in the picker of each row. Then select **Save links**.
- **Add a pattern** opens a form with a preview, for example "This links 4 resources".
- The tab **Linked** shows each link with its method. **Unlink** stores "no link".

### From the command line

```bash
ccd resources unlinked
ccd resources link 10.0.3.4:9100 i-0abc12
ccd resources patterns add "*:9100" "*"
ccd resources linked
```

Each pattern text has exactly one `*`. The pattern from `*:9100` to `*` changes `i-web-2:9100` into `i-web-2`. Use `--source inventory` for inventory names. `ccd resources unlink NAME` stores "no link", and `ccd resources reset NAME` deletes your decision.

A pattern cannot find an instance ID from an IP address. For such a name, link it by hand, or export the metrics with the instance ID as `ResourceId`.

!!! note "Import the bill first"
    The tool links names only to resources of the bill. Before the first billing import, the tool says "Import a billing file. The tool links the resources after the import."
