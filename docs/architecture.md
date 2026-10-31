# Cloud Cost Detective: Architecture

This document describes the architecture of Cloud Cost Detective. It covers the components, the data model, the data flows, and the rules that every component must obey. Section 13 describes the user interface.

This document uses Simplified Technical English (ASD-STE100) structural rules. Sentences are short. Each term has one meaning. The glossary gives that meaning.

## 1. Glossary

Each term below has one meaning in this document and in the code.

| Term | Meaning |
|---|---|
| Workspace | One local folder that holds one database file, the import archive, and the server file. |
| Source file | A billing, metrics, or inventory file that the user gives to the tool. |
| Import | One run of the import pipeline on one source file or one folder of source files. Each import has an ID. |
| Mapping profile | A saved set of rules that maps the columns of a source file to the fields of the cost record. |
| Cost record | One normalized row of billing data. The schema is in section 6. |
| Cloud provider | A company that sells cloud infrastructure, for example AWS, Azure, or Google Cloud. |
| AI provider | A service that runs a language model, on this computer or hosted. "The model" in this document always means this language model. |
| Local endpoint | An AI provider endpoint with a loopback address or `localhost` as its host. Each other endpoint is hosted. |
| Source partition | All cost records for one cloud provider, one billing account, and one billing period. A replacement always applies to full source partitions. |
| Superseded record | A cost record that a later import replaced. Queries ignore it. Deletion of the later import makes it active again. |
| Active record | A cost record that is not superseded. |
| Charge date | The calendar date of a charge in the time zone of its source. Daily totals use the charge date. |
| Billed cost | The amount on the invoice for a charge. |
| Effective cost | The billed cost with commitment purchases spread over the period that they cover. The tool uses it by default. |
| List cost | The cost at public prices with no discount. |
| Cost kind | The origin of an amount: `actual` (from a bill), `estimated` (calculated by a tool), or `allocated` (a share of a shared cost). |
| Charge category | The reason for a charge: `usage`, `purchase`, `tax`, `credit`, `refund`, or `adjustment`. |
| Charge frequency | How often a charge occurs: `usage_based`, `recurring`, or `one_time`. |
| Metric sample | One measured value for one resource at one time, for example CPU utilization. |
| Inventory record | One observed configuration of one resource, for example "volume vol-1 is not attached". |
| Resource identity | The link between a billing resource ID and the names that metrics and inventory use for the same resource. |
| Scope | A set of filters that selects cost records, for example "service = Object Storage, account = prod". |
| Daily rollup | A table with the daily sums of active records. Analytics reads it for daily, weekly, and monthly results. |
| Data end date | The newest charge date of an active record. A charge that is longer than one day counts with its first day only. |
| Settle window | The last days up to the data end date. Cloud providers often add charges to these days later. The default is 2 days. |
| Provisional day | A day inside the settle window when the data end date is not the last day of a month. Its cost can still change. Rules do not use provisional days. |
| Reference date | The last settled day. It is the data end date minus the settle window. When the data end date is the last day of a month, it is the data end date. Each analysis run uses this date as "today". |
| Month | 30.44 days (365.25 / 12) in all impact and savings figures. Calendar months stay calendar months in period selectors. |
| Rule | A deterministic function that reads data and makes zero or more findings. |
| Analysis run | One run of all enabled rules on the workspace. Each analysis run has an ID. |
| Event | One continuous period in which a rule detects a condition, for example three spike days in sequence. |
| Finding | One result of a rule. A finding has a title, evidence, impact, confidence, risk, and next steps. |
| Impact | The money effect of a finding over one month. Section 5.4.4 gives the calculation for each rule. |
| Evidence item | One fact that supports a finding. Each evidence item points to the query and the records that made it. |
| Suppression | A user decision to hide future findings from one rule for one scope, until an expiry date. |
| Savings estimate | A deterministic calculation of the money that a change may save. It is a range, not one number. |
| Measured savings | The measured change in cost after the user marks a finding as resolved. The product description calls this "verified savings". |
| Job | One long task that runs in the background, for example an import or an analysis run. |
| Connector | A read-only module that gets data from an external system, for example Prometheus. |
| Plugin | An addition that the tool loads at run time: a mapping profile, a YAML rule, a WASM rule, or a connector program (section 5.11). |
| YAML rule | A rule that a YAML file defines with a SQL query, limits, and finding text. |
| WASM rule | A rule in a WebAssembly module. The tool runs it in a sandbox with no network and no file access. |
| Connector program | A separate program that the tool starts and calls over gRPC to get data from an external system. |
| AI assistant | The optional module that sends a bounded evidence bundle to a language model and shows the answer. |
| Evidence bundle | The redacted, size-limited set of evidence that the AI assistant sends to a language model. |
| Pseudonym | A stable placeholder name, for example `account-1`, that replaces a real identifier in an evidence bundle. |
| AI log | The local record of each question and each AI report paragraph, with the exact requests and responses (section 5.8.5). |
| Consent | The acceptance by the user to send data to one hosted endpoint (section 5.8.3). |

## 2. Architecture goals

The product description gives the goals. This section changes each goal into a design constraint.

1. **Local first.** The tool runs on one computer. It does not need a cloud account, a hosted service, or an AI key.
2. **Deterministic numbers.** Application code calculates all totals, differences, baselines, and savings. The language model never calculates a number that the user sees as a fact.
3. **Reproducible results.** The same data and the same settings always give the same findings. The result does not depend on the date of the run.
4. **Traceable claims.** Each number in the user interface links to the query and the records that made it.
5. **Read-only.** No module has code that changes cloud infrastructure. The codebase has no write API for any external system.
6. **Private by default.** The tool sends no data off the computer, unless the user enables a connector or a hosted AI provider. Rule plugins run in a sandbox and cannot send data. Third-party connector programs are outside this promise, and the UI says so (section 10.6).
7. **Honest uncertainty.** Each finding shows its confidence, its missing data, and its assumptions.
8. **Extensible.** New source formats, rules, and connectors are plugins. A plugin does not need changes to the core.
9. **Easy to try.** The tool is one executable file with no runtime dependencies. One install command and one start command show the tool with sample data.

## 3. System context

The tool is one local process. The user operates it through a browser or a command line.

```mermaid
flowchart LR
    U[User] -->|browser| UI[Web UI]
    U -->|terminal| CLI[CLI]
    UI -->|HTTP on 127.0.0.1, token| API[Local API server]
    CLI -->|HTTP when the server runs| API
    CLI -->|direct, when no server runs| CORE[Core engine]
    API --> CORE
    CORE --> DB[(Workspace database)]
    F[Billing, metrics, and inventory files] --> CORE
    CORE -. optional, read-only .-> CON[Connectors: Prometheus, Kubernetes, OpenCost, Docker, cloud billing exports]
    CORE -. optional, off by default .-> LLM[Language model provider]
```

Dashed lines show optional connections. Both optional connections are off when the user installs the tool.

## 4. Technology choices

| Area | Choice | Reason |
|---|---|---|
| Backend language | Go | One static executable for each platform, with no runtime to install. The official clients of Kubernetes, Prometheus, OpenCost, Docker, and AWS are Go libraries. The language is small and explicit. |
| Frontend language | TypeScript | The web UI (section 13). |
| Analytics database | DuckDB, one file for each workspace, through the DuckDB Go driver | It reads CSV, gzip, and Parquet files fast. It runs SQL aggregations on millions of rows on a laptop. It needs no server. The driver uses cgo. |
| Money type | `apd.Decimal` from `cockroachdb/apd` and DuckDB `DECIMAL(38, 10)` | Floating-point numbers make rounding errors in money sums. |
| Statistics | A small internal package: median, MAD, modified z-score, and Theil-Sen slope | The rules need only these functions. Each function has tests against known values. |
| API server | `net/http` with `huma` | Huma makes the OpenAPI schema from the Go types. The frontend makes its types from that schema. |
| CLI | `cobra` | The CLI and the API call the same core functions. |
| Web UI | React, TypeScript, Vite | The build makes static files. The Go executable embeds them with `go:embed`. |
| Charts | Observable Plot (SVG) | SVG patterns show the difference between actual and estimated costs. |
| Tables | TanStack Table | It supports sorting, grouping, and virtual rows for large tables. |
| Report templates | `html/template` and `text/template` | `html/template` escapes text for its context. This stops unsafe text in billing data. |
| Secrets | OS keychain through `zalando/go-keyring`, with a file fallback (section 10.1) | The database never contains API keys or tokens. |
| Logs | `log/slog` | Structured logs from the standard library. |
| WASM runtime | `tetratelabs/wazero` | It runs WASM rules in a sandbox (section 5.11). It is pure Go and needs no cgo. |
| Connector programs | `hashicorp/go-plugin` with gRPC | Terraform and Vault use the same model. A connector program can use any language. |
| Release | GoReleaser, a Homebrew tap, and a container image | CI builds the executable on each platform, because the DuckDB driver uses cgo. |
| License | MIT License | It is a short, permissive license. Bundled fonts use the SIL Open Font License. |

## 5. Components

The core engine contains eleven components. Each component has one job. The arrows show the direction of calls.

```mermaid
flowchart TB
    subgraph Interfaces
        CLI[CLI]
        API[API server]
    end
    subgraph Core
        JOB[Jobs]
        ING[Ingestion]
        STO[Storage]
        ANA[Analytics]
        DET[Detection]
        SAV[Savings]
        FIN[Findings]
        REP[Reports]
        AI[AI assistant]
        CON[Connectors]
        PLG[Plugin host]
    end
    CLI --> API
    CLI --> JOB & ANA & FIN & REP & AI
    API --> JOB & ANA & FIN & REP & AI
    JOB --> ING & FIN
    ING --> STO
    CON --> ING
    DET --> ANA
    DET --> SAV
    FIN --> DET
    FIN --> STO
    REP --> ANA & FIN
    AI --> ANA & FIN
    ANA --> STO
    DET --> PLG
    CON --> PLG
    PLG --> ANA
```

### 5.1 Ingestion

Ingestion reads source files and writes cost records, metric samples, or inventory records. Ingestion does these eight steps in sequence. Each import runs as a job (section 5.10).

1. **Receive.** Ingestion receives a file upload or a local path (section 5.1.1).
2. **Read.** Ingestion detects the format, the delimiter, the encoding, and the header row. Ingestion rejects a file with a header row and no data rows. It also rejects a binary file. A NUL byte or a control character in the header row shows a binary file. The error names the file. A path that starts with `~` starts in the home folder of the user.
3. **Fingerprint.** Ingestion calculates a SHA-256 hash of the file bytes. If an earlier import has the same hash, ingestion stops and tells the user.
4. **Map.** Ingestion applies a mapping profile. If no profile fits, ingestion proposes a mapping from the header names. The user accepts or edits it. The profile that maps the most fields wins. A user profile wins a tie with a built-in profile only if it reads the file in a different way. The UI names the columns that matched.
5. **Validate.** Ingestion examines each row against the schema. It sorts problems into errors, warnings, and information (section 5.1.6).
6. **Normalize.** Ingestion converts dates (section 5.1.4), amounts, currency codes, and tags (section 5.1.5). It sets the charge category, the charge frequency, and the cost kind.
7. **Deduplicate.** Ingestion compares each row with the active records (section 5.1.7).
8. **Commit.** Ingestion writes all rows of the import and updates the daily rollup in one database transaction. A failure writes no rows.

Ingestion copies each source file into the workspace import archive. The user can delete the archive copy. The cost records keep the import ID and the source row number after the deletion.

#### 5.1.1 Input methods and file formats

| Format | Extensions |
|---|---|
| CSV | `.csv` |
| Compressed CSV | `.csv.gz` |
| Parquet | `.parquet` |

The tool accepts two input methods:

1. **Browser upload.** The server writes the upload to the archive in chunks. It never holds the full file in memory. The default size limit is 2 GB. A setting changes the limit.
2. **Local path.** The user gives a file path or a folder path. The server reads the files directly. A folder becomes one import with many files. Cloud exports, for example AWS Cost and Usage Reports, often have many files for one month.

For a folder, the import fingerprint is the SHA-256 hash of the sorted list of file hashes. The local path method is available only when the server binds to `127.0.0.1` (section 10.1).

#### 5.1.2 Import states

An import moves through these states. Each state change is a row in the `import_event` table.

```mermaid
stateDiagram-v2
    [*] --> received
    received --> mapped: mapping accepted
    mapped --> validated: validation complete
    validated --> committing: user commits
    committing --> committed
    committing --> failed
    received --> cancelled
    mapped --> cancelled
    validated --> cancelled
    committed --> deleted: user deletes import
```

- Validated rows wait in the `staged_row` table until the commit or the cancellation.
- The user can leave an import in the `received`, `mapped`, or `validated` state and continue later.
- At each server start, storage finds imports that stayed in these three states for more than 7 days. Storage deletes these imports and their staged rows.

#### 5.1.3 Generic billing format

The tool documents one generic billing format. The column names follow the FinOps Open Cost and Usage Specification (FOCUS) where a FOCUS column exists. Columns that FOCUS does not define use the FOCUS prefix `x_`. This choice makes later support for FOCUS exports from AWS, Azure, and Google Cloud easier.

| Column | Required | Notes |
|---|---|---|
| `ChargePeriodStart` | Yes | ISO 8601 date or date-time. |
| `ChargePeriodEnd` | No | If it is empty, ingestion uses the start plus one day. |
| `BilledCost` | Yes | Decimal number. Credits and refunds can have a negative value. |
| `EffectiveCost` | No | Decimal number. If it is empty, ingestion uses the billed cost and records a warning for `purchase` rows. |
| `ListCost` | No | Decimal number. Savings estimates can use it as a price source. |
| `BillingCurrency` | Yes | ISO 4217 code. If the whole file has no currency column, the user must select one currency for the import. |
| `ServiceName` | Yes | Free text. |
| `ServiceCategory` | No | If it is empty, a lookup table gives a value from the service name. |
| `ProviderName` | No | If it is empty, the user sets one value for the import. |
| `BillingAccountId` | No | If it is empty, the user sets one value for the import. The source partition needs it. |
| `SubAccountId` | No | Project, subscription, or linked account. |
| `ResourceId` | No | Resource findings need this column. |
| `ResourceName` | No | |
| `RegionId` | No | |
| `SkuId` | No | |
| `SkuPriceId` | No | The price item inside a SKU, for example a usage type. |
| `PricingCategory` | No | `standard`, `committed`, `dynamic`, or `other`. |
| `ConsumedQuantity` | No | Unit cost calculations and the price and volume split (section 5.3.5) need this column. |
| `ConsumedUnit` | No | |
| `ChargeCategory` | No | `usage`, `purchase`, `tax`, `credit`, `refund`, or `adjustment`. If it is empty, ingestion uses `usage` for positive amounts and `adjustment` for negative amounts. It also records a warning. |
| `ChargeFrequency` | No | `usage_based`, `recurring`, or `one_time`. If it is empty, analytics infers it (section 5.3.4). |
| `BillingPeriodStart` | No | Invoice month. If it is empty, ingestion uses the calendar month of the charge date. |
| `Tags` | No | JSON object or `key=value;key=value` text. Columns with the prefix `tag:` are also tags. A mapping can set another prefix, for example `label_` (section 5.1.5). |
| `x_LineItemId` | No | A unique line ID from the cloud provider. If it exists, duplicate detection uses it (section 5.1.7). |
| `x_CostKind` | No | `actual`, `estimated`, or `allocated`. The default is `actual`. |
| `x_SourceTimeZone` | No | The name of an IANA time zone. It overrides the time zone of the mapping profile. |

A mapping profile can map any source column to any field. It can also set a constant value, join two columns, apply a date format, set aliases for tag keys, or set the decimal separator. Users can export and import their own profiles as YAML files.

The tool includes these mapping profiles:

| Profile | Source | Time zone |
|---|---|---|
| Generic FOCUS | The generic billing format and FOCUS exports. | UTC |
| Sample data | The sample data set (section 7.1). | UTC |
| Google Cloud billing export | The BigQuery billing export with flat column names, for example `usage_start_time`, `service_description`, and `label_env`. The SKU comes from `sku_id`, or from `sku_description` when the file has no `sku_id`. The profile does not read `credits_amount`, so these credits are not in the totals. | `America/Los_Angeles` |
| AWS Cost and Usage Report | The CUR with column names such as `lineItem/UnblendedCost`. Tags come from the columns with the prefix `resourceTags/`. | UTC |

A built-in profile does not map a charge type column, because the provider values, for example `regular` or `DiscountedUsage`, are not the values of `ChargeCategory`.

**Header names.** Without a fitting profile, ingestion matches each field to a column by its name. For example, `location_region` gives the region and `sku_description` gives the SKU. If the file has columns with the prefix `tag:` or `label_`, the proposal reads them as tags.

**Decimal separator.** The default decimal separator is a point, for example `5.41`. A mapping can set the decimal separator to a comma. Then ingestion reads `5,41` as 5.41 and `1.234,56` as 1234.56.

With a comma, an amount has an optional sign, digits, and one optional comma. A thousands separator is a point, a space, or a no-break space, and only in groups of three digits. Ingestion rejects all other amounts, for example `5.41`. Thus no value changes its meaning without a record.

Ingestion sets the comma in the proposal when these two conditions are true:

1. A CSV file of the import has a delimiter that is not a comma, for example `;` or a tab. Only such a file can have a decimal comma without quotes.
2. In the first 20 rows, the cost column has only numbers with a decimal comma. At least one value has a part after the comma that is not three digits. Thus `1,234` alone does not set the comma, because it can be 1234 with a thousands comma. If no column is the cost column, any column can meet this condition.

The comma is part of the mapping, so a saved profile keeps it. The user can change it in the import flow. Sometimes an amount is not a number, but it is a number with the other decimal separator. Then the problem message tells the user to change the decimal separator.

#### 5.1.4 Dates and time zones

Each import has a source time zone. The mapping profile gives the default. For example, the AWS profile uses UTC and the Google Cloud profile uses `America/Los_Angeles`, because Google Cloud bills its days in Pacific time. The generic profile uses UTC. The user can change the value in the import flow.

A date-time with an offset, for example `2026-09-01 00:00:00 UTC`, is one instant. The source time zone does not change the instant. It only gives the charge date.

Thus a day from 00:00 to 24:00 UTC covers two dates in `America/Los_Angeles`, and the daily rollup splits it. For this reason, the proposal uses UTC when each preview row starts at 00:00 with the offset 0 and ends 24 hours later. The validation summary names rows of 24 hours or less that cover two dates, for example "Charges of one day or less cover two dates in America/Los_Angeles. Daily totals split them."

1. **Date values.** A date with no time stays a calendar date. Ingestion never converts it to UTC. It becomes the charge date.
2. **Date-time values.** Ingestion stores the instant in UTC. It calculates the charge date in the source time zone.
3. **Hourly analysis.** The off-schedule rule converts instants to the time zone of the user schedule.
4. **Time zone in the UI.** The UI shows instants in the reporting time zone of the workspace. The default is the time zone of the computer.

If two sources use different time zones, `coverage` reports it. The UI then shows a note: "Daily totals combine days from 2 time zones."

#### 5.1.5 Tags

Ingestion normalizes tag keys and keeps the original keys.

1. Ingestion deletes spaces at the start and end of keys and values.
2. Ingestion changes keys to lowercase.
3. Ingestion deletes the AWS prefix `user:` from keys. It keeps the system prefixes of cloud providers, such as `aws:`.
4. Ingestion applies the key aliases of the mapping profile, for example `environment` to `env`.
5. Ingestion stores an empty value as `(empty)`.

The `tags` column holds the normalized tags. The `tags_raw` column holds the original tags. Tag values can change over time for one resource. By default, analytics uses the tag values of each record on its charge date. Explore has an option to use the latest tag values of each resource instead (section 5.3.2).

**Tag columns.** A column that holds one tag has a prefix and the tag key, for example `tag:env` or `label_team`. These rules apply:

1. Without a mapping prefix, the columns with the prefix `tag:` are tags. The `Tags` column can give more tags.
2. A mapping can set another prefix for the field `Tags`. Then only the columns with that prefix are tags. The mapping cannot also use a `Tags` column.
3. The comparison of the prefix ignores case. Ingestion removes the spaces around the prefix. A blank prefix is not valid.
4. The tag key is the rest of the column name. An empty value gives no tag.
5. A tag column can also give the value of another field. Ingestion does not prevent this, because the value is correct for both uses.

#### 5.1.6 Validation

Validation never changes a value without a record of the change.

| Problem | Level | Action |
|---|---|---|
| Required field is empty | Error | Ingestion rejects the row. |
| Amount is not a number | Error | Ingestion rejects the row. |
| Date is not valid | Error | Ingestion rejects the row. |
| Currency code is not ISO 4217 | Error | Ingestion rejects the row. |
| Optional field is empty | Warning | Ingestion keeps the row. It adds the field name to `missing_fields`. An empty `Tags` field is not a warning, because many rows have no tags. `credit`, `refund`, and `tax` rows have no usage. Thus an empty SKU, SKU price ID, usage quantity, or usage unit on these rows is not a warning. |
| Charge category is missing on a negative amount | Warning | Ingestion sets `adjustment`. |
| A `purchase` row has no effective cost | Warning | Ingestion keeps the row. Effective cost then equals billed cost, and the purchase is not spread. |
| Charge date is after the day of the validation in the time zone of the row | Warning | Ingestion keeps the row. The message gives the day of the validation and tells the user to examine the year and the time zone. |
| Charge period is longer than one day | Information | Ingestion keeps the row. The daily rollup spreads it (section 5.3.4). |
| Charge period of 24 hours or less covers two dates in the source time zone | Information | Ingestion keeps the row. The daily rollup splits it over the two dates (section 5.1.4). |
| File contains more than one currency | Information | Ingestion keeps all rows. The UI shows the currencies separately. |
| Two tag keys become one key after normalization | Information | Ingestion keeps the last value and records both originals in `tags_raw`. |

The user sees a validation summary before the commit step. The user can commit the valid rows, fix the mapping, or cancel. Ingestion writes rejected rows, with the reason for each row, to a rejected-rows CSV file in the archive.

#### 5.1.7 Duplicates and restated charges

A second import of the same data must never count a cost two times. Ingestion also must never drop a real charge as a duplicate. Ingestion uses three levels of protection.

1. **File level.** The import fingerprint finds an exact re-import. Ingestion stops and shows the date of the earlier import.
2. **Line ID.** If the rows have `x_LineItemId`, the row key uses the line ID. The key is the cloud provider, the billing account, the charge period start, and the line ID.
3. **Natural key.** If the rows have no line ID, the row key is the natural key plus an occurrence number.

The natural key contains these fields:

- Cloud provider, billing account, and sub-account.
- Charge period start and charge period end.
- Service, SKU, SKU price ID, pricing category, charge category, and charge frequency.
- Cost kind, resource ID, region, consumed unit, currency, and sorted tags.

Some files contain two or more real charges with the same natural key and the same amount. Ingestion numbers these rows 1, 2, 3 in file order. This number is the occurrence number. Thus two equal rows in one file stay two charges.

The row fingerprint is a SHA-256 hash of the row key, the billed cost, and the effective cost. Ingestion compares each row with the active records in the same source partition. Three results are possible:

- **New.** No active record has the same row key. Ingestion adds the row.
- **Duplicate.** An active record has the same row key and the same fingerprint. Ingestion skips the row and counts it.
- **Conflict.** An active record has the same row key and a different fingerprint. Cloud providers sometimes restate past charges, so this case is normal.

If an import has conflicts, the user selects one of three options:

1. **Replace.** The import replaces each source partition that has a conflict. The old active records of these partitions become superseded records. All rows of the file for these partitions become active.
2. **Skip.** The import skips the rows that have a conflict and adds the new rows.
3. **Cancel.** The import stops and writes nothing.

The UI names each partition in the question, for example "Replace September 2026 for account prod-main".

**Deletion.** The user can delete an import. Storage then does these steps in one transaction:

1. Storage deletes all records of the import.
2. Storage makes the records that this import superseded active again.
3. Storage rebuilds the daily rollup for the affected source partitions.

After the deletion, a new analysis run starts. Thus an import and then its deletion always give the original totals.

#### 5.1.8 Metrics format

Optimization rules need usage metrics. Before connectors exist, the user can import a generic metrics file. Its columns are `ResourceId`, `Timestamp`, `MetricName`, `Value`, `Unit`, and optional `Labels`. The tool documents a fixed list of metric names, for example `cpu_utilization_pct`, `memory_used_bytes`, `gpu_utilization_pct`, `k8s_cpu_request_cores`, `inference_requests`, and `inference_tokens`. The same import pipeline applies to metrics files.

