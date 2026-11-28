# File formats

Cloud Cost Detective imports three kinds of files: billing, metrics, and inventory. This page gives the generic format of each kind. Use these formats for your own exports and for the files of a [connection program](../plugins/connector-programs.md).

The tool reads CSV (`.csv`), compressed CSV (`.csv.gz`), and Parquet (`.parquet`) files. A folder of files is one import.

The cloud exports of AWS, Azure, and Google Cloud need no change. Built-in mapping profiles read them. For another format, map the columns in the import flow, or add a [mapping profile](../plugins/mapping-profiles.md).

## Kind of a file

The tool finds the kind from the header row. The comparison of the names ignores case.

1. A header with `MetricName` and `Value` is a metrics file.
2. A header with `ObservedAt` is an inventory file. A header with `ResourceType` is an inventory file only when it has no `BilledCost` and no `ChargePeriodStart` column. FOCUS billing files also have a `ResourceType` column.
3. Each other header is a billing file.

A saved profile whose columns are all in the header sets the kind first. `ccd import --kind billing|metrics|inventory` sets the kind yourself.

## Billing format

The column names follow the [FinOps Open Cost and Usage Specification (FOCUS)](https://focus.finops.org/) where a FOCUS column exists. Other columns have the prefix `x_`.

```csv title="billing.csv"
ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,RegionId,ChargeCategory,Tags
2026-09-01,12.40,USD,Compute,AWS,111122223333,i-web-1,us-east-1,usage,"{""team"": ""shop"", ""env"": ""prod""}"
2026-09-01,3.10,USD,Object Storage,AWS,111122223333,logs-archive,us-east-1,usage,team=data;env=prod
2026-09-02,12.40,USD,Compute,AWS,111122223333,i-web-1,us-east-1,usage,"{""team"": ""shop"", ""env"": ""prod""}"
```

| Column | Required | Notes |
|---|---|---|
| `ChargePeriodStart` | Yes | ISO 8601 date or date-time. |
| `ChargePeriodEnd` | No | If it is empty, the tool uses the start plus one day. |
| `BilledCost` | Yes | Decimal number. Credits and refunds can be negative. |
| `EffectiveCost` | No | Decimal number. If it is empty, the tool uses the billed cost and gives a warning for `purchase` rows. |
| `ListCost` | No | Decimal number. Savings estimates can use it as a price. |
| `BillingCurrency` | Yes | ISO 4217 code. If the file has no currency column, select one currency for the import. |
| `ServiceName` | Yes | Free text. |
| `ServiceCategory` | No | If it is empty, the tool finds a value from the service name. |
| `ProviderName` | No | If it is empty, set one value for the import. |
| `BillingAccountId` | No | If it is empty, set one value for the import. |
| `SubAccountId` | No | Project, subscription, or linked account. |
| `ResourceId` | No | Resource findings need this column. |
| `ResourceName` | No | |
| `RegionId` | No | |
| `SkuId` | No | |
| `SkuPriceId` | No | The price item inside a SKU, for example a usage type. |
| `PricingCategory` | No | `standard`, `committed`, `dynamic`, or `other`. |
| `ConsumedQuantity` | No | Unit costs and the price and volume split need this column. |
| `ConsumedUnit` | No | |
| `ChargeCategory` | No | `usage`, `purchase`, `tax`, `credit`, `refund`, or `adjustment`. If it is empty, the tool uses `usage` for positive amounts and `adjustment` for negative amounts, with a warning. |
| `ChargeFrequency` | No | `usage_based`, `recurring`, or `one_time`. If it is empty, the tool infers it. |
| `BillingPeriodStart` | No | The invoice month. If it is empty, the tool uses the calendar month of the charge date. |
| `Tags` | No | A JSON object, or `key=value;key=value` text. |
| `x_LineItemId` | No | A unique line ID from the cloud provider. If it exists, the tool uses it to find duplicate rows. |
| `x_CostKind` | No | `actual`, `estimated`, or `allocated`. The default is `actual`. |
| `x_SourceTimeZone` | No | An IANA time zone. It overrides the time zone of the import for the row. |

### Dates

- A date with no time, for example `2026-09-01`, is a calendar date. It becomes the charge date.
- A date-time with an offset, for example `2026-09-01T00:00:00Z`, is one instant. The tool calculates the charge date in the source time zone of the import.
- The generic profile uses UTC.

### Tags

- The `Tags` column holds a JSON object, for example `{"team": "shop"}`, or text such as `team=shop;env=prod`.
- A column with the prefix `tag:`, for example `tag:env`, holds one tag. A mapping can set another prefix, for example `label_`.
- The tool changes tag keys to lowercase and removes the spaces at the ends. It removes the AWS prefix `user:`. An empty value becomes `(empty)`.

### Decimal separator

The default decimal separator is a point, for example `5.41`. A mapping can set a comma. The tool then reads `5,41` as 5.41 and `1.234,56` as 1234.56. The import flow sets the comma when a file with the delimiter `;` or a tab has amounts such as `5,41`.

## Metrics format

Optimization rules need usage metrics, for example the CPU use of a server.

```csv title="metrics.csv"
ResourceId,Timestamp,MetricName,Value,Unit
i-web-1,2026-09-01T10:00:00Z,cpu_utilization_pct,4.5,percent
i-web-1,2026-09-01T11:00:00Z,cpu_utilization_pct,3.9,percent
```

| Column | Required | Notes |
|---|---|---|
| `ResourceId` | Yes | The name of the resource in the metrics, for example `i-web-2:9100`. The tool links it to a resource ID of the bill. |
| `Timestamp` | Yes | ISO 8601 date-time. A value with no offset uses the source time zone of the import. A date with no time is an error. A Unix time is not valid. |
| `MetricName` | Yes | A name from the list below. The tool also keeps other names. |
| `Value` | Yes | Decimal number. |
| `Unit` | No | The unit of the metric name. Another unit is an error. |
| `Labels` | No | The same format as `Tags`. Labels never go to the AI provider and never go in reports. |

### Metric names

| Metric name | Unit | Type | Rules that use it |
|---|---|---|---|
| `cpu_utilization_pct` | percent, 0 to 100 | gauge | Idle compute, Oversized instances |
| `memory_utilization_pct` | percent, 0 to 100 | gauge | Idle compute, Oversized instances |
| `gpu_utilization_pct` | percent, 0 to 100 | gauge | Idle GPUs |
| `storage_used_bytes` | bytes | gauge | Log retention |
| `log_ingested_bytes` | bytes | count | Log retention |
| `inference_requests` | requests | count | Inference unit cost |
| `inference_tokens` | tokens | count | Inference unit cost |
| `k8s_cpu_request_cores` | cores | gauge | Kubernetes requests |
| `k8s_cpu_usage_cores` | cores | gauge | Kubernetes requests |
| `k8s_memory_request_bytes` | bytes | gauge | Kubernetes requests |
| `k8s_memory_usage_bytes` | bytes | gauge | Kubernetes requests |

- **Gauge and count.** A gauge sample is the level at its time. A count sample is the number of new events since the previous sample. For a Prometheus counter, export `increase(...)` for each step, not the raw counter.
- **Units.** `%`, `pct`, and `percent` are valid for percent. `B`, `byte`, and `bytes` are valid for bytes. The tool does not convert units.
- **Kubernetes.** The resource of a Kubernetes sample is a workload: `<cluster>/<namespace>/<controller kind>/<controller name>`, for example `prod-eks/shop/deployment/checkout`. The value is the sum over the pods of the workload.
- **Steps.** A step of 5 minutes or 1 hour is enough for all rules.

## Inventory format

Some rules need the configuration of a resource, for example the attachment state of a volume.

```csv title="inventory.csv"
ResourceId,ResourceType,ObservedAt,State,AttachedTo,Size,SizeUnit
vol-1,volume,2026-09-01,available,,100,GB
i-web-1,instance,2026-09-01,running,,,
```

| Column | Required | Notes |
|---|---|---|
| `ResourceId` | Yes | The name of the resource. |
| `ResourceType` | Yes | `instance`, `volume`, `bucket`, `log_group`, `gpu_node`, or `other`. Each other value becomes `other`. |
| `ObservedAt` | Yes | ISO 8601 date or date-time. A date is the start of that day in the source time zone. |
| `State` | No | Free text. |
| `AttachedTo` | No | The resource that uses the volume. For a volume, an empty value means "not attached". |
| `Size` | No | Decimal number. |
| `SizeUnit` | No | `B`, `KB`, `MB`, `GB`, `TB`, `KiB`, `MiB`, `GiB`, or `TiB`. A `Size` needs it. `KB` is 1,000 bytes, and `KiB` is 1,024 bytes. |
| `InstanceType` | No | For example `vm-standard-4`. |
| `RetentionDays` | No | Whole number, 0 or more. Empty means "not known". 0 means "never expires". |
| `Labels` | No | The same format as `Tags`. |

Rules use the newest record of each resource.

## Links to the bill

Metrics and inventory name their resources in their own way, for example `i-web-2:9100`. The tool links each name to a resource ID of the bill. These names get a link:

- A name that is equal to a resource ID.
- A name that is the end of a resource ID, after `/` or `:`.
- A name that is equal to a resource name.

For other names, add a link or a pattern on the **Resource matching** screen of **Data**, or with `ccd resources`:

```bash
ccd resources unlinked
ccd resources link 10.0.3.4:9100 i-web-2
ccd resources patterns add '*:9100' '*'
```

The commands use the metrics resources. Add `--source inventory` for the inventory resources. The second argument of `link` must be a resource ID of the bill.

A metrics or inventory resource with no link has no effect on the rules.