#### 5.1.9 Inventory format

Some rules need the configuration of a resource, for example the attachment state of a volume. The user can import a generic inventory file. Its columns are `ResourceId`, `ResourceType`, `State`, `AttachedTo`, `Size`, `SizeUnit`, `InstanceType`, `RetentionDays`, `Labels`, and `ObservedAt`. Connectors make the same records later.

#### 5.1.10 Resource identity

Metrics and inventory often use other names than the billing data. For example, Prometheus uses `instance="10.0.3.4:9100"` and the bill uses an ARN. Rules can use a metric sample only when it has a link to a billing resource ID.

Ingestion makes links with these match methods, in this order:

1. **Exact.** The metric resource ID equals the billing resource ID.
2. **Suffix.** The billing resource ID ends with the metric resource ID, for example an ARN that ends with `i-07c2...`.
3. **Name.** The metric resource ID equals the billing resource name.
4. **Pattern.** A user pattern in the mapping profile changes the metric ID into a billing ID.
5. **Manual.** The user selects the billing resource in the UI.

The `resource_identity` table stores each link with its match method. The Data screen lists the metric resources that have no link. Rules list unlinked resources under "Missing data".

### 5.2 Storage

Storage owns the DuckDB database file and all schema migrations. Other components do not write SQL that changes tables. They call storage functions.

- Each workspace has one database file: `<workspace>/ccd.duckdb`.
- The default workspace is `~/.cloud-cost-detective/default`. The `--workspace` option selects a different folder.
- Storage applies numbered migrations at start. Storage writes a backup copy of the database before each migration.
- All settings are in the `setting` table, with the workspace data. Thus an analysis run and the settings that it used are in one transaction. The CLI can export and import settings as YAML.

**Write access.** DuckDB permits only one process to open a database file with write access.

1. The server opens the database at start. It writes `<workspace>/server.json` with its port, its process ID, and its access token. The file has the permission `0600`.
2. When `server.json` exists and the server answers, the CLI sends each command to the server API.
3. When no server runs, the CLI opens the database directly. It holds the lock file `<workspace>/.lock` until it stops.
4. If a different process holds the lock, the CLI stops with exit code 3. The message is "Another ccd process uses this workspace".

**Daily rollup.** The `daily_cost` table holds the daily sums of active records. Its columns are the charge date, the main dimensions, and the eight most used tag keys. It also holds the sums of billed cost, effective cost, list cost, and consumed quantity. Ingestion updates it in the commit transaction. Storage rebuilds it for affected source partitions after each deletion or replacement.

### 5.3 Analytics

Analytics answers all cost questions with SQL. It is the only component that calculates totals and differences. Detection, reports, the API, and the AI assistant all call analytics. This makes every number reproducible.

#### 5.3.1 Measures and cost kinds

A measure is the cost column that a result sums.

| Measure | Use |
|---|---|
| Effective cost | Default for the UI, the reports, and detection. It spreads commitment purchases over the period that they cover. |
| Billed cost | Matches the invoice. The user selects it to compare totals with a bill. |
| List cost | Public prices. Savings estimates can use it. Its sums do not include the records with no list cost. Each result with this measure gives the effective cost and the number of these records (`missing_list_cost`). |

The cost kind is a separate axis. Each result keeps `actual`, `estimated`, and `allocated` amounts in separate fields. Totals never add allocated amounts to actual amounts, because allocated amounts are shares of actual amounts.

#### 5.3.2 Functions

| Function | Result |
|---|---|
| `summary(scope, period, measure)` | Gross cost, credits, refunds, net cost, and record count for each currency and each cost kind. |
| `breakdown(scope, period, measure, dimension, top_n)` | Cost for each value of one dimension. One "Other" row holds the values below the top N. |
| `trend(scope, period, measure, grain)` | Cost for each day, week, or month. Provisional days have a flag. A week is an ISO week (Monday to Sunday). With "rolling weeks", a week is 7 days from the first day of the period. Rules use rolling weeks to show the weeks that they sum. The option `values` names the series of a split in place of the top N. |
| `compare(scope, period_a, period_b, measure, dimension)` | For each period: total, day count, and daily average. Then absolute difference, relative difference, daily average difference, and share of the total change. The rows are the top N values by the larger of their two period amounts, sorted by the size of the change. The totals and the rows also have the daily averages over the settled days with data (rule 8 of section 5.3.4). |
| `contributors(scope, period_a, period_b, measure)` | The changes of the largest absolute size across all dimensions, sorted, with the price and volume split (section 5.3.5). |
| `coverage(scope)` | First date, data end date, reference date, missing days, accounts, currencies, time zones, and the percent of cost with resource IDs and tags. |
| `records(scope, period, limit)` | The active cost records that make a number, with import ID and source row. Each record also has its cost inside the period, so the sum of the records is equal to the number. |
| `unit_cost(scope, period, driver)` | Cost per unit of a driver. A driver is a consumed quantity or a metric, for example cost per 1,000 tokens. |
| `metric_summary(resource, metric, period)` | Average, p50, p95, maximum, sample count, and the percent of the period with samples. |

Each function accepts the option `tag_values = as_charged | latest`. The default is `as_charged`.

#### 5.3.3 Rules for all results

1. **No currency mixing.** Each result groups by currency. No function adds amounts in different currencies. The tool has no exchange rate conversion in the first release.
2. **Cost kinds stay separate.** See section 5.3.1.
3. **Credits stay visible.** Results show gross cost, credits and refunds, and net cost as separate values.
4. **Dimensions.** Analytics supports these dimensions:
   - Cloud provider, billing account, and sub-account.
   - Service category, service, resource, region, and SKU.
   - Charge category, charge frequency, pricing category, and any tag key.
5. **Query reference.** Each result includes a query reference. The query reference is the function name and its parameters as JSON. The UI and the reports use it to repeat the query and show the records.
6. **Active records only.** Results never include superseded records.
7. **Source of rows.** Daily, weekly, and monthly results read the daily rollup. A tag key outside the eight rollup keys reads the cost records. The result then has a flag, and the UI shows "This view can be slow on large data."

#### 5.3.4 Time rules

1. **Reference date.** Each analysis run uses the reference date as "today". Relative periods, for example "last 30 days", end at the reference date. Thus the same data gives the same result on any day. Detection uses one reference date for each account and currency. It applies the same rule to the data end date of that account and currency (section 5.4.2, "Accounts").
2. **Settle window.** The provisional days are the days inside the settle window. Data that ends on the last day of a month is a closed bill. Then no day is provisional, and the reference date is the data end date. For example, a bill for August that the user imports in October has its reference date on August 31. The rule uses only the data, so the same data gives the same result on any day.

   Rules ignore provisional days. Charts show them with a provisional mark (section 13.3.2). The user can change the settle window in the settings.
3. **Spread of long charges.** The daily rollup divides a charge that is longer than one day into parts for each day of its period. The parts use the number of hours in each day. Only the first day of the charge sets the data end date. Analytics reads no part after the data end date. For example, data to October 15 counts 15 of the 31 parts of a monthly charge for October. The other parts count when data for their days arrives. Thus days after the data end date have no cost and no data.

   This rule has two limits. A monthly charge can last longer than the newest usage record. The data end date then comes from the usage, so a closed month can count as open. An account with only monthly charges has its data end date on the first day of its newest charge. Its newest month then shows a small part of each charge, for example "5.00 of 155.00 USD".

   An import with more data corrects both. The sum of the records of a number is still equal to that number (section 13.4.2).
4. **Commitment purchases.** If the file has effective cost, the cloud provider already spread the purchase. If the file has no effective cost, a `purchase` row stays on its charge date. Coverage then reports "The tool does not spread commitment purchases."
5. **Recurring charges.** If `ChargeFrequency` is empty, analytics infers `recurring` for a series with all of these properties:
   - The same account, service, and SKU.
   - Cost on 2 or fewer days in each calendar month.
   - The same day of the month, plus or minus one day, for 3 or more months.
   - Amounts inside plus or minus 10 % of their median.

   The record keeps a flag that shows the inferred value.
6. **Month length.** Impact and savings figures use a month of 30.44 days. A "monthly spend" limit uses the 30 days that end at the reference date. If less than 30 days of data exist, analytics scales the sum to 30.44 days. The limit then has the label "scaled from N days".
7. **Unequal periods.** A comparison of periods with different day counts shows the daily average difference next to the total difference. Rules that compare periods use the daily average. "About the same" needs a change below 2 % in the total and in the daily average. If only one of them changes by 2 % or more, the text says both.
8. **Partial periods.** If a period has missing or provisional days, the result says so. The daily averages over the days with data (`data_day_averages`) do not include the provisional days. They divide the cost of the settled days by the number of settled days with data (`days_a` and `days_b`). Provisional days often have only part of their cost, so they would decrease an average. The UI and the reports compare these averages when a period has missing days. They say that the averages do not include the provisional days.

   A recurring charge of one day that recurs once a month gets its daily share in these averages. An example is a monthly support fee on the first day of a month. The rollup does not spread such a charge (rule 3).

   A series is one account, service, and SKU. A month of a series gets the share when the series has cost on 2 or fewer days in that month. This is the limit of rule 5.

   A charge of each day can start or end near the edge of a month, so that month has few days. The neighbor days of a month are the day before its first cost day and the day after its last cost day. A month does not get the share when a neighbor day has cost in a month with more than 2 cost days.

   Thus the averages count a monthly charge for its calendar month. Each settled day with data in that month and in the period gets the cost of the charge divided by the days of the month.

   For example, data on 8 days of October counts 8/31 of a fee of October 1. Without this rule, the full fee would count in 8 days, and the October average would rise for no reason. A charge on a day before the start of the period also counts for the days of its month inside the period. Its value of the dimension then has a row. Thus the sum of the rows is equal to the group. The totals do not change.

   A charge of each day keeps its cost on its day. An example is the hourly fee of a commitment. This is also true in a month where the charge has few days, for example when it ends on the second day.

#### 5.3.5 Price and volume split

A cost change has two possible causes: more usage, or a different price. `contributors` separates them at SKU level when both periods have a consumed quantity in the same unit.

```text
rate_a        = cost_a / quantity_a
rate_b        = cost_b / quantity_b
volume_effect = (quantity_b − quantity_a) × rate_a
price_effect  = (rate_b − rate_a) × quantity_b
volume_effect + price_effect = cost_b − cost_a   (exact)
```

For a service, analytics adds the effects of its SKUs. SKUs that exist in only one period make a third part: "new or removed items". The rows of a SKU with no consumed quantity, for example credits, make a fourth part: "without usage quantity" (`without_quantity`). Its reason is `credits` when all these rows are credits or refunds, and `no_quantity` for other rows. The sum of the four parts is equal to the change.

A SKU is new or removed only when it has no row in a period. A SKU with a quantity in one period and rows with no quantity in the other period goes to "without usage quantity". A quantity of zero is a quantity. With zero usage in the earlier period, new usage is a volume effect. A change of cost with zero usage in both periods is a price effect.

If the unit of a SKU differs, the split is "not available". If no row has a quantity, the split is also "not available", with the reason `credits` or `no_quantity`. The UI then says why.

### 5.4 Detection

Detection runs rules.

#### 5.4.1 Rule interface

A rule implements a Go interface. Built-in rules are Go code. YAML rules and WASM rules (section 5.11) use the same interface through an adapter.

```go
type Rule interface {
    ID() string             // for example "anomaly.spike"
    Version() string        // changes when the logic changes
    Kind() Kind             // Event or Continuous
    Requires() []DataNeed   // for example CostDaily, ResourceID, MetricCPU
    DefaultParams() Params
    Evaluate(ctx context.Context, rc RuleContext) (Result, error)
}
```

`RuleContext` gives these values:

- The first date and the reference date of each account and currency.
- The lookback window.
- The parameters.
- An analytics client.
- The list of available data needs.

`Result` contains zero or more findings and a status: `evaluated`, `not_enough_history`, or `missing_data`. A rule that the user disabled does not run. Its status in the analysis run is `turned_off`, with the reason "Off in Settings." The UI shows rules that did not run and the reason.

An evaluated rule can also give notes about data that it did not examine. The API, the CLI, and the UI show these notes. Thus the user knows what the tool did not examine.

Each rule uses analytics functions to get its numbers. A rule never reads the database directly.

An `event` rule reports conditions with a start and an end, for example a spike. A `continuous` rule reports a condition that continues, for example an idle server. Section 5.6 uses this difference for finding identity.

#### 5.4.2 Anomaly rules (first release)

All anomaly rules use effective cost and explainable statistics. They use only `usage` rows. They ignore `purchase`, `tax`, `credit`, `refund`, and `adjustment` rows. A credit or a refund falls on one day. In a baseline or in a period, it makes a flat cost look like a change. Ingestion stores a negative amount with no category as an adjustment, so an adjustment is often a credit.

Each rule has a minimum history and a minimum amount. These limits prevent findings for small, normal changes.

| Rule ID | Kind | It detects | Method | Default limits |
|---|---|---|---|---|
| `anomaly.spike` | event | A sudden increase in total or service cost | Modified z-score of daily cost against the trailing 28-day median and median absolute deviation (MAD). If 8 or more weeks of history exist, the baseline uses the same weekday only. Recurring charges are not part of the series. Consecutive spike days make one event. | z ≥ 3.5, increase ≥ 20 %, increase ≥ 1 % of monthly spend and ≥ 5 currency units. Minimum history 14 days. |
| `anomaly.new_cost` | event | A new service or resource with significant cost | First date with cost for the service or resource, inside the lookback window | Cost since first date ≥ 2 % of monthly spend or ≥ 20 currency units |
| `anomaly.sustained_growth` | continuous | Steady growth in storage, logging, networking, or compute | Theil-Sen slope of weekly cost. The weeks are 7-day weeks that end at the reference date. The rule also counts the weeks with growth. | ≥ 6 full weeks before the current week (49 days), growth ≥ 5 % each week, growth in ≥ 4 of the last 6 weeks |
| `anomaly.period_change` | event | A large change from the previous period | `compare` and `contributors` with daily averages, for the last full month or week. A week has only one week as its baseline, so its confidence is at most `medium`. | Daily average change ≥ 10 % and ≥ 1 % of monthly spend |
| `anomaly.usage_change` | event | Usage that differs from its baseline | Same method as `anomaly.spike`, on the daily consumed quantity of each SKU. If `anomaly.spike` finds the same event in the same run, this rule makes no finding (see below). | Same as `anomaly.spike`. Needs `ConsumedQuantity`. |
| `anomaly.unit_rate_change` | event | A change in the price for each unit of a SKU | Effective cost per unit in each 7-day window against the 28 days before that window. The event starts on the first day with the new price. Its baseline is the 28 days just before that day. The event ends on the last day whose own price stays at least the minimum change above the baseline. A lower price on fewer than 7 days with usage does not end the event. One cheaper day is noise in a price that holds. A day with no usage does not count. The new price is the price of the event days that stay above the limit. Each series of windows that pass starts one event. A later series of windows that pass starts a new event on the day of the rise. The start uses only the days up to the first window that passes, so more data never moves it. Known limit: two price rises with less than 7 days between them can make one event. | Change ≥ 10 % and impact ≥ 5 currency units. Needs `ConsumedQuantity`. |
| `anomaly.off_schedule` | continuous | Cost outside a user schedule | Cost per hour inside and outside the schedule | Needs hourly data and a user schedule. Else the status is `missing_data`. |

Users can change each limit in the settings. The finding shows the limits that the rule used.

**One event, one finding.** A cost spike of a service often occurs together with a usage spike of one of its SKUs. After all rules run, the tool removes an `anomaly.usage_change` finding when an `anomaly.spike` finding has these properties:

1. The spike is on a service of that SKU, in the same account, currency, and cost kind.
2. The two events share at least one day.
3. The spike finding is in the same run. Or `anomaly.spike` did not run, and the spike finding is active. A rule that did not run keeps its findings (section 5.6), so its active findings still show their events.

If `anomaly.spike` finds nothing and has no active finding of the event, the usage finding stays.

Later, a spike finding can show the event of a usage finding that the tool stored before. The tool then deletes the usage finding if its review status is `open` and it has no review actions. The finding does not move to the Ended list, because its condition did not end. A usage finding with review actions keeps its state and its history. This is also true when the user undid the review.

**SKUs with more than one unit.** `anomaly.usage_change` and `anomaly.unit_rate_change` compare quantities of one unit. A SKU with more than one consumed unit in the data has no single series, so these two rules do not examine it. The rule result gives a note that names these SKUs.

**Accounts.** Each rule examines the data of each account and currency from its first date to its own reference date. A day with no data of the account and currency is a missing day. The monthly spend of a limit is the usage cost of the account in that currency. Thus new data of one account does not find, change, or end a finding of another account.

The data end date of an account is the newest charge date of its records. A long charge counts with its first day only. The reference date and the lookback window of an analysis run in the API and the CLI are the dates of the workspace. An account can have an earlier reference date.

**History.** Event rules examine each settled day of the lookback window, not only the newest days. Thus an event that started weeks ago also becomes a finding. The default lookback window is the 90 days that end at the reference date of the account. The user can change it in the settings.

1. For each day, the rule uses the baseline of the days before that day. A day never uses later days as its baseline.
2. Consecutive days that pass the limits make one event. The event starts on its first day and ends on its last day.
3. An event that ends inside the window keeps its real first day, also when that day is before the window. The first day is part of the finding key. Thus a change of the window does not make a second finding for the same event.
4. `anomaly.period_change` is the exception. It compares only the last full month or week with the period before it.

#### 5.4.3 Optimization rules (need metrics or inventory)

These rules need metric samples or inventory records with resource identity links. If the data is missing, the status is `missing_data`. The UI then tells the user which data would let the rule run.

| Rule ID | Kind | It detects | Evidence it needs |
|---|---|---|---|
| `optimize.idle_compute` | continuous | Compute with sustained low utilization | Daily cost by resource. CPU and memory metrics for 14 or more days, with p95 and maximum values. |
| `optimize.oversized` | continuous | Instances that may be too large | Same as above, plus the instance type from inventory and a price source. |
| `optimize.unattached_storage` | continuous | Storage volumes with no attachment | Volume cost and the attachment state from inventory. |
| `optimize.log_retention` | continuous | Log storage that grows faster than log ingestion | Logging cost by week, stored bytes, and the retention setting from inventory if available. |
| `optimize.k8s_requests` | continuous | Kubernetes requests much higher than usage | Requests and p95 usage for each workload, plus allocated cost from OpenCost or a metrics file. |
| `optimize.gpu_utilization` | continuous | GPU workloads with low utilization | GPU cost and GPU utilization metrics. |
| `optimize.inference_unit_cost` | continuous | AI inference with a high cost per request or per token | `unit_cost` with the driver `inference_requests` or `inference_tokens`. |

Low utilization alone never makes a high-confidence finding. Each optimization rule examines these points before it sets confidence:

1. Peak usage (p95 and maximum), not only the average.
2. The length of the observation window.
3. The percent of the window with metric samples.
4. Tags that show production, redundancy, or disaster recovery, for example `env=prod` or `role=standby`.

If a point is unknown, the finding lists it under "Missing data". The confidence then decreases.

#### 5.4.4 Impact

Each finding has one impact value in its currency. The impact uses the same unit for all rules: money over one month. Thus priority can compare anomalies with savings.

| Rule | Impact | Label in the UI |
|---|---|---|
| `anomaly.spike`, `anomaly.usage_change` | If the last 3 settled days stay above the limit: average daily excess × 30.44. Else: the total excess cost of the event. | "a month if it continues" or "one-time" |
| `anomaly.new_cost` | Average daily cost of the last 7 settled days × 30.44 | "a month if it continues" |
| `anomaly.sustained_growth` | (Current daily cost − daily cost 6 weeks ago) × 30.44 | "more each month than 6 weeks ago" |
| `anomaly.period_change` | Daily average difference × 30.44 | "a month if it continues" |
| `anomaly.unit_rate_change` | Rate difference × quantity of the last 30 days | "a month if it continues" |
| `anomaly.off_schedule` | Daily cost outside the schedule × 30.44 | "each month" |
| Optimization rules | The expected value of the savings estimate (section 5.5) | "potential savings" |

Anomaly impacts are cost increases. Optimization impacts are possible savings. The UI never adds the two types into one total.

### 5.5 Savings

The savings component calculates a savings estimate for each finding that can have one. A language model never makes or changes a savings estimate.

Each savings estimate contains these fields:

| Field | Meaning |
|---|---|
| `baseline_cost` | The current monthly cost of the scope, from analytics. |
| `avoidable_low`, `avoidable_expected`, `avoidable_high` | The range of monthly cost that the change may avoid. |
| `formula` | The formula as text, with each input value. |
| `assumptions` | A list of assumptions. Each assumption has an ID, a text, a value, an allowed range, and a source: `observed`, `user_setting`, or `default`. |
| `price_source` | `observed_unit_rate`, `list_cost`, `user_price`, or `none`. |
| `status` | `potential` or `measured`. |

Example: `optimize.oversized` on a resource that costs 300 USD each month.

```text
baseline_cost        = 300.00 USD   (observed, last 30.44 days)
observed p95 CPU     = 18 %
target size          = half of current size   (assumption: default)
price ratio          = 0.50   (assumption: same instance family, linear price)
avoidable_expected   = 300.00 × (1 − 0.50) = 150.00 USD
avoidable_low        = 150.00 × 0.6 = 90.00 USD   (price ratio uncertainty)
avoidable_high       = 150.00 USD
```

Savings rules obey these limits:

1. The avoidable amount is never more than the baseline cost.
2. If the price source is `none`, the expected value is empty. The finding then says "Savings not estimated: no price data".
3. The tool never adds savings in different currencies.
4. The total "potential savings" in the UI counts each resource one time. If two findings apply to the same resource, the total uses the larger estimate only.

**User prices.** The user can enter unit prices in the `user_price` table. Each price has a cloud provider, a SKU or instance type, a unit, an amount, and a currency. A savings estimate uses a user price only when no observed unit rate exists.

**Assumption overrides.** The user can change the value of an assumption inside its allowed range. The `assumption_override` table stores the change. The savings component then calculates the estimate again. The source of the assumption becomes `user_setting`. Overrides stay for later analysis runs.

**Measured savings.** When the user marks a finding as resolved, the tool records the date R. It then calculates measured savings with this method:

1. The "before" window is the 30 days before R. The "after" window starts 7 days after R and is 30 days long. The 7 days let the change take effect.
2. The calculation waits until the after window ends on or before the reference date.
3. Both windows must have full data and no provisional days. Else the result is "not measurable" with the reason.
4. The raw result is (daily average before − daily average after) × 30.44.
5. The tool also calculates the result for each unit, if both windows have a consumed quantity or a driver metric. This result ignores the effect of usage growth.
6. The result lists other events in the same scope and windows. Examples are other resolved findings, `anomaly.unit_rate_change` events, and coverage gaps.
7. The result has a confidence. Each item in step 6 lowers it one level.

The UI shows measured savings with the label "measured" and with the items from step 6. The UI never shows potential savings as measured savings.

### 5.6 Findings

The findings component stores findings, gives them a stable identity, follows their lifecycle, and sorts them.

**Identity.** The finding key depends on the rule kind:

- **Event rules:** `rule_id + scope_key + event_start`. Each new event makes a new finding. A dismissed event never hides a later event.
- **Continuous rules:** `rule_id + scope_key`. A new analysis run updates the finding with the same key. Thus the review status of the user stays.

A rule must keep its key format across versions. A change to the key format needs a new rule ID.

**Contents.** Each finding has these parts. They match section 7 of the product description.

| Part | Content |
|---|---|
| Title | One plain sentence, for example "Object Storage cost increased 42 % this week". |
| Observation | Observed value, baseline value, difference, period, and detection method. |
| Why it matters | A fixed text for each rule, with the numbers inserted. |
| Evidence | A list of evidence items. Each item has an ID, a label, a value, and a query reference. The query reference selects the records that the rule used for the value. A flag tells if the total of the records is equal to the value. For a calculated value, for example an average, a count, or a score, the flag is false. |
| Impact | The impact value and its label (section 5.4.4), or the savings estimate. |
| Confidence | `high`, `medium`, or `low`, with the reasons. |
| Risk | `low`, `medium`, or `high`, with the trade-offs. |
| Missing data | Data that would increase confidence. |
| Next steps | Steps to investigate the finding. Then steps to make the change. |
| Review status | `open`, `acknowledged`, `dismissed`, or `resolved`. |
| Detection state | `active` or `no_longer_detected`. |

**Next steps.** Each rule has a next-step template for each cloud provider: `templates/<rule>/<provider>.md`. If no template exists for the cloud provider, the rule uses `generic.md`.

**Lifecycle.** The review status belongs to the user. The detection state belongs to the tool.

1. Each analysis run sets the detection state of each finding that it reproduces to `active`.
2. A run can evaluate a rule and not reproduce a finding of that rule. The detection state of that finding then becomes `no_longer_detected`, with the date. A rule that did not run (status `turned_off`, `missing_data`, or `not_enough_history`) examined nothing. Thus its findings keep their detection state.

   An event can end before the lookback window of its account in the run. If the window is the only reason, the finding keeps its detection state. The rule did not examine its days.

   The finding ends if the data no longer covers the event. It also ends if the run used a different rule version or different limits. A run on a workspace with no cost data ends all findings.
   - The finding records the limits that the rule used. If the run that ends a finding used other limits, the finding gets the flag `ended_by_limits`. Only the limits that both runs have count. A limit that a new rule version adds is not a change. The UI then says "Ended: no longer passes the limits you set" and not "Not detected since". The tool cannot tell if new data also changed the result, so the text names only the limits.
3. Open findings with the state `no_longer_detected` move to a separate list. They do not count in the open total.
4. If a later run reproduces the finding, the state becomes `active` again, and the history shows it.

**Confidence.** A rule calculates confidence from the evidence. It starts at `high`. Each item of missing data or each short history lowers it one level. The finding lists each reason.

**Risk.** Each rule has a base risk. A production tag raises the risk one level. A rule that suggests deletion has a base risk of `medium` or higher.

**Priority.** The findings component sorts open, active findings by a priority score. The formula is public and the UI shows it.

```text
priority = impact × confidence_factor × risk_factor
confidence_factor: high 1.0, medium 0.6, low 0.3
risk_factor:       low 1.0,  medium 0.9, high 0.8
```

The impact is the impact of the finding (section 5.4.4). The list has two groups. First come the findings whose cost continues and the events that ended in the last 30 days. Then come the events that ended more than 30 days before the reference date of the account of the finding.

The tool counts the 30 days up to the reference date of the account of the finding. An event that ended 30 days before that date stays in the first group. An event that ended 31 days before it goes to the second group. This rule applies to each event, also to an event with the label "a month if it continues". Inside each group, the priority sorts the findings. Thus a cost that continues always ranks above an event that ended.

The risk is the risk of the change, not of the cost. Thus it lowers the priority less than a low confidence.

A finding with no impact value (for example "Savings not estimated") has a priority of 0. Findings with the same priority sort by baseline cost. Findings in different currencies sort inside each currency group. The group of the main currency comes first. The main currency is the currency with the most cost. The other groups follow in the order of their cost.

**Review.** The user can acknowledge, dismiss, or resolve a finding. A dismissal needs a reason: `expected`, `not_relevant`, `false_positive`, or a free text. The user can undo each review action.

**Suppression.** A dismissal with the reason `expected` can make a suppression. The user selects the duration: 30 days, 90 days (default), or no expiry. The `suppression` table stores the rule ID, the scope key, the reason, and the expiry date. A new finding that matches an active suppression gets the review status `dismissed` and the note "Hidden by suppression". It stays visible in the dismissed list.

The user can delete a suppression. The findings that it hid then become open.

The user can undo the delete. The undo restores the suppression with its expiry date. It hides the findings that the delete opened again, except the findings that are not open now. An undo of the delete of an expired suppression thus hides its earlier findings again, but it does not hide new findings.

**Analysis runs.** Each analysis run stores the reference date, the rule IDs, the rule versions, the parameters, and the data coverage. A finding links to the analysis run that last updated it. If a rule version changes, the finding history shows the change. Thus the user can reproduce each result.

The tool starts an analysis run after each import, after each deletion of an import, and after each change to rule settings. The user can also start one from the UI or the CLI.

### 5.7 Reports

The reports component makes a report from a snapshot of findings and analytics results.

- **Inputs.** A report has a period, a comparison period, and a set of finding statuses. The default period is the last full month. The default comparison period has the same number of whole months just before the period. For a period that is not whole months, it has the same number of days just before the period. The default statuses are open, acknowledged, and resolved. A report covers all accounts of the workspace and uses effective cost. It shows each currency separately.
- **Findings of the period.** A report covers its period. It includes the findings with the selected statuses whose event days overlap the period. A continuous finding has no event days. The report includes it if its detection span overlaps the period.

  The detection span starts at the lookback window of the analysis run that first found the finding. It ends at the reference date of the run that last found it. The report does not include the other findings. The method appendix gives their number. "What to check next" uses the same findings.
- **Period with no data.** The tool does not store a report for a period with no cost data. The API answers 409 with "No cost data in January 2025.", and the CLI stops with exit code 2. The preview shows the period and the words "No data in January 2025.".

- **Formats.** The reports component makes four formats:
  - HTML: one self-contained file, with a print style for PDF.
  - Markdown.
  - CSV: one row for each finding. The file starts with a UTF-8 byte order mark, so spreadsheet programs read the characters correctly.
  - JSON: the full snapshot.
- **Contents.** A report contains these sections, in this sequence:
  - The title, the comparison period, and the days with data of the period. For example, "Data: Oct 1 to Oct 10, 2026, 2 accounts." If the comparison period has no data, the line says so.
  - One answer for each currency, with the same rules and words as the Overview. For example, "You spent 370.57 EUR in September 2026. That is 10.58 EUR less than August 2026 (−2.8 %), but about the same each day. Three changes explain 94.7 % of the decrease." The main currency comes first, the same as on the Overview.
  - "What to check next": the largest change of each currency. A short table then shows the top five findings with their impact, confidence, and status.
  - Spend summary for each currency.
  - The facts about the report: scope, measure, reference date, statuses, and the analysis run.
  - Daily cost for each currency.
  - The top changes with the price and volume split. The split names the part without usage quantity and its reason. Thus the sum of the parts is equal to the change. An example is "without usage quantity +25.00 USD (credits have no usage quantity)".
  - The sorted findings with evidence.
  - The savings estimates with formulas and assumptions, and the measured savings. This section starts in milestone M5. Before M5, a report has no savings section.
  - The rules that did not run, and the reasons.
  - The finding keys, if the report is not redacted.
  - A method appendix.
- **Charts.** The HTML report has two charts: the daily cost of the period, and the top changes as a bridge chart. The Markdown report shows the same data as tables. CSV and JSON have no charts. The bridge chart has the same shape as the bridge chart on the Overview. Sometimes the changes are small compared with the totals. The bars then do not start at zero, and a note says so.
- **Periods with missing days.** If a period has days with no data, the totals do not compare. The answer and the spend summary then compare the daily averages of the days with data. The daily averages do not include the provisional days, the same as on the Overview. The answer gives the days with data. An example is "You spent 1,384.91 USD in October 2026 so far (Oct 1 to 10).". The notes name the period that has days with no data.

  The report then has no largest change and no impact share. "What to check next" says why it has no largest change. A note above the bridge chart says that the bars show totals. In Markdown, the note says that the amounts are totals. The changes then have neutral colors, because a smaller total of fewer days is not a saving.
- **Days with no data.** The daily chart has no bar for a day with no data. The table of the day says "No data". A day before the first date has no data. A missing day of the workspace also has no data.

  The daily table stops at the data end date, because the later days are still to come. The section then says one time where the data ends, for example "Data ends Oct 10, 2026.".
- **Comparison period with no data.** Each value is then new. Thus the report has no top changes and no bridge chart. The section says "No top changes: May 2026 has no data to compare with.". The spend summary shows "No data" for the comparison period, not 0.00.
- **Valid periods.** The comparison period must end before the report period starts. The API answers 422 for a comparison period that is equal to the period, overlaps it, or comes after it. The CLI stops with exit code 1.
- **Finding texts.** The impact of a finding that continues says "a month", for example "+191.77 USD, a month if it continues". For a continuous finding, the report gives the date of the analysis that found it, for example "By the analysis on Oct 25, 2026". If the period has no findings but other findings are outside the period, the Findings section says "No findings in this period."
- **File name.** The file name is `report-<period>.<extension>`, for example `report-2026-09.html`. A redacted report adds `-ids-hidden`, for example `report-2026-09-ids-hidden.html`.
- **Snapshot.** The report stores the numbers at the time of generation. A later import does not change an exported report. The `report` table keeps the snapshot, the format, and the options. A download makes the file again from the stored snapshot in the same format. Thus the numbers in a download never change. The tool keeps each report until the user deletes it.
- **AI text.** A report includes AI text only if the user selects "Include AI explanations". Export then makes one paragraph for each currency, after the answer of that currency. The paragraph uses the evidence of a guided Increase question (section 5.8.1) for the report period and the comparison period. It uses the AI provider and the mode of the settings. The paragraph shows the facts and the possible causes as plain text. Its label is "AI explanation (model <name>, not checked by a person)".
- **AI text at export.** The snapshot stores the paragraphs. Thus a download never calls the model. If the AI provider fails, the export stops with status 502 and stores nothing. The fix is "Export without AI explanations, or test the model in Settings."

  Sometimes the model does not return a valid answer, also after the retry. Then the export stops in the same way. The fix is then "Export without AI explanations, or try again." A report never shows a placeholder for a paragraph. `ccd report --ai` stops with exit code 4 in both cases. The AI log records each paragraph (section 5.8.5).
- **AI text and redaction.** A redacted report keeps the pseudonyms in the AI paragraph. A report that is not redacted changes them back to the real IDs. Each format escapes AI text the same as billing text.

  The preview never calls the model. It says "The model writes the AI explanations at export." The option `--ai` of `ccd report` selects AI text.
- **AI text in detail.** Each paragraph is a guided question, also when the mode is `tool`. Its scope is the currency, and its dimension is service. The paragraph has the facts and then the possible causes. Each possible cause comes after the words "Possible cause:".

  A number that is not in the evidence gets the note "(not in evidence)". The note comes after the full token with its unit, for example "99 % (not in evidence)". The paragraph has no evidence IDs such as "E2" or "finding F1", because a report has no evidence links. The tool removes the evidence IDs in brackets or parentheses, for example "[E2]" or "(see E1 and E4)". It replaces an evidence ID that is part of a sentence with the label of its evidence item, in quotes. Thus a sentence such as "The value of E2 is 10.00 USD." stays complete.

  A CSV report has one row for each finding and no answers. Thus `POST /reports` with `ai` and the format `csv` returns 422. A report with AI text needs a ready assistant, else 409. A hosted endpoint needs consent, else 409 with the type `consent-required`. The field `accept_provider: true` records consent. `ccd report --ai` asks for consent in a terminal, and the option `--yes` gives it.
- **Redaction.** The user can export a report with pseudonyms for account IDs and resource IDs. The report and the UI use the words "stand-in name" for a pseudonym. Reports and the AI assistant use the same `pseudonym` table (section 5.8.3). Thus one ID has the same pseudonym in all reports. The tool applies the pseudonyms before it stores the snapshot. Thus a redacted report never stores the real IDs, and a later download shows the same pseudonyms.
- **Defaults.** The default period is the last full month. If the reference date is the last day of its month, that month is the last full month. Else it is the month before. For a period of whole months, the default comparison period is the same number of whole months just before it. For example, a quarter has the quarter before it as its comparison period. For other periods, it is the same number of days just before the period.

  The status "open" also selects the open findings that the latest run no longer detects. The report shows them as ended.
- **Report contents in detail.** The top changes are the five largest changes by service, the same as the bridge chart on the Overview. The findings use the order of the Findings screen: by currency, then by priority. The section "Rules that did not run" also lists the rules that did not examine some data.
- **Preview.** `POST /reports/preview` returns the start of the HTML report for the current choices. The start has the title, the answers, and "What to check next". It also has the spend summary and the facts about the report. The preview has no export time. The preview stores nothing, also no pseudonyms. The UI shows it in a sandboxed frame.
- **Delete and undo.** A delete marks the report as deleted. `POST /reports/{id}/restore` undoes the delete. The user can undo only the latest delete. The next delete of a report and the next server start (`ccd start`) delete the deleted reports permanently. A CLI command without a server keeps them.
- **Redaction in detail.** Redaction collects the identifiers from three sources:
  - The account IDs, sub-account IDs, resource IDs, and resource names of all cost records, also the superseded records.
  - The account, sub-account, and resource values in the scopes of all findings. A reviewed finding stays after the deletion of its import, and its texts keep the IDs of the deleted data.
  - All real values in the `pseudonym` table.

  Redaction replaces these identifiers in each text of the snapshot. This includes titles, observations, evidence labels, query references, next steps, rule notes, and the names of the top changes.
- **Redaction matches.** A resource name gets the pseudonym of its resource ID. A match must start and end at a word boundary. A match is case-sensitive, because the rule texts copy each ID with no change. A test makes sure of this. Letters, digits, and "_" are word characters.

  Thus the ID "db" does not change "mongodb", but the ID "prod" changes "prod-backup" to "account-1-backup". A redacted report has no finding keys, because a key is a hash of the real scope.
- **Export time.** The report shows the export time and the time of the analysis run. It uses the reporting time zone of the settings. The list of earlier reports uses the same time zone.
- **Number format.** Reports use the same number rules as the UI (section 10.3). They use the English number format. It has a comma between groups of thousands, a point before the decimals, and the true minus sign. Reports do not use the number format setting of the UI.
- **Look.** The HTML report uses the light tokens of section 13.3 and a system font stack, so the file stays small. It adapts to screens down to 320 px wide. A wide table scrolls inside its own box.
- **Output safety.** The tool does not trust text from billing data. Each format applies its own protection:
  - HTML: `html/template` escape by context, inline SVG charts, no scripts, and a strict Content-Security-Policy.
  - Markdown: escape of Markdown control characters in data strings. The escape also stops automatic links. It puts a backslash before the ":" of "://", the "." of "www.", and each "@".
  - CSV: some text cells start with a tab, a carriage return, or a line feed. Each such cell gets a leading `'`. Some text cells have `=`, `+`, `-`, or `@` as the first character after spaces and line breaks. Each such cell also gets a leading `'`. This stops spreadsheet formulas.

    The byte order mark comes before the header row, so it is never in front of a data cell. Number columns stay plain decimals with no group separators, for example `77.274`.
  - Download: the API sends each report file as an attachment with the headers `Content-Security-Policy: sandbox; default-src 'none'; style-src 'unsafe-inline'` and `X-Content-Type-Options: nosniff`.

### 5.8 AI assistant

The AI assistant is optional. It is off by default. All other parts of the tool work fully when it is off. The design has five parts: AI providers, tools, redaction, conversations, and answer validation.

#### 5.8.1 AI providers and modes

The assistant uses an AI provider adapter. The first adapter supports any HTTP API that is compatible with the OpenAI chat-completions format. This includes local servers such as Ollama and llama.cpp, and hosted AI providers. Each other adapter is also part of the Go code of the tool. The user sets the endpoint, the model name, and an optional API key. The tool keeps the API key in the secret store (section 10.1).

**Settings.** The AI settings are one JSON value under the setting key `ai`. Only `GET /ai/settings` and `PUT /ai/settings` change them. `PUT /settings` does not include them.

| Field | Default | Meaning |
|---|---|---|
| `enabled` | `false` | The assistant is on. |
| `endpoint` | `http://127.0.0.1:11434/v1` (Ollama) | The base URL of the AI provider. |
| `model` | Empty | The model name. It is necessary. |
| `share_account_ids` | `false` | Real account IDs go to the AI provider (section 5.8.3). |
| `share_resource_ids` | `false` | Real resource IDs and names go to the AI provider. |
| `tag_keys` | `env`, `environment`, `team`, `project`, `app`, `application` | The tag keys that go to the AI provider. |
| `ask_before_new_provider` | `true` | The tool asks for consent before it sends data to a new hosted endpoint. |
| `context_tokens` | 8192 | The context size of the model. |
| `answer_tokens` | 1024 | The maximum size of an answer. |
| `request_timeout_seconds` | 120 | The time limit of one request. |

**Local or hosted.** The host of the endpoint tells if the AI provider is local or hosted (section 1, "Local endpoint"). The choice "On this computer" or "Hosted" in Settings only sets a default endpoint. An endpoint that is not local must use HTTPS (section 10.1).

**Rules of the AI settings.**

- `enabled` can change from `false` to `true` only when the stored test result has the mode `tool` or `guided`. Else `PUT /ai/settings` returns 409. A change to the endpoint or the model of an assistant that is on keeps it on. But the assistant is not ready until the next test.
- The endpoint must not contain a user name, a password, a query, or a fragment. The database never holds a secret. The error has the type `ai-endpoint-invalid`, so that the UI shows it at the address field. The fix is "Remove the user name, password, and anything after ? or # from the address. Type the API key in its own field."
- A tag key has no space and at most 128 characters. A list item can hold more than one key. A comma or a semicolon separates them.
- `answer_tokens` is at most half of `context_tokens`, so that the evidence fits.

**Requests.** The tool sends the header `Authorization: Bearer <key>` only when the secret store has a key. All requests use temperature 0. Each request has a timeout of `request_timeout_seconds`. A connection has a timeout of 10 seconds. One question has a limit of 5 minutes. The input budget is `context_tokens` minus `answer_tokens`, and the tool estimates tokens as bytes divided by 4.

Many small local models do not support tool calls or strict JSON output. Thus the assistant runs a capability test with two fixed prompts. "Save and test model" in Settings saves the AI settings and then runs the test (`POST /ai/provider/test`). The result sets the mode:

| Test result | Mode | Behavior |
|---|---|---|
| Tool calls and JSON work | Tool mode | The model selects tools (section 5.8.2). |
| Only JSON works | Guided mode | The assistant classifies the question and selects the evidence itself (see below). The model only writes the answer. |
| JSON does not work | Not available | The UI explains that this model cannot give answers in the required format. |

**Capability test.**

- **JSON test.** The prompt gives one evidence item, `E1` = 12.50 USD, and asks for the answer format (section 5.8.6). The test passes if the reply is a valid answer with one fact that cites `E1` and contains 12.50.
- **Tool test.** The prompt gives one tool, `get_test_value`. The test passes if the model calls the tool with valid JSON arguments. After the tool result (`E1` = 42.17 USD), the model must return a valid answer that cites `E1`.
- **JSON method.** The JSON test first sends `response_format` with the value `{"type":"json_object"}`. If the AI provider answers 400, the test sends the prompt again without it. The result records the JSON method. The parser removes one Markdown code fence around the JSON.
- **Key errors.** A 401 or 403 answer makes the test fail. With no stored key, the fix is "Add the API key of this AI provider." With a stored key, the fix is "Check the API key in Settings, or type it again."
- **Status errors.** Each other error status of the AI provider has plain words with the status. An example is "The AI provider had an error (500)." with the fix "Try again later."
- **Stored result.** The `ai` setting stores the mode (`tool`, `guided`, or `not_available`), the JSON method, and the test time. It also stores the reason for each failure. A change to the endpoint, the model, or the key clears the stored result. The test runs again only through "Save and test model" or `ccd ai test`.
- **Ready.** The assistant is ready when `enabled` is true and the mode is `tool` or `guided`.

In guided mode, a deterministic classifier puts each question into one of eight types. The classifier changes the question to lower case. The first rule that matches sets the type. A word rule matches if the question contains one of its words. Each type has fixed evidence:

| Rule | Question type | Match | Evidence |
|---|---|---|---|
| 1 | Finding | The user asks on a finding page. | `get_finding` for the finding on the screen |
| 2 | Savings | save, saving, cheaper, reduce, waste | `list_findings` with the open findings by priority, at most 10 |
| 3 | Unit cost | per unit, per request, per token, unit cost | No model call in M4. The fixed answer is "Unit cost needs metrics data. This comes in a later version." |
| 4 | Missing data | missing, gap, coverage, complete, not checked | `get_coverage` |
| 5 | Increase | increase, rise, rose, up, grow, spike, jump, change, drop, decrease, why | `compare_periods` by the dimension, `get_top_contributors` with a limit of 5, and the top 5 open findings |
| 6 | Priority | look at first, check first, start with, priority, should I look, should I check | `get_summary` and the top 5 open findings |
| 7 | Breakdown | where, which, what, top, most, biggest, breakdown | `get_summary` and `get_breakdown` |
| 8 | General | No other rule matches. | `get_summary`, `get_breakdown` by service, and the top 5 open findings |

**Guided parameters.** The default period is the last full month, compared with the month before. A month name in the question selects that month. The word "week" selects the last 7 settled days and the 7 days before them. A dimension word sets the dimension: service, account, region, resource, SKU, or an allowed tag key. The default dimension is service. Service names and pseudonyms in the question become scope filters.

**Currency of the findings.** If the scope has one currency, `list_findings` gets that currency too. Thus the paragraph of a report in EUR never cites findings in USD.

The UI shows the mode in the Ask panel.

#### 5.8.2 Tools

The language model cannot read the database. It can only call a fixed set of read-only tools. Each tool calls an analytics or findings function. All tools use effective cost. A `period` is `{from, to}`. A `scope` is a list of `{dimension, values}` filters.

| Tool | Calls | Arguments | Result |
|---|---|---|---|
| `get_summary` | `analytics.summary` | `period`, optional `scope` | For each currency and cost kind: gross, credits and refunds, net, record count, and period status |
| `get_breakdown` | `analytics.breakdown` | `period`, `dimension`, optional `scope`, `top_n` up to 20 (default 10) | Rows with key, amount, and share in percent, and one "Other" row |
| `get_trend` | `analytics.trend` | `period`, `grain` (`day`, `week`, or `month`), optional `scope` | At most 50 points, each with an amount and a provisional flag |
| `compare_periods` | `analytics.compare` | `period_a`, `period_b`, optional `dimension`, optional `scope`, `top_n` up to 20 | Totals, daily averages, change, change in percent, share of change, and data-day averages |
| `get_top_contributors` | `analytics.contributors` | `period_a`, `period_b`, optional `dimension`, optional `scope`, `limit` up to 10 | Changes with the price and volume split, with `without_quantity` and its reason |
| `list_findings` | `findings.list` | Optional `status` (default `open`), optional `currency`, `limit` up to 10 | F-IDs with title, rule, impact and impact label, confidence, risk, status, event dates, and redacted scope |
| `get_finding` | `findings.get` | `finding` (an F-ID) | Observation, evidence as E-IDs, missing data, and next steps |
| `get_coverage` | `analytics.coverage` | None | Dates, reference date, missing days, accounts, currencies, resource-ID share, and the shares of the allowed tag keys. Also the rules that did not run, with their reasons. |

`get_unit_cost` and `get_metric_summary` are part of milestone M5, with the metrics data.

A scope filter can also use the dimension `currency`, with ISO 4217 codes as values. Without a dimension, `get_top_contributors` does not include the changes of tag keys that are not on the allowlist. The rules store the dimension of the largest change in its query.

`get_finding` hides the label and the value of an evidence item whose query uses such a tag key. It also hides them for a `contributors` query with no dimension, because such a query covers all dimensions.

The arguments of a call must not have unknown fields. A tool error, for example a field that is not valid, goes to the model as the tool result `{"error": "..."}`. A tool error never repeats the arguments or the tool name of the model. Thus the model cannot add a number to the evidence through an error.

Each tool result includes the percentages and differences that analytics already calculated. Thus the model does not need to calculate them.

**Values and IDs.**

- A result gives each ratio as a percent with 1 decimal place. Analytics gives ratios as fractions, so the tool changes them.
- A result gives each amount as a decimal string with its currency code. The string has the minor units of its currency (section 10.3).
- Each result row and each evidence item of a finding gets an E-ID. The E-ID is unique in the conversation. Two rows of one question with the same label and the same query get the same E-ID. Thus `compare_periods` and `get_top_contributors` do not repeat an evidence item. The evidence IDs of findings repeat across findings, so the assistant does not use them.
- Each finding gets an F-ID.
- The model never sees finding keys, import IDs, file names, or source rows.

**Limits for each question.**

- At most 6 tool calls. The assistant does not run a 7th call. If one response has more calls than the limit allows, each extra call gets the error "The limit of tool calls is reached." as its result. The assistant then asks the model for the final answer with the evidence that it has. It sends no tools.
- At most 50 rows for each tool result. A larger result keeps 50 rows and adds `truncated: true` and `rows_total`.
- A fixed token budget (section 5.8.1). A result that is larger than the budget returns the error "Result too large: ask for fewer rows or a shorter period." This error counts as a call. The rows of that result get no E-IDs.
- Tool errors go to the model as tool results.

These limits make the evidence bundle small and bounded.

#### 5.8.3 Redaction

Redaction works in both directions. Reports and the AI assistant use the same redactor, in the package `internal/redact`.

**Data to the AI provider.** Before data goes to the AI provider, the redaction step applies the privacy settings. Both sharing switches are off by default.

1. Account IDs and sub-account IDs become pseudonyms, for example `account-1`. If "Share account IDs" is on, they go as they are.
2. Resource IDs and resource names become pseudonyms, for example `resource-17`. If "Share resource IDs and names" is on, they go as they are.
3. Only tag keys on the allowlist go to the AI provider. The default allowlist is `env`, `environment`, `team`, `project`, `app`, and `application`. The comparison ignores case. The values of an allowed key get the identifier scan of section 5.7. A tool call with a tag key that is not on the list gets the error "This tag key is not shared with the AI provider."
4. Cloud providers, service categories, services, regions, SKUs, and charge categories go to the AI provider as they are. Each such string also gets the identifier scan.
5. Finding texts get the same identifier scan as reports.
6. Raw cost records never go to the AI provider. Only aggregated results go.
7. Redaction also applies to the question of the user. The step finds known account IDs, resource IDs, and resource names in the text. It replaces each one with its pseudonym. The match uses the word boundaries of section 5.7, but it ignores case. Data from the database uses the exact, case-sensitive match. A question has at most 500 characters.

**Data from the AI provider.**

1. Tool-call arguments from the model can contain pseudonyms. The step changes them to the real values before the tool runs. If sharing is off, an account or resource filter value must be a known pseudonym. Else the tool returns an error to the model.
2. The step changes pseudonyms in the answer to the real names before the UI shows it. Only exact pseudonyms at word boundaries change. An unknown pseudonym in the answer gets the mark "Not in evidence".

The `pseudonym` table stores the map in the workspace database. Each real value has one pseudonym, and each pseudonym has one real value. Unique indexes enforce this, and a lock makes two callers take turns. Thus pseudonyms stay stable across conversations, reports, and the AI log.

The migration `0007_ai.sql` repairs a workspace that has duplicates. It keeps the first pseudonym of each real value. It gives a new number to a later real value with a pseudonym that is in use. Stored reports do not change, because they hold the pseudonyms as text.

The map never goes off the computer. Deletion of the AI log does not delete the map. The map stays until the user deletes the workspace.

**Consent.** Before the first question to a hosted endpoint, the UI asks for consent (section 13.5.7). The sheet shows the redacted question and the data that the tool does not send. In guided mode, it also shows the exact evidence bundle. In tool mode, it shows what each tool can send. After each answer, "What was sent" shows the exact requests.

Consent applies to one endpoint. The setting `ai_consent` stores each accepted endpoint with the date. A new endpoint needs consent again, but a new model on the same endpoint does not. A local endpoint needs no consent. If "Ask before each new AI provider" is off, the tool never asks. A question with no consent gets status 409 with the type `consent-required` (section 8.2).

#### 5.8.4 Untrusted data

Tag values, resource names, and service names come from user files. They can contain text that looks like an instruction to the model. The assistant uses these controls:

1. The system prompt is fixed text in the code. It has a version, and the AI log records the version.
2. The user message is one JSON object. Its field `question` is a JSON string. Its field `evidence` is a JSON object. They never go as instruction text. Tool results go in tool messages as JSON. The system prompt marks these fields as data, not instructions.

   In guided mode, `evidence` has the reference date and the results of the tools of the question type. In tool mode, `evidence` has the reference date, the first date, the data end date, and the last full month. It also has the currencies and the F-ID of the finding on the screen.
3. Redaction first deletes control characters (Unicode Cc) and format characters (Unicode Cf). An example of a format character is a zero-width space or a soft hyphen. Thus such a character cannot hide an ID. Redaction does this also for the question. An ID also matches in its clean form.

   Then redaction replaces the identifiers. It cuts each data string to 128 characters. It cuts the texts that the rules write to 400 characters, for example finding titles, observations, labels, and next steps. Redaction replaces the identifiers first and then cuts, so that a cut never leaves a part of a real ID.

   The reverse map deletes the same characters from the real values. `ccd ask` deletes them from all output. Thus an escape sequence in billing data cannot change the terminal.
4. The model has no tools except read-only tools. Text in the data cannot make the tool change anything.
5. The UI shows answer text as plain text. It never renders HTML or Markdown links from the model.
6. Answer validation (section 5.8.6) catches numbers that are not in the evidence.

#### 5.8.5 Conversations

A conversation contains a maximum of 10 questions. The 11th question gets status 409 and a message that tells the user to start a new conversation. The `ai_conversation` table stores each conversation. The user can start a new conversation at any time.

Each follow-up question sends the earlier questions, the earlier answers, and the evidence IDs, inside the token budget. If the budget is too small, the assistant drops the oldest evidence first, and then the oldest questions. The earlier questions, answers, and evidence go through redaction again before each request. In tool mode, the earlier questions use at most half of the room that the new question leaves. Thus the tool results fit.

A conversation keeps its endpoint, its model, its mode, and its privacy settings: `share_account_ids`, `share_resource_ids`, and `tag_keys`. A change to one of them ends the conversation. Thus earlier answers never go with other privacy settings. A question to an ended conversation gets status 409 and the fix "Start a new conversation." The UI then starts a new one.

Only one question at a time runs in a conversation. A second question gets status 409. The Ask panel shows only the latest conversation. The AI log keeps the earlier conversations.

Each question runs as a job of kind `ai_answer` (section 5.10). The result of the job holds the answer. The result also has `periods`: the periods of the data that the tools read, each with its comparison period. The UI shows them under the question. An answer keeps the numbers of the time of the question. An evidence link opens the records of its query reference with the current data.

The assistant does not stream the answer text. Answer validation needs the full JSON. The UI shows progress steps instead: "Getting evidence", "Waiting for the model", and "Validating the answer". These steps are the messages of the job.

**AI log.** One `ai_log` row is one question or one report paragraph. The row stores these items:

- The original question, the exact request bodies, the response bodies, and the validated answer.
- The evidence index, the status, and the validation result.
- In `validation_result`: the question as the tool sent it, the question type, and the periods of the data. Also the error of a question with no answer.

`GET /ai/log/{id}` also returns `shown_answer` and `shown_evidence`. They have the real names, the same as the Ask panel. The AI log view shows them with evidence links. The request bodies keep the stand-in names that the tool sent.

The request bodies contain only redacted data, and the log never stores headers. A question that the AI provider fails writes a row with the status `failed`. A question that the user stops after the first request writes a row with the status `cancelled`. Thus the log shows what the tool sent. A question that the user stops before the first request writes no row.

The tool never deletes log rows automatically. "Delete AI log" deletes all conversations and the log, but not the pseudonym map (section 5.8.3). `POST /ai/log/restore` undoes the delete. The user can undo only the latest delete. The next delete of the AI log and the next server start (`ccd start`) delete the deleted rows permanently. `ccd ai delete-log` deletes the rows permanently at once.

While a question runs, "Delete AI log" gets status 409. This includes each queued or running `ai_answer` job. It also includes a job that ended its question but did not save its result yet.

The result of an `ai_answer` job holds a copy of the answer. While its log row is deleted, `GET /jobs` and `GET /jobs/{id}` do not show the answer. A permanent delete also removes the copy from the job. Then it writes the database file again (`FORCE CHECKPOINT`), so that no old text stays in the write-ahead log.

#### 5.8.6 Answer format and validation

The language model must return JSON with four lists:

- `facts`: each item has text and one or more evidence IDs.
- `possible_causes`: each item has text, the evidence IDs that support it, and the data that would test it.
- `unknowns`: data that the answer needs but does not have.
- `next_steps`: suggested actions.

Each list has at most 8 items. Each text has at most 400 characters, and the tool cuts a longer text.

Answer validation runs before the UI shows the answer:

1. Each fact must cite at least one evidence ID. Each cited E-ID or F-ID must exist in the conversation. Answer validation removes each fact that fails. The panel then says "The tool removed N statements. They did not cite valid evidence."
2. Answer validation finds each number in the text (rules below). Each number must match a value in the evidence bundle. If a number does not match, the UI marks it "Not in evidence". A number that does not match never causes a retry.
3. If the JSON does not parse or does not obey the schema, the tool asks the model one more time. The schema accepts a list item as a string or as an object with `text`. Each item needs a text that is not empty. A list with more than 8 items keeps the first 8. A possible cause keeps its known IDs and loses the unknown ones. This request includes the parse error.

   If the second answer is also not valid, the UI shows the error text of section 13.5.7. It also shows the evidence list with E-links.

**Number rules.**

- Before the number scan, answer validation masks pseudonyms, E-IDs, and F-IDs. It also removes control characters from the answer.
- The answer can quote a name of the evidence, for example a service name. A plain number inside a quoted name is part of the name, for example "Service 2.0". An amount or a percentage inside a quoted name still needs a match.
- These tokens are numbers: amounts, percentages, and numbers with a decimal part or with 3 or more digits. A number can have thousands separators.
- These tokens are not numbers:
  - Dates, and years next to a month name.
  - Evidence IDs such as `E2` or `F1`.
  - Whole numbers up to 31 next to a time unit, such as "3 weeks".
- A number matches when it equals an evidence value. For the comparison, answer validation rounds the evidence value to the decimal places that the model used.
- An amount with a currency code must match an evidence amount in the same currency.
- A percentage must match a percentage in the evidence. Answer validation never calculates a percentage itself.
- A number with no currency code and no percent sign can match any evidence value.
- A number with an explicit + or − sign must match the signed value. A number with no sign uses the absolute value, so "fell 10.58 EUR" matches the change −10.58 EUR. Answer validation does not check words of direction, such as "fell". The signs $, €, £, and ¥ before a number count as USD, EUR, GBP, and JPY.
- The values come from the evidence fields, not from names, the question, or tool errors. A number in a service name, a dimension value, an account, or a label is not an evidence value. Thus a name with a number in it cannot add a value.

Answer validation does not check that a number belongs to the right label. This is a known limit. The evidence links let the user do this check.

The system prompt tells the model not to give prices, savings, metrics, or causes that the evidence does not contain. Answer validation is the control. The prompt is not the control.

### 5.9 Connectors

A connector gets data from an external system and gives it to ingestion. All connectors use read-only access. Connectors are a later milestone (see section 12).

Built-in connectors implement a Go interface. Connector programs (section 5.11) implement the same operations over gRPC.

```go
type Connector interface {
    ID() string                  // for example "prometheus"
    Permissions() []string       // the read permissions it needs, shown to the user
    AllowedOperations() []string // the only API operations that the guard permits
    Produces() []DataNeed
    Test(ctx context.Context, cfg Config) (TestResult, error)
    Fetch(ctx context.Context, cfg Config, period Period) iter.Seq2[SourceBatch, error]
}
```

The built-in connectors use the official Go clients: the AWS SDK for Go v2, `client-go` for Kubernetes, the Prometheus API client, and the Docker client.

These are the planned built-in connectors:

| Connector | Data | Permission |
|---|---|---|
| FOCUS export (M8, section 5.12) | Billing data from FOCUS exports of AWS, Azure, or Google Cloud | Read access to the export bucket or a local folder |
| AWS Cost and Usage Report (M8, section 5.12) | Billing data | Read access to the report bucket only |
| Prometheus | CPU, memory, GPU, and custom metrics | Read access to the query API |
| Kubernetes | Requests, limits, workload metadata, and inventory | A read-only role for `get` and `list` on pods, deployments, nodes, and persistent volumes |
| OpenCost | Allocated cost for each workload | Read access to the OpenCost API |
| Docker | Container resource usage | Read access to the Docker socket API |

**Operation guard.** Each connector declares `allowed_operations`, for example `s3:GetObject` and `s3:ListBucket`, or `GET /api/v1/query_range`. A guard in the client layer rejects each other operation before it leaves the computer, and writes a log entry. For the AWS SDK for Go, the guard is a middleware in the request stack. For Kubernetes, the guard is a client wrapper that permits only the verbs `get`, `list`, and `watch`. For HTTP clients, the guard is an `http.RoundTripper` that permits only listed methods and paths. Tests show that the guard rejects a write operation for each connector.

The UI shows the `permissions` list before the user saves a connector. For each connector, the project publishes the IAM policy or RBAC role with the minimum read-only permissions. The files are in `docs/permissions/`. A connector that needs write permission does not pass code review.

### 5.10 Jobs

Imports, deletions, analysis runs, report exports, connector runs, and questions to the AI assistant can take a long time. They run as jobs.

1. The API starts a job and returns `202 Accepted` with the job ID.
2. The `job` table stores the kind, the status, and the progress from 0 to 100. It also stores a message, the start and end times, and the result.
3. The status values are `queued`, `running`, `succeeded`, `failed`, and `cancelled`.
4. Only one job that writes data runs at a time. Other write jobs wait in the queue. Read queries run at the same time as jobs.
5. The UI gets progress from `GET /jobs/{id}/events` (server-sent events) or from `GET /jobs/{id}`.
6. The user can cancel a job. A cancelled import cancels its transaction and writes nothing.
7. If the server stops during a job, the job becomes `failed` at the next start. The data stays as it was before the job, because each write is one transaction.
8. A question to the AI assistant is a job of kind `ai_answer`. It writes no data, but it waits in the same queue as the write jobs. Thus all evidence of one question is from one data state. The messages of the job are the three progress steps of section 5.8.5. The result of the job holds the answer. "Stop" in the Ask panel cancels the job.

### 5.11 Plugins

The plugin host loads three types of plugin. No plugin runs as code inside the tool process.

| Type | Format | Runs as | Access |
|---|---|---|---|
| Mapping profile | YAML file | Data. No code. | None |
| YAML rule | YAML file with a SQL query | A query in DuckDB with external access disabled | The daily rollup and the metric views only |
| WASM rule | WebAssembly module | A sandbox in `wazero` | Only the analytics functions that the host gives it |
| Connector program | Executable file | A separate process over gRPC (`hashicorp/go-plugin`) | The network, with the permissions of the user |

Plugins are in `<config>/plugins/`. The default `<config>` folder is `~/.cloud-cost-detective/`.

#### 5.11.1 YAML rules

Most custom rules have one pattern: a query, a limit, and a finding. A YAML rule describes this pattern with no code.

```yaml
id: custom.nat_gateway_cost
version: "1.0"
kind: continuous
requires: [cost_daily]
params:
  min_daily_cost: 10
query: |
  SELECT resource_id, currency, sum(effective_cost) / 30 AS daily_cost
  FROM daily_cost
  WHERE service_name = 'NAT Gateway'
    AND charge_date >  $reference_date - INTERVAL 30 DAY
    AND charge_date <= $reference_date
  GROUP BY resource_id, currency
  HAVING sum(effective_cost) / 30 >= $min_daily_cost
finding:
  scope: [resource_id]
  title: "NAT Gateway {{resource_id}} costs {{daily_cost}} {{currency}} each day"
  why: "NAT Gateway charges for each hour and for each GB of processed data."
  impact: { type: daily_to_monthly, column: daily_cost }
  confidence: medium
  risk: medium
  next_steps:
    - "Find the workloads that send traffic through this gateway."
    - "Use VPC endpoints for traffic to cloud services."
```

The plugin host applies these controls:

1. The host prepares the query and rejects each statement type other than `SELECT`.
2. The query runs with the DuckDB setting `enable_external_access = false`. Thus it cannot read files or the network.
3. The query can read only the daily rollup and the metric views.
4. The query has a time limit of 10 seconds.
5. Each result row makes one finding. The row values become evidence items, and the query becomes the query reference.
6. The impact type must be one of the types in section 5.4.4.

#### 5.11.2 WASM rules

A WASM rule is for logic that a single query cannot express. The module uses the ABI `ccd-rule/1`:

1. The module exports `info`, which returns the rule ID, version, kind, data needs, and default parameters as JSON.
2. The module exports `evaluate`. The host calls it with the reference date and the parameters as JSON. The module returns the result as JSON.
3. The host gives one import function: `analytics_call`. It accepts one request for an analytics function from section 5.3.2 and returns the result as JSON.

The sandbox has these limits:

- No network, no file system, no environment variables, and no clock. The reference date comes as input. Thus the result is reproducible.
- A memory limit of 256 MB and a time limit of 10 seconds for each evaluation.

The project publishes a Go SDK for WASM rules. Rust and other languages that compile to WASM can also use the ABI.

#### 5.11.3 Connector programs

A connector program is a separate executable file. The tool starts it with `hashicorp/go-plugin` and calls it over gRPC. The service definition is `proto/connector/v1/connector.proto`. It has three methods:

| Method | Result |
|---|---|
| `Info` | ID, version, permissions, and data needs |
| `Test` | The result of a connection test |
| `Fetch` | A stream of source batches for one period |

1. The tool gives the program its configuration and its own secrets only.
2. The normal ingestion pipeline processes each source batch, with validation and duplicate detection.
3. The handshake includes a protocol version. The tool rejects a program with a version that it does not support.
4. The tool cannot apply the operation guard inside a separate process. Section 10.6 gives the trust rules for connector programs.

The project publishes a Go SDK for connector programs. Authors in other languages use the `.proto` file directly.

### 5.12 Automatic billing sync (milestone M8)

In milestones M1 to M7, the user exports a billing file from the cloud console and imports it. This section describes how the tool gets new billing data with no manual steps. The design keeps the read-only rule of section 10.1: the cloud provider writes the billing files, and the tool only reads them.

#### 5.12.1 Sources

Each cloud provider can write billing data on a schedule. The user enables this export one time. After that, the tool reads the new data.

| Cloud provider | Native export | Location | Read access that the tool needs |
|---|---|---|---|
| AWS | Data Exports: a FOCUS export or a Cost and Usage Report 2.0, as CSV or Parquet, refreshed daily | An S3 bucket | `s3:ListBucket` and `s3:GetObject` on the export prefix |
| Azure | Cost Management scheduled export, with the FOCUS option | A container in a storage account | Read access to blobs in that container |
| Google Cloud | Cloud Billing export | A BigQuery table | Read access to the dataset, and permission to run query jobs |

- The FOCUS export connector and the AWS Cost and Usage Report connector (section 5.9) read the files.
- A BigQuery reader reads the Google Cloud table. It reads only the partitions that changed since the last sync, because each query has a cost.
- In AWS, the export must usually be in the management account of the organization. Only an export in that account includes all linked accounts.

#### 5.12.2 Setup helper

A change to the cloud account is a write action, so the tool never creates the export itself. Instead, the command `ccd setup aws|azure|gcp` writes text files to a local folder:

1. The CLI commands, or a CloudFormation, Terraform, or Bicep file, that create the export.
2. The minimum read-only policy or role for the tool.
3. The source configuration for the tool.

The user reviews the files and runs them with their own permissions. The setup helper calls no cloud API. The UI shows the same steps in Settings, in the "Sources" section.

#### 5.12.3 Sync

The sync step imports new and changed data from each source:

1. For each source, the sync step lists the files or table partitions that changed since the last sync. The `sync_state` table stores what it read. It stores the object key or partition, the ETag or change time, the size, and the import ID.
2. The sync step imports each new or changed file through the normal pipeline of section 5.1. Duplicate detection skips rows that are already in the workspace.
3. Cloud providers write the files of the current month again several times. A changed file for a known billing period is a restated charge. For a sync source, the default conflict choice is `replace` (section 5.1.7). The user can change the default to "ask", so that the import waits for a choice.
4. While the server runs, it starts a sync at start and every 6 hours. The user can change the interval in the settings. The user can also run `ccd sync` from a scheduler such as `cron` or `launchd`.
5. Each import is one transaction, so a failed sync changes no data. The Data screen shows the error and how to fix it.

#### 5.12.4 Quick start from cost APIs (optional)

The cost APIs of the cloud providers give data with no export setup. Examples are the AWS Cost Explorer API and the Azure Cost Details API. A quick-start source can use them for a first view of a real account. It has these limits:

- The AWS Cost Explorer API gives totals by group, not single billing lines, and it charges for each request.
- Each API has its own format and rate limits, so long histories are slow.
- Resource rules cannot use data that has no resource IDs.

The quick start is optional. It comes after the export readers.

#### 5.12.5 Risks

- Cloud providers change the names and options of their billing exports. Before implementation, validate each source against the current provider documentation.
- The first export file can need as much as 24 hours to appear.
- BigQuery queries have a small cost for each scan.

## 6. Data model

All tables are in the workspace DuckDB file. Money columns use `DECIMAL(38, 10)`. Instants use `TIMESTAMP` in UTC. Charge dates use `DATE`.

```mermaid
erDiagram
    IMPORT ||--o{ COST_RECORD : contains
    IMPORT ||--o{ METRIC_SAMPLE : contains
    IMPORT ||--o{ INVENTORY_RECORD : contains
    IMPORT ||--o{ IMPORT_EVENT : has
    IMPORT ||--o{ STAGED_ROW : stages
    IMPORT ||--o{ COST_RECORD : supersedes
    MAPPING_PROFILE ||--o{ IMPORT : "used by"
    RESOURCE_IDENTITY }o--|| COST_RECORD : "links to resource of"
    ANALYSIS_RUN ||--o{ FINDING : updates
    FINDING ||--o{ EVIDENCE_ITEM : has
    FINDING ||--o| SAVINGS_ESTIMATE : has
    FINDING ||--o{ ASSUMPTION_OVERRIDE : has
    FINDING ||--o{ REVIEW_EVENT : has
    SUPPRESSION }o--o{ FINDING : hides
    REPORT }o--o{ FINDING : snapshots
    AI_CONVERSATION |o--o{ AI_LOG : contains
```

| Table | Main columns |
|---|---|
| `import` | `id`, `source_name`, `fingerprint`, `kind` (billing, metrics, or inventory), `input_method`, `mapping_profile_id`, `source_time_zone`, `state`, `created_at`, `rows_new`, `rows_duplicate`, `rows_conflict`, `rows_rejected`, `conflict_choice`, `partitions` (JSON), `currency_set` |
| `import_event` | `import_id`, `at`, `from_state`, `to_state`, `note` |
| `staged_row` | `import_id`, `source_row`, `row_key`, `row_fingerprint`, `result` (new, duplicate, conflict, or rejected), `values` (JSON), `problems` (JSON) |
| `mapping_profile` | `id`, `name`, `version`, `built_in`, `definition` (YAML text) |
| `cost_record` | Identity: `id`, `import_id`, `source_row`, `row_key`, `row_fingerprint`, `line_item_id`, `occurrence`, `superseded_by_import`. Account: `provider`, `billing_account_id`, `sub_account_id`, `billing_period_start`. Time: `charge_period_start`, `charge_period_end`, `charge_date`. Dimensions: `service_category`, `service_name`, `resource_id`, `resource_name`, `region_id`, `sku_id`, `sku_price_id`, `pricing_category`. Usage: `consumed_quantity`, `consumed_unit`. Charge: `charge_category`, `charge_frequency`, `charge_frequency_inferred`, `cost_kind`. Amounts: `billed_cost`, `effective_cost`, `list_cost`, `currency`. Other: `tags` (MAP), `tags_raw` (MAP), `missing_fields` (LIST). |
| `daily_cost` | `charge_date`, `provider`, `billing_account_id`, `sub_account_id`, `billing_period_start`, `service_category`, `service_name`, `resource_id`, `region_id`, `sku_id`, `charge_category`, `charge_frequency`, `pricing_category`, `cost_kind`, `currency`, `tag_1` to `tag_8`, `billed_cost`, `effective_cost`, `list_cost`, `consumed_quantity`, `consumed_unit`, `record_count` |
| `metric_sample` | `import_id`, `resource_id`, `ts`, `metric_name`, `value`, `unit`, `labels` (MAP) |
| `inventory_record` | `import_id`, `resource_id`, `resource_type`, `state`, `attached_to`, `size`, `size_unit`, `instance_type`, `retention_days`, `labels` (MAP), `observed_at` |
| `resource_identity` | `alias`, `alias_source` (metrics, inventory, or a connector ID), `billing_resource_id`, `match_method`, `created_at` |
| `analysis_run` | `id`, `started_at`, `reference_date`, `engine_version`, `rules` (JSON with ID, version, parameters, status), `coverage` (JSON) |
| `finding` | `key`, `rule_id`, `rule_version`, `scope` (JSON), `event_start`, `event_end`, `title`, `observation` (JSON), `confidence`, `confidence_reasons`, `risk`, `risk_reasons`, `missing_data`, `next_steps`, `currency`, `impact`, `impact_label`, `priority`, `status`, `detection_state`, `no_longer_detected_at`, `ended_by_limits`, `suppression_id`, `first_seen_run`, `last_seen_run` |
| `evidence_item` | `finding_key`, `evidence_id`, `label`, `value`, `unit`, `query_ref` (JSON), `value_is_total`, `no_records_expected` |
| `savings_estimate` | `finding_key`, `baseline_cost`, `avoidable_low`, `avoidable_expected`, `avoidable_high`, `formula`, `assumptions` (JSON), `price_source`, `status`, `measured_value`, `measured_value_per_unit`, `measured_confidence`, `measured_caveats` (JSON), `measured_at` |
| `assumption_override` | `finding_key`, `assumption_id`, `value`, `created_at` |
| `user_price` | `id`, `provider`, `sku_or_type`, `unit`, `amount`, `currency`, `note` |
| `review_event` | `finding_key`, `at`, `action`, `reason`, `note`, `undone_at` |
| `suppression` | `id`, `rule_id`, `scope_key`, `reason`, `created_at`, `expires_at`, `source_finding_key`, `deleted_at`, `reopened_keys` (JSON) |
| `saved_view` | `id`, `name`, `query` (JSON), `created_at` |
| `report` | `id`, `created_at`, `format`, `period`, `compare_period`, `statuses`, `redacted`, `ai_text` (BOOLEAN), `snapshot` (JSON), `deleted_at` |
| `schedule` | `id`, `name`, `timezone`, `weekly_hours` (JSON) |
| `setting` | `key`, `value` (JSON), `updated_at` |
| `job` | `id`, `kind`, `status`, `progress`, `message`, `created_at`, `started_at`, `finished_at`, `result` (JSON) |
| `ai_conversation` | `id`, `created_at`, `endpoint`, `model`, `mode`, `privacy` (JSON text of the sharing switches and the tag allowlist), `ended_at`, `deleted_at` |
| `ai_log` | `id`, `conversation_id` (NULL for a report paragraph), `source` (ask or report), `turn`, `at`, `question`, `requests` (JSON), `responses` (JSON), `answer` (JSON), `evidence` (JSON index from each E-ID and F-ID to its query reference or finding key), `status` (answered, invalid, failed, or cancelled), `validation_result` (JSON), `prompt_version`, `duration_ms`, `endpoint`, `deleted_at` |
| `pseudonym` | `kind`, `real_value`, `pseudonym` |
| `plugin_state` | `name`, `type` (mapping, yaml_rule, wasm_rule, or connector_program), `version`, `sha256`, `enabled`, `enabled_at` |
| `source` (M8) | `id`, `provider`, `kind` (focus_export, cur, bigquery, or cost_api), `config` (JSON, no secrets), `conflict_choice`, `interval_hours`, `enabled` |
| `sync_state` (M8) | `source_id`, `object_key`, `etag`, `changed_at`, `size`, `import_id`, `synced_at`, `error` |

The migration `0007_ai.sql` adds the AI tables and `report.ai_text`. The `pseudonym` table does not change. The `setting` table holds the AI settings under the key `ai` (section 5.8.1) and the accepted endpoints under the key `ai_consent` (section 5.8.3).

## 7. Main data flows

### 7.1 First run with sample data

1. The user installs the tool with one command, for example `brew install cloud-cost-detective`. Other methods are a downloaded executable and the container image.
2. The user runs `ccd start`.
3. The server starts on `127.0.0.1:8740` and opens the browser with the access token in the URL.
4. The UI shows an empty workspace with two actions: "Try with sample data" and "Import a billing file".
5. The user selects "Try with sample data".
6. A job imports the synthetic data set.
7. Detection runs. The UI shows the overview with findings.

**Sample data set.** The generator is deterministic. It uses a fixed random seed. The tests use the same data set. It has 120 days, 2 billing accounts, 2 currencies (USD and EUR), 14 services, a metrics file, and an inventory file. It contains these planted scenarios:

| Scenario | Expected result |
|---|---|
| Log bucket in Object Storage grows each week | `anomaly.sustained_growth` and `optimize.log_retention` |
| One-day spike in data transfer | `anomaly.spike`, one-time impact |
| New Vector DB service in the last month | `anomaly.new_cost` |
| Price per unit of one SKU increases 15 % | `anomaly.unit_rate_change` |
| Annual commitment purchase on day 40 | No anomaly, because effective cost spreads it |
| Support fee on the first day of each month | No anomaly, because it is recurring |
| Lower cost on weekends | No anomaly |
| GPU nodes idle at night | `optimize.gpu_utilization` and `anomaly.off_schedule` |
| Instance with a p95 CPU of 18 % | `optimize.oversized` |
| Volume with no attachment | `optimize.unattached_storage` |
| Metrics with Prometheus-style instance names | Resource identity with the suffix and pattern methods |
| Second September file with 18 restated rows | Conflict and replacement flow |
| Last 2 days with partial data | Provisional days, no anomaly |

The file `expected_findings.yaml` lists the expected findings. The rule tests compare the results with this file.

### 7.2 Import of a user file

```mermaid
sequenceDiagram
    actor User
    participant UI
    participant API
    participant Jobs
    participant Ingestion
    participant Storage
    participant Detection
    User->>UI: Drop file or enter a local path
    UI->>API: POST /imports or POST /imports/from-path
    API->>Ingestion: receive, read, fingerprint, propose mapping
    Ingestion-->>UI: import ID, mapping proposal, and 20 preview rows
    User->>UI: Accept or edit mapping and time zone
    UI->>API: POST /imports/{id}/validate
    API->>Jobs: validation job
    Jobs-->>UI: progress events, then the validation summary and partitions with conflicts
    User->>UI: Commit, with a conflict choice if needed
    UI->>API: POST /imports/{id}/commit
    API->>Jobs: commit job
    Jobs->>Ingestion: write rows and daily rollup in one transaction
    Ingestion->>Storage: commit
    Jobs->>Detection: analysis run job
    Detection-->>UI: run complete, new and changed findings
```

### 7.3 Question to the AI assistant

1. The user types a question of at most 500 characters.
2. Redaction changes known identifiers in the question to pseudonyms.
3. If the endpoint needs consent, the UI gets the preview from `POST /ai/preview` and shows the consent sheet. The user accepts or cancels.
4. `POST /ai/conversations/{id}/ask` starts a job of kind `ai_answer`. The job waits in the queue (section 5.10).
5. In tool mode, the assistant sends the question and the tool list to the AI provider. In guided mode, the assistant classifies the question and runs the tools of its type.
6. In tool mode, the model calls tools. Redaction changes pseudonyms in the arguments to real values. Each call runs locally.
7. Redaction changes each tool result before it goes to the AI provider.
8. The model returns JSON.
9. Answer validation examines the JSON and the numbers.
10. Redaction changes pseudonyms in the answer to real names.
11. The AI log stores the question, the requests, the responses, and the validated answer.
12. The UI gets the answer from the job result. It shows facts with evidence links, possible causes, unknowns, and next steps.

## 8. API

The API server serves the UI static files and a JSON API under `/api/v1`. The OpenAPI schema is at `/api/v1/openapi.json`.

### 8.1 Conventions

1. **Money.** The API sends each amount as an object with a decimal string and a currency code, for example `{"amount": "412.2000000000", "currency": "USD"}`. It never sends money as a JSON number.
2. **Errors.** Errors use the Problem Details format (RFC 9457). Each error has `type`, `title`, and `detail`. The extra field `fix` contains a sentence that tells the user how to fix the problem. A request with fields that are not valid lists each field in `errors`. Its `detail` says the problem of each field in plain words, for example "request_timeout_seconds must be 5 or more." The CLI shows this text.
3. **Long tasks.** Endpoints that start a job return `202 Accepted` and a job ID (section 5.10).
4. **Versions.** The UI, the CLI, and the server ship in one executable, so they always have the same version. A breaking change to the API needs a new prefix, for example `/api/v2`. Plugins and scripts can then keep the old version for one minor release.
5. **Access.** Each request needs the access token (section 10.1).
6. **Unknown paths.** A path under `/api/` with no endpoint gets 404 and a Problem. This includes a path with the wrong version, for example `/api/findings`. It never gets the page of the UI.

### 8.2 Endpoints

| Group | Endpoints |
|---|---|
| Workspace | `GET /workspace`, `GET /coverage` |
| Jobs | `GET /jobs`, `GET /jobs/{id}`, `GET /jobs/{id}/events`, `POST /jobs/{id}/cancel` |
| Imports | `POST /imports`, `POST /imports/from-path`, `POST /imports/sample`, `GET /imports`, `GET /imports/{id}`, `POST /imports/{id}/mapping`, `POST /imports/{id}/validate`, `POST /imports/{id}/commit`, `POST /imports/{id}/cancel`, `DELETE /imports/{id}`, `GET /imports/{id}/rejected.csv`, `GET /imports/{id}/changed.csv` |
| Mapping profiles | `GET /mappings`, `POST /mappings`, `PUT /mappings/{id}`, `DELETE /mappings/{id}`, `GET /mappings/{id}/export`, `POST /mappings/import` |
| Resources | `GET /resources/unlinked`, `GET /resources/identity`, `PUT /resources/identity`, `DELETE /resources/identity/{alias}` |
| Analytics | `POST /query/summary`, `POST /query/breakdown`, `POST /query/trend`, `POST /query/compare`, `POST /query/contributors`, `POST /query/records`, `POST /query/records.csv`, `POST /query/unit-cost`, `POST /query/metric-summary` |
| Saved views | `GET /views`, `POST /views`, `PUT /views/{id}`, `DELETE /views/{id}` |
| Analysis | `POST /analysis-runs`, `GET /analysis-runs`, `GET /rules`, `PUT /rules/{id}/params` |
| Findings | `GET /findings`, `GET /findings/{key}`, `POST /findings/{key}/review`, `DELETE /findings/{key}/review/{event}`, `PUT /findings/{key}/assumptions/{assumption_id}`, `DELETE /findings/{key}/assumptions/{assumption_id}` |
| Suppressions | `GET /suppressions`, `DELETE /suppressions/{id}`, `POST /suppressions/{id}/restore` |
| Prices | `GET /prices`, `POST /prices`, `PUT /prices/{id}`, `DELETE /prices/{id}` |
| Reports | `POST /reports`, `POST /reports/preview`, `GET /reports`, `GET /reports/{id}/download`, `DELETE /reports/{id}`, `POST /reports/{id}/restore` |
| AI | `GET /ai/status`, `GET /ai/settings`, `PUT /ai/settings`, `PUT /ai/key`, `DELETE /ai/key`, `POST /ai/provider/test`, `POST /ai/preview`, `POST /ai/conversations`, `POST /ai/conversations/{id}/ask`, `GET /ai/conversations`, `GET /ai/conversations/{id}`, `GET /ai/log`, `GET /ai/log/{id}`, `DELETE /ai/log`, `POST /ai/log/restore` |
| Settings | `GET /settings`, `PUT /settings`, `GET /schedules`, `PUT /schedules/{id}` |
| Plugins | `GET /plugins`, `PUT /plugins/{name}` |
| Connectors | `GET /connectors`, `POST /connectors/{id}/test`, `POST /connectors/{id}/run` |
| Sources (M8) | `GET /sources`, `POST /sources`, `PUT /sources/{id}`, `DELETE /sources/{id}`, `POST /sources/{id}/test`, `POST /sources/{id}/sync`, `GET /sources/{id}/setup` |

The API has no endpoint that changes external systems.

**AI endpoints.**

- `GET /ai/status` returns `ready`, `local`, `endpoint_host`, `model`, `mode`, `tested_at`, `api_key_store`, and `consent_needed`.
- `GET /ai/settings` returns the `ai` setting with `api_key_set` (true or false) and `api_key_store` (`env`, `keychain`, or `file`). The API never returns the key.
- `PUT /ai/key` stores the API key, and `DELETE /ai/key` removes it. The API cannot change or delete a key from the environment.
- `POST /ai/preview` takes a question and an optional `finding_key`. It returns the redacted question, and the evidence bundle or the tool categories. The preview shows the evidence of a first question only. Its E-IDs start at E1. It does not show the earlier questions of a conversation.
- `PUT /ai/settings` ignores the fields that it does not know. Thus a client can send the body of `GET /ai/settings` again, with its read-only fields.
- `POST /ai/conversations/{id}/ask` returns `202 Accepted` with a job of kind `ai_answer`. With no consent, it returns 409 with the type `consent-required`. The field `accept_provider: true` records consent.
- `GET /ai/conversations/{id}` returns the questions and answers of a conversation. `GET /ai/log/{id}` returns one row of the AI log. Each row of `GET /ai/log` has the host of its AI provider and tells if the AI provider is local.
- Errors of the AI provider use plain words, for example "Nothing answers at 127.0.0.1:11434". The technical error is only in the AI log (`validation_result.provider_error`).
- The tools list of `POST /ai/preview` gives each tool a plain label next to its name, for example "Cost totals for a period".
- The evidence labels use plain words and dates, for example "Compute, Sep 1 to 30, 2026, in EUR". The query reference keeps the exact selection.
- `DELETE /ai/log` deletes the AI log and all conversations. `POST /ai/log/restore` undoes the delete. With `?permanent=true`, the user cannot undo the delete.
- The result of an `ai_answer` job is the field `ai_answer` of the job. It has the answer and the evidence list with E-IDs and F-IDs. It also has the number of statements that answer validation removed.
- An error of the AI provider gives status 502. A missing consent gives 409 with the type `consent-required`. An assistant that is not ready gives 409 with the type `ai-not-ready`. An endpoint that is not valid gives 422 with the type `ai-endpoint-invalid`.
- A report export with an answer that is not valid gives 502 and stores nothing (section 5.7).
- `PUT /settings` replaces all settings except the AI settings.

## 9. CLI

The CLI calls the same core functions as the API. When the server runs, the CLI sends its commands to the server (section 5.2). Each command can write JSON with `--json`. A command that waits for a job shows its progress line only on a terminal. In a script or a log, the line is not useful.

| Command | Action |
|---|---|
| `ccd start [--host H] [--port P]` | Start the local server and open the browser. |
| `ccd sample` | Import the synthetic sample data. |
| `ccd import PATH [--mapping NAME] [--time-zone TZ] [--on-conflict replace\|skip\|cancel]` | Import a file or a folder. |
| `ccd imports [list\|show ID\|delete ID]` | List, show, or delete imports. |
| `ccd mappings [list\|export ID FILE\|import FILE]` | Manage mapping profiles. |
| `ccd summary [--period P] [--by DIMENSION] [--measure M]` | Print a spend summary. |
| `ccd compare --from P1 --to P2 [--by DIMENSION]` | Print a period comparison with the price and volume split. Each change is the exact difference, rounded (section 10.3). The price and volume split shows only when both periods have data on the same share of their days. This is the same as in the UI. It names the part without usage quantity and its reason. Thus the sum of the parts is equal to the change. If the later period is not complete, the changes use only its settled days and the same days of the earlier period. The command then shows the note of the report (section 13.5.8). A missing value has the words of the UI, for example "(no tag)" or "(no resource ID)". |
| `ccd analyze` | Start an analysis run. The result gives the days of the lookback window that the rules examined and the days of data in all. |
| `ccd findings [--status open] [--min-confidence medium] [--fail-on CONDITION]` | List findings. The impact has the label of section 5.4.4, for example "a month if it continues". |
| `ccd findings show KEY` | Show one finding with its evidence, next steps, and history. |
| `ccd review KEY ack\|dismiss REASON\|resolve\|undo` | Review a finding. `reopen` is the same as `undo`. A dismissal with the reason `expected` says until when future findings stay hidden. `--suppress` with another reason is a usage error. |
| `ccd rules [list\|set ID PARAM VALUE]` | Show or change rule parameters. |
| `ccd settings [get KEY\|set KEY VALUE\|export FILE\|import FILE]` | Show or change settings. The AI settings are not part of this command. |
| `ccd report [--period P] [--compare P] [--status open,acknowledged,resolved] [--format html\|md\|csv\|json] [--out FILE] [--redact] [--ai] [--yes]` | Export a report. The defaults are the same as in the Reports screen. The default format is HTML. The default file is `report-<period>.<extension>` in the current folder. With `--redact`, `-ids-hidden` comes before the extension, for example `report-2026-09-ids-hidden.html`. The command makes the empty file before it stores the report. If the file exists or the command cannot write it, the command stops with exit code 1 and stores no report. It never replaces a file. A period with no cost data stops with exit code 2. A `--compare` period that does not end before the period, and `--ai` with `--format csv`, are usage errors with exit code 1. |
| `ccd ask "QUESTION" [--yes] [--conversation ID] [--json]` | Ask the AI assistant. The command prints the four answer sections and then the evidence list: E-ID, label, value, and query. Each call starts a new conversation, unless `--conversation` gives one. If the endpoint needs consent, a terminal shows the preview and asks "Send? [y/N]". With no terminal, the command stops with exit code 4 and the fix "Run it in a terminal or add --yes." A workspace with no cost data stops the command with exit code 2. |
| `ccd ai [status\|test\|set KEY VALUE\|set-key\|delete-key\|log\|delete-log]` | Show or change the AI settings, test the model, and manage the API key and the AI log. `set-key` reads the key from standard input, never from an argument. `set` takes the JSON name of a setting, for example `ccd ai set model llama3.1:8b`. A list setting takes values separated by commas. `test` prints the mode and the result of each test prompt. `delete-log` deletes the AI log permanently. |
| `ccd jobs [list\|cancel ID]` | Show or cancel jobs. |
| `ccd workspace [list\|create NAME\|use NAME\|delete NAME]` | Manage workspaces. With `--workspace`, the list marks that folder as the current workspace. |
| `ccd setup aws\|azure\|gcp [--out DIR]` (M8) | Write the files that create a billing export and the read-only access for the tool. It changes nothing in the cloud account. |
| `ccd sync [--source ID]` (M8) | Import new and changed billing data from the sync sources. |

**Exit codes.** Scripts and CI pipelines can use these codes.

| Code | Meaning |
|---|---|
| 0 | Success. |
| 1 | Usage error, for example an unknown option or a value that is not valid, such as a rule limit out of range. |
| 2 | Data error, for example a file with no valid rows. |
| 3 | Another process holds the workspace lock. |
| 4 | The AI assistant gave no answer. Possible causes: AI is off, the model is not ready, consent is missing, the AI provider failed, or no answer is valid. |
| 10 | A finding matched the `--fail-on` condition, for example `--fail-on "confidence>=high and impact>=100"`. |

## 10. Cross-cutting rules

### 10.1 Security and read-only design

1. **Access token.** The server makes a random access token at each start. It opens the browser with the token in the URL. The UI then changes the token into an `HttpOnly`, `SameSite=Strict` cookie. Each API request needs the cookie or an `Authorization: Bearer` header. The CLI reads the token from `server.json`.
2. **Host validation.** The server rejects each request with a `Host` header other than `127.0.0.1:<port>`, `localhost:<port>`, or a host that the user configured. This stops DNS rebinding attacks from web pages.
3. **No CORS.** The server sends no CORS headers. Other web origins cannot read API responses.
4. **Bind address.** The server binds to `127.0.0.1` by default. If the user binds it to another address, the server shows a warning and disables imports from local paths.
5. **No write APIs.** The codebase has no client library call that writes to a cloud provider. The operation guard (section 5.9) enforces this at run time. A CI test searches the source for write operations of cloud SDKs and fails on a match.
6. **Secrets.** The tool reads a secret from these sources, in this order:
   1. The environment variable with the prefix `CCD_SECRET_`, for example `CCD_SECRET_AI_API_KEY`.
   2. The OS keychain. The service is `cloud-cost-detective`. The account is `<absolute workspace folder>/ai_api_key`.
   3. The file `<workspace>/secrets.yaml`. The tool refuses to read it if its permission is broader than `0600`.

   A save from the UI or the CLI writes to the keychain. If no keychain is available, the save writes to `secrets.yaml` with the permission `0600`. A keychain is not available when the first keychain call fails, for example on Linux with no Secret Service. With `CCD_SECRET_STORE=file`, the tool uses only the file store. The tests and the container image set this variable.

   The deletion of a workspace with `ccd workspace delete` also deletes its keychain item. A save of a key to the keychain removes an older copy from `secrets.yaml`. A delete of a key fails when the keychain gives an error other than "not found". Each keychain call has a time limit of 5 seconds.

   A key that is too long for the macOS keychain goes to `secrets.yaml`, and `api_key_note` in the AI status says so. `CCD_SECRET_STORE` accepts only `file`. Another value is an error. `ccd ai set-key` does not show the key as the user types it in a terminal.

   **API key and endpoint.** The tool stores the endpoint with the API key. It never sends a stored key to another endpoint. Two endpoints are the same when their scheme, host, port, and path are the same. Scheme and host ignore case.

   If the endpoint is different, the test and the questions fail. The reason is "The stored API key is for <endpoint>", and the fix is "Type the API key for this AI provider". The AI status shows this reason and its fix, and the field `api_key_other_host` is true.

   A key from the environment variable goes to each endpoint, because the user sets it for the process. An API error never repeats a value of the request, so it never repeats a key. A save to `secrets.yaml` in place of the keychain first deletes an older keychain item. The save fails if the keychain still gives the older key. An error about `secrets.yaml` never quotes the file.

   The UI shows which store holds each secret. The API never returns a secret. Logs never contain secrets, and the AI log stores no headers. Known limit: on macOS, `go-keyring` gives the secret to `/usr/bin/security` as a command argument. A process list can thus show it for a short time.
7. **Untrusted text.** The tool never trusts text from source files. This applies to every output: the UI (React escapes text), reports (section 5.7), and AI prompts (section 5.8.4).
8. **Container.** The image binds to `0.0.0.0` inside the container. The documented command publishes the port on the host loopback only:

   ```text
   docker run -p 127.0.0.1:8740:8740 -v ~/.cloud-cost-detective:/data ghcr.io/<org>/cloud-cost-detective
   ```

   The container prints the URL with the token at start. Imports from local paths use paths inside the container, so the user must mount the source folder.
9. **Notice.** The UI shows the text "This tool does not change your infrastructure" next to each next-step list.
10. **AI provider connection.** An endpoint that is not local must use HTTPS. The validation of the AI settings rejects `http` for such an endpoint. The fix is "Use an https endpoint, or use an SSH tunnel to localhost." The HTTP client never follows a redirect to another host.

### 10.2 Privacy

1. The tool sends no telemetry.
2. The built-in code makes network calls only to configured connectors and to the configured AI provider.
3. The AI assistant is off by default. A local AI provider keeps all data on the computer. Before data goes to a hosted endpoint, the user gives consent (section 5.8.3).
4. The user can delete a workspace. The deletion deletes the database, the archive, the AI log, the pseudonym map, the keychain item, and `secrets.yaml`.
5. Deletion of the AI log keeps the pseudonym map. The map never goes off the computer.

### 10.3 Money and numbers

1. The backend calculates all money with `apd.Decimal`. It rounds only when it shows a value, with the round-half-even method.
2. Shown amounts use the minor units of ISO 4217 for each currency. For example, USD has 2 decimal places, JPY has 0, and BHD has 3. Percentages have 1 decimal place.
3. The backend calculates totals from the exact values, not from the rounded values. A shown total can thus differ from the sum of its shown parts by one minor unit. The method appendix of each report gives this information.
4. A change is the exact difference, rounded. It can differ by one minor unit from the difference of the rounded amounts. The CLI, the reports, and the UI use this rule.
5. The frontend never calculates money. It formats the decimal strings from the API. Charts change amounts to floating-point numbers only to draw the chart. Labels and tables use the decimal strings.

### 10.4 Correctness and testing

1. **Golden data sets.** The test suite includes the sample data set and small hand-made data sets with known totals. Each analytics function has tests against these totals.
2. **Property tests.** Property tests with `rapid` show these properties:
   - A re-import never changes totals.
   - An import and then its deletion give the original totals, also after a replacement.
   - Two equal rows in one file count as two charges.
   - The sum of the price effect and the volume effect equals the total change.
   - A redaction and then the reverse map give the original text.
3. **Rule tests.** Each rule has four types of test:
   - A true finding.
   - A normal fluctuation that must not make a finding.
   - A short history that must give `not_enough_history`.
   - The same data with two different run dates must give the same findings.
4. **Sample data tests.** The results of the sample data set must match `expected_findings.yaml`.
5. **Savings tests.** Tests show that each estimate is less than or equal to the baseline cost. They also show that no sum mixes currencies.
6. **Time tests.** Tests use sources in UTC and in `America/Los_Angeles`, and periods across a daylight saving change.
7. **AI tests.** The tests use a fake model server, not a live model. The fake is in `internal/ai/aitest` and is compatible with the OpenAI chat-completions format. It records each request and plays a script of responses. A script can contain text, tool calls, JSON that is not valid, a 401 answer, or a slow answer.

   With sharing off, a test makes sure that no recorded request contains a real account or resource ID. The Go end-to-end tests use the same fake, and the Playwright tests start a small Node fake.
8. **Security tests.** Tests send requests with a wrong `Host` header and with no token. Tests export billing data that contains formulas and HTML. Tests run each connector guard against a write operation.
9. **UI tests.** Playwright tests run the sample-data flow from first start to report export.
10. **Benchmarks.** A benchmark in CI measures the targets in section 10.5 on a generated data set of 5 million rows.

### 10.5 Performance targets

| Operation | Target on a 2023 laptop |
|---|---|
| Import of 1 million rows | Less than 30 seconds |
| Overview query on 5 million rows | Less than 1 second |
| Explore query on a rollup tag key, 5 million rows | Less than 1 second |
| Full analysis run on 5 million rows | Less than 20 seconds |

The daily rollup makes these targets possible. A query that reads cost records directly has no target. The UI warns the user before such a query.

### 10.6 Extensibility and plugin trust

Section 5.11 describes the plugin types. The trust rules depend on the type:

1. **Mapping profiles** are data. The tool loads them with no warning.
2. **YAML rules and WASM rules** run in a sandbox. They cannot send data or read files. The user enables each one in the settings, because its findings appear in the UI. The UI shows the name, the version, and the text: "This rule runs in a sandbox. It can read your cost data but cannot send it anywhere."
3. **Connector programs** run as separate processes with the permissions of the user. They can use the network. The user enables each one in the settings. The UI shows the name, the version, the permissions list, and the text: "This connector is third-party code. It runs with your user permissions and can send data over the network."
4. The `plugin_state` table records each enablement with the SHA-256 hash of the plugin file. If the file changes, the tool disables the plugin until the user enables it again.
5. Built-in rules and connectors are part of the executable. They follow all rules in this document.

### 10.7 Localization

The first release has English text only. The UI keeps all text in message catalogs in ICU MessageFormat. Thus translations need no code changes. The UI formats numbers and dates with the browser `Intl` API and the number format setting.

## 11. Repository layout

```text
cloud-cost-detective/
├── cmd/ccd/                # main package: CLI commands and server start
├── internal/
│   ├── api/                # HTTP routes, schemas, access token, host validation
│   ├── jobs/               # job queue and progress events
│   ├── ingest/             # receive, read, map, validate, normalize, deduplicate
│   ├── identity/           # resource identity match methods
│   ├── storage/            # DuckDB access, embedded SQL migrations, daily rollup, locks
│   ├── analytics/          # measures, time rules, functions, price and volume split
│   ├── stats/              # median, MAD, modified z-score, Theil-Sen slope
│   ├── detection/          # rule runner and rule interface
│   │   └── rules/          # built-in anomaly and optimization rules, next-step templates
│   ├── savings/            # savings estimates, user prices, measured savings
│   ├── findings/           # identity, lifecycle, priority, review, suppressions
│   ├── reports/            # snapshots, templates, output safety
│   ├── redact/             # pseudonyms, identifier scan, and the reverse map for reports and AI
│   ├── ai/                 # AI provider adapters, modes, tools, redaction, answer validation
│   │   └── aitest/         # fake model server for tests
│   ├── connectors/         # built-in read-only connectors and the operation guard
│   ├── plugins/            # YAML rules, WASM host (wazero), connector program host (go-plugin)
│   ├── sync/               # sync sources, schedule, and the setup helper (M8)
│   ├── secrets/            # keychain, environment, and file stores
│   └── sample/             # synthetic data generator and expected findings
├── sdk/                    # public Go SDK for WASM rules and connector programs
├── proto/                  # gRPC service definition for connector programs
├── web/                    # React app (see section 13), embedded in the executable
├── mappings/               # built-in mapping profiles (YAML)
├── docs/                   # user and developer documentation
│   └── permissions/        # minimum read-only policies for each connector
└── e2e/                    # Playwright tests and benchmarks
```

Unit tests and property tests are next to the code, in `_test.go` files. Golden data sets are in `testdata/` folders next to the tests.

## 12. Milestones

Each milestone gives a complete tool that people can use.

| Milestone | Scope |
|---|---|
| M1: Billing analysis | Import of CSV, gzip, and Parquet files by upload or local path. Mapping, time zones, tags, validation, duplicates, and replacement. Jobs, the daily rollup, and the time rules. Analytics with the price and volume split. Sample data. Access token and host validation. Overview, Explore, and Data screens. CLI. |
| M2: Findings | Anomaly rules with the history scan. Findings with evidence, impact, confidence, risk, lifecycle, review, and suppressions. Findings screens, and "What to check next" on the Overview. |
| M3: Reports | HTML, Markdown, CSV, and JSON reports with redaction and output safety. Stored report snapshots, the Reports screen, and `ccd report`. No savings section until M5, and no AI text until M4. |
| M4: AI assistant | Secret store and AI settings. AI provider adapter, capability test, tool and guided modes, redaction in both directions, consent, conversations, evidence preview, answer validation, and the AI log. Ask panel, `ccd ask`, `ccd ai`, and "Include AI explanations" in reports. The unit-cost and metric tools are part of M5. |
| M5: Metrics | Metrics and inventory import, resource identity, the optimization rules, the savings component with user prices and assumption overrides, and measured savings. Anomaly findings need no savings estimate, so the savings component comes with the first rules that make estimates. |
| M6: Connectors | Operation guard, Prometheus, Kubernetes, OpenCost, and Docker connectors, and the published permission policies. |
| M7: Plugins | Plugin host, YAML rules, WASM rules, connector programs, the Go SDK, the `.proto` file, and plugin trust in the settings. |
| M8: Automatic billing sync | Setup helper for AWS, Azure, and Google Cloud. FOCUS export and AWS Cost and Usage Report readers for S3 and Azure Storage, and a BigQuery reader. `ccd sync`, the server schedule, and the Sources section in Settings and on the Data screen (section 5.12). Optional: quick start from cost APIs. |
| Later | Budgets and notifications. Forecasts with ranges. Before-and-after comparisons. A Python SDK for connector programs, if users ask for it. Translations. Optional team hosting. Approval-based change workflows. |

M1 to M3 make the "Initial scope" of the product description. M4 adds item 8 of that scope.

The "Later" items need their own design documents. The approval-based change workflow must not weaken the read-only rule in section 10.1. It must be a separate, optional component.

## 13. User interface

This section describes the web UI: the design direction, the design tokens, each screen, and the frontend structure. The CLI in section 9 and the web UI call the same core functions.

### 13.1 Brief

**Subject.** The product is a local tool that reads a cloud bill and explains it.

**Audience.** Developers and small teams who pay a cloud bill but have no FinOps specialist. They know Docker and Kubernetes. They do not know words like "amortized cost" or "blended rate".

**Primary job.** In less than one minute, the user must know three things:

1. How much they spent.
2. What changed, and why.
3. What to check next.

After that, the user must be able to examine every number down to the billing rows that make it.

**Ease-of-use principles.**

1. **Answer first, evidence second.** Each screen starts with a plain sentence that answers the question of the screen. Charts and tables follow as proof.
2. **Every number is a link.** A click on any amount opens the cost records that make it, with the source file and row number.
3. **One primary action for each screen.** The screen shows one filled button only.
4. **Value before setup.** One click loads sample data. The user sees a full overview before they import their own file.
5. **Sensible defaults.** The default period is the last full month. The default comparison period is the month before it. The user changes nothing to get a useful first view.
6. **Undo, not "Are you sure?".** Review actions are reversible with one click. Only the deletion of an import asks for confirmation, because it changes totals.
7. **Plain words.** The UI uses the words of the user, not the words of a billing console.

### 13.2 Design direction: the marked statement

When people investigate a bank statement, they print it, take a highlighter, and mark the rows that matter. Then they write notes in the margin. Cloud Cost Detective uses this act as its visual idea.

- **The statement** is the base. It has calm paper, dark ink, and clear rows of figures. It looks like a document that you can trust.
- **The highlighter** is the one bold element. It marks evidence: the rows, bars, and numbers that support a finding. Nothing else uses this color.
- **The margin note** is the finding. It sits next to the data that proves it and points to it.

This idea has a function. The highlighter tells the user "this is the evidence" at a glance. It connects the explanation to the data. This connection is the central promise of the tool.

### 13.3 Design tokens

#### 13.3.1 Color

| Token | Light | Dark | Use |
|---|---|---|---|
| `paper` | `#F5F6F8` | `#151A22` | Page background. A cool grey-white, like printed statement paper. |
| `sheet` | `#FFFFFF` | `#1C222C` | Tables, the chart area, and panels. |
| `ink` | `#1C2433` | `#E4E8EE` | Text, total bars, and primary buttons. A blue-black, like pen ink. |
| `bar-quiet` | `#8A93A3` | `#6F7A8C` | Bars of a chart with one series, so the chart stays calm. |
| `graphite` | `#5B6475` | `#9AA3B2` | Secondary text, axes, and units. |
| `rule` | `#DCE0E6` | `#2C3440` | Table lines and borders. |
| `marker` | `#FFE45C` | `#E3C93F` | Highlighter. Evidence marks only. Text on `marker` is always `#1C2433`. |
| `up` | `#B23A2B` | `#F07F6E` | Cost increases. |
| `error` | `#B23A2B` | `#F07F6E` | Errors: field errors, problem notes, and the message that the tool cannot reach its server. It has the values of `up`, but a different meaning. |
| `down` | `#23775A` | `#5FC49C` | Cost decreases and savings. |
| `focus` | `#2F5BD3` | `#7E9CF2` | Keyboard focus ring and text links. |
| `series-1` to `series-6` | `#0576BD`, `#F5637D`, `#719901`, `#4918CC`, `#911470`, `#BC42F7` | `#1F98ED`, `#B74B5E`, `#8C9510`, `#684FF9`, `#FE1F9D`, `#AF33BB` | Charts with more than one series. A hash of the series value picks the slot, so any two colors can be next to each other. All pairs passed the color-blind and normal-vision separation tests and have 3:1 contrast on `sheet`, in both themes. Yellow, red, and the `down` green are not in the set, because the highlighter, cost increases, and cost decreases use them. |
| `series-other` | `#B4BAC4` | `#4A5363` | The "Other" series. A hatch in this color marks cost with no value, for example "(no resource ID)". |

A series keeps its color in every view, because the color follows the series value, not its rank. Two series of a chart can have the same slot, so a color can change when the set of series in the chart changes. Each chart with more than one series has a legend.

Color never carries meaning alone. Each increase has a "+" sign and the word "more". Each decrease has a "−" sign and the word "less". Each evidence mark also has an evidence number, for example "E2".

#### 13.3.2 Value types and measures

The tool must never let an estimate look like an actual amount. The UI uses one visual rule everywhere: in charts, tables, and reports.

| Value type | Chart mark | Number format |
|---|---|---|
| Actual cost | Solid fill: `bar-quiet` for one series, a series color for more series, `ink` for totals | `4,812.40 USD` |
| Estimated cost | 45° hatch in `ink` | `≈ 310.00 USD est.` |
| Allocated cost | Dotted outline, light fill | `1,200.00 USD alloc.` |
| Provisional day | The normal fill at 45 % opacity with a dashed top edge | `96.10 USD provisional` |
| Potential savings | Range bar with hatch | `120–310 USD a month, potential` |
| Measured savings | Solid `down` fill | `214.00 USD a month, measured` |

Every chart with more than one value type shows a legend with these marks.

The measure (section 5.3.1) is a separate choice. A switch shows the three options side by side, each with one line of help text. The switch has a fixed size, so a new choice never moves the controls around it:

- **Effective cost** (default): "Purchases such as reserved instances are spread over the months that they cover."
- **Billed cost**: "The amounts on your invoice."
- **List cost**: "The cost at public prices, with no discounts."

If the data has no effective cost column, the switch shows a note: "Your file has no effective cost. Effective cost equals billed cost."

With list cost, the notes of the answer give the cost of the records with no list cost, for each period. An example is "150.00 USD of costs in September have no list cost and are not in the totals." The switch keeps its size. `ccd summary` and `ccd compare` print the same sentence for `--measure list`.

#### 13.3.3 Currency rule

- Every amount shows its currency code, for example `412.00 EUR`. The UI never shows an amount with only a symbol.
- The UI never adds amounts in different currencies. If the workspace has two currencies, each summary repeats for each currency. Charts become one small chart for each currency.
- A note explains this at the first appearance: "The tool shows EUR costs separately. It does not convert currencies."
- Each currency uses its own number of decimal places (section 10.3), for example 0 for JPY.

#### 13.3.4 Typography

The UI uses one type family in two cuts. Both cuts come from the Braille Institute: **Atkinson Hyperlegible Next** and **Atkinson Hyperlegible Mono**. The Braille Institute designed the family for maximum character recognition. It makes `0` and `O`, and `1`, `l`, and `I`, clearly different. In a tool that is full of resource IDs and amounts, this is a direct benefit.

| Role | Face | Size and line height | Weight |
|---|---|---|---|
| Answer sentence (overview headline) | Next | 34 / 42 px | 500 |
| Screen title | Next | 26 / 34 px | 600 |
| Section heading | Next | 20 / 28 px | 600 |
| Body | Next | 16 / 24 px | 400 |
| Table text | Next | 14 / 20 px | 400 |
| Amounts in table columns | Mono | 14 / 20 px | 400 |
| Resource IDs, formulas, file names | Mono | 14 / 20 px | 400 |
| Small notes | Next | 13 / 18 px | 400 |

- The scale uses a ratio of about 1.25.
- The Mono cut has one job. It aligns digits in columns and shows text that the user can copy into a terminal. Labels never use it.
- Text columns are 72 characters wide or less.
- Labels use sentence case. The UI has no all-caps labels.

#### 13.3.5 Layout and space

- The spacing scale is 4, 8, 12, 16, 24, 32, 48, and 64 px.
- The content width is 1200 px or less, and the content aligns to the left. Text blocks align to the left edge of the content. Amounts align to the right in all tables.
- Controls, such as buttons and inputs, have a corner radius of 6 px. Data surfaces, such as tables and charts, have a corner radius of 0 px. Data surfaces look like a printed sheet. Controls look like things you press.
- Elevation: only drawers and menus have a shadow. Tables and sections use `rule` lines, not shadows.

#### 13.3.6 Motion

- **One orchestrated moment.** After the first import, the bridge chart on the Overview draws each contributor row in sequence, top to bottom. Then the highlighter mark sweeps across the contributor that a finding explains. The full sequence takes about 900 ms. It shows the user how the total changed, step by step.
- **Response motion only, after that.** A drawer opens with a slide from the right. A table row expands to show detail. A dismissed finding leaves the list and an "Undo" message appears.
- When the system setting "reduce motion" is on, all motion stops. Elements appear in their final position.

#### 13.3.7 Review of the plan against generic defaults

Before the screen design, we compared the plan with the default look of many generated dashboards. These parts changed:

| First idea | Problem | Change |
|---|---|---|
| A row of four KPI tiles at the top of the Overview | This is the default dashboard header. It shows numbers but not what they mean. | One answer sentence, then the bridge chart that explains the change. |
| Findings as a grid of rounded cards with shadows | Cards hide the order of priority and make comparison hard. | A ranked list with aligned columns, like a ledger. |
| Dark navy theme with a neon green accent | A common "developer tool" default. It has no relation to bills. | Light statement paper with ink and a highlighter. Dark theme is available. |
| A tracked all-caps label above each section | Template decoration. It adds no information. | Plain sentence-case headings only. |
| Monospace for all numbers and small labels | A common default that reduces readability. | Mono only for table amount columns, IDs, and formulas. |
| Left sidebar with icons | Five sections do not need a sidebar. Tables need the width. | A top bar with five text links. |

### 13.4 Global structure

#### 13.4.1 Navigation

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Cloud Cost Detective   Overview  Explore  Findings (9)  Reports  Data        │
│                    Settings   (•) Data: Jun 3 to Oct 10, 2 accounts   Ask    │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Overview.** It shows where the money goes and what changed.
- **Explore.** It answers free questions about cost, by any dimension and period.
- **Findings.** It shows the ranked list of things to examine.
- **Reports.** It lets the user export a report.
- **Data.** It shows the imports, the data coverage, and the mapping profiles.
- **Coverage line.** It always shows the date range and the number of accounts. A click opens Data. If the data has gaps, the line says "Data: 3 days missing" in `up` color. If the newest days are provisional, the line adds "last 2 days provisional".

  The short text from 960 to 1339 px keeps this state, for example "Data to Oct 10 · 2 provisional". At 1340 px and wider, the line shows its full text. Below 960 px, the line is in the menu, and "Ask" stays next to "Menu". If the workspace has no data, the line says "No data yet", and a click opens the import flow.
- **Job progress.** While a job runs, a thin line under the top bar shows its name and progress. An example is "Importing billing-sep.csv, 40 %". A click opens the job details. The user can use the rest of the tool during the job. The line does not show `ai_answer` jobs, because the Ask panel shows their progress.
- **Ask.** It is a text button with a fixed width at the end of the top bar. It opens the Ask panel. The button shows also when AI is off. The panel then explains the feature and links to Settings. The rest of the tool works the same. The first-start screen does not show the button.
- **Settings.** It is a text link at the end of the navigation.

#### 13.4.2 Records drawer

Every amount in the tool is a link. A click opens the records drawer from the right.

```text
                                   ┌──────────────────────────────────────────┐
                                   │ 612.40 USD                         Close │
                                   │ Object Storage, prod-main, Sep 2026      │
                                   │ minus Aug 2026                           │
                                   │──────────────────────────────────────────│
                                   │ 1,284 cost records                       │
                                   │ Date     Resource         SKU    Amount  │
                                   │ Sep 30   logs-archive-eu  STD    41.20   │
                                   │ Sep 30   media-uploads    STD    12.05   │
                                   │ ...                                      │
                                   │──────────────────────────────────────────│
                                   │ Source: billing-sep.csv, rows 2 to 9,811 │
                                   │ Imported Oct 2 with profile "Generic"    │
                                   │ Query: compare(service=Object Storage..) │
                                   │                                          │
                                   │ Open in Explore      Download CSV        │
                                   └──────────────────────────────────────────┘
```

The drawer shows the query reference from analytics. A user can thus repeat the calculation.

A charge that is longer than one day counts only its days inside the period (section 5.3.4, rule 3). Its row shows that part next to the full amount, for example "0.50 of 15.00 USD". Thus the sum of the records is equal to the amount in the heading. The drawer shows active records only. The import detail shows superseded records.

A change has two periods. The drawer shows a button for each period with the total of that period, for example "Sep 2026: 4,247.45 USD". The list and the download hold the records of the selected period, and the download button names that period. Each row of the file has the part of its cost inside the period. This part is in `period_effective_cost` and the other `period_` columns. Thus the sum of the rows is equal to the total of the period.

#### 13.4.3 Keyboard

| Key | Action |
|---|---|
| `/` | Go to the Explore query sentence. |
| `g` then `o`, `e`, `f`, `r`, `d` | Go to Overview, Explore, Findings, Reports, or Data. |
| `j` / `k` | Next or previous row in a list. |
| `Enter` | Open the selected row. |
| `a` | Open the Ask panel. |
| `?` | Show all shortcuts. |

All functions also work with a mouse or touch input. All elements have a visible `focus` ring.

#### 13.4.4 Connection problems

- **Link with no access.** The server makes a new access token at each start. A link that goes to another browser has no token. If the server refuses the token, the UI shows one page with the title "No access to this app". The page says: "Open this app from the address that ccd start printed." The server page for a link with a wrong token has the same words.

  After the first refusal, the UI sends no more requests. The browser tab keeps the path of the link. If the user opens the address of `ccd start` in the same tab, the UI then opens that path.
- **No answer.** If the server does not answer, one message shows under the top bar. It tells the user to start the server again. The message is one short paragraph in the page flow, so the page moves only a small distance. While the page scrolls, the message stays under the top bar. The scroll padding includes its height, so a focused control is never under it. The sections of the screen do not repeat this message. The UI removes the message when a request is successful again.

  A screen that did not load has a "Try again" button. If the server did not answer, the button loads the route again. Else the button loads the page again.

### 13.5 Screens

#### 13.5.1 First start (empty workspace)

The first screen has one job: to show value with no setup.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Cloud Cost Detective                                                         │
│                                                                              │
│   See where your cloud money goes.                                           │
│                                                                              │
│   Everything runs on this computer. Nothing leaves it.                       │
│                                                                              │
│   [ Try with sample data ]     Import a billing file                         │
│                                                                              │
│   The sample is 120 days of made-up costs for a small team,                  │
│   with some problems hidden in it. Can you find them?                        │
│                                                                              │
│   ┌ Drop a CSV, compressed CSV, or Parquet file here ─────────────────────┐  │
│   │                                                                       │  │
│   └───────────────────────────────────────────────────────────────────────┘  │
│   Which file? See how to export your bill from AWS, Azure, or Google Cloud.  │
└──────────────────────────────────────────────────────────────────────────────┘
```

- "Try with sample data" is the primary button. It imports the sample and opens the Overview with the bridge chart animation.
- A drop of a file anywhere on the page starts the import flow.
- The link "Import a billing file" also accepts a local file or folder path.
- The export help link opens short guides for each cloud provider.

#### 13.5.2 Import flow

The import flow is a real sequence, so it shows numbered steps. It opens as a full page.

```text
 1 Choose file  ──  2 Match columns  ──  3 Review problems  ──  4 Import
```

**Step 1: Choose file.** The step has a drop area, a file button, and a field for a local file or folder path. The example in the path field is a path in the home folder of the server, for example `/Users/ann/billing/2026-09.csv` on macOS. The server gives it as `path_example`. The tool accepts CSV, compressed CSV (`.csv.gz`), and Parquet files. A folder becomes one import. If the import fingerprint matches an earlier import, the flow stops here:

> This file is already imported (Oct 2, 12,402 rows). Nothing new to add.
> [Open that import]  [Choose another file]

If the earlier import is not finished, the flow says where it waits instead. An example is "It waits for its column match", with the action "Continue import".

**Step 2: Match columns.** The tool proposes a match for each field. The user only fixes what is wrong.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Match columns                      Saved profile: [ Detect automatically ▾ ] │
│                                                                              │
│ Required                                                                     │
│ Charge date       [ usage_date      ▾ ]  2026-09-01, 2026-09-01, 2026-09-02  │
│ Cost              [ cost            ▾ ]  12.40, 0.03, 101.22                 │
│ Currency          [ currency        ▾ ]  USD, USD, USD                       │
│ Service           [ product_name    ▾ ]  Object Storage, Compute, DNS        │
│                                                                              │
│ Optional, adds more detail                                                   │
│ Resource ID       [ resource_id     ▾ ]  vol-0a1f..., i-07c2..., (empty)     │
│ Account           [ account_id      ▾ ]  1234-5678, 1234-5678                │
│ Tags              [ tag:* columns   ▾ ]  env=prod, team=api                  │
│ Charge category   [ Not in file     ▾ ]  The tool guesses from the sign.     │
│ Cost kind         [ All actual      ▾ ]                                      │
│ Effective cost    [ Not in file     ▾ ]  The tool will not spread purchases. │
│ Time zone         [ UTC             ▾ ]  Daily totals use this time zone.    │
│ ...                                                                          │
│                                                                              │
│ Save as profile: [ My AWS export      ]                                      │
│                                                  Back   [ Continue ]         │
└──────────────────────────────────────────────────────────────────────────────┘
```

- Each field shows three sample values from the file. The user sees the result of a match before the next step.
- If a required field has no match, the field shows an error. An example is "Choose the column that holds the charge date. Without it, the tool cannot place costs in time."
- If the file has no currency column, the field "Currency" changes to a selector. The user selects one currency for the whole file.
- Optional fields explain what they enable, for example "Resource ID: needed for findings about single resources".
- The time zone comes from the profile, for example `America/Los_Angeles` for Google Cloud. The user changes it only when the profile is wrong.
- Tags can come from one column or from all columns with a prefix, for example `label_`. If the samples of the Tags column are not tags, the field shows a warning.
- The decimal separator is a point or a comma. A file with the delimiter `;` and amounts such as `5,41` starts with a comma (section 5.1.3). A profile with no decimal separator keeps the current choice.
- The proposal can find no date column and no cost column. Then the step asks: "This file has no cost or date columns. Is it a billing export?" The action "Choose another file" cancels the import and returns to step 1.
- A saved profile can expect a column that the file does not have. The field then has no match. A required or an optional field says why, for example "Generic FOCUS expects EffectiveCost, which is not in this file." The fields under "More fields" keep their help text.
- If "Continue" finds errors, the focus moves to the first field with an error. Thus a small screen shows the error.
- "Save as profile" saves the mapping as a new profile. If the user returns to this step and continues again, the flow updates the profile that it saved. The field then shows "Updates the profile My AWS export".

**Step 3: Review problems.** The step shows a short summary. Each line expands to show the rows.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Review problems                                                              │
│                                                                              │
│ 12,402 rows are ready to import.                                             │
│                                                                              │
│ 3 rows have errors. The tool will skip them.                    Show rows ▾  │
│ 1,204 rows are already in the workspace. The tool will skip them.            │
│                                                                 Show rows ▾  │
│ 860 rows have no resource ID. They still count in all totals.   Show rows ▾  │
│ The file has 2 currencies: USD, EUR. They stay separate.                     │
│                                                                              │
│ 18 rows changed since the last import of September.             Show rows ▾  │
│ Cloud providers sometimes restate past charges. What should happen?          │
│   (•) Replace September 2026 for account prod-main                           │
│   ( ) Keep the old data and skip these 18 rows                               │
│                                                                              │
│                                          Back   [ Import 12,402 rows ]       │
└──────────────────────────────────────────────────────────────────────────────┘
```

- The button label states the exact action and the count.
- Each problem line has the same form, for example "12 rows have no resource ID." Some amounts are numbers with the other decimal separator. These amounts have a line of their own, which tells the user to change the separator.
- The list of changed rows shows 20 rows. A download gives all changed rows as a CSV file. The file gives each amount as a number with all decimals, and the currency in a separate column.
- The help text of "Replace" says: "The old rows stay in the workspace as replaced rows. If you delete this import later, the tool restores them."
- The question about restated charges comes first, before the other problems. The help text of each choice is on a line under the choice.
- An optional field can be empty in every row. Then it is one note about the file, for example "Sub-account is empty in this file." The note has no rows to show.
- The user can keep the old data when no row is new. Then the button says "Nothing new to import" and is off. The button keeps the same width for both choices.
- "Cancel import" is in the page header from step 2. Before step 2, nothing has started, so the header has no action.
- Another tab or window can commit the same import. The flow then shows the real state when the window gets the focus again. It also shows it when its own commit fails: "This file is already imported (…)" with "Open that import".

**Step 4: Import.** The import runs as a job. A progress bar shows the step and the percent. "Cancel import" stops the job and writes nothing. The user can leave the page. The top bar then shows the progress.

At the end, a message says "Imported 12,402 rows. 3 new findings." with the actions "Open overview" and "See findings". If the analysis run detected ended findings again, the message adds "2 findings are back." The message shows one time, in the page. After a reload of this step, the count of new findings comes from the first analysis run that started after the commit.

- If the commit ends before the cancellation, the rows stay. The flow then says "The import finished before the tool could cancel it."

**Browser history.** The browser Back button goes to the previous step. When the user continues from step 2, the address of step 2 gets `step=match`. When the check of the rows ends, the flow adds a new address for step 3. Thus Back from step 3 opens step 2, and Forward opens step 3 again.

#### 13.5.3 Overview

The Overview answers "Where is our money going?" and "What caused the change?". The bridge chart is the memorable element of the tool.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ [ September 2026 ▾ ] compared with [ August 2026 ▾ ] [Effective|Billed|List] │
│                                                                              │
│ You spent 4,812.40 USD in September.                                         │
│ That is 1,036.10 USD more than August (+27 %).                               │
│ Three changes explain 85 % of the increase.                                  │
│                                                                              │
│ How August became September                                                  │
│                                                                              │
│ August                3,776.30  ███████████████████████████                  │
│ Object Storage          +612.40                            ▓▓▓▓▓  E          │
│ GPU compute             +301.90                                 ▓▓▓          │
│ New: Vector DB          +190.00                                    ▓▓        │
│ Compute credits          −68.20                                  ░           │
│ 11 other services         −0.00                                              │
│ September             4,812.40  ██████████████████████████████████████       │
│                                                                              │
│ Credits and refunds this month: −142.00 USD. Net cost: 4,670.40 USD.         │
│──────────────────────────────────────────────────────────────────────────────│
│ What to check next                                      See all 9 findings   │
│                                                                              │
│ Object Storage grew 42 % in 3 weeks     120–310 USD a month   Medium conf.   │
│ New service: Vector DB, 190 USD         Cost increase          High conf.    │
│ GPU nodes idle at night                 Not estimated          Low conf.     │
│──────────────────────────────────────────────────────────────────────────────│
│ Where the money goes                                     Explore all costs   │
│                                                                              │
│ By service     Compute 41 %  Object Storage 23 %  GPU 14 %  Other 22 %       │
│ By account     prod-main 78 %  staging 22 %                                  │
│ By tag env     prod 71 %  staging 19 %  (no tag) 10 %                        │
│                                                                              │
│ Daily cost, last 90 days                                                     │
│ ▁▁▂▁▂▂▁▂▃▂▂▃▃▂▃▃▄▃▄▄▅▄▅▅▆▅▆▆▇                                                │
│──────────────────────────────────────────────────────────────────────────────│
│ Also in this workspace: 820.00 EUR in account eu-prod. Shown separately.     │
│ Open EUR overview                                                            │
└──────────────────────────────────────────────────────────────────────────────┘
```

**Answer sentence.** The tool writes this sentence from analytics results with a fixed template. It is not AI text. Its variants include "less than", "about the same as" (change below 2 %), and "This month is not complete. It has 10 of 31 days." for partial periods.

If the two periods have different day counts, the sentence adds the daily average, for example "or 31.20 USD more each day". "About the same" then needs a change below 2 % in the total and in the daily average. Otherwise the sentence says both, for example "That is about the same as August in total, but 3.80 USD more each day (+2.8 %)."

If a period has days with no data, the sentence compares the daily averages over the days with data. An example is "On the days with data, that is 3.20 USD less each day than September (−2.3 %)." "About the same" then also uses the daily averages. These averages do not include the provisional days. A note says so: "The averages do not include the last 2 days, which can still change."

If the earlier period has no data, the sentence says "There is no data for May. Import it to compare.", and the Overview shows no bridge chart. If the current period has no data, the sentence says the same for the current period. The sentence never counts provisional days without the note "The last 2 days can still change."

**Bridge chart.** It is a horizontal waterfall chart from the previous total to the current total. Each row is one contributor from `analytics.contributors`.

- Rows read top to bottom, like a calculation.
- Increases use `up`, decreases use `down`, and totals use `ink`.
- A change of zero has no row and no bar.
- The rest row, for example "9 other services", opens the records of all other values.
- The contributor that a finding explains carries the `marker` highlight and the evidence mark "E". A click on the mark opens that finding.
- Each contributor row expands to show the price and volume split (section 5.3.5). An example is "Usage +540.10 USD, price +72.30 USD". The part without usage quantity follows with its reason. An example is "Without usage quantity: −25.00 USD. Credits have no usage quantity."

  A row with only new items says so. An example is "New in October: +100.80 USD". If the split is not available, the row says why. An example is "No usage quantity in the file".
- A click on the row name opens Explore with a filter for that contributor and the two periods.
- Below the chart, a "Show as table" control shows the same values as a table. Screen readers use this table, and users can copy it.
- The bars always show totals. If a period has days with no data, a note above the bars says so. An example is "The bars show totals. October has data on 10 of 31 days."
- A month that is not complete compares its settled days with the same days of the earlier month. An example is October 1 to 8 and September 1 to 8. The caption names these days. A note says why: "October is not complete, so the bars compare its first 8 days with the same days of September." The answer sentence still compares the daily averages of the whole months.
- If the two periods have data on a different share of their days, the totals do not compare. The changes then have no `up` and `down` colors. The note adds "Thus the bars have no up or down colors."
- A value is "New" only when the earlier period has data on all its days. A value is "Removed" only when the later period has data on all its days. Otherwise a missing day can hold the cost of the value. The same rule applies to each account of the currency. An account with no data on some days of a period gets a note, for example "kunde-österreich has no data for August."

**What to check next.** This section shows the top three open findings by priority. Each row opens the finding detail.

**Where the money goes.** This section shows share bars for service, account, and the most used tag key. A click on a segment opens Explore with that filter. The "Other" segment opens Explore with a filter that removes the shown values. With no cost in the period, the section says so and asks the user to choose another month. If less than 50 % of the cost has tags, a note says so: "Only 34 % of costs have tags. Tag views may be incomplete."

**Daily cost.** The daily trend shows the same last 90 days as Explore. They end at the reference date. The provisional days come after them with the provisional mark from section 13.3.2, and the caption counts them.

**Period.** The Overview opens on the newest month with data on all of its days up to the reference date. If no month is complete, it opens on the month of the reference date. A month in the address after the data end date also opens this month.

**Multiple currencies.** The Overview shows the main currency, which is the currency with the most cost. A line at the bottom links to the overview of each other currency.

**Address.** The address can name a currency and a comparison month. A currency that the workspace does not have gives the main currency and a note. The currency in the address ignores case. A comparison month that is not before the period gives the month before the period and a note.

#### 13.5.4 Explore

Explore answers any cost question. The query is a sentence with editable parts. Users read it as English. They do not need to learn a query builder.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ [ Effective cost | Billed cost | List cost ]       Save view   Saved views   │
│                                                                              │
│ Show cost by [ service ▾ ] for [ last 30 days ▾ ] per [ day ▾ ],             │
│ compared with [ previous 30 days ▾ ], where [ + add filter ]                 │
│                                                                              │
│ All costs  ›  Object Storage  ›  by resource                                 │
│                                                                              │
│ [Chart: stacked daily bars, the top 6 rows of the table plus "Other"]       │
│                                                                              │
│ Resource            This period   Previous    Change       Share   Trend     │
│ logs-archive-eu      1,140.20       702.10   +438.10 ▲      38 %   ▁▂▄▆█     │
│ media-uploads          612.00       598.30    +13.70        20 %   ▅▅▅▅▅     │
│ backups-daily          410.90       401.00     +9.90        14 %   ▄▄▄▅▅     │
│ (no resource ID)       212.00       220.40     −8.40        7 %    ▅▅▄▅▄     │
│ ...                                                                          │
│                                                        Download records      │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Sentence parts.**
  - Measure (the switch above the sentence): effective cost, billed cost, list cost, net cost, or credits.
  - Cost kind (in the filter menu): actual, estimated, or allocated.
  - Dimension: cloud provider, account, sub-account, service category, service, resource, region, or SKU.
  - Dimension (more): charge category, charge frequency, pricing category, or any tag key.
  - Period: presets and a calendar. Grain: day, week, or month. The presets end at the reference date. A note shows the dates of a preset, for example "Dates: Sep 9 to Oct 8, 2026."
  - Comparison: none, previous period, same period last year, or custom.
  - Custom dates open with the dates of the current period or comparison.
  - Tag values (in the filter menu): "as charged" (default) or "latest for each resource".
- **Drill-down.** A click on a row adds it as a filter. The dimension then changes to the next useful one: service, then resource, then SKU. The breadcrumb shows each step. A click on a breadcrumb returns to that step.
- **Change column.** It shows the absolute change, then an arrow for changes larger than 10 %. The rows are the values with the largest cost in either period. The sort order is by absolute change when a comparison is active. The column menu adds "Daily average", "Usage effect", and "Price effect".

  A usage or price column also adds a "New or removed" column. It shows the part of items that are in only one period. Thus the sum of the three parts is equal to the change.
- **Unequal coverage.** The two periods can have data on a different share of their days. Then the change column shows no arrows and no colors. A note says so, for example "The previous period has data on 28 of 90 days. The table sorts by the change each day with data." The note comes after the notes of the periods.

  The data coverage of the workspace sets the day counts, not the filters. The table then adds the column "Change each day with data" and sorts the rows by it. The usage and price columns stay off, because they split a change of the totals. The column "Daily average" always divides by the settled days with data.
- **Chart.** The chart shows the six values at the top of the table. "Other" in the chart holds all other values, so a large change never hides in its grey. Each currency and cost kind has its own chart, with the top values of its own table. With a comparison, the chart shows the current period only, and a note under its caption says so.

  The axis ends at the data end date. A wide chart has a date under the axis at the two ends. Between them, it has a date at each bucket of one fixed step. The tooltip of a bucket shows its total and each value with its color.

  A click on a segment opens the records of that value in that bucket. A chart with one value names the value in its caption. A light band marks the buckets with days with no data. With a filter on accounts, the days of those accounts count.
- **Trend column.** The trend line does not show a short or provisional bucket at either end. Such a bucket looks like a fall in cost.
- **Other row.** Its amounts open the records of all values that have no row of their own. A filter on the same dimension limits these values. Its trend shows the same values.
- **Download records.** The button names the period, for example "Download records for September 2026". The file has a currency column. With more than one currency, a note says that the file does not add the rows of different currencies.
- **Rows with missing values.** The row "(no resource ID)" or "(no tag)" is always visible. The user can see how much cost the tool cannot assign.
- **URL.** The full query is in the URL. A user can bookmark a view or share it with a teammate who has the same data. A filter can exclude values, for example `filter=service!=Compute`.

  A period in the URL can be not valid or start after the data end date. Explore then shows the last 30 days with a note: "The address had a period that is not valid. It shows the last 30 days." Explore also ignores a dimension, a measure, a time step, a comparison, or a filter that is not valid. A note names these parts and says that Explore uses its defaults for them.
- **Saved views.** "Save view" and the menu of saved views are next to the sentence. "Save view" opens its form in a panel over the page, as the menu does. An error, for example a name that exists, shows in the panel. A name has at most 100 characters, and a count under the field shows the length. Escape closes the form.

  Each view in the menu has "Rename" and "Delete". After a delete, "Undo" shows for 10 seconds. A second delete in that time replaces the "Undo" of the first delete. The first delete then stays.
- **Empty workspace.** A box offers "Import a billing file" and "Try the sample data", as on the other screens.
- **Partial periods.** If a period has missing or provisional days, the chart shows them, and a note under the sentence says so.
- **Slow views.** A tag key outside the daily rollup reads the cost records. Before the query runs, a note says "This view can be slow on large data."

#### 13.5.5 Findings list

The Findings list answers "What should we investigate or change next?".

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Findings                                                                     │
│ 9 open. Up to 430–780 USD a month in potential savings.  How we rank these ▾ │
│                                                                              │
│ [ Open 9 ] [ Acknowledged 2 ] [ Dismissed 4 ] [ Resolved 1 ] [ Ended 2 ]     │
│ Type: [ All ▾ ]  Confidence: [ Any ▾ ]  Currency: [ USD ▾ ]                  │
│                                                                              │
│    Finding                          Impact           Confidence  Change risk │
│ 1  Object Storage grew 42 % in 3 weeks   120–310 USD      Medium      Low    │
│ 2  Instance api-7 may be oversized       ≈ 90–150 USD     Medium      Medium │
│ 3  New service: Vector DB, 190 USD       +190 USD cost    High        –      │
│ 4  GPU nodes idle at night               Not estimated    Low         Medium │
│ ...                                                                          │
│                                                                              │
│ ▸ 4 rules did not run. Add data to run them.                                 │
└──────────────────────────────────────────────────────────────────────────────┘
```

- The numbers in the first column show the priority rank. The rank is a real order, so numbers are appropriate here.
- "How we rank these" expands to show the priority formula in plain words. The text is "Costs that continue, and events that ended in the last 30 days, come first. Events that ended more than 30 days ago come after them. In each group, the tool sorts by the impact, reduced for lower confidence and higher change risk." The formula line gives the factors of section 5.6.
- The risk column has the name "Change risk", because it is the risk of the change, not of the cost.
- The potential savings total counts each resource one time.
- Anomaly findings show a cost increase, not savings. The column has the name "Impact", because it shows monthly amounts and one-time totals. Each cell shows its unit with the label from section 5.4.4. Examples are "+190 USD, a month if it continues" and "+64 USD, one-time, ended Aug 26". The date of a label stays on one line.
- **Currencies.** Each currency has its own table. The table of the main currency comes first (section 5.6).
- **Loading.** The page shows the list, the tabs, and the filters when it knows that the workspace has cost data. The section "Rules that did not run" shows after the list. Thus no part of the page shows and then moves or disappears.
- **Ended.** An open finding that the latest analysis run did not reproduce moves to the Ended list. Its row says "Not detected since Oct 12". If the run used other limits, the row says "Ended: no longer passes the limits you set" (section 5.6). If a later run detects the condition again, the finding returns to Open.
- **Date line.** Each row has a date line under its title. An event shows its days. A finding of a continuous rule shows "First found Oct 2, 2026".
- **Rule that is off.** A rule that is off does not examine its findings again. Their rows show: "The Spikes rule is off in Settings, so the analysis does not check this finding again." A link opens the rule in Settings.
- **Dismissed with a suppression.** A dismissal can make a suppression. The row of that dismissal shows the expiry of the suppression. It also has the link "Manage the suppression in Settings".
- **No cost data.** A workspace with no cost data gets only this text: "No cost data yet. Import a billing file or try the sample data." The links are "Import a billing file" and "Try the sample data". The tabs, the filters, and "How we rank these" do not show.
- **Hidden by suppression.** The Dismissed list includes findings that a suppression hid. Each row names the finding whose dismissal made the suppression. It also gives the expiry date. An example is "Hidden until Jan 23, 2027 by the suppression from “Data Transfer cost in prod-main spiked on Aug 26”." The action "Delete suppression" has the color of a link. The undo message of the delete says how many findings the suppression hides again.
- **New analysis runs.** A run can start in another tab or in the CLI. A visible tab asks for the latest analysis run every 15 seconds. When a new run ends, the tab gets the findings again. A tab also gets the findings again when it gets focus.
- **Rules that did not run.** This section lists each rule with the status `turned_off`, `missing_data`, or `not_enough_history`. Each line says what data would let it run, with a direct action:

  > Idle compute: needs CPU and memory metrics. [Import a metrics file]
  > Spending outside working hours: needs hourly data and a schedule. [Set a schedule]
  > Spikes: needs 14 days of history. You have 9.

- **Data that a rule did not examine.** The same section also lists evaluated rules that did not examine some data, with their notes (section 5.4.1). Its summary then says "N rules did not run or omitted some data."
- **Empty list.** The text is "No open findings. The last analysis ran on Oct 10 at 09:12 on 120 days of data." with the action "Run analysis again".

#### 13.5.6 Finding detail

The finding detail is a full page with its own URL. A user can link to it. It has a main column with the explanation, and a narrow margin column with the actions.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ ‹ Findings                                                                   │
│                                                                              │
│ Object Storage grew 42 % in 3 weeks                    [ Acknowledge ]       │
│ Sustained growth rule. First found Oct 2. Open.          Dismiss...          │
│                                                          Mark resolved       │
│                                                          Ask about this      │
│ What we saw                                                                  │
│ Weekly Object Storage cost rose from 291.00 USD to                           │
│ 413.20 USD. It grew in 5 of the last 6 weeks.                                │
│ [Chart: weekly cost, baseline band, growth weeks highlighted]                │
│                                                                              │
│ Why it may matter                                                            │
│ Storage cost often continues to grow until someone sets                      │
│ a retention or lifecycle rule. At this rate it adds                          │
│ about 25 USD each week.                                                      │
│                                                                              │
│ Evidence                                                                     │
│ E1  Weekly cost, last 6 weeks       291.00 → 413.20 USD   See records        │
│ E2  Largest resource growth         logs-archive-eu       See records        │
│ E3  Growth rate (Theil-Sen slope)   +24.80 USD a week     See query          │
│                                                                              │
│ How we estimated this                                                        │
│  baseline_cost      = 413.20 USD a week  (observed)                          │
│  avoidable_expected = ...                                                    │
│  Assumptions                                                                 │
│   Older logs are not needed after 90 days      Default     Change            │
│   Storage price stays the same                 Observed                      │
│  Potential savings  120 ────●──── 310 USD a month                            │
│                                                                              │
│ Confidence: Medium                                                           │
│  The growth is steady (5 of 6 weeks). The tool cannot see the retention      │
│  setting, so it cannot tell if the growth is planned.                        │
│                                                                              │
│ Risk: Low                                                                    │
│  A retention rule deletes old objects. Make sure nothing reads them.         │
│                                                                              │
│ Missing data                                                                 │
│  The retention setting of logs-archive-eu.                                   │
│                                                                              │
│ Next steps                                                                   │
│  Investigate                                                                 │
│   1. Open logs-archive-eu and find the oldest objects.                       │
│   2. Ask the owner of the bucket if old logs are still read.                 │
│  Change                                                                      │
│   3. Add a lifecycle rule that deletes logs older than 90 days.              │
│  This tool does not change your infrastructure.                              │
│                                                                              │
│ History                                                                      │
│  Oct 2   Found by analysis run 14                                            │
│  Oct 9   Updated by analysis run 17: growth went from 38 % to 42 %           │
│  Oct 12  Rule updated from version 1.2 to 1.3                                │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Evidence marks.** Each evidence item has a number (E1, E2, E3). The chart and the text mark the same data with `marker` and the same number.
- **Chart period.** The chart starts at the start of the baseline, so that it shows the baseline and the finding. If the rule gives a usual cost for one bar, the chart shows a dashed line at that value. While the chart loads, its place has the height of a chart. Thus the facts below it do not move.
- **How we estimated this.** The formula shows in Mono with each input value. Each assumption shows its source: "Observed", "Your setting", or "Default". The user can change an assumption inside its allowed range. The estimate then updates at once, and the finding records the change. "Reset" deletes the change.
- **No price data.** If the price source is `none`, the section says: "Savings not estimated. The tool has no price data for this resource. Add a price in Settings to get an estimate."
- **Impact.** The impact line shows the label from section 5.4.4, for example "a month if it continues" or "one-time".
- **Confidence and risk** are words with a reason, never color alone.
- **Next steps** use the template for the cloud provider of the scope. If no template exists, the steps are generic, and the page says so.
- **Dismiss** opens a short menu with the reasons "Expected cost", "Not relevant", "Wrong finding", and "Other...". The reason "Expected cost" also asks for a duration: 30 days, 90 days (default), or no expiry. The note explains the effect: "Future findings from this rule for this scope stay hidden for 90 days. You can still see them in the Dismissed list."
- **Mark resolved** records the date. The page then shows: "Measured savings appear 37 days after this date." After that, the impact line shows the measured value in `down` color. It also shows the value for each unit of usage and the caveats. An example caveat is "Usage grew 12 % in the same period". If the tool cannot measure the result, the line says why.
- **Undo.** Each review action shows an "Undo" message for 10 seconds. The History section can also reverse each action.
- **Review actions stay in place.** The first action is "Acknowledge" for an open finding and "Reopen" for a reviewed finding. The review status and its date, for example "Acknowledged on Oct 12.", show one time, on their own line under the title.

  The note of a dismissal gives the reason and until when future findings stay hidden. This note and the actions "Dismiss" and "Mark resolved" use the same place below the first action. The place keeps the height of the actions when they hide. Thus "Acknowledge", "Mark resolved", and "Reopen" do not move the actions or the explanation. A dismissal note with more lines than the actions makes the place taller. Then the content below the place moves by those lines.
- **Focus.** An action can remove the control that has focus. Focus then goes to the first review action. The page does not scroll when that action is in view.
- **Dismiss menu.** On a short screen, the open menu scrolls into view, so that its "Dismiss finding" button shows.
- **History.** A dismissal that made a suppression says until when future findings stay hidden. If the user undid the dismissal, or the suppression no longer exists, the line does not say it. Undone review actions with the same text in a row show as one line with a count, for example "Acknowledged (3 times, each undone, last on Oct 12)".
- **Rule that is off.** The rule of the finding can be off. Then the page says "The Spikes rule is off in Settings, so the analysis does not check this finding again." A link opens the rule.
- **No such finding.** A key can name no finding. Then the page shows the heading "This finding does not exist" and the link "Open the findings list". The API gives status 404 for each such key, also for a key with a wrong format.

#### 13.5.7 Ask panel (AI assistant)

The Ask panel is a drawer, the same as the records drawer (section 13.4.2). It is 420 px wide, opens under the top bar, and does not change the page layout. Escape and a press outside close it. The conversation and a running question stay. The key `a` or the "Ask" button opens it again.

**When AI is off.**

```text
┌──────────────────────────────────────────┐
│ Ask                                Close │
│                                          │
│ Ask questions about your costs in plain  │
│ language. The answers use the same       │
│ numbers and findings as the rest of the  │
│ tool. They link to the evidence.         │
│                                          │
│ This needs a language model. You can use │
│ one on this computer (for example        │
│ Ollama) or a hosted provider.            │
│                                          │
│ [ Configure AI in Settings ]             │
│                                          │
│ Everything else works without it.        │
└──────────────────────────────────────────┘
```

**When AI is on.**

```text
┌──────────────────────────────────────────┐
│ Ask                     Local model: on  │
│                                          │
│ Why did spending change last month?      │
│ Data used: September 2026 compared with  │
│ August 2026                              │
│                                          │
│ From your data                           │
│ • Cost rose 312.00 USD (+18 %).  [E1]    │
│ • Object Storage is 196.00 USD of        │
│   it.  [E2] [F1]                         │
│                                          │
│ Possible causes                          │
│ • Log volume in logs-archive-eu may be   │
│   growing.  [E3]                         │
│   Test it: compare stored bytes by week. │
│                                          │
│ Not known                                │
│ • The retention setting of the bucket.   │
│                                          │
│ Next steps                               │
│ • Open finding F1.                       │
│ This tool does not change your           │
│ infrastructure.                          │
│                                          │
│ What was sent    Copy answer             │
│──────────────────────────────────────────│
│ [ Ask a question about your costs      ] │
│ Enter sends. Shift+Enter makes   [Send]  │
│ a new line.                              │
│ Question 2 of 10                         │
└──────────────────────────────────────────┘
```

- **Four fixed sections.** The sections are "From your data", "Possible causes", "Not known", and "Next steps". They show the four lists of the answer JSON in section 5.8.6. A section with no items does not show. Facts always use normal text. Possible causes always use italic text and a "Test it" line.

  "Next steps" has the note "This tool does not change your infrastructure." (section 10.1). The first section is not "Measured", because that word is for measured savings. The fixed answer of a unit cost question is one line with no section heading.
- **Data used.** A line under each question names the periods of the evidence, for example "Data used: September 2026 compared with August 2026". The line comes from `periods` of the answer (section 5.8.5).
- **Numbers.** Each number stays on one line with its unit. A matched amount uses the number format of the user, for example "5,447.45 USD".
- **Copy answer.** The copied text has the question, the "Data used" line, and the sections. Each cited evidence item shows with its label.
- **Evidence chips.** `[E1]` opens the evidence in the records drawer, above the Ask panel. `[F1]` opens the finding. Escape closes the records drawer and puts focus on the chip again. The URL state is then `?ask=1&records=<query_ref>`. The chips are buttons in the tab order.
- **Number validation.** A number that answer validation cannot match to the evidence has a dotted underline and the note "Not in evidence". An unknown pseudonym gets the same note.
- **Removed statements.** If answer validation removed facts, the panel says "The tool removed N statements. They did not cite valid evidence."
- **AI provider line.** The header always shows where the question goes, for example "Local model: on" or "Hosted: api.example.com".
- **Mode.** In guided mode, the panel shows the note: "This model cannot select data itself. The tool selects the data for each type of question."
- **States.**
  - Empty: the AI provider line, the mode note, and the suggested questions.
  - Running: the question, then a progress block with three fixed lines and "Stop". The lines are "Getting evidence", "Waiting for the model", and "Validating the answer".
  - Answer: the answer replaces the progress block in one change.
  - Error: the error text below, with "Try again". Only the latest question has "Try again". The evidence of a question with no answer is in a closed section "Evidence (N)".
  - Stopped: "Stop" reads the job again at once, so that the stopped state shows without delay.
  - Not tested or not available: the panel says why and links to Settings.
  - AI off: the panel shows the first mock above.
- **Nothing moves.** The question field stays at the bottom of the panel in all states. If the user scrolled the panel, new content does not scroll it.
- **Keyboard.** Enter sends the question, and Shift+Enter makes a new line. Focus stays in the question field. A polite live region says "Answer ready."
- **Narrow screens.** Below 640 px, the panel covers the full screen. The question field stays above the on-screen keyboard. The back button closes the panel.
- **Conversation.** Follow-up questions use the earlier answers. "New conversation" starts again. It shows one time, in the header. The panel shows only the latest conversation, and the AI log keeps the earlier ones. The note under the field says "Question 3 of 10".

  After 10 questions, the note says "This conversation is full." in the same place, and the place of "Send" starts a new conversation. Thus the footer keeps its height. A change to the endpoint, the model, or the mode also ends the conversation (section 5.8.5). Its note shows below the suggested questions, so that a late note does not move them.
- **Plain text.** The panel shows answer text as plain text. It never renders links or HTML from the model.
- **First question.** Before the first question to a new hosted endpoint, a consent sheet shows what the question sends (section 5.8.3):

  ```text
  Before you send
  This question sends the following to api.example.com:
    Question: "Why did account-1 cost more in September?"
      account-1 stand for names that the tool does not share.
    Aggregated costs by service for 2 weeks (14 rows)
    3 findings with their evidence
  Not sent: billing rows, account IDs (shown as account-1),
            resource IDs (shown as resource-1 to resource-6)
  [ Show full data ]
                                   Cancel   [ Send ]
  ```

  In guided mode, "Show full data" shows the exact evidence bundle. In tool mode, the sheet lists the data that the model can ask for, one plain line for each kind. When the question has stand-in names, a note under the question says what they mean. After each answer, "What was sent" shows the exact requests. A local endpoint needs no consent.

- **Suggested questions.** The suggested questions are "Why did spending change last month?", "Which services explain the change?", "What should I check first?", and "What data is missing?". On a finding page, the panel offers "Why did this happen?" and "What should I check first?". Savings questions are part of milestone M5.
- **Errors.** The error text is "The model did not return a valid answer. The evidence is below. Try again or rephrase the question." The evidence list below the error has E-links. "Try again" sends the question again.

#### 13.5.8 Reports

Reports has one form and one preview.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Export a report                          │ Preview                           │
│                                          │                                   │
│ Period     [ September 2026 ▾ ]          │  Cost report, September 2026      │
│ Compare    [ August 2026 ▾ ]             │  Data: Sep 1 to 30, 2 accounts    │
│ Findings   [x] Open  [x] Acknowledged    │  You spent 4,812.40 USD ...       │
│            [ ] Dismissed  [x] Resolved   │  ...                              │
│ Format     (•) HTML, prints to PDF       │                                   │
│            ( ) Markdown                  │                                   │
│            ( ) CSV, one row per finding  │                                   │
│            ( ) JSON, all data            │                                   │
│ Options    [ ] Hide account and          │                                   │
│                resource IDs              │                                   │
│            [ ] Include AI explanations   │                                   │
│                                          │                                   │
│ [ Export report ]                        │                                   │
│──────────────────────────────────────────┴───────────────────────────────────│
│ Earlier reports                                                              │
│ Oct 1, September 2026, HTML        Download   Delete                         │
└──────────────────────────────────────────────────────────────────────────────┘
```

- The form starts with the defaults of section 5.7. The user changes nothing to get a useful report.
- The preview shows the start of the report with the current choices. It changes when a choice changes, and it keeps its size while it loads.
- "Include AI explanations" shows only when the AI assistant is ready (milestone M4). It is disabled until the endpoint has consent, if the endpoint needs consent (section 5.8.3). AI paragraphs in the report have the label "AI explanation (model <name>, not checked by a person)".

  The preview never calls the model. It says "The model writes the AI explanations at export." An export with a failure of the AI provider stores nothing. An export with no valid answer of the model also stores nothing. The screen shows the fix of section 5.7.
- The report uses the same tokens, cost-kind marks, and print styles. It is a calm document that a manager can read.
- If the export takes more than 300 ms, the status line says "Exporting…". After export, the message says: "Exported report-2026-09.html.". All messages of the screen end with a full stop.
- With no review status, the preview says that the user must choose a status. If the preview does not load, the last preview stays, dimmed. A note says why, and a "Try again" button loads the preview again.
- In dark mode, the preview shows the light report on a dark frame, a little less bright.
- If another window deleted a report, a download or a delete of it loads the list again. The message says: "This report was deleted in another window."
- "Earlier reports" lists the stored reports, the newest first. "Download" makes the file again from the stored snapshot. "Delete" removes the report, and an undo message follows. The empty list says: "Reports that you export appear here."
- If the workspace has no cost data, the screen says: "No cost data yet. Import a billing file or try the sample data." The form does not show.
- The top changes of a report use the rule of the Overview bridge (section 13.5.3). A period that is not complete compares its settled days with the same days of the comparison period. A note says so, for example "October 2026 is not complete, so the changes compare its first 8 days with the same days of September 2026."

#### 13.5.9 Data

Data answers "What data does the tool have, and where did it come from?".

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Data                                                     [ Import a file ]   │
│                                                                              │
│ Coverage                                                                     │
│ prod-main   ████████████████████████████████████████████ Jun 3 to Oct 10     │
│ staging     ████████████████████░░░████████████████████  3 days missing      │
│ eu-prod     ███████████████████████████████████████████  EUR                 │
│ 88 % of cost has a resource ID. 66 % has an "env" tag.                       │
│ Daily totals use dates in 2 time zones: UTC and America/Los_Angeles.         │
│                                                                              │
│ Imports                                                                      │
│ File               Imported   Period          Rows     Skipped  Problems     │
│ billing-sep.csv    Oct 2      Sep 1–30        12,402   1,204    3 rejected   │
│ billing-aug.csv    Sep 3      Aug 1–31        11,870   0        –            │
│ metrics-sep.csv    Oct 3      Sep 1–30        84,000   0        –            │
│ inventory-oct.csv  Oct 3      Oct 3           1,920    0        –            │
│                                                                              │
│ Resource matching                                                            │
│ 214 metric resources have a link. 6 have no link.    Match resources         │
│                                                                              │
│ Mapping profiles                                                             │
│ Generic FOCUS (built-in), Sample data (built-in), My AWS export              │
└──────────────────────────────────────────────────────────────────────────────┘
```

- A click on an import opens its detail. The detail shows the source file, the fingerprint, the mapping profile, the source time zone, and all counts. It also shows these items:
  - The source partitions.
  - The records that a replacement superseded.
  - Rejected rows with reasons.
  - A link to Explore for that import.
- **Resource matching** lists the metric and inventory resources with no link to a billing resource. The user selects the billing resource for each one, or adds a pattern to the mapping profile.
- **Sources (M8).** Each sync source shows its cloud provider and the result of the last sync. It also shows the times of the last and the next sync. The action "Sync now" starts a sync. A failed sync shows what happened and how to fix it.
- **Delete unfinished import.** An import that is not committed has "Continue import" and "Delete import" in the import list and in its detail. "Delete import" cancels the import with no dialog, because it changes no totals.
- **Delete import.** This is the only confirmation dialog in the tool:

  > Delete billing-sep.csv?
  > This deletes 12,402 cost records from Sep 1 to 30. Totals for September will drop by 4,812.40 USD. Findings update after the deletion.
  > Cancel   [ Delete import ]

  If the import replaced earlier records, the dialog adds: "This import replaced September 2026 for prod-main. The deletion restores the 12,380 earlier records. Totals will change by −22.18 USD." The change includes the restored records. A record that a later import replaced stays replaced.

- **Import that does not exist.** An address with an unknown import ID shows "This import does not exist" and a link to Data.

- While the coverage loads, the section shows gray bars in the form of the coverage rows. The sections "Imports" and "Mapping profiles" appear when all data of the page is available. Thus the content of the page does not move lower on the page.
- Coverage gaps link to Explore so the user can see their effect. Each account shows its date range and its missing days, for example "3 days missing: Sep 4 to Sep 6". A date range stays on one line.

  The link opens Explore by day for the account. The period starts 7 days before the first missing day. It ends 7 days after the last missing day. It stays inside the dates of the account.

  If the workspace has more than one currency, each account shows its currencies, for example "Sep 1 to Sep 30 · EUR". The resource ID share links to the cost with no resource ID. The tag share links to the cost with no value for that tag. A line under the bars gives the first and the last date.
- **Replaced imports.** A later import can replace the records of an import. Then the import list says so, for example "152 records replaced by billing-sep-restated.csv". The import detail links to the later import. Its list of source partitions shows "Replaced by billing-sep-restated.csv" for each partition that the later import replaced. "Skipped" counts only the rows that the commit did not write. A replace writes all rows of the replaced partitions, so the commit skips none of them.
- **Earlier attempts.** Cancelled, failed, and deleted imports are under "Earlier attempts", which is closed at first.
- **No data.** A workspace with no cost data shows "Import a billing file" and "Try the sample data". Findings and Reports show the same choices.

#### 13.5.10 Settings

Settings has one page with sections and a left list of anchors.

| Section | Contents |
|---|---|
| AI assistant | On or off (off by default). AI provider type: "On this computer" or "Hosted". Endpoint, model, and API key. What to share: "Share account IDs" (off), "Share resource IDs and names" (off), and tag keys (allowlist). "Ask before each new AI provider" (on). AI log: count, size, "View", and "Delete AI log". "View" opens `/settings/ai-log`. "Delete AI log" has an undo message, not a dialog. |
| Rules | One row for each rule: on or off, its limits with the default shown next to each value, and "Reset to default". The switch label shows the state: "On" or "Off". A rule that is off has the note "Off. Its findings stay in the list." Each limit has a one-line explanation, for example "Minimum increase: smaller changes are normal noise." Each rule has its own "Save limits". The address `/settings#rule-<rule ID>` (with each dot changed to a hyphen) scrolls to the rule and puts focus on its switch. If the user did not save the limits, the page asks before the user leaves it. |
| Schedules | A weekly grid of working hours and a time zone. The off-schedule rule uses it. |
| Data | Settle window (default 2 days), lookback window (default 90 days), reporting time zone, and upload size limit (default 2048 MB). Each number field looks like a rule limit: a text field, its unit, and its default next to it. The default has no group separators, so the user can copy it into the field. The section has its own "Save data settings". |
| Suppressions | Active suppressions with their rule, scope, and expiry date. The column "Later findings hidden" counts the findings that the suppression hid. The dismissed finding that made the suppression is not one of them. "Delete" for each one. |
| Prices | Optional unit prices for savings estimates when the bill has no unit rate. |
| Connections | Connectors (later milestone). Each connector shows the read permissions it needs before the user saves it. |
| Workspace | Folder location, workspace switcher, and "Delete workspace". |
| Plugins | Installed plugins with their type, version, and state. Each rule plugin and connector program is off until the user enables it. The enable dialog shows the text from section 10.6. |
| Appearance | Theme: system, light, or dark. The page shows a new theme at once, with the note "Preview. Save to keep it." Number format. Language (English only in the first release). The section has its own "Save appearance settings". |

A fixed note at the top of Settings says: "This tool reads data only. It never changes your cloud infrastructure."

**AI assistant section.** It is the first section of Settings. The user can enable the assistant only after a test passes. The section shows the store that holds the key, the mode, and the test date. "Save and test model" saves the section and runs the capability test (section 5.8.1). The field errors of this section follow the rules below.

The AI provider type only sets a default endpoint. "On this computer" sets `http://127.0.0.1:11434/v1`. "Hosted" sets `https://api.openai.com/v1`. The hint under the choice and the help of the address follow the choice. Both hints keep their place, so a change of the choice moves nothing.

The key line says where the key is, for example "A file on this computer stores the key." The server can reject the address, for example for a password in it. Its error then shows at the address field, in the place of the help. The field gets focus.

A key for another address shows one message, at the key field. The test line then says "Add the key for this address, then test again." Tag keys can have commas or semicolons between them. A key with a space or with more than 128 characters is an error.

**Field errors.** The error of a field shows in the place of its help text. Thus the fields below do not move. A press on Save with an invalid field saves nothing. This applies to each section and to each rule. Focus then moves to the first invalid field, and a live region says "Not saved." with the error.

**Loading.** The sections appear at the same time, when all their data is available. Until then the page shows one loading line. Thus a late section does not move the other sections lower.

### 13.6 Words

The UI uses one word for each idea. These words match the glossary in section 1.

| UI word | Meaning | Not |
|---|---|---|
| Import | Add a file to the workspace | Upload, ingest, load |
| Finding | A result of a rule | Insight, alert, issue |
| Rule | A test that reads the data and makes findings | Detector, alert rule |
| Evidence | Facts that support a finding | Proof, data points |
| Effective cost | Cost with purchases spread over the months that they cover | Amortized cost |
| Billed cost | The amounts on the invoice | Invoice cost |
| Actual cost | An amount from a bill | Real cost |
| Estimated cost | Cost that a tool calculated | Projected |
| Allocated cost | Cost that a tool split across workloads | Shared |
| Provisional | A recent day that can still change | Incomplete, pending |
| Potential savings | A savings estimate | Savings opportunity |
| Measured savings | The change in cost measured after a resolved finding | Verified, realized |
| Ended | The tool no longer detects the condition of a finding | Closed, fixed |
| Dismiss | Hide a finding with a reason | Ignore, archive |

**Writing rules for the UI.**

1. Buttons name the action and the object: "Import 12,402 rows", "Export report", "Delete import". The result message uses the same verb: "Imported", "Exported", "Deleted".
2. Error messages say what happened and how to fix it. They do not apologize.
3. Empty screens say what will appear and give the action that makes it appear.
4. Hedges stay. If a rule says "may be oversized", the UI says "may be oversized". The UI never makes a claim stronger than the evidence.
5. The UI uses sentence case everywhere. It has no exclamation marks.

### 13.7 Responsive behavior

| Width | Layout |
|---|---|
| 1024 px and more | Full layout. The Ask panel and the records drawer are 420 px wide. They open under the top bar and do not change the page layout. |
| 640 to 1023 px | One column. The margin column of the finding detail moves below the title. Drawers cover 80 % of the width. Wide tables scroll inside their own frame. |
| Less than 640 px | Tables become stacked rows with the amount on the right. The bridge chart keeps its rows and shortens the labels. Drawers cover the full screen. Page gutter is 16 px. |

Below 960 px, the top navigation becomes a menu button, and the coverage line moves into the menu. The "Ask" button stays in the bar, next to "Menu". The product name, the links, and a readable coverage line need 960 px in one row. From 960 to 1339 px, the coverage line shows only the last date, for example "Data to Oct 10". Its full text shows when the pointer is on it. At 1340 px and wider, the coverage line shows its full text.

Below 380 px, the top bar shows the short name "CCD" in place of the product name. Thus the bar keeps one row. The Findings link always keeps room for its open count, up to "(99+)". Thus a new count does not move the links.

The page never scrolls horizontally.

### 13.8 Accessibility

- The UI meets WCAG 2.2 level AA for contrast, focus, and target size. The minimum target size is 24 × 24 px.
- Each chart has a "Show as table" control and a text summary for screen readers.
- Cost kinds use patterns and text, not only color.
- All drawers and dialogs trap focus and return focus to the trigger when they close.
- Every menu, drawer, and dialog closes with Escape and with a press outside it.
- Each word-control of the Explore sentence keeps the width of its longest option. Thus a new choice never moves the rest of the sentence.
- Status messages, for example "Imported 12,402 rows", use an ARIA live region.
- The UI respects "reduce motion" and the system color scheme.
- Each screen gives the browser tab a title, for example "Findings – Cloud Cost Detective".
- After a change of screen, focus moves to the content. A screen that sets its own focus keeps it.

### 13.9 Frontend structure

#### 13.9.1 Stack

The frontend uses these libraries:

- React with TypeScript, and Vite for the build.
- Observable Plot for charts and TanStack Table for tables.
- TanStack Query for server data and TanStack Router for type-safe routes and URL state.
- CSS custom properties for the tokens in section 13.3, and CSS modules for components.

A generator makes the API client from the OpenAPI schema of the server. All UI text is in ICU MessageFormat catalogs (section 10.7). Money stays a decimal string from the API to the screen (section 10.3).

#### 13.9.2 Routes

| Route | Screen |
|---|---|
| `/` | Overview, or First start when the workspace is empty |
| `/explore?measure=&by=&period=&grain=&compare=&filter=` | Explore |
| `/findings?status=&type=&confidence=&currency=` | Findings list. The status values include `ended`. |
| `/findings/:key` | Finding detail |
| `/reports` | Reports |
| `/data` | Data |
| `/data/imports/:id` | Import detail |
| `/data/resources` | Resource matching |
| `/import` | Import flow |
| `/settings#section` | Settings |
| `/settings/ai-log` | AI log: the questions and the report paragraphs, with the exact requests and responses of each row |

The records drawer, the Ask panel, and the job details are URL state too. Their keys are `?records=<query_ref>`, `?ask=1`, and `?job=<id>`. The browser back button closes them.

#### 13.9.3 Shared components

| Component | Job |
|---|---|
| `Amount` | Shows an amount with its currency, cost kind, and sign. It accepts the decimal string and the currency from the API, and never calculates. Every amount is a link that opens the records drawer. |
| `SavingsRange` | Shows a potential range or a measured value with the matching mark from section 13.3.2. |
| `EvidenceMark` | The highlighter mark with its number. It links evidence in text, charts, and lists. |
| `QuerySentence` | The editable sentence of Explore. |
| `BridgeChart` | The waterfall chart of the Overview. |
| `RecordsDrawer` | Shows the cost records and provenance for a query reference. |
| `ConfidenceRisk` | Shows confidence and risk as words with reasons. |
| `CoverageBar` | Shows the days with data for each account. |
| `AskPanel` | The AI panel, its evidence preview, its progress steps, and its answer sections. |
| `JobProgress` | The progress line under the top bar and the job details. |

The `Amount` component makes the currency rule and the cost-kind rule hard to break. Code that shows money must use it. A lint rule rejects formatted money outside it.

#### 13.9.4 Delivery

The build makes static files. The Go executable embeds them with `go:embed`, and the local server serves them. The UI works with no internet connection: fonts and all assets are in the executable.

- The server compresses scripts and style sheets with gzip.
- Each file name in `/assets` contains a hash of the file. Thus the browser keeps these files for one year.
- The browser always checks `index.html` again.
- A request for a file in `/assets` that does not exist gets the status 404. The UI then loads the page again, one time only. Thus an open tab gets the files of a new version.

## 14. Coverage of the product description

This table maps each capability and principle of the product description to the sections of this document.

| Product requirement | System design | User interface |
|---|---|---|
| 1. Billing data import, generic CSV, column mapping | 5.1, 5.1.1, 5.1.3 | 13.5.1, 13.5.2 |
| Provenance and no double counting | 5.1.7, 5.2 | 13.4.2, 13.5.2 steps 1 and 3, 13.5.9 |
| Missing fields, credits, refunds, adjustments, billing periods, currencies | 5.1.4, 5.1.6, 5.3.3, 5.3.4 | 13.3.3, 13.5.2 step 3, 13.5.3 |
| 2. Cost exploration by provider, account, service, resource, tags, time | 5.1.5, 5.3.2, 5.3.3 | 13.5.4 |
| Daily and monthly trends, period comparison, top contributors, explanation of changes | 5.3.2, 5.3.4, 5.3.5 | 13.5.3, 13.5.4 |
| Billed versus estimated versus allocated | 5.3.1 | 13.3.2 |
| No currency mixing | 5.3.3 rule 1, 5.5 rule 3, 10.3 | 13.3.3, 13.9.3 `Amount` |
| 3. Anomaly detection, including usage against a baseline | 5.4.2, 5.4.4 | 13.5.5, 13.5.6 |
| Insufficient history and normal variation | 5.3.4, 5.4.2 limits, rule status | 13.5.5 "Rules that did not run" |
| 4. Resource and workload optimization | 5.1.8 to 5.1.10, 5.4.3 | 13.5.5, 13.5.6, 13.5.9 |
| Peaks, redundancy, missing evidence | 5.4.3 points 1 to 4 | 13.5.6 "Missing data" |
| 5. Transparent savings estimates | 5.5 | 13.5.6 "How we estimated this" |
| Potential versus verified savings | 5.5 "Measured savings" | 13.3.2, 13.5.6 |
| 6. AI-assisted investigation | 5.8 | 13.5.7 |
| AI optional, no invented numbers | 5.8.1, 5.8.6, 10.2 | 13.5.7, 13.5.10 |
| 7. Reports and recommendations | 5.6, 5.7 | 13.5.5, 13.5.6, 13.5.8 |
| 8. Optional integrations, small permissions | 5.9 | 13.5.10 "Connections" |
| Read-only by default | Section 2 goal 5, 5.9, 10.1 | 13.5.6 "Next steps", 13.5.10 |
| Privacy by design | 5.8.3, 5.8.4, 10.2, 10.6 | 13.5.1, 13.5.7 "First question", 13.5.10 |
| Deterministic financial calculations | Section 2 goals 2 and 3, 5.3, 5.5, 10.3 | 13.5.3 answer sentence, 13.5.6 |
| Evidence before explanations | 5.3.3 rule 5, 5.6 | 13.4.2, 13.5.6 evidence marks |
| Local trial without credentials | 7.1 | 13.5.1 |
