# Cloud Cost Detective: Architecture

This document describes the architecture of Cloud Cost Detective. It covers the components, the data model, the data flows, and the rules that every component must obey. Section 13 describes the user interface.

This document uses Simplified Technical English (ASD-STE100) structural rules. Sentences are short. Each term has one meaning. The glossary gives that meaning.

## 1. Glossary

Each term below has one meaning in this document and in the code.

| Term | Meaning |
|---|---|
| Workspace | One local folder that holds one database file, the import archive, and the server file. |
| Source file | A billing, metrics, or inventory file that the user gives to the tool, or that a fetch writes. |
| Import | One run of the import pipeline on one source file or one folder of source files. Each import has an ID. |
| Mapping profile | A saved set of rules that maps the columns of a source file to the fields of a cost record, a metric sample, or an inventory record. |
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
| Alias | The name of a resource in a metrics or inventory file, for example `i-web-2:9100`. Resource identity links each alias to one billing resource ID or to none. |
| Gauge metric | A metric whose sample is a level at one time, for example CPU utilization in percent. |
| Count metric | A metric whose sample is the number of new events since the previous sample of the same series, for example requests. |
| Observation window | The days that an optimization rule examines. The default is the 30 days that end at the reference date of the account of the resource. |
| Resolve date | The calendar date of "Mark resolved" in the reporting time zone. Measured savings start from this date. |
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
| Connection | One saved configuration of a connector, for example "Prometheus at 127.0.0.1:9090" (section 5.9). |
| Fetch | One run of a connection. It reads the external system and imports the data as source files. |
| Billing period | The invoice month of a charge. A source partition has one billing period. |
| Billing export | The files or the table with billing data that a cloud provider writes on a schedule. An example is a FOCUS export in an S3 bucket (section 5.12). |
| Billing connection | A connection that reads a billing export: an AWS, Azure, or Google Cloud billing export. |
| Manifest | A file of a billing export that lists the data files of one billing period. |
| Watched months | The months that a billing connection reads again when their export changes: the current month and the months before it (section 5.12.2). |
| Quick start | A connection that reads daily cost totals from the cost API of AWS or Azure, with no export. An export of the same account replaces its totals month by month (section 5.12.11). |
| Origin | The place that metric samples come from: the file imports, or one connection. All file imports are one origin. |
| Workload | A Kubernetes controller and its pods, for example the deployment `checkout` in the namespace `shop`. |
| Plugin | An addition that the tool loads at run time: a mapping profile, a YAML rule, a WASM rule, or a connector program (section 5.11). |
| YAML rule | A rule that a YAML file defines with a SQL query, limits, and finding text. |
| WASM rule | A rule in a WebAssembly module. The tool runs it in a sandbox with no network and no file access. |
| Connector program | A separate program that the tool starts and calls over gRPC to get data from an external system. The UI calls it a "connection program". |
| Plugin manifest | The file `plugin.yaml` in the folder of a plugin. It gives the name, the type, the version, and the definition of the plugin (section 5.11.1). |
| Plugin hash | The SHA-256 hash of all files of a plugin folder. An enable pins it. A different hash disables the plugin (section 5.11.2). |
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
| Connector clients | `client-go` for Kubernetes. `net/http` for Prometheus, OpenCost, and Docker. The AWS SDK for Go v2 (`config` and `service/s3`) for S3. `net/http` for Azure Blob Storage and BigQuery, with `golang.org/x/oauth2/google` for the Google sign-in. | `client-go` supports all login methods of kubeconfig files. The other M6 connectors need only a few GET requests (section 5.9.1). The AWS SDK signs requests and reads all sign-in methods of the shared AWS config. Azure and BigQuery need only a few REST calls (section 5.12.1). |
| WASM runtime | `tetratelabs/wazero` | It runs WASM rules in a sandbox (section 5.11). It is pure Go and needs no cgo. |
| Connector programs | `hashicorp/go-plugin` with gRPC and protocol buffers | Terraform and Vault use the same model. A connector program can use any language. |
| gRPC code generation | `buf` with `protoc-gen-go` and `protoc-gen-go-grpc`, through `go run` with fixed versions | Pure Go tools. A developer needs no `protoc` installation. The executable needs no generator (section 5.11.6). |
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

A connection is a third input method (section 5.9). Its fetch writes source files in the generic formats and imports them with the input method `connector`.

The columns of a folder import come from all its files. Validation examines the header row of each file against the mapping:

- A file without a column of a required field of the mapping is an error. Ingestion rejects all rows of the file and commits none of them. The message names the file and the columns, for example "sample-b.csv does not have the columns of this mapping: Timestamp, Value."
- A file with a header row and no data rows gets an information line, for example "sample-c.csv has a header row but no data rows."
- Column names of two files that differ only in letter case are one column, for example `resourceid` and `ResourceId`.
- Each example row of a folder import names its file next to its row number, for example "sample-a.csv, row 2". The CLI, the API, and the UI show it.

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

- Validated rows wait in the `staged_row` table until the commit or the cancellation. Metric samples wait in `staged_metric`, and inventory records wait in `staged_inventory`.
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
| `PricingCategory` | No | `standard`, `committed`, `dynamic`, or `other`. Ingestion reads the FOCUS 1.0-preview values `On-Demand` as `standard` and `Commitment-Based` as `committed`. |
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

A field with source columns can also have a list of values (`values`). The list changes each source value into another value, for example `Tax` into `tax`. A source value that is not in the list is empty. For the charge category, ingestion then infers the category with a warning. A profile can also set a service name for the tax rows (`tax_service_name`).

The tool includes these mapping profiles:

| Profile | Source | Time zone |
|---|---|---|
| Generic FOCUS | The generic billing format and FOCUS exports. | UTC |
| Sample data | The sample data set (section 7.1). | UTC |
| Google Cloud billing export | The BigQuery billing export with flat column names, for example `usage_start_time`, `service_description`, and `label_env`. The SKU comes from `sku_id`, or from `sku_description` when the file has no `sku_id`. The profile does not read `credits_amount`, so these credits are not in the totals. | `America/Los_Angeles` |
| AWS Cost and Usage Report | The CUR with column names such as `lineItem/UnblendedCost`. Tags come from the columns with the prefix `resourceTags/`. The charge category comes from `lineItem/LineItemType` (see below). | UTC |
| AWS CUR 2.0 | The CUR 2.0 export of AWS Data Exports, with column names such as `line_item_unblended_cost`. Tags come from the JSON column `resource_tags` (section 5.12.1). The charge category comes from `line_item_line_item_type` (see below). Milestone M8 adds it. | UTC |

The two AWS CUR profiles change the line item type into the charge category with a list of values:

| Line item type | Charge category |
|---|---|
| `Usage`, `DiscountedUsage`, `SavingsPlanCoveredUsage`, `SavingsPlanNegation`, `FlatRateSubscription` | `usage` |
| `Fee`, `RIFee`, `SavingsPlanUpfrontFee`, `SavingsPlanRecurringFee` | `purchase` |
| `Tax` | `tax` |
| `Credit`, `Discount`, `BundledDiscount`, `EdpDiscount`, `PrivateRateDiscount`, `SppDiscount`, `DistributorDiscount` | `credit` |
| `Refund` | `refund` |

AWS gives a tax row the product code of the taxed service, for example `AmazonEC2`. Thus the two profiles set the service name `Tax` for the tax rows, as Cost Explorer does. The other built-in profiles do not map a charge type column. The Google Cloud values, for example `regular`, are not the values of `ChargeCategory`.

**Header names.** Without a fitting profile, ingestion matches each field to a column by its name. For example, `location_region` gives the region and `sku_description` gives the SKU. If the file has columns with the prefix `tag:` or `label_`, the proposal reads them as tags.

**Nested columns.** A BigQuery download of the billing export table has nested columns, for example `service` with `{"id": "C7E2-9256-1C43", "description": "Vertex AI"}`. Ingestion examines the key fields of the proposed mapping: the cloud provider, the accounts, the service, the SKU, the region, and the resource. If one of them reads a JSON object, ingestion stops at once. The fix tells the user to export flat columns with a query, for example `service.description AS service_description`.

**Decimal separator.** The default decimal separator is a point, for example `5.41`. A mapping can set the decimal separator to a comma. Then ingestion reads `5,41` as 5.41 and `1.234,56` as 1234.56.

With a comma, an amount has an optional sign, digits, and one optional comma. A thousands separator is a point, a space, or a no-break space, and only in groups of three digits. Ingestion rejects all other amounts, for example `5.41`. Thus no value changes its meaning without a record.

Ingestion sets the comma in the proposal when these two conditions are true:

1. A CSV file of the import has a delimiter that is not a comma, for example `;` or a tab. Only such a file can have a decimal comma without quotes.
2. In the first 20 rows, the cost column has only numbers with a decimal comma. At least one value has a part after the comma that is not three digits. Thus `1,234` alone does not set the comma, because it can be 1234 with a thousands comma. If no column is the cost column, any column can meet this condition.

The comma is part of the mapping, so a saved profile keeps it. The user can change it in the import flow. Sometimes an amount is not a number, but it is a number with the other decimal separator. Then the problem message tells the user to change the decimal separator. The message gives this hint only when more than half of the rows have such an amount. Thus a few values such as `1,000` in a file with a decimal point give no hint.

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
4. Ingestion applies the key aliases of the mapping profile, for example `environment` to `env`. A profile can also name one more prefix that ingestion deletes from keys. An example is `remove_tag_prefix: user_` in the AWS CUR 2.0 profile.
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
| An optional field has a value that the tool does not know, for example the pricing category `Spot` | Warning | Ingestion keeps the row and its cost. The field stays empty. For an unknown charge category, ingestion infers the category as for an empty one. An unknown `x_CostKind` is an error, because an estimate must not count as an actual cost. |
| `Tags` is not a JSON object or `key=value` text | Warning | Ingestion keeps the row and its cost. The value gives no tags. The tag columns still give tags. |
| Optional field is empty | Warning | Ingestion keeps the row. It adds the field name to `missing_fields`. An empty `Tags` field is not a warning, because many rows have no tags. `credit`, `refund`, and `tax` rows have no usage. Thus an empty SKU, SKU price ID, usage quantity, or usage unit on these rows is not a warning. |
| Charge category is missing on a negative amount | Warning | Ingestion sets `adjustment`. |
| A `purchase` row has no effective cost | Warning | Ingestion keeps the row. Effective cost then equals billed cost, and the purchase is not spread. |
| Charge date is after the day of the validation in the time zone of the row | Warning | Ingestion keeps the row. The message gives the day of the validation and tells the user to examine the year and the time zone. |
| Charge period is longer than one day | Information | Ingestion keeps the row. The daily rollup spreads it (section 5.3.4). |
| Charge period of 24 hours or less covers two dates in the source time zone | Information | Ingestion keeps the row. The daily rollup splits it over the two dates (section 5.1.4). |
| File contains more than one currency | Information | Ingestion keeps all rows. The UI shows the currencies separately. |
| Two tag keys become one key after normalization | Information | Ingestion keeps the last value and records both originals in `tags_raw`. |
| A file of a folder does not have the columns of the mapping | Error | Ingestion rejects all rows of the file (section 5.1.1). |
| A file of a folder has no data rows | Information | Ingestion reads the other files. |
| A CSV file writes empty values as the text `NULL` | Information | Ingestion reads `NULL` in any letter case as an empty value. One line names it for all files of the import. |

The user sees a validation summary before the commit step. The user can commit the valid rows, fix the mapping, or cancel. Ingestion writes rejected rows, with the reason for each row, to a rejected-rows CSV file in the archive.

The CLI asks no question. When more than half of the rows have errors, the mapping usually does not fit the file. Then the CLI commits nothing and cancels the import. The error gives the count of rows with errors and the command `ccd imports show ID`.

#### 5.1.7 Duplicates and restated charges

A second import of the same data must never count a cost two times. Ingestion also must never drop a real charge as a duplicate. Ingestion uses three levels of protection.

1. **File level.** The import fingerprint finds an exact re-import. Ingestion stops and shows the date of the earlier import. An earlier import with the choice "Skip" does not count, because it did not write all rows of the file. Thus the user can import the same file again with a different choice.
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

**Full replacement (M8).** A fetch of a billing connection commits with the internal choice `replace_all`. The import replaces each source partition that it has rows for, also with no conflict. The API and the CLI do not accept this choice. Section 5.12.2 gives the reason.

**Partitions of a billing connection (M8).** A user file can have rows in a source partition whose active records come from a billing connection. Validation counts each such partition as a conflict partition, also when no row has a conflict. The rows keep their results, so the count of conflicts and the list of changed rows have only the real conflicts. The commit needs a choice when such a partition exists. Thus a month never counts two times:

1. "Replace" replaces the full partition, the same as `replace_all`. The next fetch replaces it again only when the export of that month changes (section 5.12.2).
2. "Skip" skips all rows of the partition, also the new rows. The connection keeps the partition. The result of the import gives the count of skipped rows and names the connection and the month.
3. The default is "Skip", because the connection keeps the month up to date.

**Partitions of a quick start (M8).** A partition whose active records come from a quick start (section 5.12.11) is also a conflict partition. The commit always replaces it, with each choice and with no question, because the file has the line items of the totals.

**Deletion.** The user can delete an import. Storage then does these steps in one transaction:

1. Storage deletes all records of the import.
2. Storage makes the records that this import superseded active again.
3. Storage rebuilds the daily rollup for the affected source partitions.

After the deletion, a new analysis run starts. Thus an import and then its deletion always give the original totals.

#### 5.1.8 Metrics format

Optimization rules need usage metrics. The user imports a generic metrics file, or a connection fetches the samples (section 5.9). The import pipeline of section 5.1 applies, with the rules of this section.

**File type.** Each import has a kind: `billing`, `metrics`, or `inventory`. Ingestion detects the kind from the header row. The comparison of the names ignores case.

1. A header with `MetricName` and `Value` is a metrics file.
2. A header with `ObservedAt` is an inventory file. A header with `ResourceType` and no `BilledCost` or `ChargePeriodStart` is also an inventory file. FOCUS billing files have `ResourceType` too.
3. Each other header is a billing file.

A saved user profile can decide the kind before these rules. When all columns of the profile are in the header, the kind of the profile wins. If more than one profile fits, the profile with the most fields wins. Thus a user who saved a profile for a Prometheus export gets the metrics kind for the next export.

A file with a header row and no data rows stops the import. The fix uses the words of the kind, for example "Export a period that has samples."

A mapping profile has a kind too. The default kind is `billing`, so older profile files stay valid. When the user selects a profile, its kind wins. Step 2 of the import flow shows the kind, and the user can change it (section 13.5.2). The CLI option `--kind` sets it. The built-in profiles "Generic metrics" and "Generic inventory" use UTC.

Sometimes a billing file has no cost or date column that the tool knows. If its header names give all required fields of a metrics or an inventory file, the API gives `suggested_kind`. Step 2 says "Change the File type to Metrics", and the CLI says "Run the command again with --kind metrics." The CLI does not cancel that import, so the next run continues it.

**Columns.**

| Column | Required | Notes |
|---|---|---|
| `ResourceId` | Yes | The alias of the resource, for example `i-web-2:9100`. Section 5.1.10 links it to a billing resource ID. |
| `Timestamp` | Yes | ISO 8601 date-time. A value with no offset uses the source time zone of the import (section 5.1.4). A date with no time is an error. |
| `MetricName` | Yes | A name from the list below. Ingestion also keeps other names. |
| `Value` | Yes | Decimal number. The decimal separator of the mapping applies. |
| `Unit` | No | If it is set, it must be the unit of the metric name. |
| `Labels` | No | The same format as `Tags` (section 5.1.5). Labels never go to the AI provider and never go in reports. |

**Metric names.** Each name has one fixed unit and one type.

| Metric name | Unit | Type | Rules that use it |
|---|---|---|---|
| `cpu_utilization_pct` | percent, 0 to 100 | gauge | `optimize.idle_compute`, `optimize.oversized` |
| `memory_utilization_pct` | percent, 0 to 100 | gauge | `optimize.idle_compute`, `optimize.oversized` |
| `gpu_utilization_pct` | percent, 0 to 100 | gauge | `optimize.gpu_utilization` |
| `storage_used_bytes` | bytes | gauge | `optimize.log_retention` |
| `log_ingested_bytes` | bytes | count | `optimize.log_retention` |
| `inference_requests` | requests | count | `optimize.inference_unit_cost`, `unit_cost` |
| `inference_tokens` | tokens | count | `optimize.inference_unit_cost`, `unit_cost` |
| `k8s_cpu_request_cores` | cores | gauge | `optimize.k8s_requests` |
| `k8s_cpu_usage_cores` | cores | gauge | `optimize.k8s_requests` |
| `k8s_memory_request_bytes` | bytes | gauge | `optimize.k8s_requests` |
| `k8s_memory_usage_bytes` | bytes | gauge | `optimize.k8s_requests` |

**Kubernetes metric names.** The alias of a Kubernetes sample is a workload ID: `<cluster>/<namespace>/<controller kind>/<controller name>`, for example `prod-eks/shop/deployment/checkout`. The value is the sum over the pods of the workload at the time of the sample. Thus a request sample and a usage sample of the same time compare directly. The OpenCost connector makes these samples (section 5.9.7). A metrics file can also give them. A negative value of a Kubernetes metric is an error.

- **Units.** The comparison of `Unit` ignores case and the spaces at the ends. These aliases are valid: `%`, `pct`, and `percent` for percent. `B`, `byte`, and `bytes` are valid for bytes. `core`, `cores`, `request`, `requests`, `token`, and `tokens` are also valid. Ingestion does not convert units. Each other unit is an error, for example "Use percent for cpu_utilization_pct. The tool does not convert units."
- **Gauge and count.** A gauge sample is the level at its time. A count sample is the number of new events since the previous sample of the same series. A series is one alias, one metric name, and one set of labels. Thus the sum of the count samples in a period is the count of the period. A Prometheus counter only increases, so export `increase(...)` for each step, not the raw counter.
- **Other metric names.** Ingestion keeps a sample with a name that is not on the list. The validation summary gives one information line, for example "120 samples have metric names that no rule uses: disk_io, net_rx." `metric_summary` can read these samples. Their unit is the `Unit` value of the samples.
- **Resolution.** The tool keeps each sample and does not reduce the data. An export with a step of 5 minutes or 1 hour is enough for all rules. The usual step of a series is the median time between two of its samples. Thus one gap in the data does not change it. A usual step of more than 1 hour gives the line "Samples are more than 1 hour apart. Coverage counts whole hours." The line counts the samples of these series.

**Validation.** The levels are the same as in section 5.1.6.

| Problem | Level | Action |
|---|---|---|
| Required field is empty | Error | Ingestion rejects the row. |
| Value is not a number | Error | Ingestion rejects the row. |
| Timestamp is not valid or has no time | Error | Ingestion rejects the row. The message is "Metric samples need a time. Use ISO 8601 times, for example 2026-09-01T10:00:00Z." A Unix time is not valid. |
| A count metric or a Kubernetes metric has a negative value | Error | Ingestion rejects the row. |
| The absolute value is more than 10^15 (1,000,000,000,000,000) | Error | Ingestion rejects the row. The message is "The value is too large." |
| The unit is not the unit of the metric name | Error | Ingestion rejects the row. |
| A percent value is below 0 or above 100 | Warning | Ingestion keeps the row and the value. |
| Timestamp is after the day of the validation | Warning | Ingestion keeps the row. |
| Metric name is not on the list | Information | Ingestion keeps the row. |
| Alias has no link to a billing resource | Information | Ingestion keeps the row. The line is "6 metric resources have no link to the bill. Rules cannot use them. You can match them after the import." |
| Sample is outside the dates of the billing data | Information | Ingestion keeps the row. A workspace with no billing data gets no line, because the result already says to import a billing file. |

**Duplicates.** Metrics have no source partitions and no conflict question. The row key of a sample is the alias, the metric name, the timestamp, and the sorted labels. The import fingerprint stops an exact re-import (section 5.1.7). A sample with the row key of a sample in the workspace is a duplicate, and ingestion skips it. If the value differs, step 3 says "1,200 samples differ from samples already in the workspace. The tool keeps the earlier values." The line follows the line of the samples that are already in the workspace. The deletion of an import deletes only its own samples.

**Origins.** A metrics file and a connection can give the same series, for example the CPU of `i-web-2`. Their times can differ, so duplicate detection does not find the copies. A count metric would then count its events two times. Thus this rule applies to all metric names:

1. The tool uses the samples of one origin only for one billing resource, metric name, and UTC day. The two names of a Kubernetes pair count as one name, for example `k8s_cpu_request_cores` and `k8s_cpu_usage_cores`. Thus both samples of a pair come from one origin.
2. The origin with the most samples on that day wins. Thus a series with a step of 5 minutes wins over an hourly series.
3. A tie goes to the file imports. Then it goes to the connection that the user added first. Each import stores the connector and the time when the user added its connection. Thus this order stays after the permanent delete of a connection.
4. The rule uses only the data, so the order of the imports does not change the result. After the deletion of an import, the tool selects the origin again.
5. The metric functions of section 5.3.2 and all rules read the samples through one view that applies this rule. The records drawer shows only the samples that the tool uses.

The rule applies to aliases with a link. The Resource matching screen counts all samples of an alias. Inventory needs no such rule, because rules use only the newest record of a resource.

**Day and hour of a sample.** A daily result puts a sample on a calendar day. The day uses the source time zone of the billing records of the linked resource. If these records use more than one time zone, the day uses UTC. Thus metric days and charge dates agree, and no UI setting changes a result. Coverage and idle hours use whole UTC hours.

**Effect on dates.** Metrics and inventory never change the data end date, the reference date, or the provisional days. Rule windows end at the reference date of the billing account of the linked resource.

**Staging.** Validated samples wait in `staged_metric` with the source file, the source row, the result, and the problems. Thus the rejected-rows CSV and the provenance work the same as for billing.

#### 5.1.9 Inventory format

Some rules need the configuration of a resource, for example the attachment state of a volume. The user imports a generic inventory file. The Kubernetes connector makes the same records (section 5.9.8).

| Column | Required | Notes |
|---|---|---|
| `ResourceId` | Yes | The alias of the resource. |
| `ResourceType` | Yes | `instance`, `volume`, `bucket`, `log_group`, `gpu_node`, or `other`. Each other value becomes `other`, with an information line. |
| `ObservedAt` | Yes | ISO 8601 date or date-time. A date is the start of that day in the source time zone. |
| `State` | No | Free text. Ingestion stores it in lowercase. |
| `AttachedTo` | No | The alias of the resource that uses the volume. For a volume, an empty value means "not attached". |
| `Size` | No | Decimal number. |
| `SizeUnit` | No | `B`, `KB`, `MB`, `GB`, `TB`, `KiB`, `MiB`, `GiB`, or `TiB`. A `Size` needs it. Ingestion stores the size in bytes. `KB` is 1,000 bytes, and `KiB` is 1,024 bytes. |
| `InstanceType` | No | For example `vm-standard-4`. |
| `RetentionDays` | No | Whole number, 0 or more. Empty means "not known". 0 means "never expires". |
| `Labels` | No | The same format as `Tags` (section 5.1.5). |

**Validation.** These problems are errors:

- A required field is empty.
- `ObservedAt` or `RetentionDays` is not valid.
- `Size` is not a number.
- `SizeUnit` is missing or unknown.

An `ObservedAt` after the day of the validation is a warning. An unknown `ResourceType` and an alias with no link are information.

**Records over time.** The row key of a record is the alias and `ObservedAt`. A record with the row key of a record in the workspace is a duplicate. Ingestion skips it and keeps the earlier values, the same as for metrics. Validated records wait in `staged_inventory`.

Rules use the newest record of each resource, whatever its date. This record can be newer than the reference date, because billing data often arrives days later. The evidence gives the observation date.

#### 5.1.10 Resource identity

Metrics and inventory often use other names than the billing data. For example, Prometheus uses `instance="10.0.3.4:9100"`, and the bill uses an ARN. Rules use a metric sample or an inventory record only when its alias has a link to a billing resource ID.

The candidates are the resource IDs and the resource names of the active cost records of all accounts. The match methods run in this order. The first method that gives exactly one billing resource wins:

1. **Exact.** The alias equals a billing resource ID.
2. **Suffix.** A billing resource ID ends with the alias, and the character before the alias is `/` or `:`. For example, `chat-prod` matches `arn:...:endpoint/chat-prod`.
3. **Name.** The alias equals a billing resource name.
4. **Pattern.** A pattern changes the alias into a billing resource ID. The result must then match by method 1 or 2.

The resource IDs of cost records with the cost kind `allocated` are candidates for the exact method only. This is also true for the result of a pattern. Thus a workload ID never gets a link by suffix or by name, for example from the alias `checkout`.

A manual decision of the user wins over these methods. It is a link to one billing resource (`manual`) or "no link" (`none_manual`). "No link" stops a wrong automatic link.

**Ambiguous matches.** A method that gives 2 or more billing resources gives no link, and the next method runs. If no method gives exactly one, the alias has no link. The `reason` gives the cause, for example "Matches 3 billing resources", and `candidates` lists them.

**Patterns.** A pattern has a source (`metrics` or `inventory`), a "from" text, and a "to" text. Each text has exactly one `*`.

- The `*` of "from" matches any text. The "to" text puts that text in the place of its `*`.
- From `*:9100` to `*` changes `i-web-2:9100` into `i-web-2`.
- From `*` to `arn:aws:ec2:us-east-1:111122223333:instance/*` adds an ARN prefix.
- Patterns apply in their order. The first pattern whose result matches wins.
- A pattern whose "from" and "to" texts are the same changes no name. Thus such a new pattern is not valid. A new pattern that is equal to another pattern is not valid. A stored pattern that stays unchanged is not checked again, so a delete always works.
- The setting `identity_patterns` of the workspace stores the patterns. Thus a pattern applies to all imports of its source.

A pattern cannot find an instance ID from an IP address. For such an alias, the user makes a manual link, or exports the metrics with the instance ID as `ResourceId`.

**When matching runs.** Matching runs after each commit or deletion of an import, and after each change to the links or the patterns. It runs before the analysis run that follows. It calculates all automatic links again, and manual decisions stay. Thus the order of the imports does not change the links.

**More than one alias.** A billing resource can have more than one alias, for example a node exporter alias and a GPU exporter alias. Rules use the samples of all its aliases as one set.

**Accounts.** A link goes to a resource ID. If one resource ID has cost in 2 accounts, each account gets its own finding with the same samples.

The `resource_identity` table stores one row for each alias. The match methods are `exact`, `suffix`, `name`, `pattern`, `manual`, `none` (no match), and `none_manual`. The Resource matching screen lists the aliases with no link (section 13.5.9). Each rule note gives the number of aliases with no link that the rule could not use.

### 5.2 Storage

Storage owns the DuckDB database file and all schema migrations. Other components do not write SQL that changes tables. They call storage functions.

- Each workspace has one database file: `<workspace>/ccd.duckdb`. The file and its write-ahead log get the permission `0600`. DuckDB makes the write-ahead log again after each checkpoint. Thus the process sets its umask to `077` when it opens a workspace. Each new file of the process then gets the permission `0600`. Windows has no umask. A file system that does not accept the change, for example exFAT, does not stop the workspace. The server log then has a warning.
- The default workspace is `~/.cloud-cost-detective/default`. The `--workspace` option selects a different folder.
- Storage applies numbered migrations at start. Storage writes a backup copy of an existing database before each migration. The backup has the permission `0600`. A new database has no data, so it gets no backup.
- All settings are in the `setting` table, with the workspace data. Thus an analysis run and the settings that it used are in one transaction. The CLI can export and import settings as YAML.

**Write access.** DuckDB permits only one process to open a database file with write access.

1. The server opens the database at start. It writes `<workspace>/server.json` with its port, its process ID, and its access token. The file has the permission `0600`.
2. When `server.json` exists and the server answers, the CLI sends each command to the server API.
3. When no server runs, the CLI opens the database directly. It holds the lock file `<workspace>/.lock` until it stops.
4. If a different process holds the lock, the CLI stops with exit code 3. The message is "Another ccd command uses this workspace. Wait for the other command to end, then run this command again."

**Daily rollup.** The `daily_cost` table holds the daily sums of active records. Its columns are the charge date, the main dimensions, and the eight most used tag keys. It also holds the sums of billed cost, effective cost, list cost, and consumed quantity. Ingestion updates it in the commit transaction. Storage rebuilds it for affected source partitions after each deletion or replacement.

**Metrics tables.** The migration `0008_metrics.sql` adds the metrics, inventory, identity, and savings tables of section 6. These tables have no primary key, the same as the other tables. DuckDB changes an UPDATE of a list column in an indexed table into a DELETE and an INSERT. The commit writes the metric samples in the order of the alias, the metric name, and the time. Thus DuckDB can skip blocks that a query does not need.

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
| `coverage(scope)` | First date, data end date, reference date, missing days, accounts, currencies, time zones, and the percent of cost with resource IDs and tags. Also the number of linked resources with samples, the first and the last sample, the newest inventory observation, and the number of aliases with no link. |
| `records(scope, period, limit)` | The active cost records that make a number, with import ID and source row. Each record also has its cost inside the period, so the sum of the records is equal to the number. |
| `unit_cost(scope, period, driver)` | Cost for each unit of a driver, one row for each currency. The driver is `quantity:<consumed unit>`, `inference_requests`, or `inference_tokens`. For a metric, the cost is the usage cost of the linked billing resources in the scope. The driver is the sum of the samples of their aliases on the same days (section 5.1.8). Only days with cost and samples count, and the result gives their number. The scale is fixed: per 1,000 requests, per 1 million tokens, or per 1 unit of a quantity. The result gives the scale as text. If no day has cost and samples, the result is "not available" with the reason. |
| `metric_summary(resource, metric, period)` | For one billing resource ID: average, p50, p95, maximum, sample count, the percent of whole hours with samples, the first and the last sample, and the aliases that it used. Percentiles use the nearest rank (`quantile_disc`) on all samples of the period. The samples of all aliases and labels are one set. |
| `metric_samples(resource, metric, period, limit)` | The samples that make a metric number, with the alias, the source file, and the source row. |
| `inventory_records(resource)` | The inventory records of a resource, the newest first, with the source file and the source row. |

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
8. **Origin kinds.** The totals of a quick start and line items can have different service names (section 5.4.2, "Origin kind"). Sometimes the two periods of `compare` or `contributors` have different origin kinds for one account. An example is September from the quick start and October from an export. Then the rows of that account become one row of kind `account`, its account total. This applies to each dimension except the cloud provider and the billing account. The row has no price and volume split, with the reason `totals`. `contributors` with no dimension names no other value of such an account. The result lists these accounts in `totals_accounts`, with the name of the quick start. The UI and the reports then give a note, for example "September 2026 has totals only, from AWS cost totals. The changes show only the total of account 111122223333."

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

If the unit of a SKU differs, the split is "not available". If no row has a quantity, the split is also "not available", with the reason `credits` or `no_quantity`. The total of an account with two origin kinds has the reason `totals` (section 5.3.3, rule 8). The UI then says why.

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

`Result` contains zero or more findings and a status: `evaluated`, `not_enough_history`, or `missing_data`. A plugin rule can also have the status `failed` (section 5.11.7). A rule that the user disabled does not run. Its status in the analysis run is `turned_off`, with the reason "Off in Settings." The UI shows rules that did not run and the reason.

An evaluated rule can also give notes about data that it did not examine. The API, the CLI, and the UI show these notes. Thus the user knows what the tool did not examine.

Each rule uses analytics functions to get its numbers. A rule never reads the database directly.

An `event` rule reports conditions with a start and an end, for example a spike. A `continuous` rule reports a condition that continues, for example an idle server. Section 5.6 uses this difference for finding identity.

#### 5.4.2 Anomaly rules (first release)

All anomaly rules use effective cost and explainable statistics. They use only `usage` rows. Anomaly rules use `actual` and `estimated` cost only. Allocated cost is a share of actual cost, so it would show each change of a cluster a second time. They ignore `purchase`, `tax`, `credit`, `refund`, and `adjustment` rows. A credit or a refund falls on one day. In a baseline or in a period, it makes a flat cost look like a change. Ingestion stores a negative amount with no category as an adjustment, so an adjustment is often a credit.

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

**Origin kind (M8).** Each source partition has an origin kind: `totals` for the imports of a quick start (section 5.12.11), else `line_items`. The service names of the two kinds can differ. Thus these rules apply:

1. A rule on a service, sub-account, or SKU uses only baseline days of the kind of the tested day. When the kinds differ, the rule skips that series for that day.
2. `anomaly.new_cost` on a service, sub-account, SKU, or resource uses a different start for the minimum history. The start is the last change of the origin kind on or before the first date. The change can be from `totals` to `line_items` or from `line_items` to `totals`. Thus a name of the new kind is not new until the minimum history after the change ends.
3. `anomaly.period_change` with two periods of different kinds compares only the account totals. It names no service as a contributor. `compare` and `contributors` use the same rule (section 5.3.3, rule 8).
4. Rules on account totals use all days, because the account totals of the two kinds are the same.

**Accounts.** Each rule examines the data of each account and currency from its first date to its own reference date. A day with no data of the account and currency is a missing day. The monthly spend of a limit is the usage cost of the account in that currency. Thus new data of one account does not find, change, or end a finding of another account.

The data end date of an account is the newest charge date of its records. A long charge counts with its first day only. The reference date and the lookback window of an analysis run in the API and the CLI are the dates of the workspace. An account can have an earlier reference date.

**History.** Event rules examine each settled day of the lookback window, not only the newest days. Thus an event that started weeks ago also becomes a finding. The default lookback window is the 90 days that end at the reference date of the account. The user can change it in the settings.

1. For each day, the rule uses the baseline of the days before that day. A day never uses later days as its baseline.
2. Consecutive days that pass the limits make one event. The event starts on its first day and ends on its last day.
3. An event that ends inside the window keeps its real first day, also when that day is before the window. The first day is part of the finding key. Thus a change of the window does not make a second finding for the same event.
4. `anomaly.period_change` is the exception. It compares only the last full month or week with the period before it.

#### 5.4.3 Optimization rules (need metrics or inventory)

These rules need metric samples or inventory records with resource identity links. If the data is missing, the status is `missing_data`. The UI then tells the user which data would let the rule run.

| Rule ID | Name in the UI | Kind | It detects | Data needs | Base risk |
|---|---|---|---|---|---|
| `optimize.idle_compute` | Idle compute | continuous | Compute with sustained low utilization | `resource_id`, `metric_cpu`, `identity_links` | medium |
| `optimize.oversized` | Oversized instances | continuous | Instances that may be too large | `resource_id`, `metric_cpu`, `identity_links` | medium |
| `optimize.unattached_storage` | Unattached storage | continuous | Volumes with no attachment | `resource_id`, `inventory`, `identity_links` | high |
| `optimize.log_retention` | Log retention | continuous | Log storage that keeps logs longer than needed | `resource_id`, `inventory`, `metric_storage`, `identity_links` | medium |
| `optimize.gpu_utilization` | Idle GPUs | continuous | GPU resources that are idle for many hours | `resource_id`, `metric_gpu`, `identity_links` | medium |
| `optimize.inference_unit_cost` | Inference unit cost | continuous | AI inference whose cost for each request or token rose | `resource_id`, `metric_inference`, `identity_links` | low |
| `optimize.k8s_requests` | Kubernetes requests | continuous | Kubernetes workloads that request much more CPU or memory than they use | `kubernetes`, `identity_links` | medium |

**Data needs.** If a need is not available, the status is `missing_data`. The first need of the rule that is not available, in the order of this table, gives the line in "Rules that did not run" (section 13.5.5). The line has the form "<Name in the UI>: <text>", for example "Idle compute: needs CPU metrics. [Import a metrics file]".

| Need | Available when | Text and action |
|---|---|---|
| `resource_id` | Some usage cost has a resource ID. | "needs billing data with resource IDs." [Import a billing file] |
| `inventory` | The workspace has inventory records. | "needs an inventory file." [Import an inventory file] |
| `metric_cpu` | The workspace has `cpu_utilization_pct` samples. | "needs CPU metrics." [Import a metrics file] |
| `metric_storage` | The workspace has `storage_used_bytes` samples. | "needs storage size metrics." [Import a metrics file] |
| `metric_gpu` | The workspace has `gpu_utilization_pct` samples. | "needs GPU metrics." [Import a metrics file] |
| `metric_inference` | The workspace has `inference_requests` or `inference_tokens` samples. | "needs request or token metrics." [Import a metrics file] |
| `kubernetes` | The workspace has `k8s_cpu_request_cores` and `k8s_cpu_usage_cores` samples, and cost records with the cost kind `allocated`. | "needs Kubernetes requests, usage, and allocated cost." [Add an OpenCost connection] |
| `identity_links` | An alias of the needed data has a link to a billing resource. | "needs metrics or inventory with a link to the bill." [Match resources] |

**Rules for all optimization rules.**

1. **Observation window.** The window is the 30 days that end at the reference date of the account of the resource. A rule examines a resource only when its samples cover 14 or more days of the window. Else the rule omits the resource and gives a note. Examples are "Metrics for 3 resources end before Sep 24. Import newer metrics." and "2 resources have samples on fewer than 14 days." If the rule can examine no resource, its status is `not_enough_history`. Old metrics can be the only cause. Then the line in "Rules that did not run" gives the note about the end of the metrics. The need of the metric gives the action, for example [Import a metrics file]. The CLI command `ccd analyze` gives the same text.
2. **Cost of a resource.** The cost is the effective cost of the `usage` rows of the resource ID. Only the cost kinds `actual` and `estimated` count, the same as for the anomaly rules. It uses the account and the currency of these rows (section 5.4.2). `optimize.k8s_requests` is the exception. Its cost is only the `allocated` cost of the SKUs `cpu` and `memory` (section 5.9.7). The baseline cost is the cost of the window × 30.44 ÷ 30. With fewer days of cost, analytics scales the cost to 30.44 days, with the label "scaled from N days" (section 5.3.4, rule 6). A resource with no cost in the window gets no finding.
3. **Minimum savings.** Each rule has the limit "Minimum savings", by default 5 currency units a month. The unit is the currency of the finding, also for allocated cost. Settings says "in the currency of the finding". If the expected savings are below it, the rule makes no finding. The check uses the default values of the assumptions. Thus an assumption override never removes a finding (section 5.5).
4. **GPU resources.** Only `optimize.gpu_utilization` examines a resource with `gpu_utilization_pct` samples.
5. **Omitted resources.** A finding whose resource the rule omitted keeps its detection state (section 5.6). The rule note names these resources. The rule also omits a resource with no data that it can read. An example is a resource whose metrics lost their link to the bill.
6. **Names in texts.** The title and the texts of a finding use a short name of the resource. The short name is the resource name in the bill, if it is not the same as the resource ID. Else it is a linked alias that ends the resource ID after "/" or ":", for example `chat-prod` for `arn:...:endpoint/chat-prod`. Else it is the resource ID. Two resources can have the same name in the bill. Their short names then add the resource ID, for example "worker (i-0abc12)". Thus their titles are different. The notes of a rule also use the short names. The scope, the evidence queries, and the details keep the resource ID. Redaction gives a linked alias its own pseudonym (section 5.8.3).

**Confidence.** Low utilization alone never makes a high-confidence finding. A utilization rule starts at `high`. It lowers the confidence one level for each point below, to a minimum of `low`. The finding lists each point in its confidence reasons, and a missing value also under "Missing data".

1. **Peak usage.** The rules always use p95 and the maximum. `optimize.idle_compute` and `optimize.oversized` also need memory. With no memory samples, "Memory metrics of i-web-2" goes under "Missing data".
2. **Window length.** The resource has samples on fewer than 30 days of the window.
3. **Coverage.** Fewer than 90 % of the hours of the window have samples.
4. **Tags.** The resource has no tags, or a tag shows redundancy. A redundancy tag has the key `role`, `purpose`, or `tier`, and the value `standby`, `replica`, `dr`, `failover`, `backup`, or `ha`. The reason is "The tool cannot tell if i-web-2 is a standby."
5. **Containers only.** The CPU samples that the rule uses come from the Docker connector. The connector of an import tells it (section 6). These samples do not include processes outside containers (section 5.9.9). The reason is "The Docker connection counts only the containers on host-1."

**Observation.** The utilization rules compare the observed value with a limit of the rule, not with a baseline. "What we saw" then shows "Limit of the rule" and the difference in percentage points, for example "22 points below the limit". For `optimize.idle_compute` and `optimize.oversized`, the limit is the "CPU p95 limit". For `optimize.gpu_utilization`, the limit is the "Minimum idle share".

A production tag does not change the confidence. It raises the risk (section 5.6). Points 1 to 4 apply to `optimize.idle_compute`, `optimize.oversized`, and `optimize.gpu_utilization`. Point 5 applies to `optimize.idle_compute` and `optimize.oversized`. The other rules give their own points below.

**`optimize.idle_compute`.**

- Scope: one billing resource with CPU samples and no GPU samples.
- Condition: the CPU p95 is below 5 %, and the CPU maximum is below 20 %. When memory samples exist, the memory p95 is also below 20 %.
- Limits: "CPU p95 limit" 5 %, "CPU maximum limit" 20 %, "Memory p95 limit" 20 %, "Minimum days with samples" 14, and "Minimum savings" 5.
- Title: "Server i-eu-1 may be idle".
- Evidence: CPU p95 and maximum, memory p95, the baseline cost, and the tags.

**`optimize.oversized`.**

- Scope: one billing resource with CPU samples and no GPU samples, which the idle condition does not match. Thus one resource gets at most one of the two findings. The check uses the limits of `optimize.idle_compute` in the settings, also when that rule is off.
- Condition: the CPU p95 is 40 % or less, and the CPU maximum is 80 % or less. When memory samples exist, the memory p95 is also 40 % or less. A size of one half then keeps the p95 at 80 % or less. The help texts of the limits in the settings say "at or below". The description of the rule says that the rule omits the servers that the limits of Idle compute find.
- The rule reads the instance type from the newest inventory record. Without it, the rule still makes the finding. "The instance type of i-web-2" goes under "Missing data", and the confidence decreases one more level.
- Limits: "CPU p95 limit" 40 %, "CPU maximum limit" 80 %, "Memory p95 limit" 40 %, "Minimum days with samples" 14, and "Minimum savings" 5.
- Title: "Instance i-web-2 may be oversized".

**`optimize.unattached_storage`.**

- Condition: the newest inventory record of the resource has `ResourceType` `volume` and an empty `AttachedTo`. The volume also has usage cost in the 7 days that end at the reference date.
- Confidence: `high` when an earlier record also shows no attachment. That record is 7 or more days before the newest record, and no record between them shows an attachment. Else `medium`, with the reason "One inventory observation on Oct 3." The utilization points do not apply. The reasons say "The rule uses the inventory, not metrics."
- Limits: "Minimum savings" 5.
- Title: "Volume vol-orphan-1 is not attached".
- The first step to change is "Take a snapshot before you delete the volume."

**`optimize.log_retention`.**

- Log storage: an inventory record with `ResourceType` `log_group`, or with `ResourceType` `bucket` and the label `purpose=logs`. The rule makes no guess from names.
- Stored size: each week is 7 days, and the last week ends at the reference date. The size of a week is the average of the `storage_used_bytes` samples in that week. The rule omits a resource with no samples in one of the last 7 weeks. The texts name the two sizes. The observation and the evidence use "weekly average". S in the estimate uses "newest sample" (section 5.5).
- Condition: the stored size rises in 4 or more of the last 6 changes from week to week. Also, `RetentionDays` is empty, 0, or more than the assumption "Keep logs for" (section 5.5). If `RetentionDays` is set and is not more than that value, the rule makes no finding.
- Confidence: starts at `high`. An empty `RetentionDays` lowers it one level, with "The retention setting of logs-archive" under "Missing data". No `log_ingested_bytes` samples lower it one level, with "The daily log volume of logs-archive" under "Missing data".
- Limits: "Weeks with growth" 4 and "Minimum savings" 5.
- Title: "Logs in logs-archive may be kept too long".

**`optimize.gpu_utilization`.**

- Scope: one billing resource with GPU samples. Each GPU resource gets its own finding.
- An idle hour is a whole UTC hour with a low GPU average. The average of the GPU samples of the resource in that hour is below the "Idle GPU limit".
- Condition: the idle hours are at least the "Minimum idle share" of the hours with samples in the window.
- Limits: "Idle GPU limit" 10 %, "Minimum idle share" 30 %, "Minimum days with samples" 14, and "Minimum savings" 5.
- Title: "GPU gpu-node-1 is idle in 50 % of its hours". The title does not say "at night", because that needs a time zone and a schedule.
- Evidence: the idle share, the hour-of-day profile, and the baseline cost. The profile uses the time zone of the days of the resource (section 5.1.8).

**`optimize.inference_unit_cost`.** The rule compares a resource with its own history. It uses no benchmark prices.

- Scope: one billing resource with `inference_requests` or `inference_tokens` samples. If both exist, the rule uses tokens.
- Windows: the current window is the 30 days that end at the reference date. The earlier window is the 30 days before it. The rule uses only the days with cost and samples. The unit cost of a window is the cost of these days ÷ the sum of their samples.
- Each window needs 14 or more days with cost and samples. Else the rule omits the resource.
- Condition: the current unit cost is at least the earlier unit cost × (1 + the "Minimum rise").
- Confidence: starts at `high`. Each window with fewer than 28 days with cost and samples lowers it one level.
- Limits: "Minimum rise" 20 %, "Minimum days with samples" 14, and "Minimum savings" 5.
- Title: "Cost per 1,000 requests of chat-prod rose 25 %". For tokens, the scale is per 1 million tokens.
- An `anomaly.unit_rate_change` finding can show a price rise of a SKU of the same resource. Both findings stay. The totals never add them, because one is a cost increase and one is a potential saving.

**`optimize.k8s_requests`.** The rule finds workloads whose CPU or memory requests are much higher than their use. Kubernetes reserves node capacity for each request. Thus a request that is too high costs money also when the workload is idle.

- Scope: one billing resource with `k8s_cpu_request_cores` samples. The resource ID is the workload ID (section 5.1.8). Its allocated cost records come from OpenCost (section 5.9.7) or from a billing file.
- Pairs: a CPU pair is a `k8s_cpu_request_cores` sample and a `k8s_cpu_usage_cores` sample with the same alias, origin, and time. Its share is usage ÷ request. A request of 0 gives no pair. Memory pairs use the two memory names in the same way.
- Days: the rule counts the days with CPU pairs. The rule omits a workload with no request samples above 0, with the note "2 workloads have no CPU request."
- Observed values: Pc is the p95 of the CPU shares in the window. Mm is the maximum of the memory shares. CPU use can wait for a short time, but memory use cannot. Thus memory uses the maximum, not the p95.
- Condition: Pc is at or below the "CPU p95 limit", or Mm is at or below the "Memory maximum limit". With no memory pairs, only the CPU condition applies.
- Confidence: starts at `high`. Each of these points lowers it one level, to a minimum of `low`:
  1. The workload has no memory pairs. "Memory metrics of checkout" goes under "Missing data".
  2. The workload has CPU pairs on fewer than 30 days of the window.
  3. Fewer than 90 % of the hours of the window have CPU pairs.
  4. The usual step of the CPU or memory usage samples is more than 15 minutes. The reason is "The usage samples of checkout are hourly averages. Short CPU and memory peaks can be higher." OpenCost gives hourly averages, so this point applies to its samples.
- Limits: "CPU p95 limit" 50 % of the request, "Memory maximum limit" 50 % of the request, "Minimum days with samples" 14, and "Minimum savings" 5.
- Title: "Workload checkout may request too much CPU", "... too much memory", or "... too much CPU and memory". The words follow the conditions that pass.
- Observation: the "Limit of the rule" is the CPU p95 limit. When only the memory condition passes, it is the memory maximum limit.
- Evidence: Pc, Mm, the current requests, the allocated CPU and memory cost of the window, and the tags. The current request is the median of the request samples of the last 7 days of the window. It shows in cores and in GiB (section 10.3).
- Chart: the daily p95 and maximum of `k8s_cpu_usage_cores`. The dashed line is the current CPU request × the CPU p95 limit. The legend calls it "CPU p95 limit", for example "CPU p95 limit, 2 cores". Thus the line does not conflict with the "Limit of the rule" of a finding where only the memory condition passes.
- Risk: a lower request can slow the workload when its node is busy. A lower memory request can also let Kubernetes stop the pod when the node has no free memory. The risk text says both.
- Next steps: the template `templates/optimize.k8s_requests/generic.md`. It gives one step for each resource whose condition passes: CPU, memory, or both. Each step gives the new request as a share of the current request of each pod, for example "Set the CPU request of each pod of checkout to about 33 % of its current value." The share is rc or rm of the estimate (section 5.5), with the headroom of the estimate. It rounds up to a whole percent. Thus an override of the headroom changes the steps at once. The samples are sums over all pods, so the share is the same for each pod. A resource whose condition does not pass gets no step.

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
| Optimization rules | The expected value of the savings estimate (section 5.5). The impact is empty when the price source is `none`. | "potential savings" |

Anomaly impacts are cost increases. Optimization impacts are possible savings. The UI never adds the two types into one total. Anomaly findings never have a savings estimate.

### 5.5 Savings

The savings component calculates a savings estimate for each optimization finding. Anomaly findings never get one. A language model never makes or changes a savings estimate.

Each savings estimate contains these fields:

| Field | Meaning |
|---|---|
| `baseline_cost` | The current monthly cost of the scope, from analytics (section 5.4.3). |
| `avoidable_low`, `avoidable_expected`, `avoidable_high` | The range of monthly cost that the change may avoid. |
| `formula` | The formula as text, with each input value and the reason for each fixed factor. |
| `assumptions` | A list of assumptions. Each assumption has an ID, a text, a value, a unit (`percent`, `days`, `text`, `bytes`, `number`, or `money` or `amount` with a `currency`), an allowed range, and a source: `observed`, `user_setting`, or `default`. A `money` value is a price for each unit and shows 4 decimals. An `amount` value is a total and shows the decimals of its currency. |
| `price_source` | `observed_unit_rate`, `list_cost`, `user_price`, `allocated_cost`, or `none`. |
| `price_source_detail` | The SKU or the type and its rate, for example "vm-standard-2 at 0.1150 USD an hour". |
| `status` | `potential` or `measured`. |

**Formulas.** B is the baseline cost. Each rule uses these formulas. A fixed factor is part of the formula and has its reason in the formula text.

| Rule | Expected | Low | High | Assumptions that the user can change |
|---|---|---|---|---|
| `optimize.idle_compute` | B × s | B × 0.5 ("A smaller server stays") | B | s, "Share of the cost that stops": default 100 %, allowed 50 to 100 % |
| `optimize.oversized` | B × (1 − p) | expected × 0.6 ("Prices of sizes are not always linear") | expected | t, "Smaller size": default 50 % of the current size, allowed 25 to 75 %. "Smaller type": text, empty by default. |
| `optimize.unattached_storage` | B | B × (1 − n) ("A snapshot of the data stays") | B | n, "Snapshot cost": default 50 % of the volume cost, allowed 0 to 100 % |
| `optimize.log_retention` | B × max(0, 1 − I × T ÷ S) | expected × 0.5 ("Some old logs are still needed") | B × max(0, 1 − I × 7 ÷ S) (logs kept for 7 days) | T, "Keep logs for": default 90 days, allowed 7 to 3650 days |
| `optimize.gpu_utilization` | B × h × d | expected × 0.5 ("Some idle hours must stay") | B × h | d, "Idle hours that can stop": default 80 %, allowed 10 to 100 % |
| `optimize.inference_unit_cost` | (u1 − u0) × V | expected × 0.5 ("Part of the rise may be needed") | expected | None |
| `optimize.k8s_requests` | Bc × (1 − rc) + Bm × (1 − rm) | expected × 0.5 ("The cluster saves money only when it runs fewer nodes") | Bc × (1 − Pc) + Bm × (1 − Mm) | m, "Headroom above peak use": default 30 %, allowed 0 to 100 % |

- **Oversized.** p is the price ratio. By default, p = t, because the price is linear in the size. When the user names a smaller type, the tool finds its price per unit in this order:
  1. The observed rate of that SKU in the bill in the window. The rows must have the account, region, currency, and consumed unit of the resource.
  2. A user price (see below).

  Then p = the price of the type ÷ the current rate of the resource. The current rate is the cost ÷ the consumed quantity of the resource in the window. If the resource has no consumed quantity in one unit, or no price exists, the estimate uses t. The formula then says why, for example "No price for vm-standard-2. The estimate uses the smaller size." A user price for the type can have another provider, unit, region, or currency. The formula then names the difference, for example "Your price for vm-standard-2 has the unit GB. This resource has the unit Hours." The value of p is at most 1.

  A type that does not cost less gives no savings. The formula then says "vm-memory-8 costs more than the current type, so no savings."

  When the type has a price, the estimate does not use t. The assumptions then do not show "Smaller size". The suggestions for "Smaller type" are the SKUs of the bill with the consumed unit of the resource, in the services of the resource. The types of the user prices with that unit are also suggestions. The current type of the resource is not a suggestion.
- **Log retention.** S is the newest `storage_used_bytes` sample up to the end of the reference date. I is the daily log volume: the sum of the `log_ingested_bytes` samples of the window ÷ the days with samples. With no such samples, I is the Theil-Sen slope of the daily stored size in the window. This is correct when no logs expire now. The estimate then lists the assumption "No logs expire now", with the source `observed`.
- **Idle GPUs.** h is the observed share of idle hours (section 5.4.3).
- **Inference unit cost.** u1 and u0 are the unit costs of the current and the earlier window. V is the monthly volume: the sum of the samples on the days used × 30.44 ÷ the number of these days.
- **Kubernetes requests.** Bc and Bm are the monthly allocated cost of the SKUs `cpu` and `memory` of the workload. B is Bc + Bm. Pc and Mm are the observed shares of section 5.4.3. The new request is a share of the current request. m is the headroom. The CPU share is rc = min(1, Pc × (1 + m)). The memory share is rm = min(1, Mm × (1 + m)). For a resource whose condition does not pass, its share and its observed share are 1. Thus its part of the expected value and of the high value is 0. With no memory pairs, the memory condition does not pass, so the memory part is 0. OpenCost gives each workload a cost in proportion to its request when the request is more than its use. Thus a lower request lowers the allocated cost in the same proportion.

  Example: Bc = 200.00 USD, Bm = 100.00 USD, Pc = 25 %, Mm = 50 %, and m = 30 %. Both conditions pass. Then rc = 32.5 % and rm = 65 %. The expected value is 200.00 × 0.675 + 100.00 × 0.35 = 170.00 USD. The low value is 85.00 USD. The high value is 200.00 × 0.75 + 100.00 × 0.5 = 200.00 USD.
- **Observed values.** The assumptions also list each observed input with the source `observed`. Examples are the CPU p95 and the stored size. The user cannot change an observed value.
- **Order.** The tool keeps low ≤ expected ≤ high ≤ B. A value outside this order becomes the nearest limit.
- **Baseline line.** The first line of the formula is "baseline_cost = 803.62 USD a month (observed, scaled to 30.44 days)". Thus the user can link it to the cost of the last 30 days in the evidence.

Example: `optimize.oversized` on a resource that costs 300 USD each month.

```text
baseline_cost        = 300.00 USD a month   (observed, scaled to 30.44 days)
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
4. The potential savings total counts each resource one time (see below).

**Price sources.** The tool uses the first price source that exists, in this order: `observed_unit_rate`, `user_price`, `list_cost`, and `none`. The rules of milestone M5 start from the cost of the resource in the bill. Thus their price source is `observed_unit_rate`, or `user_price` for a smaller type of `optimize.oversized`. `list_cost` and `none` are for rules that estimate a resource with no rows in the bill, for example YAML rules (milestone M7). `optimize.k8s_requests` uses `allocated_cost`, because its baseline is the allocated cost of the workload, not a bill. The detail names the parts, for example "Allocated cost of checkout: CPU 200.00 USD and memory 100.00 USD a month".

**Potential savings total.** For each currency, the UI and the reports show the sum of the low values and the sum of the high values. The total counts only the findings with the review status `open`, the detection state `active`, and an estimate. Each resource counts one time. If two findings have the same resource, the total uses the finding with the larger expected value. A tie goes to the rule ID that sorts first. A finding with no estimate is not in the total, and the line gives their number, for example "3 findings are not estimated."

Known limit: the allocated cost of a workload is a share of the cost of its nodes. A node can have an `optimize.idle_compute` or `optimize.oversized` finding while its workloads have `optimize.k8s_requests` findings. The total then can count the same money two times. When the counted findings include both types in one currency, the line adds "Node and workload savings can overlap."

**User prices.** The user can enter unit prices in the `user_price` table. Each price has a cloud provider, a SKU or instance type, an optional region, a unit, an amount, a currency, and an optional note. A savings estimate uses a user price only when no observed unit rate exists.

A price applies when all these conditions are true:

1. The cloud provider is the same.
2. `sku_or_type` equals the SKU ID or the instance type. The comparison is case-sensitive.
3. The unit equals the consumed unit after the tool removes the spaces at the ends and changes both to lowercase.
4. The currency is the currency of the finding. A price in another currency never applies. The formula then says "Your price for vm-standard-2 is in EUR. This cost is in USD."
5. The region is the region of the resource or empty. A price with the region wins over a price with no region.

The amount is more than 0. Two prices with the same provider, SKU or type, region, unit, and currency are not allowed. Each save, change, or delete of a price starts an analysis run.

**Assumption overrides.** The user can change the value of an assumption inside its allowed range. The `assumption_override` table stores the change for the finding. The source of the assumption becomes `user_setting`.

- The API request calculates the estimate, the impact, and the priority again at once. It does not wait for an analysis run. When the next steps use values of the estimate, the request writes the steps again too (section 5.4.3).
- The finding history gets a line, for example "Changed "Keep logs for" from 90 to 30 days." An empty text value is "Not set". A save of the value that the estimate uses already, or a reset with no change, adds no line.
- A value in days is a whole number. The field says "Allowed: 7 to 3,650 whole days". A value with a fraction gets the error "Enter a whole number of days, for example 30." The range texts and the errors use the same number format.
- "Reset" deletes the override, and the estimate uses the default again.
- Each later analysis run applies the stored overrides.
- An override never removes a finding, because the "Minimum savings" check uses the default values (section 5.4.3).
- After a new rule version, an override stays with its assumption ID. If the new version has no such ID, the tool ignores the override and keeps it. If the value is outside the new range, the estimate uses the nearest limit. The formula then says "Your value 4000 is above the limit 3650. The estimate uses 3650."

**Measured savings.** Only findings with a savings estimate get measured savings. Anomaly findings do not. When the user marks a finding as resolved, the tool records the resolve date R (section 1). It then calculates measured savings with this method:

1. The "before" window is the 30 days from R − 30 to R − 1. The "after" window is the 30 days from R + 7 to R + 36. The 7 days let the change take effect.
2. Each analysis run calculates the measurement when the after window ends on or before the reference date of the account. Until then, the status is `waiting`. The UI says "Measured savings need complete data up to Dec 6, 2026." The date is R + 36.
3. The scope is the resource of the finding, in its account and currency, with the cost of section 5.4.3. Both windows need data of the account on all days, with no missing and no provisional days. Else the status is `not_measurable`, with the reason. An example is "prod-main has no data on 3 days of the after window." A resource with no cost in the after window has a cost of 0 there. This is the expected result of a deletion.
4. The raw result is (cost before ÷ 30 − cost after ÷ 30) × 30.44.
5. The tool also calculates the result for each unit when both windows have one consumed unit. The text names the unit in the singular and in lowercase, for example "From the cost for each hour". The UI and the CLI use the same words. For `optimize.inference_unit_cost`, the unit is the driver metric. The result is (rate before − rate after) × quantity after ÷ 30 × 30.44, and a rate is the cost ÷ the quantity. This result ignores the effect of a change in usage.
6. The result lists these caveats. Another finding of the same resource has a resolve date inside the windows. An `anomaly.unit_rate_change` event of a SKU of the resource overlaps the windows. The usage quantity changed by 10 % or more between the windows, for example "Usage grew 12 % in the same period".
7. The result has a confidence. It starts at `high`, and each caveat lowers it one level, to a minimum of `low`.
8. Each analysis run calculates the measurement again while the finding stays resolved. Thus a later import of the same days can change it. The history records each change of the value. "Undo" of the resolve, or "Reopen", deletes the measurement. A new resolve sets a new R.

The status is `waiting`, `measured`, or `not_measurable`. The UI shows measured savings with the label "measured" and with the caveats. The UI never shows potential savings as measured savings.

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

**Next steps.** Each rule has a next-step template for each cloud provider: `templates/<rule>/<provider>.md`. If no template exists for the cloud provider, the rule uses `generic.md`. The finding page then says "No steps exist for this cloud provider, so these steps are generic." A rule with only `generic.md`, such as `optimize.k8s_requests`, has no steps for any cloud provider. Its page does not show this note.

**Lifecycle.** The review status belongs to the user. The detection state belongs to the tool.

1. Each analysis run sets the detection state of each finding that it reproduces to `active`.
2. A run can evaluate a rule and not reproduce a finding of that rule. The detection state of that finding then becomes `no_longer_detected`, with the date. A rule that did not run (status `turned_off`, `missing_data`, `not_enough_history`, or `failed`) examined nothing. Thus its findings keep their detection state.

   An event can end before the lookback window of its account in the run. If the window is the only reason, the finding keeps its detection state. The rule did not examine its days.

   An optimization rule can omit a resource, for example after the deletion of a metrics import (section 5.4.3). A finding of that resource then keeps its detection state, because the rule did not examine the resource.

   The finding ends if the data no longer covers the event. It also ends if the run used a different rule version or different limits. A run on a workspace with no cost data ends all findings.
   - The finding records the limits that the rule used. If the run that ends a finding used other limits, the finding gets the flag `ended_by_limits`. Only the limits that both runs have count. A limit that a new rule version adds is not a change. The UI then says "Ended: no longer passes the limits you set" and not "Not detected since". The tool cannot tell if new data also changed the result, so the text names only the limits.
3. Open findings with the state `no_longer_detected` move to a separate list. They do not count in the open total.
4. If a later run reproduces the finding, the state becomes `active` again, and the history shows it.

**Confidence.** A rule calculates confidence from the evidence. It starts at `high`. Each item of missing data or each short history lowers it one level. The finding lists each reason. Section 5.4.3 gives the points of the optimization rules.

**Risk.** Each rule has a base risk. A production tag raises the risk one level, to a maximum of `high`. A production tag has the key `env` or `environment` and the value `prod` or `production`. A rule that suggests deletion has a base risk of `medium` or higher.

**Priority.** The findings component sorts open, active findings by a priority score. The formula is public and the UI shows it.

```text
priority = impact × confidence_factor × risk_factor
confidence_factor: high 1.0, medium 0.6, low 0.3
risk_factor:       low 1.0,  medium 0.9, high 0.8
```

The impact is the impact of the finding (section 5.4.4). The list has two groups. First come the findings whose cost continues and the events that ended in the last 30 days. Then come the events that ended more than 30 days before the reference date of the account of the finding.

The tool counts the 30 days up to the reference date of the account of the finding. An event that ended 30 days before that date stays in the first group. An event that ended 31 days before it goes to the second group. This rule applies to each event, also to an event with the label "a month if it continues". Inside each group, the priority sorts the findings. Thus a cost that continues always ranks above an event that ended.

The risk is the risk of the change, not of the cost. Thus it lowers the priority less than a low confidence.

A finding with no impact value (for example "Savings not estimated") has a priority of 0. Findings with the same priority sort by impact, then by finding key. Findings in different currencies sort inside each currency group. The group of the main currency comes first. The main currency is the currency with the most cost. The other groups follow in the order of their cost.

**Review.** The user can acknowledge, dismiss, or resolve a finding. A dismissal needs a reason: `expected`, `not_relevant`, `false_positive`, or a free text. The user can undo each review action.

**Suppression.** A dismissal with the reason `expected` can make a suppression. The user selects the duration: 30 days, 90 days (default), or no expiry. The `suppression` table stores the rule ID, the scope key, the reason, and the expiry date. A new finding that matches an active suppression gets the review status `dismissed` and the note "Hidden by suppression". It stays visible in the dismissed list.

The user can delete a suppression. The findings that it hid then become open.

The user can undo the delete. The undo restores the suppression with its expiry date. It hides the findings that the delete opened again, except the findings that are not open now. An undo of the delete of an expired suppression thus hides its earlier findings again, but it does not hide new findings.

**Analysis runs.** Each analysis run stores the reference date, the rule IDs, the rule versions, the parameters, and the data coverage. A finding links to the analysis run that last updated it. If a rule version changes, the finding history shows the change. Thus the user can reproduce each result.

The tool starts an analysis run after each import, after each deletion of an import, and after each change to rule settings. It also starts one after each change to user prices, resource links, or patterns, and after each fetch that commits data (section 5.9.3). The user can also start one from the UI or the CLI. A new version of the tool can add rules or change rule versions. `ccd start` compares the rules with the latest run with data. If that run did not know a rule or a rule version, `ccd start` adds one analysis run to the job queue. Thus "Rules that did not run" shows the new rules with their data needs. The findings also get the next steps of the new rule version.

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
  - Allocated cost is a share of the actual cost, not more spending. Thus its answer does not say "You spent". An example is "Allocated cost in September 2026: 187.20 USD alloc. That is 6.24 USD alloc. less than August 2026 (−3.2 %), but about the same each day. One change explains all of the decrease. Allocated cost is a share of the actual cost, not more spending." Each amount of an estimated or allocated group has its mark (section 13.3.2). In the answer, the largest change, the spend summary, and the top changes have the mark. The largest change of each group uses the same rule for all cost kinds. The Overview shows the actual cost of a currency, so it has no such answer.
  - "What to check next": the largest change of each currency. A short table then shows the top five findings with their impact, confidence, and status. When an account has the totals of a quick start in one period only, its change is its account total. A note then says so, after the largest change and above the top changes (section 5.3.3, rule 8).
  - Spend summary for each currency.
  - The facts about the report: scope, measure, reference date, statuses, and the analysis run.
  - Daily cost for each currency.
  - The top changes with the price and volume split. The split names the part without usage quantity and its reason. Thus the sum of the parts is equal to the change. An example is "without usage quantity +25.00 USD (credits have no usage quantity)".
  - The sorted findings with evidence.
  - The savings estimates with formulas and assumptions, and the measured savings. This section starts in milestone M5. Before M5, a report has no savings section. See "Savings section" below.
  - The rules that did not run, and the reasons.
  - The finding keys, if the report is not redacted.
  - A method appendix.
- **Savings section.** The section has one part for each currency, with the findings of the report that have an estimate:
  - The potential savings total of section 5.5, for these findings. The line says that the total counts only the open findings.
  - One block for each finding. The block has the title, the range, the price source, the formula, and the assumptions with their sources. In print, a block does not break across two pages.
  - A resolved finding starts its last line with the date, for example "Resolved on Oct 30, 2026.". Then the line gives the measured savings with their caveats, or "Not measured yet: needs data up to Dec 6, 2026.", or "Not measurable: <reason>".

  The estimates come from the latest analysis run, not from the report period. The section says so, for example "Estimates from the analysis on Oct 25, 2026." With no such findings, the section says "No savings estimates in this report."
- **Savings in CSV and JSON.** CSV adds the columns `savings_low`, `savings_expected`, `savings_high`, `price_source`, `measured_savings`, and `measured_status`. They are plain decimals, the same as the other number columns. JSON adds the full savings estimate of each finding. JSON also adds `savings_totals`: one item for each currency, with `currency`, `low`, `high`, `findings_counted`, `not_estimated`, and `overlap`. The items have the same form as the `savings_totals` of `GET /findings` and `ccd findings --json`. They are the totals of the savings section, also in a redacted report. The main currency comes first. A snapshot of an earlier version has no totals, so the download calculates them from its findings.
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
- **AI text in detail.** Each paragraph is a guided question, also when the mode is `tool`. Its scope is the currency, and its dimension is service. The paragraph has the facts and then the possible causes. Each possible cause comes after the words "Possible cause:". The paragraph uses the true minus sign, the same as the rest of the report.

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
  - The aliases of `resource_identity`, the aliases of the metric samples and the inventory records, and the `AttachedTo` values. Their kind is `resource`. Labels never go in a report.

  Redaction replaces these identifiers in each text of the snapshot. This includes titles, observations, evidence labels, query references, next steps, rule notes, and the names of the top changes. It also includes the formulas and the assumption texts of the savings section.
- **Tags in a redacted report.** A redacted report applies the tag allowlist of the AI settings (`tag_keys`, section 5.8.1). A tag with a key on the allowlist keeps its value, for example "env=prod". The value of an allowed tag can also be a hidden name. Then the report shows the stand-in of that name, for example "team=account-4". The AI requests do the same. A tag with another key keeps its key, and its value becomes "hidden", for example "owner=hidden". The rule applies to the tags of the evidence, the scopes, the changes by tag, and the query references. The tags of the evidence are pairs of a key and a value, so the rule uses the exact key. A hidden value can come from a scope, a change, or a query reference. If it has 3 or more characters, it also changes in each text of the snapshot. The label of a largest change by such a tag key names no value, for example "Largest change: tag owner hidden". A largest change of an older version has no dimension, so its label is "Largest change: hidden". Thus all four formats and the JSON snapshot obey the rule. A report that is not redacted shows all tags. The AI assistant uses the same allowlist function. But the AI provider gets no key that is not on the allowlist (section 5.8.3).
- **Redaction matches.** A resource name and a linked alias each get their own pseudonym. They do not get the pseudonym of the resource ID. Thus each pseudonym changes back to the exact text. A tool filter on the pseudonym of a resource name uses its resource ID. A match must start and end at a word boundary. A match ignores case, and `-` and `_` match each other. A plugin rule can change an ID in these ways (section 5.8.3). When two IDs differ only in these ways, the exact match wins. Letters, digits, and "_" are word characters.

  Thus the ID "db" does not change "mongodb", but the ID "prod" changes "prod-backup" to "account-1-backup". A redacted report has no finding keys, because a key is a hash of the real scope.
- **Export time.** The report shows the export time and the time of the analysis run. It uses the reporting time zone of the settings. The list of earlier reports uses the same time zone.
- **Number format.** Reports use the same number rules as the UI (section 10.3). They use the English number format. It has a comma between groups of thousands, a point before the decimals, and the true minus sign. Reports do not use the number format setting of the UI.
- **Look.** The HTML report uses the light tokens of section 13.3 and a system font stack, so the file stays small. It adapts to screens down to 320 px wide. A wide table scrolls inside its own box.
- **Output safety.** The tool does not trust text from billing data. Each format applies its own protection:
  - HTML: `html/template` escape by context, inline SVG charts, no scripts, and a strict Content-Security-Policy.
  - Markdown: escape of Markdown control characters in data strings. The escape also stops automatic links. It puts a backslash before the ":" of "://", the "." of "www.", and each "@".
  - CSV: some text cells start with a tab, a carriage return, or a line feed. Each such cell gets a leading `'`. Some text cells have `=`, `+`, `-`, or `@` as the first character after spaces and line breaks. Each such cell also gets a leading `'`. This stops spreadsheet formulas.

    The byte order mark comes before the header row, so it is never in front of a data cell. Number columns stay plain decimals with no group separators, for example `77.274`.
  - All formats: the tool deletes the control and format characters (Unicode Cc and Cf) of the texts. It keeps tabs and line feeds. This also applies to a stored report.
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

**Requests.** The tool sends the header `Authorization: Bearer <key>` only when the secret store has a key. All requests use temperature 0. Each request has a timeout of `request_timeout_seconds`. A network connection has a timeout of 10 seconds. One question has a limit of 5 minutes. The input budget is `context_tokens` minus `answer_tokens`, and the tool estimates tokens as bytes divided by 4.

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
| 2 | Savings | save, saving, cheaper, reduce, waste | `list_findings` with `with_savings`: the open findings with a savings estimate, by priority, at most 10. Each row has the savings range, the price source, and the measured value. |
| 3 | Unit cost | per unit, per request, per token, unit cost, tokens cost, token cost, million tokens, cost of a request | `get_unit_cost` for the last full month and for the month before. A question with the word "token" selects `inference_tokens`. Each other question selects `inference_requests`. With no samples of the driver, the assistant calls no model. The fixed answer is "Unit cost needs a metrics file with inference_requests or inference_tokens." |
| 4 | Missing data | missing, gap, coverage, complete, not checked | `get_coverage` |
| 5 | Increase | increase, rise, rose, up, grow, spike, jump, change, drop, decrease, why | `compare_periods` by the dimension, `get_top_contributors` with a limit of 5, and the top 5 open findings |
| 6 | Priority | look at first, check first, start with, priority, should I look, should I check | `get_summary` and the top 5 open findings |
| 7 | Breakdown | where, which, what, top, most, biggest, breakdown | `get_summary` and `get_breakdown` |
| 8 | General | No other rule matches. | `get_summary`, `get_breakdown` by service, and the top 5 open findings |

**Guided parameters.** The default period is the last full month, compared with the month before. A month name in the question selects that month. The word "week" selects the last 7 settled days and the 7 days before them. A dimension word sets the dimension: service, account, region, resource, SKU, or an allowed tag key. The default dimension is service. Service names and pseudonyms in the question become scope filters. A service name before the word "account" or "accounts" names an account, for example "storage account", so it is no filter.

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
| `list_findings` | `findings.list` | Optional `status` (default `open`), optional `currency`, `limit` up to 10, optional `with_savings` (only the findings with a savings estimate) | F-IDs with title, rule, impact and impact label, confidence, risk, status, event dates, and redacted scope. An optimization finding also has the savings range, the price source, and the measured value. |
| `get_finding` | `findings.get` | `finding` (an F-ID) | Observation, evidence as E-IDs, missing data, and next steps. For an optimization finding, also the savings range, the formula, the assumptions, and the measured savings, each as an E-ID. |
| `get_coverage` | `analytics.coverage` | None | Dates, reference date, missing days, accounts, currencies, resource-ID share, and the shares of the allowed tag keys. Also the rules that did not run, with their reasons. |
| `get_unit_cost` | `analytics.unit_cost` | `period`, `driver` (`inference_requests`, `inference_tokens`, or `quantity:<unit>`), optional `scope` | For each currency: the cost, the driver total, the unit cost with its scale text, the days used, and the period status. The query of the evidence selects the usage records, and for a metric driver only the resources with samples of the metric. |
| `get_metric_summary` | `analytics.metric_summary` | `resource` (a pseudonym when sharing is off), `metric` (a name of section 5.1.8), `period` | Average, p50, p95, maximum, sample count, and the percent of hours with samples, each with its unit |

The plain labels of the two metrics tools in the consent sheet are "Cost for each unit" and "Usage metrics of a resource".

A scope filter can also use the dimension `currency`, with ISO 4217 codes as values. Without a dimension, `get_top_contributors` does not include the changes of tag keys that are not on the allowlist. The rules store the dimension of the largest change in its query.

`get_finding` hides the label and the value of an evidence item whose query uses such a tag key. It also hides them for a `contributors` query with no dimension, because such a query covers all dimensions.

The evidence item "Tags" of an optimization finding keeps only the tags of the allowed keys. The words "(other tags not shared)" replace the other tags. The item keeps each tag as a key and a value apart, and the allowlist applies to the exact key. The tool never reads tags from a text. Thus a key such as "team=x", or a value such as "x, team=evil", can never become another tag.

A finding of an older version stored its tags as one text. The AI provider then gets "(not shared)" for the item, and a redacted report shows "hidden" for it. The next analysis stores the tags as pairs. The finding page and the CLI show the item as it is stored.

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
2. Resource IDs and resource names become pseudonyms, for example `resource-17`. If "Share resource IDs and names" is on, they go as they are. Aliases and `AttachedTo` values are resource identifiers too (section 5.7). Metric and inventory labels never go to the AI provider.
3. Only tag keys on the allowlist go to the AI provider. The default allowlist is `env`, `environment`, `team`, `project`, `app`, and `application`. The comparison ignores case. The values of an allowed key get the identifier scan of section 5.7. A tool call with a tag key that is not on the list gets the error "This tag key is not shared with the AI provider."
4. Cloud providers, service categories, services, regions, SKUs, and charge categories go to the AI provider as they are. Each such string also gets the identifier scan.
5. Finding texts get the same identifier scan as reports.
6. Raw cost records never go to the AI provider. Only aggregated results go.
7. Redaction also applies to the question of the user. The step finds known account IDs, resource IDs, and resource names in the text. It also finds the names and the targets of the connections. A target is the address, its host and port, the kubeconfig, the context, or the socket path. A billing or quick-start connection also has the target of section 5.12 and its parts. These parts are the bucket, the export path, the storage account, and the container path. They are also the project, the dataset, the table, the payer account, and each ID of an Azure scope. A single folder name stays, for example `billing`. It can be a plain word of a question. A Google Cloud billing account ID also matches with `_` in place of `-`. This form matches also inside a word. An example is the table name `gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9`. A connection name that is the connector name with an optional number, for example "Prometheus 2", stays. The step replaces each one with its pseudonym. A connection gets a pseudonym such as `connection-1`. The match uses the word boundaries of section 5.7. It ignores case, and `-` and `_` match each other. The redaction of reports and of the evidence for the AI uses the same match. A plugin rule can change an ID, for example with `upper(billing_account_id)`. A question has at most 500 characters.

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

   Then redaction replaces the identifiers. It cuts each data string to 128 characters. It cuts the texts that the rules write to 400 characters, for example finding titles, observations, labels, evidence values, savings formulas, assumptions, and next steps. Redaction deletes line breaks, so the lines of a savings formula go as one line, with "; " between them. Redaction replaces the identifiers first and then cuts, so that a cut never leaves a part of a real ID.

   The reverse map deletes the same characters from the real values. `ccd ask` deletes them from all output. Thus an escape sequence in billing data cannot change the terminal.
4. The model has no tools except read-only tools. Text in the data cannot make the tool change anything.
5. The UI shows answer text as plain text. It never renders HTML or Markdown links from the model.
6. Answer validation (section 5.8.6) catches numbers that are not in the evidence.

#### 5.8.5 Conversations

A conversation contains a maximum of 10 questions. Only a question with an answer counts. Thus "Try again" after an error does not use one of the 10 questions. The 11th question gets status 409 and a message that tells the user to start a new conversation. The `ai_conversation` table stores each conversation. The user can start a new conversation at any time.

Each follow-up question sends the earlier questions, the earlier answers, and the evidence IDs, inside the token budget. If the budget is too small, the assistant drops the oldest evidence first, and then the oldest questions. The earlier questions, answers, and evidence go through redaction again before each request. In tool mode, the earlier questions use at most half of the room that the new question leaves. Thus the tool results fit.

A conversation keeps its endpoint, its model, its mode, and its privacy settings: `share_account_ids`, `share_resource_ids`, and `tag_keys`. A change to one of them ends the conversation. Thus earlier answers never go with other privacy settings. A question to an ended conversation gets status 409 and the fix "Start a new conversation." The UI then starts a new one.

Only one question at a time runs in a conversation. A second question gets status 409. The Ask panel shows only the latest conversation. The AI log keeps the earlier conversations.

Each question runs as a job of kind `ai_answer` (section 5.10). The result of the job holds the answer. The result also has `periods`: the periods of the data that the tools read, each with its comparison period. Only a tool call that returned evidence rows adds its periods.

The UI shows the periods under the question. An answer keeps the numbers of the time of the question. An evidence link opens the records of its query reference with the current data.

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
4. An answer must have at least one statement. If all four lists are empty, the tool asks the model one more time, as in rule 3. If answer validation removed all statements, the answer is not valid. Thus the status and the texts are the same as for an answer that is not valid. `ccd ask` stops with exit code 4.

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

### 5.9 Connectors (milestone M6)

A connector gets data from an external system and gives it to ingestion. All connectors use read-only access. Milestone M6 adds four built-in connectors: Prometheus, OpenCost, Kubernetes, and Docker. Milestone M8 adds the billing connectors of section 5.12.

A connection is one saved configuration of a connector. A fetch is one run of a connection. A fetch writes source files in the generic formats of sections 5.1.3, 5.1.8, and 5.1.9. The import pipeline of section 5.1 then reads them. Thus validation, duplicates, provenance, the archive, and the deletion of an import work the same as for a file from the user.

#### 5.9.1 Connector interface

Built-in connectors implement a Go interface. Connector programs (section 5.11) implement the same operations over gRPC.

```go
type Connector interface {
    ID() string                     // for example "prometheus"
    Permissions() []string          // the read permissions in plain words, shown to the user
    AllowedOperations() []Operation // the only operations that the guard permits
    Produces() []domain.ImportKind  // the kinds of the files that a fetch writes
    Test(ctx context.Context, c Connection) (TestResult, error)
    Fetch(ctx context.Context, c Connection, req FetchRequest) (FetchResult, error)
}

type FetchRequest struct {
    From, To time.Time      // the period [From, To) in UTC, zero for a connector with no history
    State    json.RawMessage // the state that the previous fetch returned
    Dir      string          // a temporary folder in the workspace for the files
}

type FetchResult struct {
    Files []SourceFile    // one gzip CSV file for each kind, in Dir
    State json.RawMessage // the state for the next fetch
    Notes []string        // information lines for the fetch summary
}
```

`Connection` holds the stored configuration and the secret from the secret store. `SourceFile` holds the kind, the path, and the row count. Milestone M8 adds the profile, the time zone, and the billing month (section 5.12.3). The file name is `<connector>-<fetch start>.<kind>.csv.gz`, for example `prometheus-20261107T1000Z.metrics.csv.gz`.

| Connector | Client | Kinds that a fetch writes |
|---|---|---|
| Prometheus | `net/http` | Metrics |
| OpenCost | `net/http` | Metrics (Kubernetes metric names) and billing (allocated cost) |
| Kubernetes | `client-go` | Inventory |
| Docker | `net/http` on a Unix socket | Metrics |

`client-go` reads kubeconfig files with all their login methods, for example `aws eks get-token`. The other three connectors need only a few GET requests. The Prometheus client library sends POST requests for queries, and the guard permits only GET. Thus these connectors use `net/http` and add no dependency.

#### 5.9.2 Connections

The `connection` table stores each connection (section 6). Its `config` column holds the fields of the connector as JSON. It never holds a secret.

**Common fields.**

| Field | Default | Rules |
|---|---|---|
| `name` | The connector name, for example "Prometheus". A second connection of the same connector gets a number, for example "Prometheus 2". | 1 to 64 characters. The name is unique among the connections that are not deleted. The comparison ignores case. |
| `interval_hours` | 24. For Docker, 1. | A whole number from 0 to 168. For Docker, 0, 1, or 2. A Docker CPU sample needs a fetch at most 2 hours after the previous fetch (section 5.9.9). 0 means "only when you run it" (section 5.9.4). |

**Secrets.** A Prometheus or OpenCost connection can have one secret: a password or a token. The secret store of section 10.1 holds it under the name `connection_<id>_secret`. The environment variable is thus `CCD_SECRET_CONNECTION_<ID>_SECRET`, with the ID in capitals. `ccd connections show` prints the name of this variable. The API returns only `secret_set` and `secret_store`. Kubernetes and Docker connections have no secret. The kubeconfig file holds the credentials for Kubernetes.

The secret belongs to the address and the sign-in type of the connection. A change of the scheme, the host, the port, or the path deletes the stored secret. A slash at the end of the path is not a change. A change of `auth` between `basic` and `bearer` also deletes it, because a password is not a token. The test then says "Add the password for this address." with the fix "Store the password, then test again." For a token, the test says "token" in place of "password". Thus a stored secret never goes to another server. A secret from the environment goes to each address, the same as the AI key (section 10.1).

**Delete of a workspace.** `secrets.Forget` in `internal/secrets` deletes a fixed list of secret names. The connection secrets are not on this list. Thus the deletion of a workspace does these steps before it removes the folder:

1. It reads the IDs of all rows of `connection`, also of the deleted connections.
2. It deletes the secret `connection_<id>_secret` of each ID from the keychain.

**Test.** "Save and test connection" saves the connection and runs `Test` (`POST /connections/{id}/test`). The test reads the external system and writes no data. It runs the checks of section 10.1, item 11 first. Its result has one line for each check. Each line has a state (`passed`, `warning`, or `failed`), a sentence, and a fix for each failure. Sections 5.9.6 to 5.9.9 give the checks. The `connection` row stores the result and the test time. A change to a field or to the secret clears the stored result. A test has a time limit of 60 seconds.

**Ready.** A connection is ready when its stored test has no failed line. The schedule fetches only ready connections. Some failures can pass at the next try: a status 429 or 5xx, a network error, or a time limit. When such failures are the only failed lines of a test and the earlier test was ready, the connection stays ready. The test stores these lines as warnings, with their text and fix. Thus a short failure of the cloud provider does not stop the schedule. "Fetch now" also works on a connection that is not ready. Its error then tells the user what to fix.

**Local server only.** The Kubernetes and Docker connectors read local files and sockets. A `ca_file` is a local file too. When the server does not bind to `127.0.0.1`, these rules apply (section 10.1, item 11):

- The Kubernetes and Docker connectors are not available. This is also true when their path fields are empty and use the default paths.
- A Prometheus or OpenCost connection with a `ca_file` is not available.
- A billing connection or a quick start that uses the sign-in of this computer is not available. Its `auth` is `profile`, `azure_cli`, or `adc` (section 5.12.4).
- Create, change, test, and fetch of such a connection fail with 403 and the type `local-files-off`. The schedule skips it.
- The Data screen and Settings show "Needs a server on 127.0.0.1." for it.

**Delete.** A delete marks the connection as deleted and stops its schedule. It also cancels the fetch of the connection that waits or runs. Its imports stay, because findings can use them. The user can delete them on the Data screen. `POST /connections/{id}/restore` undoes the delete. A restore fails with 409 when a connection that is not deleted has the same name. The next delete of a connection and the next server start (`ccd start`) delete the deleted connections permanently, with their secrets and their fetch rows. This is the same as the delete of a report (section 5.7). `ccd connections delete` deletes permanently at once.

#### 5.9.3 Fetch

A fetch runs as a job of kind `connector_fetch` (section 5.10). It has two phases. The read phase uses the network and writes no data, so it runs outside the write queue. The import phase holds the write slot of the queue. A fetch does these steps:

1. **Period.** The connector calculates the period from `fetched_to` of the connection. A connection with no `fetched_to` starts 60 days before the end of the period. These 60 days cover the two windows of `optimize.inference_unit_cost`.
2. **Read.** The connector reads the external system. It writes its files to a temporary folder in the workspace. This step ends the read phase.
3. **Import.** The job waits for the write slot. Ingestion then receives each file with the input method `connector` and copies it into the archive. It applies the built-in profile of the kind: "Generic metrics", "Generic inventory", or "Generic FOCUS". The source time zone is UTC. Ingestion validates and commits each file with no question. The conflict choice is `skip`, so a fetch of an M6 connector never replaces a record. A billing connection replaces full billing periods (section 5.12.2).
4. **Problems.** Ingestion writes rejected rows to the rejected-rows CSV file, the same as for a user file. The fetch summary gives the error and warning lines of each import. It does not show the information lines and the lines of empty optional columns. A connector leaves some columns empty by design. The import shows all lines. If ingestion rejects all rows of a file, the fetch fails.
5. **State.** After all imports commit, the fetch stores `fetched_to` and the state of the connector in one transaction. A fetch that fails keeps the earlier values. Then the job gives back the write slot.
6. **Matching and analysis.** Each commit runs resource matching (section 5.1.10). Then the fetch starts an analysis run, or joins the analysis run that waits in the queue. When an analysis run already runs, a fetch that commits starts a new analysis run. The fetches of `ccd fetch` start no analysis run. The command starts one analysis run after its last fetch. Thus one `ccd fetch` of four connections gives one analysis run.
7. **Summary.** The `fetch_run` row stores the result: the period, the imports, the row counts, the notes, and the error.

**Cancel.** The user can cancel a fetch in both phases. In the read phase, the connector stops its requests and deletes its files. In the import phase, the import that did not commit writes nothing. In both phases, `fetched_to` keeps its earlier value.

**No new data.** A fetch with no rows makes no import. A file with the fingerprint of an earlier import makes no import either (section 5.1.7). A file with no new rows after validation makes no import too. An example is a file with only duplicates and conflicts. The fetch cancels these imports. In all these cases, the fetch succeeds with no rows, and the UI and the CLI show "No new data." The notes of the fetch do not repeat it. A fetch with an empty period, for example a second fetch on the same day, still sends one request: the first request of the test. Thus a server that does not answer makes the fetch fail.

**Repeated fetches.** A fetch can stop after the commit of one file and before the next file. `fetched_to` then keeps its earlier value. The next fetch reads the same period again. Duplicate detection skips the rows that are already in the workspace (sections 5.1.7 and 5.1.8). Thus a repeated fetch never counts a value two times. A metrics file and a connection with the same series obey the origin rule of section 5.1.8.

**Deletion of an import.** The user can delete an import of a connection on the Data screen. `fetched_to` does not change. Thus the next fetch does not read these days again. The dialog says so (section 13.5.9).

**Limits.** These limits apply to all connectors of milestone M6. Section 5.12.3 gives the limits of the billing connectors.

- Each HTTP request has a time limit of 30 seconds. A network connection has a time limit of 10 seconds.
- A response body has at most 100 MB. A larger body fails the fetch with the fix of the connector (see the table below).
- A network error or the status 429, 502, 503, or 504 makes the connector send the request again. It waits 1 second before the second try and 4 seconds before the third try. A `Retry-After` header of at most 60 seconds sets the wait. Other errors do not make a new try.
- The read phase has a time limit of 15 minutes.
- The files of one fetch have at most 5,000,000 rows.
- The HTTP clients follow no redirect.

**Days and limits.** Prometheus and OpenCost read whole UTC days, the oldest day first. The last day of a Prometheus period can end before midnight (section 5.9.6). Thus the time limit and the row limit never stop a fetch for ever:

1. When the next day would pass the row limit, the fetch stops the read phase. The fetch also stops when the time limit ends during a day. It drops the files of that day.
2. The fetch imports the days that it read. It sets `fetched_to` to the end of the last such day.
3. The summary has the note "The fetch continues at the next run." The next fetch starts at the new `fetched_to`.
4. When the first day alone passes a limit, the fetch fails with the fix of the connector. The text is "One day of data has more than 5,000,000 rows." or "One day of data took more than 15 minutes."

Kubernetes and Docker read only the current state, so they have no days. A fetch of these connectors that passes the time limit fails with "The fetch took more than 15 minutes." and the fix "Try again later." The object limit of Kubernetes and the container limit of Docker keep them below the row limit.

**Fixes of each connector.**

| Connector | One day passes a limit | Body too large |
|---|---|---|
| Prometheus | "Add a filter to the queries, for example {job=\"node\"}, or use fewer queries." | "Add a filter to the query, for example {job=\"node\"}." |
| OpenCost | "Fetch again when OpenCost is less busy." | "Report this problem. One hour of OpenCost data is more than 100 MB." |
| Kubernetes | Not used | "Report this problem. One page of 500 objects is more than 100 MB." |
| Docker | Not used | "Report this problem. Docker sent more than 100 MB in one answer." |

**Errors of HTTP connectors.** Prometheus and OpenCost use these texts. The host and the port come from the stored address.

| Cause | Text | Fix |
|---|---|---|
| Nothing answers | "Nothing answers at 127.0.0.1:9090." | "Start the server, or start kubectl port-forward to it. Then test again." |
| Time limit | "127.0.0.1:9090 did not answer in 30 seconds." | "Try again later." |
| Certificate | "The certificate of prom.example.com is not trusted." | "Add the CA file of the server." |
| Status 401 or 403 | "The server refused the credentials (401)." | "Check the user name and the password, or the token." With no secret: "Add the password or the token." |
| Redirect | "The server sent a redirect to another address." | "Use the final address of the server." |
| Status 500 or more, after the last try | "The server had an error (503)." | "Try again later." |
| Body too large | "The server sent more than 100 MB in one answer." | The fix of the connector in the table above. |

A fetch error never shows the body of an answer, a header, or a query string. These can contain secrets, label values, or the query of the user.

#### 5.9.4 Schedule

While the server runs, a scheduler examines the connections each minute. It starts a fetch of each connection with these properties:

- The connection is ready and not deleted.
- The connection is available. Section 5.9.2 ("Local server only") gives the connections that are not available.
- `interval_hours` is more than 0.
- The connection has no fetch, or its last fetch started `interval_hours` or more ago.
- No fetch of the connection waits in the queue or runs.

Thus at server start, the scheduler starts each fetch that is due. It runs a missed fetch one time, not one time for each missed interval. A new connection fetches at once after its first passed test. A scheduled fetch that fails, or that the user cancels, runs again after 1 hour, or after `interval_hours` if that is shorter. Thus a short failure does not stop the data for a full interval. `next_fetch_at` shows this time. The Data screen shows the error.

Without a server, `ccd fetch` runs the fetches. The user can run it from a scheduler such as `cron` or `launchd`. When the server runs, the CLI sends the command to the server (section 5.2).

A fetch request for a connection with a fetch in the queue or running returns that job. It does not start a second fetch. The job queue gives this with `SubmitOrJoinKey(kind, key)`, and the key is the connection ID (section 5.10). The user can cancel a fetch job in both phases (section 5.9.3).

**Docker.** `interval_hours` of a Docker connection is 0, 1, or 2. With 0, the help says "Run ccd fetch each hour, for example from cron. A CPU sample needs a fetch at most 2 hours after the previous fetch."

**Why a schedule.** Docker and the Kubernetes API give only the state at the time of a request. The rules need samples on 14 days and two inventory observations. Only repeated fetches give this history. Thus fetches on request alone would leave these rules with no data. The billing connections of milestone M8 use the same schedule (section 5.12.3).

#### 5.9.5 Operation guard

Each connector declares its allowed operations. A guard in the client layer rejects each other operation before it leaves the computer.

| Connector | Guard | Allowed operations |
|---|---|---|
| Prometheus | An `http.RoundTripper` | `GET <base>/api/v1/query`, `GET <base>/api/v1/query_range` |
| OpenCost | An `http.RoundTripper` | `GET <base>/allocation` |
| Kubernetes | An `http.RoundTripper` that `rest.Config.WrapTransport` adds to `client-go` | `GET <base>/version`, `GET <base>/api/v1/nodes`, `GET <base>/api/v1/persistentvolumes` |
| Docker | An `http.RoundTripper` on the Unix socket transport | `GET /version`, `GET /v<version>/info`, `GET /v<version>/containers/json`, `GET /v<version>/containers/<id>/stats` |

These rules apply:

1. The guard compares the method and the path. It cleans the path with `path.Clean`. The cleaned path must equal the path of the request, and it must equal an allowed path. Thus a path with `..`, `//`, or a slash at the end is not allowed.
2. The placeholders match exactly this text:
   - `<base>` is the path of the connection address with no slash at the end, for example `/prometheus`. For Kubernetes, it is the path of the cluster server, for example `/k8s/clusters/c-1`. It is empty for an address with no path.
   - `<version>` matches the regular expression `1\.[0-9]+`, for example `1.47`.
   - `<id>` is a container ID: 64 lowercase hexadecimal characters.
3. A path with an encoded slash (`%2F`) is not allowed.
4. A host other than the host of the connection is not allowed. For Prometheus and OpenCost, the host is the host of the address. For Kubernetes, it is the host of the cluster server in the kubeconfig context. For Docker, the transport sends each request to the fixed host `docker`, and the guard permits only this host.
5. A Kubernetes request with the parameter `watch` is not allowed. Thus the guard permits only the verb `list` and the version request.
6. A rejected request never leaves the computer. The test or the fetch fails with "The tool blocked a request that this connection does not need." and the fix "Report this problem. The tool has an error in the Prometheus connection." The fix names the type of the connection.
7. Each rejection writes one log entry with the level `warn` and the message "operation blocked". The entry has the connector, the connection ID, the method, and the path. It never has the query string, the headers, or the body.

The guard is the last control. The code of a connector also calls only read operations, and the CI test of section 10.1, item 5 searches `internal/connectors` for write calls. Section 5.12.8 gives the guards of the billing connectors.

**Guard tests.** For each connector, a test proves these points:

- The guard rejects POST, PUT, PATCH, and DELETE on an allowed path. The fake server records no request.
- The guard rejects GET on a path that is not on the list. Examples are `/api/v1/status/config`, `/api/v1/namespaces/default/secrets`, `/api/v1/pods`, and `/v1.47/containers/<id>/logs`.
- The guard rejects paths that cleaning changes, for example `/api/v1/query/` and `/api/v1/../v1/query`. It also rejects a `<version>` such as `2.0` and an `<id>` with capitals or with 12 characters.
- A Kubernetes delete through the typed client, for example `Pods("x").Delete`, fails. A `watch` request also fails. The fake API server records no request.
- Each rejection writes one log entry with no query string.
- A full test and a full fetch on the fake server send only allowed operations. The set of operations that the fake server records equals `AllowedOperations()`. Thus the list has no operation that the connector does not use.

#### 5.9.6 Prometheus

The Prometheus connector reads the HTTP query API of Prometheus or of a compatible server, for example Thanos or VictoriaMetrics. It gives the metric names of section 5.1.8.

| Field | Default | Rules |
|---|---|---|
| `url` | `http://127.0.0.1:9090` | The address rules of section 10.1, item 11. |
| `auth` | `none` | `none`, `basic`, or `bearer`. |
| `username` | Empty | Necessary for `basic`. With no user name, the field error is "A sign-in with a password needs a user name." The fix is "Add the user name." The CLI fix is "Add the user name, for example \"ccd connections set Prometheus username USER\"." |
| Secret | None | The password for `basic`, or the token for `bearer`. |
| `ca_file` | Empty | A PEM file with more CA certificates. A local path. |
| `queries` | The three queries below | 1 to 20 queries. |

Each query has a label, a metric name, an expression in PromQL, and an alias label. The metric name must be a name of section 5.1.8. The expression has at most 4,000 characters. The value of the alias label of a series becomes the alias. The help of a count metric says "Use increase(...[5m]), so that each sample counts the events of one step."

| Label | Metric name | Expression | Alias label |
|---|---|---|---|
| CPU | `cpu_utilization_pct` | `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))` | `instance` |
| Memory | `memory_utilization_pct` | `100 * (1 - avg by (instance) (node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes))` | `instance` |
| GPU | `gpu_utilization_pct` | `avg by (Hostname) (DCGM_FI_DEV_GPU_UTIL)` | `Hostname` |

The CPU and memory queries need the node exporter. The GPU query needs the NVIDIA DCGM exporter.

**Requests.**

- The step is 5 minutes.
- The period is [From, To). To is the last multiple of 5 minutes in UTC that is at least 10 minutes before the current time. From is `fetched_to`. With no `fetched_to`, From is To minus 60 days.
- If `fetched_to` is more than 60 days before To, From is To minus 60 days. The summary then says "The fetch reads only the last 60 days. Data from Aug 1 to Sep 7 is not in the workspace."
- The connector sends one `GET <base>/api/v1/query_range` for each query and each UTC day. The request has `query`, `start`, `end`, and `step=300`. `end` is the last step before the end of the day, so two requests never give the same time. Each request thus gives at most 288 points for each series.
- Each time is a multiple of the step. Thus a later fetch gives the same times, and duplicate detection skips the samples that are already in the workspace.
- After the fetch, `fetched_to` is To. After a stop at a limit, it is the end of the last day that the fetch read (section 5.9.3).

**Mapping.** Each point of a series becomes one row of the generic metrics format.

| Column | Value |
|---|---|
| `ResourceId` | The value of the alias label of the series. |
| `Timestamp` | The time of the point, in UTC. |
| `MetricName` | The metric name of the query. |
| `Value` | The value of the point, as the text that Prometheus gives. |
| `Unit` | The unit of the metric name. |
| `Labels` | Empty. A changed label would make a new row key and count a value two times. |

**Problems.** The texts name a query by its number, for example "Query 2". The fetch fails on the first four problems.

| Problem | Text | Fix |
|---|---|---|
| A series has no alias label. | "Query 1 gives series with no alias label." | "Group the query by its alias label, for example avg by (instance) (...)." |
| Two series have the same alias. | "Query 1 gives 3 series for one alias." | "Group the query by its alias label only." |
| One answer has more than 2,000 series. | "Query 2 gives more than 2,000 series." | "Add a filter to the query, for example {job=\"node\"}." |
| Status 400 or 422 | "Prometheus rejected query 2 (400)." | "Run the query in the Prometheus UI to see the error." |
| A value is `NaN`, `+Inf`, or `-Inf`. | The note "120 points were not numbers. The fetch skipped them." | None |

The fetch does not show the error text of Prometheus, because it can repeat the query.

**Test.**

1. `GET <base>/api/v1/query` with `query=1`. Success: "Connected to Prometheus at 127.0.0.1:9090."
2. For each query: `GET <base>/api/v1/query` with the expression at the current time. Success: "Query 1 (CPU): 12 series." The test applies the problem checks above.
3. A query with no series gives a warning. For CPU and memory, the text is "Query 1 (CPU): no series." with the fix "Install the node exporter, or change the query." For GPU, the text is "Query 3 (GPU): no series. Without GPU nodes, this is normal."

#### 5.9.7 OpenCost

The OpenCost connector reads the allocation API of OpenCost. OpenCost runs in the cluster. The usual address is a port forward: `kubectl port-forward -n opencost service/opencost 9003`. The connector gives the Kubernetes metric names and the allocated cost of each workload.

**Version.** The connector supports OpenCost 1.113 and later. The golden files of the fake OpenCost server are answers in the documented shape of OpenCost 1.113 (section 10.4, item 13). Open-source OpenCost serves one cluster. Its setting `CLUSTER_ID` gives the cluster ID.

| Field | Default | Rules |
|---|---|---|
| `url` | `http://127.0.0.1:9003` | The address rules of section 10.1, item 11. |
| `auth`, `username`, secret, `ca_file` | As for Prometheus | As for Prometheus. |
| `currency` | `USD` | An ISO 4217 code. The tool changes the code to capitals, for example `eur` to `EUR`. OpenCost does not send its currency, so the user sets the currency of its configuration. A change applies only to the days that the connection did not fetch yet (see "Billing file"). |
| `label_keys` | `app`, `application`, `team`, `env`, `environment`, `project` | At most 20 keys. Only the labels with these keys become tags. |

**Requests.**

- The period has whole UTC days. To is the start of the current UTC day. From is `fetched_to`, with the 60-day rule of Prometheus.
- For each hour of the period, the connector sends one `GET <base>/allocation` with these parameters: `window=<hour start>,<hour end>` in RFC 3339, `aggregate=cluster,namespace,controllerKind,controller`, `step=1h`, and `includeIdle=false`.
- The answer has one allocation set with one allocation for each workload.
- One hour for each request keeps each answer small. An allocation without labels has about 3 KB of JSON. Thus 10,000 workloads give about 30 MB, below the limit of 100 MB.
- The connector reads the 24 hours of a day, and then it writes the rows of the day. Thus a fetch that stops at a limit keeps whole days (section 5.9.3).
- After the fetch, `fetched_to` is To. After a stop at a limit, it is the end of the last day that the fetch read.

**Workload ID.** The ID is `<cluster>/<namespace>/<controller kind>/<controller name>`, for example `prod-eks/shop/deployment/checkout`. The cluster part is the cluster ID that OpenCost gives. Pods with no controller have the controller `__unallocated__` in OpenCost. Their cost rows keep this name. They get no metric rows, because they are not one workload. Persistent volumes with no pod have the name `__unmounted__` in OpenCost. Their cost rows have the namespace, the controller kind, and the controller `__unmounted__`, for example `prod-eks/__unmounted__/__unmounted__/__unmounted__`. They also get no metric rows.

**Metrics file.** Each workload and each hour give four rows. The time is the start of the hour. The labels are empty. An hour in which the workload did not run gives no rows. A field with the value `null` gives no row, because it is not a measured 0.

| `MetricName` | Field of the allocation | `Unit` |
|---|---|---|
| `k8s_cpu_request_cores` | `cpuCoreRequestAverage` | cores |
| `k8s_cpu_usage_cores` | `cpuCoreUsageAverage` | cores |
| `k8s_memory_request_bytes` | `ramByteRequestAverage` | bytes |
| `k8s_memory_usage_bytes` | `ramByteUsageAverage` | bytes |

**Billing file.** Each workload and each day give one row for each cost part with a sum that is not 0. Each value is the sum of the 24 hourly allocations of the day. A cost with the value `null` counts as 0.

| `SkuId` | Cost | `ConsumedQuantity` | `ConsumedUnit` |
|---|---|---|---|
| `cpu` | `cpuCost` + `cpuCostAdjustment` | `cpuCoreHours` | `core-hours` |
| `memory` | `ramCost` + `ramCostAdjustment` | `ramByteHours` ÷ 2^30 | `GiB-hours` |
| `gpu` | `gpuCost` + `gpuCostAdjustment` | `gpuHours` | `GPU-hours` |
| `storage` | `pvCost` + `pvCostAdjustment` | `pvByteHours` ÷ 2^30 | `GiB-hours` |
| `network` | `networkCost` + `networkCostAdjustment` | Empty | Empty |
| `load_balancer` | `loadBalancerCost` + `loadBalancerCostAdjustment` | Empty | Empty |

The other columns of each row:

- `ChargePeriodStart` is the day, and `ChargePeriodEnd` is the next day.
- `BilledCost` and `EffectiveCost` are the cost. `BillingCurrency` is the field `currency`.
- `ProviderName` is `Kubernetes`. `BillingAccountId` is the cluster. `SubAccountId` is the namespace.
- `ServiceName` is `Kubernetes`, and `ServiceCategory` is `Compute`.
- `ResourceId` is the workload ID. `ResourceName` is the controller name.
- `ChargeCategory` is `usage`, `ChargeFrequency` is `usage_based`, and `x_CostKind` is `allocated`.
- `x_LineItemId` is `<workload ID>|<SkuId>|<day>`, for example `prod-eks/shop/deployment/checkout|cpu|2026-11-06`.
- `Tags` are the labels of the allocation with a key in `label_keys`.

The row key thus uses the line ID (rule 2 of section 5.1.7). A repeated fetch of a day gives the same row keys. A row with a new amount is a conflict, and the fetch skips it. A row with only a new currency or new tags is a duplicate, because the row fingerprint has only the key and the amounts. Thus a day keeps the values of its first fetch. A change of the field `currency` applies only to later days.

The connector reads each JSON number as text and adds the costs with `apd.Decimal`. Thus the amounts have no floating-point error. OpenCost calculates cost from its own prices, so the amounts can differ from the bill. Allocated amounts never add to actual amounts (section 5.3.1).

**Test.**

1. `GET <base>/allocation` with `window=1d`, `aggregate=cluster`, and `step=1d`. Success: "Connected to OpenCost at 127.0.0.1:9003. It has data for the cluster prod-eks."
2. An answer with no allocation gives a warning: "OpenCost has no allocation data yet. It needs about 1 hour of data after its start."

**Limits.** An hour with more than 10,000 workloads fails the fetch with "OpenCost gives more than 10,000 workloads in one hour." The fix is "The tool supports at most 10,000 workloads in one cluster. Report this problem if you need more."

#### 5.9.8 Kubernetes

The Kubernetes connector reads the nodes and the persistent volumes. It gives inventory records. Requests and usage need history, and the Kubernetes API keeps no history. Thus they come from OpenCost (section 5.9.7).

| Field | Default | Rules |
|---|---|---|
| `kubeconfig` | Empty: the file of `$KUBECONFIG`, else `~/.kube/config` | A local path. |
| `context` | Empty: the current context of the file | A context name of the file. |

The tool reads the kubeconfig at each test and each fetch. It never copies the file or its credentials into the workspace. A kubeconfig can name a login command, for example `aws eks get-token`. `client-go` runs this command with the permissions of the user, the same as `kubectl`. Thus the Kubernetes connector is available only when the server binds to `127.0.0.1` (section 5.9.2, "Local server only").

**Requests.** The connector lists all objects of two types: `GET <base>/api/v1/nodes` and `GET <base>/api/v1/persistentvolumes`. `<base>` is the path of the cluster server (section 5.9.5). Each request has `limit=500` and the `continue` token of the previous page. A type with more than 100,000 objects fails the fetch.

**Mapping.** The connector writes one generic inventory row for each node and each persistent volume. `ObservedAt` is the start time of the fetch in UTC. `Labels` is empty.

| Column | Node | Persistent volume |
|---|---|---|
| `ResourceId` | The part of `spec.providerID` after the last `/`, for example `i-0abc12` from `aws:///us-east-1a/i-0abc12`. For Azure, the path after `azure://`. With no provider ID, the node name. | `spec.csi.volumeHandle`, for example `vol-0abc12`. For the older AWS volume type, the part of `spec.awsElasticBlockStore.volumeID` after the last `/`. Else the volume name. |
| `ResourceType` | `gpu_node` when `status.allocatable` has more than 0 of `nvidia.com/gpu` or `amd.com/gpu`. Else `instance`. | `volume` |
| `State` | `ready` when the condition `Ready` is `True`. Else `not_ready`. | `status.phase` in lowercase, for example `bound` or `released`. |
| `AttachedTo` | Empty | The `ResourceId` of the node whose `status.volumesAttached` lists the volume. An entry lists the volume when its `name` ends with `^<volume handle>`, or for the older AWS type with `/<volume ID>` or `^<volume ID>`. After the CSI migration, a node lists a volume of the older AWS type with the name of the CSI driver. Empty when no node lists the volume. |
| `Size`, `SizeUnit` | Empty | `spec.capacity.storage` in bytes, with the unit `B`. |
| `InstanceType` | The label `node.kubernetes.io/instance-type`. | Empty |

A volume that no node lists is not attached to a node. Cloud providers then bill it as a disk with no attachment. Thus `optimize.unattached_storage` can find it. The node alias in `AttachedTo` is the instance ID, the same as the alias of the node record.

**Test.**

1. The kubeconfig. A missing file gives "No kubeconfig at ~/.kube/config." with the fix "Enter the path of your kubeconfig file." An unknown context gives "The kubeconfig has no context with this name." with the fix "Use one of these contexts: prod-eks, staging." The fix lists the context names of the file.
2. The cluster of the context. These settings give a failure, because they weaken the certificate check or send requests to another host:

   | Setting | Text | Fix |
   |---|---|---|
   | `insecure-skip-tls-verify: true` | "The kubeconfig skips the certificate check for this cluster." | "Add the CA of the cluster to the kubeconfig. Then remove insecure-skip-tls-verify." |
   | `proxy-url` | "The kubeconfig sends the requests through a proxy." | "Use a context with no proxy-url." |
   | An `http` server that is not local | "The cluster address uses http." | "Use the https address of the cluster." |

   A fetch applies the same checks before its first request.
3. `GET <base>/version`. Success: "Connected to Kubernetes v1.31.2 with the context prod-eks."
4. For each type, one list request with `limit=1`. Success: "Nodes: the tool can list them." Status 403 gives "Nodes: no access (403)." with the fix "Give this user the read role of the policy. Select Show the policy, then apply it." The CLI fix is "Give this user a ClusterRole that permits the verb list on nodes and persistentvolumes."

A failed login command gives "The login command of the kubeconfig failed." with the fix "Run kubectl get nodes in a terminal to get new credentials. Then test again." The tool never shows the output of the command, because it can contain a token.

#### 5.9.9 Docker

The Docker connector reads the containers of one Docker host through its Unix socket. It gives the CPU and memory use of the host by its containers.

| Field | Default | Rules |
|---|---|---|
| `socket` | The first path that exists: `/var/run/docker.sock`, then `~/.docker/run/docker.sock` | A local path to a Unix socket. |

Docker on Windows uses a named pipe, so the connector is not available on Windows. The connector is also available only when the server binds to `127.0.0.1` (section 5.9.2, "Local server only"). For a remote host, the user runs ccd on that host. The user can also forward the socket over SSH, for example `ssh -L /tmp/docker.sock:/var/run/docker.sock host-1`.

**Requests.** Each fetch sends these requests:

1. `GET /version` gives the API version of the daemon. The connector uses that version in the other paths, for example `/v1.47/info`. A version below 1.41 (Docker 20.10) fails.
2. `GET /v<version>/info` gives the host name (`Name`), the CPU count (`NCPU`), and the memory (`MemTotal`).
3. `GET /v<version>/containers/json` gives the running containers. A host with more than 500 running containers fails the fetch.
4. For each container: `GET /v<version>/containers/<id>/stats` with `stream=false` and `one-shot=true`. The status 404 or an answer with a zero `read` time shows a container that stopped after the list. The connector skips this container.

**Values.** The alias of each sample is the host name. The sample time is the start time of the fetch.

- Memory: `memory_utilization_pct` = the sum of the container memory ÷ `MemTotal` × 100. The memory of a container is `memory_stats.usage` minus the inactive file cache. The cache is `memory_stats.stats.inactive_file` with cgroup v2, or `total_inactive_file` with cgroup v1.
- CPU: `cpu_utilization_pct` = C ÷ (T × `NCPU`) × 100. C is the CPU time of all containers since the previous fetch. T is the time since the previous fetch. The CPU time of a container is the change of `cpu_stats.cpu_usage.total_usage`. `total_usage` and T are both in nanoseconds. Thus the value is the average of the interval, not of one moment.
- State: for each running container, the ID, `total_usage`, and the fetch time.

The connector writes a CPU sample only when these conditions are true:

1. The previous fetch is at most 2 hours ago. A longer interval would hide peaks.
2. Each running container has a value in the state, or its `Created` time is after the previous fetch. A new container counts with all of its `total_usage`.
3. No `total_usage` is lower than its value in the state. A lower value shows a restart.

Else the fetch writes no CPU sample and gives a note, for example "No CPU sample for this interval: a container restarted." The first fetch only stores the state. Its note is "CPU samples start with the next fetch."

Containers that stop between two fetches do not count for that interval. Processes outside containers never count. Thus the values are the lowest possible use of the host. Confidence point 5 of section 5.4.3 says so in each finding.

**Test.**

1. A missing socket gives "No Docker socket at /var/run/docker.sock." with the fix "Start Docker, or enter the path of its socket."
2. No permission gives "This user cannot open /var/run/docker.sock." with the fix "Add the user to the docker group, or use a user with access to the socket."
3. `GET /version`, `GET /v<version>/info`, and `GET /v<version>/containers/json`. Success: "Connected to Docker 27.3.1 on host-1. 6 containers run." The host name comes from `info`.
4. An old daemon gives "Docker 19.03 is too old." with the fix "Use Docker 20.10 or later."

Access to the Docker socket gives full control of the host. The guard permits only the four GET operations above. `docs/permissions/docker.md` shows a socket proxy that permits only these requests.

#### 5.9.10 Resource identity of connector data

The alias source of a sample or a record is its kind: `metrics` or `inventory`. Thus the patterns and the manual links of section 5.1.10 apply to connector data with no change.

| Connector | Kind | Alias | Usual link |
|---|---|---|---|
| Prometheus | Metrics | The value of the alias label, for example `i-web-2:9100` | A pattern, for example from `*:9100` to `*`, or a manual link |
| OpenCost | Metrics and billing | The workload ID | Exact, because the allocated cost records have the workload ID as their resource ID. Allocated cost allows no other method (section 5.1.10). |
| Kubernetes | Inventory | A node: the instance ID. A volume: the volume handle. | Suffix, for example `i-0abc12` matches `arn:aws:ec2:us-east-1:111122223333:instance/i-0abc12` |
| Docker | Metrics | The host name of Docker | Name, a pattern, or a manual link |

#### 5.9.11 Permission policies

The project publishes the minimum read-only access for each connector in `docs/permissions/`. The executable embeds these files. `GET /connectors/{id}/policy` returns the file of a connector, and the UI shows it.

| File | Content |
|---|---|
| `README.md` | One line for each connector: what it reads and the link to its file. The read-only rule of section 10.1. |
| `prometheus.md` | The two API paths. A proxy configuration that permits only these paths for the user of the tool. The port forward command. The tool needs no admin API. |
| `opencost.md` | The one API path: `GET /allocation`. The minimum version, OpenCost 1.113. The port forward command. The currency setting and the cluster ID setting (`CLUSTER_ID`) of OpenCost. |
| `kubernetes.yaml` | A `ClusterRole` named `ccd-reader` with the verb `list` on `nodes` and `persistentvolumes`. A `ClusterRoleBinding` to the group `ccd-readers`. No other verb and no other resource. |
| `kubernetes.md` | How to add a user to the group, and how to make a kubeconfig for that user. Why the role has no `get`, no `watch`, no `pods`, and no `secrets`. Why the kubeconfig must check the certificate of the cluster and must not use a proxy. |
| `docker.md` | Why socket access gives full control of the host. The four GET operations. A socket proxy configuration that permits only them. |

Section 5.12.10 adds the files of the billing connectors. A test reads `kubernetes.yaml` and compares its rules with `AllowedOperations()` of the Kubernetes connector. The test does not include `GET /version`, because it is a URL with no resource, and a role does not need a rule for it.

A connector that needs write permission does not pass code review.

#### 5.9.12 Risks

- The APIs of OpenCost and Docker change between versions. Thus the golden files of their fakes are answers in the documented shape of the minimum versions. These are OpenCost 1.113 and Docker 20.10 (API 1.41). A test reads each field that the connector uses from these files. A new minimum version needs new golden files from that version.
- Prometheus keeps 15 days of data by default. A first fetch then gives at most 15 days. The rules need samples on 14 days of the window, so they can run.
- OpenCost prices can differ from the bill. The price source of a Kubernetes finding is thus `allocated_cost`, not the bill.
- OpenCost data can be newer than the bill. The data end date of the workspace then comes from the cluster account. Each account keeps its own reference date (section 5.4.2), so the rules of the bill do not change.

### 5.10 Jobs

Imports, deletions, analysis runs, report exports, fetches, and questions to the AI assistant can take a long time. They run as jobs.

1. The API starts a job and returns `202 Accepted` with the job ID.
2. The `job` table stores the kind, the status, and the progress from 0 to 100. It also stores a message, the start and end times, and the result.
3. The status values are `queued`, `running`, `succeeded`, `failed`, and `cancelled`.
4. Only one job that writes data runs at a time. Other write jobs wait in the queue. Read queries run at the same time as jobs.
5. The UI gets progress from `GET /jobs/{id}/events` (server-sent events) or from `GET /jobs/{id}`.
6. The user can cancel a job. A cancelled import cancels its transaction and writes nothing.
7. If the server stops during a job, the job becomes `failed` at the next start. The data stays as it was before the job, because each write is one transaction.
8. A question to the AI assistant is a job of kind `ai_answer`. It writes no data, but it waits in the same queue as the write jobs. Thus all evidence of one question is from one data state. The messages of the job are the three progress steps of section 5.8.5. The result of the job holds the answer. "Stop" in the Ask panel cancels the job.
9. A fetch is a job of kind `connector_fetch` (section 5.9.3). Its read phase does not wait in the queue, because it writes no data. Thus a slow external system does not stop imports or other fetches. The job takes the write slot only for the import phase. It gives the slot back after the last commit. While it waits for the slot, its status stays `running`, and its message is "Waiting to import". Its other messages name the step, for example "Reading Prometheus: day 12 of 60" and "Importing metrics". A cancel works in both phases. The result of the job has the ID of its `fetch_run` row.
10. Each connection has at most one fetch in the queue or running (section 5.9.4). `SubmitOrJoin` joins a job of the same kind only, and the analysis run keeps it. The queue adds `SubmitOrJoinKey(kind, key)`. It joins a job of the same kind and key, and a fetch uses the connection ID as the key.

### 5.11 Plugins (milestone M7)

The plugin host loads four types of plugin. No plugin runs as code inside the tool process.

| Type | Manifest `type` | Format | Runs as | Access |
|---|---|---|---|---|
| Mapping profile | `mapping` | YAML | Data. No code. | None |
| YAML rule | `yaml_rule` | YAML with a SQL query | A query in a separate in-memory DuckDB database with external access disabled (section 5.11.4) | A copy of the settled daily rollup and of the daily metric values |
| WASM rule | `wasm_rule` | A WebAssembly module and a YAML manifest | A sandbox in `wazero` (section 5.11.5) | Only the analytics functions that the host gives it |
| Connector program | `connector_program` | An executable file and a YAML manifest | A separate process over gRPC with `hashicorp/go-plugin` (section 5.11.6) | The network and the files of the user, with the permissions of the user |

The package `internal/plugins` holds the plugin host. It scans the plugin folder and reads the manifests. It keeps the trust state and runs the YAML rule sandbox, the WASM host, and the program host.

#### 5.11.1 Plugin folder and manifest

**Folder.** `<config>` is the folder that holds the workspaces: `~/.cloud-cost-detective/` (section 5.2). The plugins are in `<config>/plugins/`. Each plugin has its own folder `<config>/plugins/<name>/` with the manifest `plugin.yaml`. All workspaces share the installed plugins. Each workspace keeps its own trust state (section 5.11.2).

- `plugins` is a reserved workspace name. `ccd workspace create plugins` fails with "plugins is a reserved name. Use another name." The workspace list does not show the plugin folder.
- A file or a folder in `<config>/plugins/` without `plugin.yaml` is a problem line of the folder, for example "notes.txt is not a plugin. A plugin needs its own folder with a plugin.yaml file." A name that starts with `.` is not a problem. The install uses such temporary folders.
- The host scans the folder at server start and at each `GET /plugins`. It also scans it before each analysis run and each start of a program. `GET /connectors`, `GET /connections`, and `GET /connections/{id}` also scan it first. Thus a plugin that the user copies into the folder by hand appears with no restart.

**Manifest.** `plugin.yaml` has these keys. The decoder rejects unknown keys.

| Key | Types | Rules |
|---|---|---|
| `format` | All | Must be `ccd-plugin/1`. |
| `name` | All | 1 to 48 characters: `[a-z][a-z0-9_]*`. It must equal the folder name. |
| `type` | All | `mapping`, `yaml_rule`, `wasm_rule`, or `connector_program`. |
| `version` | All | 1 to 32 characters: letters, digits, `.`, `+`, and `-`, for example `1.0.0`. |
| `description` | All | 1 to 200 characters. One sentence that says what the plugin does. |
| `profile` | `mapping` | The mapping profile, with the keys of an exported profile (`ccd mappings export`, section 5.1.3). |
| `rule` | `yaml_rule`, `wasm_rule` | The rule definition (sections 5.11.4 and 5.11.5). |
| `module` | `wasm_rule` | The path of the `.wasm` file in the folder, for example `rule.wasm`. |
| `executable` | `connector_program` | The path of the program in the folder, for example `ccd-cmdb`. On Windows, the name ends with `.exe`. |
| `permissions` | `connector_program` | 1 to 10 lines in plain words of 1 to 200 characters. What the program reads, for example "The server list of the CMDB API". The enable dialog shows them. |
| `produces` | `connector_program` | 1 to 3 of `billing`, `metrics`, and `inventory`. The kinds of the files that a fetch can write. |

**Texts of the manifest.** `plugin.yaml` must be UTF-8 text. Each text of the manifest is one line. A control character or a format character (Unicode Cc or Cf) in a key or a text makes the plugin not valid. Examples are a line break, ESC, U+202E, and a zero-width space. Only `rule.query` can have line breaks and tabs. Thus a text cannot show a false line in the enable dialog or in a terminal.

**IDs.** Each plugin gets the ID `custom.<name>`. A rule plugin has the rule ID `custom.<name>`. A program has the connector ID `custom.<name>`. A mapping plugin has the profile ID `custom.<name>`. Built-in rule IDs start with `anomaly.` or `optimize.`. Built-in connector IDs and profile IDs have no dot. Thus a plugin ID never collides with a built-in ID. The folder name is unique, so two plugins never have one ID.

**Files and hash.** The plugin hash is the SHA-256 hash of a text with two lines for each file of the folder. The lines are the relative path with `/` as the separator, and the hex SHA-256 hash of the file. The files sort by path. The manifest is one of the files. The host reads each file one time, and it uses the same bytes for the hash and for the load. These limits apply:

- A folder has at most 200 files and 512 MB. A WASM module has at most 64 MB.
- A symbolic link or another file that is not a regular file makes the plugin not valid. Thus a plugin cannot point to a file outside its folder.
- `module` and `executable` are relative paths that stay inside the folder (`filepath.IsLocal`).
- On Linux and macOS, `executable` must have the permission to execute.

**Validation.** The install and each scan validate each plugin. A plugin with a problem has the state `invalid`, and it does not load. Each problem has a text and a fix. The texts name the file and the key. They never quote the contents of a file.

| Problem | Text | Fix |
|---|---|---|
| No manifest | "plugin.yaml is missing." | "Add a plugin.yaml file to the folder." |
| YAML not valid | "plugin.yaml is not valid YAML (line 12)." | "Correct the YAML at that line." |
| Unknown key | "plugin.yaml has the unknown key rule.querry." | "Remove the key or correct its name." |
| Wrong format | "plugin.yaml does not have format: ccd-plugin/1." | "Add format: ccd-plugin/1 to plugin.yaml." |
| Name | "The name in plugin.yaml must equal the folder name nat_gateway_cost." | "Rename the folder or the plugin." |
| Missing key | "plugin.yaml has no version." | "Add the version, for example version: 1.0.0." |
| Key of another type | "A yaml_rule plugin cannot have the key executable." | "Remove the key." |
| Missing file | "The module rule.wasm is not in the folder." | "Copy the file into the folder." |
| Link | "files/data is a link. A plugin can contain only regular files." | "Replace the link with the file." |
| Too large | "The folder has more than 200 files or more than 512 MB." | "Remove the files that the plugin does not need." |
| Not executable | "ccd-cmdb is not executable." | "Run chmod +x on the file." |
| Not UTF-8 | "plugin.yaml is not UTF-8 text." | "Save plugin.yaml with the encoding UTF-8." |
| Control character in the file | "plugin.yaml has a control character at line 3." | "Remove the character." |
| Control character in a key | "plugin.yaml has a key with a control character at line 3." | "Correct the name of the key." |
| Control character in a text | "rule.params.label in plugin.yaml has a line break or another control character." | "Write the text on one line with no control characters. Do not use \| or > for this text." |
| Control character in `rule.query` | "rule.query in plugin.yaml has a control character." | "Remove the character. Only line breaks and tabs are allowed." |
| Link in the plugin folder | "nat_gateway_cost is a link. The plugin folder cannot contain links." | "Replace the link with a copy of the plugin folder." |

Sections 5.11.3 to 5.11.6 give the other problems of each type.

**Install.** `ccd plugins install PATH [--replace]` copies a plugin into the folder (section 9).

1. PATH is a plugin folder, or one manifest file of the type `mapping` or `yaml_rule`. These two types need no other file. For a file, the install makes the folder `<name>` and writes the file as its `plugin.yaml`. A manifest file of the type `wasm_rule` gives "A WASM rule needs its own folder with plugin.yaml and its module." A manifest file of the type `connector_program` gives "A connection program needs its own folder with plugin.yaml and its executable." The fix is "Install the plugin folder."
2. The install validates the plugin. A plugin with a problem is not installed. The command prints each problem with its fix and exits with code 1.
3. The install copies the files into `<config>/plugins/.install-<random>/`. Then it renames that folder to `<name>`. Thus a failed install leaves no part of a plugin.
4. A plugin with the same name gives "A plugin with the name nat_gateway_cost is installed." with the fix "Add --replace to replace it." With `--replace`, the rename replaces the folder. If the files are different, the hash changes, so a plugin that was on becomes `changed` (section 5.11.2). If the files are the same, the plugin keeps its state in each workspace.
5. The install runs no plugin code. It does not change a workspace. It works with no server.

**Remove.** `ccd plugins remove NAME` and `DELETE /plugins/{name}` delete the folder and the `plugin_state` rows of the name in the current workspace. Then they apply the rules of the type:

| Type | Effect of a removal or a disable |
|---|---|
| Mapping profile | The host deletes the profile row, the same as the delete of a user profile. Imports keep their mapping, because each import stores its own mapping. A mapping plugin cannot be off. |
| YAML rule, WASM rule | The rule does not run. Its findings keep their detection state and stay in the list, the same as for a rule that is off (section 5.6). Its rule settings stay in `setting`. A new install of the same name thus gets them again. |
| Connector program | A disable makes its connections not available, with the reason "Needs the plugin cmdb. Enable it in Settings > Plugins." The schedule skips them. A removal marks its connections as deleted (section 5.9.2). In both cases, their imports stay. |

The other workspaces keep their `plugin_state` rows until their next scan. The scan then deletes the rows of each plugin that is not installed.

#### 5.11.2 Trust and plugin states

Each YAML rule, WASM rule, and program is off until the user enables it in the current workspace. A mapping profile is data, so it is always on.

| State | Meaning |
|---|---|
| `on` | The user enabled the plugin, and the files have the pinned hash. |
| `off` | The user did not enable the plugin, or disabled it. |
| `changed` | The files changed after the enable. The host disabled the plugin. |
| `invalid` | The plugin has a problem of section 5.11.1. It does not load. |

**Enable.** The enable pins the plugin hash.

1. The UI and the CLI show the enable dialog with the hash that they read (section 13.5.10).
2. `PUT /plugins/{name}` sends `{"enabled": true, "sha256": "<hash>"}`.
3. The host computes the hash again. If it differs from the hash of the request, the enable fails with 409. Thus the user enables only the files that the dialog showed.
4. The host writes `enabled = true`, the hash, and `enabled_at` to `plugin_state`, and clears `disabled_reason`.
5. For a program, the host then starts the program and calls `Info` (section 5.11.6). If `Info` fails, the host writes `enabled = false` and returns the error. The plugin stays off.
6. For a rule, the change starts an analysis run, the same as a change of rule settings (section 5.6).

**Changed files.** Before each load, the host computes the hash. A load is an analysis run with the rule, or a start of the program. If the hash differs from the pinned hash, the host writes `enabled = false` and `disabled_reason = changed`. The state becomes `changed`, with the reason "The files of this plugin changed after you enabled it. Enable it again to trust the new files." The rule then has the run status `turned_off` with the reason "The plugin files changed. Enable the plugin again in Settings > Plugins." A test or a fetch of the program then fails with 409 (see "Program that is not on" below). A disable or an enable clears the reason.

**Program that is not on.** A test or a fetch of a connection whose program is not on fails with 409. The texts are:

| Plugin state | Type | Text | Fix |
|---|---|---|---|
| `off` | `plugin-off` | "Needs the plugin cmdb." | "Enable it in Settings > Plugins." |
| `changed` | `plugin-changed` | "The plugin files changed." | "Enable the plugin again in Settings > Plugins." |
| `invalid` | `plugin-invalid` | The first problem of the plugin | The fix of that problem |
| Not installed | `plugin-not-found` | "Needs the plugin cmdb." | "Install it, then enable it in Settings > Plugins." |

A program that is on but whose `Info` failed gives 409 with "The program cmdb did not start." and the fix "Read the server log, or ask the author of the program."

The `reason` of such a connection in `GET /connections` is the text and the fix together (section 8.2). The CLI changes a fix that names Settings > Plugins to a command, for example "Run ccd plugins enable cmdb." (section 9).

**No signatures.** Milestone M7 has no signatures and no publisher identity. The hash proves only that the files did not change after the enable. It does not prove who wrote them. Section 5.11.8 gives this risk.

#### 5.11.3 Mapping profiles

A mapping plugin adds one mapping profile. It is data, and it runs no code.

```yaml
format: ccd-plugin/1
name: acme_billing
type: mapping
version: 1.0.0
description: Reads the billing CSV of the Acme cloud.
profile:
  name: Acme billing
  kind: billing
  source_time_zone: UTC
  fields:
    - field: ChargePeriodStart
      columns: [usage_date]
    # ... the other fields of section 5.1.3
```

- `mappings.Parse` validates `profile`. Its errors become problems of the plugin, for example "profile: the field BilledCost has no column."
- The profile name must differ from the name of each built-in profile, user profile, and other plugin profile. The comparison ignores case. Else the problem is "A mapping profile with the name Acme billing exists." with the fix "Use another name in profile.name."
- Migration 0011 adds the column `mapping_profile.plugin`. At each scan, the host deletes the rows with a `plugin` value. Then it writes one row for each valid mapping plugin. The row has the ID `custom.<name>`, `built_in = false`, and `plugin = <name>`. This is the same as the write of the built-in profiles (section 5.2).
- The user cannot change a plugin profile, the same as a built-in profile. `PUT` and `DELETE` on `/mappings/{id}` give 409 with the fix "Change the plugin file, then install it again." `GET /mappings` gives `plugin` for each such profile. The import flow shows "From the plugin acme_billing" next to its name.
- The profile takes part in the selection of step 4 of section 5.1 like a user profile.

#### 5.11.4 YAML rules

Most custom rules have one pattern: a query, a limit, and a finding. A YAML rule describes this pattern with no code.

```yaml
format: ccd-plugin/1
name: nat_gateway_cost
type: yaml_rule
version: 1.0.0
description: Finds NAT gateways with a high daily cost.
rule:
  name: NAT gateway cost
  description: NAT gateways that cost more than a limit each day.
  kind: continuous
  requires: [cost_daily, resource_id]
  window_days: 30
  min_history_days: 14
  params:
    - name: min_daily_cost
      label: Minimum daily cost
      explanation: Smaller costs are normal for a NAT gateway. The limit applies in each currency.
      unit: currency_units
      default: 10
      min: 0
      max: 100000
  # The limit min_daily_cost is a number with no currency, so it applies in each currency.
  # The average uses the days with data of the account, so an account whose data ends early is not too low.
  query: |
    SELECT provider, billing_account_id, currency, resource_id,
           sum(effective_cost) / any_value(days) AS daily_cost
    FROM daily_cost
    JOIN (SELECT provider, billing_account_id, currency,
                 date_diff('day', greatest(first_date, $period_start), least(reference_date, $reference_date)) + 1 AS days
          FROM account_dates) USING (provider, billing_account_id, currency)
    WHERE service_name = 'NAT Gateway'
      AND charge_category = 'usage'
      AND charge_date BETWEEN $period_start AND $reference_date
    GROUP BY ALL
    HAVING sum(effective_cost) / any_value(days) >= $min_daily_cost
  finding:
    scope: [resource_id]
    money: [daily_cost]
    title: "NAT gateway {{resource_id}} costs {{daily_cost}} {{currency}} each day"
    observation: "The average daily cost of the days with data in the last {{window_days}} days is {{daily_cost}} {{currency}}."
    why: "A NAT gateway charges for each hour and for each GB of processed data."
    evidence:
      - label: Average daily cost
        column: daily_cost
    impact: { type: daily, column: daily_cost }
    confidence: medium
    confidence_reasons: ["The rule uses the cost only. It does not see the traffic."]
    risk: medium
    risk_reasons: ["Workloads can need the gateway for internet access."]
    next_steps:
      investigate: ["Find the workloads that send traffic through {{resource_id}}."]
      change: ["Use VPC endpoints for traffic to cloud services."]
```

**Keys of `rule`.**

| Key | Rules |
|---|---|
| `name` | 1 to 48 characters, sentence case. The name in the UI. |
| `description` | 1 to 200 characters. |
| `kind` | `event` or `continuous` (section 5.4.1). |
| `requires` | 1 or more of `cost_daily`, `consumed_quantity`, `resource_id`, `metric_cpu`, `metric_storage`, `metric_gpu`, `metric_inference`, `identity_links`, and `kubernetes` (section 5.4.3). A need that is not available gives `missing_data`. The reason names each missing need with the words of section 5.4.3, for example "Needs billing data with resource IDs and CPU metrics." |
| `window_days` | A whole number from 1 to 400. The default is 30. It sets `$period_start`. |
| `min_history_days` | A whole number from 0 to 400. The default is 0. With fewer days of history (`RuleContext.HistoryDays`), the status is `not_enough_history`. |
| `params` | 0 to 10 limits. Each one has `name` (`[a-z][a-z0-9_]*`, 1 to 48 characters), `label`, `explanation`, `unit` (a unit of `domain.ParamUnit`), `default`, and the optional `min` and `max`. The default must be inside the range. A unit of `days` or `weeks` needs a whole number. |
| `query` | One SQL `SELECT` statement of at most 20,000 characters. |
| `finding` | The finding template (below). |

A parameter cannot have the name `reference_date`, `period_start`, or `window_days`. The host uses these names.

**Sandbox.** The query runs in a separate in-memory DuckDB database inside a separate process, the rule process (below). The workspace database is not open in it. The host makes the sandbox once for each analysis run that has an enabled YAML rule:

1. Storage writes four Parquet files to a temporary folder `<workspace>/.rules-<random>/` with `COPY ... TO` on the workspace database:
   - `daily_cost`: the rows of the daily rollup with all its columns. Each account and currency has only its days up to its own reference date. Thus a rule never sees a provisional day (section 5.3.4).
   - `rollup_tag_keys`: `slot` (1 to 8) and `tag_key`, the tag key of the column `tag_<slot>`.
   - `account_dates`: `provider`, `billing_account_id`, `currency`, `first_date`, `data_end_date`, and `reference_date` of each account and currency (section 5.4.2, "Accounts").
   - `metric_daily`: the daily values of the linked billing resources. It has one row for each resource, metric name, and UTC day. The days are the 400 days that end at the reference date. The columns are `billing_resource_id`, `metric_name`, `day`, `unit`, `samples`, `average`, `p95`, and `maximum`. The origin rule of section 5.1.8 selects the samples, the same as `metric_summary`. A new analytics function `MetricDailyRows` gives these rows.
2. The host starts the rule process. The process opens the sandbox with `storage.Open(ctx, "")`. It loads each file into a table of the same name with `CREATE TABLE ... AS FROM read_parquet(...)`.
3. The process runs these statements in this order: `SET threads = 2`, `SET memory_limit = '1GB'`, `SET temp_directory = ''`, `SET home_directory = '/nonexistent'`, `SET secret_directory = '/nonexistent'`, `SET autoinstall_known_extensions = false`, `SET autoload_known_extensions = false`, `SET enable_external_access = false`, and `SET lock_configuration = true`. The fixed folders keep the home folder of the user out of the settings.
4. Each enabled YAML rule runs its query in the sandbox.
5. At the end of the run, the host stops the rule process and deletes the temporary folder.

**Rule process.** DuckDB cannot stop each long function call, and its memory limit does not count all values. An example is `repeat('x', 4e9)`, which needs 4 GB outside the memory limit and does not stop at a cancel. Thus the validation and the runs of the YAML rules use a separate process:

- The process is the `ccd` executable with the one argument `__yamlrule`. The package `yamlrule` starts it in its `init` function, before the commands. Thus each executable that links the package, also a test executable, can be the rule process.
- The process has no environment variables. It does not open the workspace database. JSON requests on standard input give it the Parquet copies and the rule keys. It gives the result rows as JSON on standard output. Standard error goes nowhere.
- The process holds one sandbox for each analysis run. A rule that stops the process gets the status `failed`. The next rule starts a new process with the same Parquet copies.
- At the time limit, the host kills the process. Thus a query that does not stop at the cancel also stops after 10 seconds.
- On Linux and macOS, the host reads the memory of the process each 20 ms. It kills the process when the memory is more than 2 GB. On Linux, the memory is the resident memory (`/proc/<pid>/statm`). On macOS, it is the physical footprint (`proc_pid_rusage`), because macOS does not apply `RLIMIT_AS`. Between two reads, the process can use more memory for a short time. On Windows, the host does not read the memory of the process. Only the memory limit of DuckDB and the time limit apply there.
- A stop of the process, also a crash of DuckDB, stops only the process. The server and the other rules continue.

**Why a separate database.** `enable_external_access` is a setting of the whole DuckDB instance. Ingestion reads CSV and Parquet files with the workspace instance, so that instance cannot disable external access. The workspace database also holds the AI log, the findings, and the cost records. The sandbox holds only the four tables above. DuckDB 1.5 refuses each `SET`, `RESET`, and `PRAGMA` of a setting after `lock_configuration = true`. With external access off, DuckDB refuses `read_csv`, `read_text`, `glob`, `COPY`, `EXPORT DATABASE`, `ATTACH` of a file, `INSTALL`, `LOAD`, and URLs.

**Statement checks.** The validation and each run do these checks before the query runs. A check that fails is a problem at the install and a `failed` rule result at a run:

1. `json_serialize_sql(query)` must give exactly one statement and no error. This function serializes only `SELECT` statements. Thus it refuses `SET`, `PRAGMA`, `ATTACH`, `COPY`, `INSTALL`, `LOAD`, `CREATE`, `PIVOT`, and a second statement after a `SELECT`. The driver runs each statement before the last one at prepare, so this check must come first.
2. The prepared statement must have the type `STATEMENT_TYPE_SELECT` (`duckdb.Stmt.StatementType`).
3. The serialized tree must not call a function with the stability `VOLATILE` or `CONSISTENT_WITHIN_QUERY` in `duckdb_functions()`. Examples are `random`, `uuidv7`, `now`, `current_query`, `txid_current`, `nextval`, `sleep_ms`, and `write_log`. It also must not call `current_date`, `current_time`, `current_timestamp`, `get_current_time`, `get_current_timestamp`, `transaction_timestamp`, `today`, `current_localtime`, `current_localtimestamp`, `localtime`, `localtimestamp`, `current_setting`, or `getvariable`. DuckDB marks some of these as consistent. But their result depends on the time of the run or on the computer. A built-in macro that calls such a function or that has a subquery also fails, for example `ago` and `pg_sleep`. DuckDB serializes `current_date` and `localtimestamp` with no parentheses as column references. Thus the check also refuses a column reference with such a name. Thus the result does not depend on the date of the run (section 2, goal 3). The text is "The query uses now(). Use $reference_date in its place." For a function that does not give the time, the fix is "Remove it. A rule must give the same result in each run and cannot read the settings."
4. The named parameters of the statement must be the reserved names and the names of `params`. The text of an unknown name is "The query uses $min_cost, but the rule has no parameter with this name."
5. The only table functions are `range`, `generate_series`, and `unnest`. Other table functions read files, show the settings, or change the state of DuckDB. Examples are `read_csv`, `duckdb_settings`, `enable_logging`, `checkpoint`, and `query`. `query`, `query_table`, and `json_execute_serialized_sql` also run SQL text that the checks do not see. The text is "The query uses the table function enable_logging()."
6. A table reference must be a rule table or a table of the `WITH` clause. A reference with a schema or a catalog must be a rule table. A `WITH` table cannot have the name of a system view, for example `pg_settings`. Thus a query cannot read a system view such as `duckdb_tables`, or a file with `FROM 'file.csv'`. The text is "The query reads pg_settings, which is not a rule table."
7. The query must not use `USING SAMPLE` or `TABLESAMPLE`, because a sample changes in each run. It must not use `DESCRIBE`, `SHOW`, or `SUMMARIZE`.

The validation prepares the query in a sandbox with the four empty tables. Thus it finds syntax errors, unknown tables, unknown columns, and the result columns before any data exists. The prepare calculates the constant parts of the query, so it can run the query. Thus the validation runs in a new rule process with the limits of a run. The host keeps the result of each validation in memory with the SHA-256 of the rule key. Thus a scan, a list, or a trust check validates each rule key only one time while the server runs. This is also true for a plugin that is never enabled.

**Parameters.** The host binds named parameters. `$reference_date` is the reference date of the workspace (the latest of all accounts), as a `DATE`. `$period_start` is `$reference_date − window_days + 1`, as a `DATE`. `$window_days` is an `INTEGER`. Each parameter of `params` is a `DECIMAL(38, 10)`, or an `INTEGER` for `days` and `weeks`. The value is the user value of Settings > Rules, or the default.

**Limits.** The query has a time limit of 10 seconds. The host cancels it through the context, and DuckDB stops it. A query that does not stop at the cancel stops when the host kills the rule process at 10 seconds. The memory limits are the 1 GB of DuckDB and the 2 GB of the rule process (above). The result has at most 1,000 rows. Each text value of the result is at most 500 characters. The response of the rule process is at most 16 MB. Each filled text of the template is at most 500 characters. Each number of the columns of `finding.impact`, `finding.money`, and `finding.evidence` must fit `DECIMAL(38, 10)`. Section 5.11.7 gives the texts of the failures.

**Result columns.** The validation checks the result columns:

| Column | Need | Type |
|---|---|---|
| `provider`, `billing_account_id`, `currency` | Always | Text. `currency` is an ISO 4217 code. |
| `event_start`, `event_end` | An `event` rule only | `DATE`, with `event_start` ≤ `event_end` ≤ `$reference_date` |
| Each column of `finding.scope` | Always | Text. A NULL value matches the records with no value. |
| The column of `finding.impact` | Always | A number of 0 or more |
| The columns of `finding.money` and `finding.evidence` | Always | A number |

The columns of `finding.scope` are rollup columns: `sub_account_id`, `service_category`, `service_name`, `resource_id`, `region_id`, `sku_id`, `charge_category`, `charge_frequency`, `pricing_category`, or `tag_1` to `tag_8`. The host changes each one to its dimension, for example `service_name` to `service`, and `tag_3` to `tag:<key of slot 3>`. The scope always has the provider, the billing account, and the currency of the row. Two rows with the same scope, and for an event rule the same `event_start`, give a `failed` result.

**Finding template.** Each row makes one finding:

| Key | Use |
|---|---|
| `scope` | The scope columns (above). |
| `money` | The columns that hold money in the currency of the row. |
| `title` | 1 to 200 characters. The title of the finding. |
| `observation` | The "What we saw" text. |
| `why` | The "Why it matters" text. |
| `evidence` | 1 to 10 items. Each one has `label` and `column`. A column that is not in `money` can have `unit`, for example `GB`. |
| `impact` | `type` and `column` (below). |
| `confidence`, `risk` | `high`, `medium`, or `low`. |
| `confidence_reasons`, `risk_reasons` | 0 to 5 texts each. |
| `next_steps` | `investigate` and `change`, 0 to 10 texts each. At least one step in all. |

**Template values.** A text can contain `{{column}}` for a result column, `{{param.<name>}}` for a parameter, and `{{window_days}}`. The host replaces each placeholder with the value. It has no other template logic. A placeholder with no column or parameter is a problem of the validation, for example "finding.title uses {{dailycost}}, but the query has no such column." The values have these forms:

- A column of `money`: the amount with the minor units of the currency of the row (section 10.3). It has no currency code, for example `12.40`.
- Another number: at most 2 decimal places and a comma between the groups of thousands, for example `1,234.5`.
- A date: the date form of the UI, for example "Oct 3, 2026".
- Text: the value as it is. The UI escapes it (section 10.1, item 7).
- NULL: "none".

Then the host deletes the control characters and the format characters (Unicode Cc and Cf) of the filled text. Examples are ESC and a zero-width space. Such a character can change the output of a terminal. The host also deletes these characters from each scope value.

The host rounds each number of an evidence item that is not money. A number with the unit `%`, `pct`, or `percent` has 1 decimal place. Another number has at most 2 decimal places. Thus the CLI, the UI, the reports, and the AI show the same value.

**Impact types.** The impact uses the units of section 5.4.4:

| `impact.type` | Impact | Label |
|---|---|---|
| `daily` | The column × 30.44 | "a month if it continues" (`if_it_continues`) |
| `monthly` | The column | "each month" (`each_month`) |
| `one_time` | The column | "one-time" (`one_time`) |

A plugin rule makes no savings estimate (section 5.5). Thus it cannot use "potential savings". `domain.FindingTypeOf` gives the type `anomaly` for an ID that starts with `custom.`. The findings list shows plugin findings with the cost increases.

**Finding fields.** The host fills the other fields of `detection.Finding`:

- Observation: `summary` is the `observation` text. `observed` is the value of the first evidence item. `period` is `$period_start` to `$reference_date`, or `event_start` to `event_end` for an event rule. `method` is "Custom rule from the plugin nat_gateway_cost". The finding page shows the line with the version of the plugin in place of this method (section 13.5.10). `chart` is the `trend` query of the scope and the period with the grain `day`.
- Evidence: each item has the ID `E1`, `E2`, and so on. Its query reference is the `records` query of the scope and the period of the observation. `value_is_total` is false, because the query of the rule made the value.
- The event dates come from `event_start` and `event_end`.

**Runner.** A YAML rule implements the rule interface of section 5.4.1 through the adapter `plugins.YAMLRule`. It joins the runner like a built-in rule:

- `ID()` is `custom.<name>`. `Version()` is `<version>+<the first 12 hex characters of the plugin hash>`, for example `1.0.0+3fa2c1d09e4b`. Thus each change of the files changes the version. The finding history then shows the line "Rule updated" (section 5.6).
- `DefaultParams()` gives `params`. Settings > Rules shows and validates them like the limits of a built-in rule. `PUT /rules/{id}/params` and `ccd rules set` change them.
- The runner gets the rules of all valid plugins. A rule of a plugin that is not `on` has the status `turned_off`. The reason is "The plugin is off. Enable it in Settings > Plugins." or the reason of `changed`.
- An error of a plugin rule never stops the analysis run. It gives the new status `failed` (section 5.11.7).
- Before the save, the runner checks the findings of each plugin rule. A finding that the save cannot store gives the status `failed` for its rule only.

#### 5.11.5 WASM rules

A WASM rule is for logic that a single query cannot express. The module uses the ABI `ccd-rule/1`. The manifest holds the rule definition, so the host never runs code to read it:

```yaml
format: ccd-plugin/1
name: weekend_cost
type: wasm_rule
version: 0.2.0
description: Finds accounts whose weekend cost is close to the weekday cost.
module: rule.wasm
rule:
  name: Weekend cost
  description: Accounts that do not save cost on weekends.
  kind: continuous
  requires: [cost_daily]
  min_history_days: 28
  params:
    - name: min_weekend_share
      label: Minimum weekend share
      explanation: A lower share is a normal weekend saving.
      unit: percent
      default: 80
      min: 1
      max: 100
```

The keys of `rule` are the keys of section 5.11.4, with no `window_days`, `query`, or `finding`. The module makes its findings.

**ABI `ccd-rule/1`.** All numbers are 32-bit linear memory addresses and lengths. All texts are UTF-8 JSON.

| Name | Direction | Signature | Job |
|---|---|---|---|
| `_initialize` | Export, optional | `() → ()` | Starts the language runtime. The host calls it once after it makes the instance, if the module exports it. |
| `ccd_alloc` | Export | `(size: i32) → i32` | Gives the address of a new buffer of `size` bytes. The module keeps the buffer until the next `ccd_alloc` or the end of `ccd_evaluate`. |
| `ccd_evaluate` | Export | `(input_len: i32) → i64` | Evaluates the rule. The input is in the buffer of the last `ccd_alloc`. The result is the address in the high 32 bits and the length in the low 32 bits of a JSON buffer. The module keeps that buffer until the host reads it. 0 means "no result". |
| `ccd.analytics_call` | Import | `(req_ptr: i32, req_len: i32) → i64` | Runs one analytics function. It returns the length of the response, which the host keeps. |
| `ccd.analytics_result` | Import | `(buf_ptr: i32, buf_len: i32) → i32` | Copies the kept response into the buffer of the module. It returns 0, or 1 when `buf_len` is not the length of the response. |

The two imports never call into the module. Thus a module does not need calls into the module during an import. Standard Go does not support such calls.

A call sequence:

1. The host makes a new instance and calls `_initialize`.
2. The host calls `ccd_alloc(n)` and writes the input JSON at the address.
3. The host calls `ccd_evaluate(n)`. The module calls `analytics_call`, allocates a buffer of the returned length in its own memory, and calls `analytics_result`.
4. The host reads the result JSON and closes the instance.

**Input JSON.**

```json
{
  "abi": "ccd-rule/1",
  "rule_id": "custom.weekend_cost",
  "reference_date": "2026-10-31",
  "lookback_days": 90,
  "accounts": [{"provider": "AWS", "billing_account_id": "111122223333", "currency": "USD",
                "first_date": "2026-01-01", "data_end_date": "2026-11-02", "reference_date": "2026-10-31",
                "missing_days": [], "totals_days": []}],
  "params": {"min_weekend_share": "80"},
  "available": ["cost_daily", "resource_id"]
}
```

The values come from `RuleContext` (section 5.4.1). Numbers of parameters are decimal strings.

**Analytics calls.** The request is `{"function": "<name>", "request": {...}}`. The response is `{"result": {...}}` or `{"error": "<text>"}`. The functions are `summary`, `breakdown`, `trend`, `compare`, `contributors`, `records`, `unit_cost`, `metric_summary`, `metric_samples`, `metric_daily`, `inventory_records`, and `coverage`. The request and the response of each function are the JSON bodies of `POST /query/<function>` in the OpenAPI schema (section 8.2). For `coverage`, the request is `{}` and the response is the body of `GET /coverage`. Thus the SDK and the API use one schema. The host validates each request like the API. An error is a response with `error`, for example "period.to must not be before period.from." It does not stop the rule.

The analytics functions also show provisional days. A rule must use the reference date of each account, the same as a built-in rule.

**Result JSON.**

```json
{
  "status": "evaluated",
  "reason": "",
  "notes": [],
  "history_days": 0,
  "required_history_days": 0,
  "findings": [{
    "scope": {"filters": [{"dimension": "provider", "values": ["AWS"]},
                          {"dimension": "billing_account", "values": ["111122223333"]}],
              "currencies": ["USD"]},
    "event_start": null, "event_end": null,
    "title": "Weekend cost of 111122223333 is 96.0 % of the weekday cost",
    "observation": {"summary": "...", "observed": {}, "period": {}, "method": "..."},
    "why": "...",
    "evidence": [{"id": "E1", "label": "...", "value": {}, "query_ref": {}, "value_is_total": true}],
    "impact": {"amount": "120.0000000000", "currency": "USD"},
    "impact_label": "each_month",
    "confidence": "medium", "confidence_reasons": [],
    "risk": "low", "risk_reasons": [],
    "missing_data": [],
    "next_steps": {"investigate": ["..."], "change": ["..."]}
  }]
}
```

The example rule gives the possible saving as the impact. This is the weekend cost above `min_weekend_share` of the weekday cost, for the weekend days of a month.

- `status` is `evaluated`, `not_enough_history`, or `missing_data`. A status other than `evaluated` needs a `reason`.
- `observation`, `evidence`, `scope`, and `next_steps` use the JSON of `domain.Observation`, `domain.EvidenceItem`, `domain.Scope`, and `domain.NextSteps`.
- `impact_label` is `if_it_continues`, `one_time`, `added_each_month`, or `each_month`.
- The result can be `{"error": "<text>"}`. The rule then has the status `failed` with the text "The rule stopped with an error: <text>". The text is at most 300 characters.

**Result checks.** The host validates the result. A check that fails gives `failed` with the text "The rule gave a result that is not valid: finding 3 has no currency." The checks are:

- The JSON is at most 16 MB and has at most 1,000 findings.
- Each scope has exactly one provider, one billing account, and one currency (`detection.AccountOf`). Each scope validates (`domain.Scope`).
- An event rule gives `event_start` and `event_end` for each finding. A continuous rule gives none.
- The impact is 0 or more, in the currency of the scope.
- Each evidence item has a unique ID of the form `E<n>`. Each query reference names a function of the list above. Its `params` decode into the request type of the function.
- Texts are at most 500 characters. A scope value is at most 500 characters. Lists have at most 20 items.
- Each number of the impact, the observed value, and the evidence must fit `DECIMAL(38, 10)`. Thus its absolute value is less than 10^28. The text is "finding 3 has a number that is too large."
- Before the checks, the host deletes the control and format characters (Unicode Cc and Cf) of the result texts. This is the same as for a YAML rule (section 5.11.4). The host also deletes these characters from the values of the scopes. A title with only such characters then has no title, and the result is not valid.
- No two findings have the same finding key.

After the checks, the host rounds each number that is not money, the same as for a YAML rule (section 5.11.4). A percent has 1 decimal place. Another number has at most 2 decimal places.

**Sandbox.** The host uses one `wazero` runtime for all WASM rules:

- `wazero.NewRuntimeConfig().WithMemoryLimitPages(4096).WithCloseOnContextDone(true)`. 4,096 pages of 64 KB are 256 MB.
- The host instantiates `wasi_snapshot_preview1`, because the Go runtime needs it. The module config has no file system, no arguments, and no environment variables. The clocks and the random source keep the defaults of `wazero`. These defaults always give the same values and do not read the computer. Thus the same input gives the same result.
- Standard output goes nowhere. The host keeps the last 4 KB of standard error. Each failed evaluation writes it to the server log with the level `warn`. This includes a result that is not valid and an error result.
- The host compiles the module once for each plugin hash. Each evaluation uses a new instance, because a time limit closes the instance.
- Each evaluation has a time limit of 10 seconds. The analytics calls count in this time. An evaluation can make at most 1,000 analytics calls. Each response is at most 16 MB.

**Validation of the module.** The install and the enable compile the module. A compile runs no code of the module. The module must export `memory`, `ccd_alloc`, and `ccd_evaluate` with the signatures above. It can import only `ccd.analytics_call`, `ccd.analytics_result`, and functions of `wasi_snapshot_preview1`. Each other import is a problem, for example "rule.wasm imports env.http_get. A WASM rule can import only the functions of ccd-rule/1 and WASI."

**Go.** Go 1.25 builds such a module with `GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o rule.wasm`. The mode `c-shared` exports `_initialize`, so `main` does not end the module. `//go:wasmexport` gives the exports, and `//go:wasmimport ccd analytics_call` gives the imports. Rust and other languages that compile to `wasm32-wasip1` can also use the ABI. TinyGo is not necessary.

**Runner.** The adapter `plugins.WASMRule` joins the runner with the same rules as a YAML rule (section 5.11.4, "Runner").

#### 5.11.6 Connector programs

A connector program is a separate executable file. The tool starts it with `hashicorp/go-plugin` and calls it over gRPC. The service definition is `proto/connector/v1/connector.proto`:

```proto
syntax = "proto3";

package ccd.connector.v1;

option go_package = "github.com/PanGan21/cloud-cost-detective/proto/connector/v1;connectorv1";

service Connector {
  rpc Info(InfoRequest) returns (InfoResponse);
  rpc Test(TestRequest) returns (TestResponse);
  rpc Fetch(FetchRequest) returns (FetchResponse);
}

message InfoRequest {}

message InfoResponse {
  string name = 1;                  // the name in the UI, for example "CMDB"
  string description = 2;           // one line, for example "Servers and volumes from the CMDB"
  repeated Field fields = 3;
  string target_field = 4;          // the field whose value is the place of a connection
  int32 default_interval_hours = 5; // 0 to 168
}

message Field {
  string name = 1;
  string label = 2;
  string type = 3;                  // text, url, path, select, number, list, or secret
  string default_json = 4;          // the default as JSON, empty for a secret
  string help = 5;
  bool required = 6;
  repeated string options = 7;      // the values of a select field
  int32 min = 8;                    // the range of a number field
  int32 max = 9;
}

message TestRequest {
  bytes config_json = 1;
  string secret = 2;
}

message TestResponse {
  repeated TestLine lines = 1;
}

message TestLine {
  string state = 1;                 // passed, warning, or failed
  string text = 2;
  string fix = 3;
  string field = 4;
  bool transient = 5;
}

message FetchRequest {
  bytes config_json = 1;
  string secret = 2;
  int64 from_unix = 3;              // fetched_to of the connection, 0 before the first fetch
  int64 to_unix = 4;                // the start time of the fetch
  bytes state_json = 5;             // the state of the previous fetch
  string dir = 6;                   // the absolute path of the folder for the files
}

message FetchResponse {
  repeated SourceFile files = 1;
  bytes state_json = 2;
  repeated string notes = 3;
  int64 fetched_to_unix = 4;        // 0 for a program with no days
}

message SourceFile {
  string kind = 1;                  // billing, metrics, or inventory
  string path = 2;                  // relative to dir
  int64 rows = 3;                   // -1 when the program does not count the rows
}
```

**Code generation.** `make proto` runs `go run github.com/bufbuild/buf/cmd/buf@v1.50.0 generate` in `proto/`, with `proto/buf.yaml` and `proto/buf.gen.yaml`. `buf.gen.yaml` runs `protoc-gen-go` and `protoc-gen-go-grpc` with `go run` and fixed versions. The generated files `connector.pb.go` and `connector_grpc.pb.go` are in `proto/connector/v1/`, and the repository keeps them. `make lint` runs `make proto-check`. It generates the code into a temporary folder and compares it with the kept files. A difference fails with "The generated gRPC code is old. Run make proto." The tool executable needs no generator.

**Mapping to the Go interface.** The adapter `plugins.Program` implements `connectors.Connector` and `connectors.Configurable` of section 5.9.1:

| Go | gRPC and manifest |
|---|---|
| `ID()` | `custom.<name>` |
| `Permissions()` | `permissions` of the manifest |
| `AllowedOperations()` | Empty. The host cannot see the requests of the program. |
| `Produces()` | `produces` of the manifest |
| `Describe()` | `Info`: `name`, `description`, `fields`, and `default_interval_hours`. `MaxIntervalHours` is 168, `LocalOnly` is true, and `Group` is the new group `program`. |
| `Check(config)` | Nil. The core checks the types, the ranges, and the address rules of the fields. The program reports other problems in `Test`. |
| `Target(config)` | The value of `target_field` as text, or the plugin name when `target_field` is empty. |
| `Test(ctx, c)` | `Test` with `config_json` and `secret` of the connection. Each `TestLine` becomes a `connectors.TestLine`. |
| `Fetch(ctx, c, req)` | `Fetch` with `req.From`, `req.To`, `req.State`, and `req.Dir`. |

The core validates the `Info` fields. The type `queries` and the key `when` are not available. A field name is `[a-z][a-z0-9_]*`. At most one field has the type `secret`. The secret store holds it as `connection_<id>_secret`, the same as a built-in connection (section 5.9.2). `ProtocolVersion`, `Info`, and the manifest must agree. Else the enable fails with "The program gave a description that is not valid: the field 2 has the unknown type queries."

`connectors.Options` gets `Programs func() []Connector`. The plugin host gives the programs that are `on` and whose `Info` passed. The service finds a connector ID in the built-in list first, then in this list. Thus an enable or a disable needs no restart.

**Process.** The host starts one process for each operation: `Info`, `Test`, or `Fetch`. It stops the process after the operation. The `go-plugin` client config is:

- `HandshakeConfig`: `ProtocolVersion` 1, `MagicCookieKey` `CCD_PLUGIN`, and `MagicCookieValue` `ccd-connector-program-v1`.
- `Plugins`: one plugin with the name `connector`. `AllowedProtocols`: gRPC only. `AutoMTLS`: true.
- `SkipHostEnv`: true. `Cmd.Env` holds only `PATH`, `HOME`, and `TMPDIR` (`PATH`, `USERPROFILE`, `SystemRoot`, and `TEMP` on Windows). Thus the program gets no `CCD_SECRET_*` variable, no cloud variable, and no other secret of the environment. `go-plugin` adds its own variables.
- `Cmd.Dir` is the plugin folder. `StartTimeout` is 10 seconds.
- `SyncStdout` discards standard output. `go-plugin` uses it for the handshake. The host writes each line of standard error to the server log with the level `debug` and the plugin name. It replaces the secret of the connection with `[secret]` in each line first.

These rules apply:

1. **Protocol version.** A program with another protocol version fails the handshake. The text is "The program cmdb uses another plugin protocol." with the fix "Install a version of the program for this version of the tool." A program that does not answer with the handshake in 10 seconds gives "The program cmdb did not start in 10 seconds."
2. **Time limits.** `Info` has 10 seconds. `Test` has 60 seconds (section 5.9.2). `Fetch` has the 15 minutes of the read phase (section 5.9.3). At the limit, the host cancels the call and stops the process. The text is "The program cmdb did not answer in 60 seconds." with the fix "Ask the author of the plugin, or disable it." The same text applies when the time limit of the caller ends first. An example is the 60 seconds of a test (section 5.9.2).
3. **Cancel and stop.** A cancel of the fetch job cancels the gRPC call. Then `client.Kill` stops the process. It waits at most 2 seconds before it kills the process. On Unix, the program starts in its own process group (`Setpgid`). After `client.Kill` at the end of each operation, the host sends `SIGKILL` to the process group. Thus no process of the program stays. Also, no such process can change the files after the file checks of rule 5. When the program does not start or fails the handshake, the host sends `SIGKILL` to the process group at once. The host waits at most 3 seconds for `client.Kill`. Then it kills the group and waits at most 1 second more. Thus a process that keeps the output of the program open cannot make the operation wait. Known limit: a process that leaves the group with `setsid` or `setpgid` stays. On Windows, the host does not stop the processes that the program starts. The program side can cancel the gRPC call at the time limit. This cancel also gives the text of the time limit (rule 2).
4. **Crash.** A process that stops during a call gives "The program cmdb stopped with an error." with the fix "Read the server log, or ask the author of the program." The fetch fails, and `fetched_to` keeps its value.
5. **Files.** The host gives the program the absolute path of the temporary fetch folder of section 5.9.3 (`<workspace>/.fetch-<random>`). For each `SourceFile`, the host checks these points. A file that fails a check gives the text of its cause, and the fetch fails. The texts are "The program cmdb gave a file outside its fetch folder.", "…gave a link or a folder in place of a file.", "…gave a file that does not exist.", "…gave a file that cannot be read.", "…gave a file of a kind that is not in produces of its plugin.yaml.", "…gave two files of the same kind.", and "…gave a file larger than the upload size limit." The server log names the check that failed.
   - `path` is a relative path with `filepath.IsLocal`.
   - After `filepath.EvalSymlinks`, the file is inside the fetch folder.
   - `os.Lstat` gives a regular file, not a link.
   - `kind` is in `produces` of the manifest. Each kind occurs at most one time.
   - The file is at most the upload size limit (section 5.1.1).
6. **Import.** The host renames each file to `custom.<name>-<fetch start>.<kind>.csv.gz` (section 5.9.1). Then the import phase of section 5.9.3 runs, with the generic profiles, UTC, and the conflict choice `skip`. A program file is a gzip CSV file in the generic format of its kind.
7. **State.** `state_json` is at most 1 MB and must be JSON. Else the fetch fails.
8. **Limits of the result.** A test has at most 30 lines. A fetch has at most 20 notes. Each text is at most 500 characters. Longer texts end with "…". The host shows each text of the program on one line. A line break or a tab becomes a space. The host deletes the other control characters and format characters (Unicode Cc and Cf). This applies to the texts of `Info`, the test lines, the notes, and the error texts. A select option with such a character makes the description not valid.
9. **Server address.** A program runs on this computer and can read local files. Thus its connections need a server on `127.0.0.1` (`LocalOnly`, section 10.1, item 11). The enable of a program on another server gives 403 with the type `local-files-off`.

**No operation guard.** The tool cannot apply the operation guard inside a separate process. The program can use the network and the files of the user. The UI and the CLI say so before the enable (section 10.6) and in the connection panel (section 13.5.10).

#### 5.11.7 Rule failures

`domain.RuleStatus` gets the value `failed`. Only plugin rules can have it. A failed rule examined nothing, so its findings keep their detection state (section 5.6). The UI shows it in "Rules that did not run" with its reason. The texts are:

| Cause | Reason |
|---|---|
| A YAML query passes 10 seconds | "The query took more than 10 seconds. Make the query simpler or the window shorter." |
| A YAML query gives more than 1,000 rows | "The query gave more than 1,000 rows. Make the limits of the rule stricter." |
| A YAML query fails | "The query failed: <DuckDB error>." The text names no value of the data. The server log has the full DuckDB error. |
| A YAML query has too many nested expressions | "The query has too many nested expressions. Make the query simpler." |
| A YAML query passes the memory limit of DuckDB or of the rule process | "The query used more than 1 GB of memory." |
| The rule process stops during a YAML query, for example at a crash of DuckDB | "The rule sandbox stopped during the query." |
| Two rows have one scope | "Two rows of the query have the same scope." |
| A WASM evaluation passes 10 seconds | "The rule took more than 10 seconds." |
| A WASM trap or a memory limit | "The rule stopped with an error." |
| A YAML or WASM result that is not valid | "The rule gave a result that is not valid: <check>." Examples of a check are "the column v is too large" and "the column service_name has a text longer than 500 characters". |
| A WASM rule makes more than 1,000 analytics calls | "The rule made more than 1,000 analytics calls." |

The server log has the full error with the level `warn`.

#### 5.11.8 Go SDK and examples

The SDK is part of the main module, so it has the same version as the tool.

- **`sdk/rule`.** Go types of the input and the result JSON of section 5.11.5. `rule.Register(func(ctx *rule.Context, in rule.Input) (rule.Result, error))` registers the function of the rule. A module calls it in `init`. `ctx.Analytics(function string, request, response any) error` calls `analytics_call` and `analytics_result`. A file with the build constraint `wasip1` holds the exports. Thus the types also compile for tests on the computer of the author. An error of the function becomes `{"error": ...}`.
- **`sdk/connector`.** `connector.Serve(c connector.Connector)` serves a program. It calls `plugin.Serve` with the handshake of section 5.11.6 and the gRPC server. `connector.Connector` has the methods `Info`, `Test`, and `Fetch` with Go types of the messages.
- **`examples/plugins/`.** One example of each type. The tests use them:
  - `acme_billing/`: a mapping plugin and a small CSV file in its own `testdata/` folder.
  - `nat_gateway_cost/`: the YAML rule of section 5.11.4.
  - `weekend_cost/`: a WASM rule in Go: `main.go` and `plugin.yaml`. It uses the main module, so it has no `go.mod` file. The tests build `rule.wasm` into a temporary folder. The repository does not keep the `.wasm` file.
  - `static_inventory/`: a program in Go. It reads a JSON file from its `path` field and writes an inventory file. The tests build it into a temporary folder.

**Risks.**

- Milestone M7 has no signatures. A user who copies a plugin from an unknown source trusts its author. The enable dialog and the hash limit the risk to files that the user saw.
- A program runs with the permissions of the user. The tool cannot stop it from reading files or from sending data. Only the text of the dialog warns the user.
- The host hashes a program and then starts it. A process that changes the file between the two steps can run other code. Such a process already has the permissions of the user, so the hash cannot stop it.
- The statement checks of YAML rules depend on `json_serialize_sql` and on the settings of DuckDB 1.5. A new DuckDB version needs the escape tests of section 10.4, item 15 before the update.

### 5.12 Automatic billing fetch (milestone M8)

In milestones M1 to M6, the user exports a billing file from the cloud console and imports it. Milestone M8 adds three billing connectors. Each one reads the billing export that a cloud provider writes on a schedule. It also adds two quick-start connectors that read daily totals from the cost APIs of AWS and Azure (section 5.12.11). The design keeps the read-only rule of section 10.1. The cloud provider writes the billing files, and the tool only reads them.

A billing connector is a connector of section 5.9. Its connections use the common fields, the secret store, the test, the fetch, the schedule, and the guard of section 5.9. This section gives only the differences. Milestone M8 does not need the plugins of milestone M7.

#### 5.12.1 Billing connectors

| Connector | Name in the UI | What it reads | File formats | Client |
|---|---|---|---|---|
| `aws_export` | AWS billing export | An export of AWS Data Exports (FOCUS 1.0 or 1.2, or CUR 2.0), or a legacy Cost and Usage Report, in an S3 bucket | Parquet and gzip CSV. A legacy report: gzip CSV only. | AWS SDK for Go v2: the modules `config` and `service/s3` |
| `azure_export` | Azure billing export | The Cost Management exports of the type "Cost and usage (FOCUS)" in a blob container | Parquet, gzip CSV, and CSV | `net/http` |
| `bigquery` | Google Cloud billing export | The detailed or the standard Cloud Billing export table in BigQuery | The rows of a query | `net/http`, and `golang.org/x/oauth2/google` for the sign-in |

The descriptions in the UI are "Cost and usage files in S3", "FOCUS cost files in Azure", and "Billing table in BigQuery" (section 13.5.10). Section 5.12.11 gives the quick-start connectors `aws_cost_api` and `azure_cost_api`.

**One AWS connector.** FOCUS exports and CUR 2.0 exports of AWS Data Exports have the same bucket layout and the same manifest. A legacy report has its own layout. The connector finds the format in the manifest (section 5.12.5). Thus the user selects one type for AWS and needs no knowledge of the formats.

**Clients.** The tool uses the smallest set of modules that reads each source correctly:

- **AWS.** The SDK signs each request with Signature Version 4. Its `config` module reads the shared AWS config with all its sign-in methods: SSO, roles, and `credential_process`. A copy of this logic would be larger and less correct. Section 5.9.5 already names this SDK.
- **Azure.** The connector needs two GET operations. A SAS token is a query string, and a token of the Azure CLI is a bearer header. Thus the requests need no signature. The Azure SDK (`azblob`, `azcore`, and `azidentity`) would add many modules and MSAL for the same two requests.
- **Google Cloud.** The connector needs three REST calls. `golang.org/x/oauth2/google` makes the access token from a service account key or from the sign-in of `gcloud`. `golang.org/x/oauth2` is already in the module graph. The client library `cloud.google.com/go/bigquery` would add gRPC and the Storage Read API.

**BigQuery read method.** The connector uses `jobs.query`, for these reasons:

- `jobs.query` runs one SQL query. The query selects one invoice month, flattens the nested columns, and gives the columns of the generic billing format. `maximumBytesBilled` stops a query that would cost more than the limit.
- `tabledata.list` is free and uses GET. But it reads all columns of whole table partitions. A partition holds rows of more than one invoice month. Thus the reader cannot select one month, and it gets nested rows.
- The Storage Read API needs gRPC and a read session.

A query is a POST request. The guard of section 5.12.8 permits only the two fixed query texts of the connector.

**Mapping.** Each source uses one built-in profile. The connector selects it. The user does not.

| Source | Built-in profile | Source time zone |
|---|---|---|
| AWS FOCUS export (1.0 or 1.2) | Generic FOCUS | UTC |
| AWS CUR 2.0 export | AWS CUR 2.0 (new in M8) | UTC |
| AWS legacy Cost and Usage Report | AWS Cost and Usage Report | UTC |
| Azure FOCUS export | Generic FOCUS | UTC |
| BigQuery table | Generic FOCUS. The connector writes the generic columns (section 5.12.7). | `America/Los_Angeles` (section 5.1.4) |

The currency comes from the data: `BillingCurrency`, `line_item_currency_code`, `lineItem/CurrencyCode`, or `currency`. A billing connection has no currency field. Generic FOCUS reads the FOCUS values with capitals, for example `Usage-Based`, because normalization changes them (section 5.1.3).

FOCUS exports have `EffectiveCost`. The CUR profiles have no effective cost, because the amortized cost of a CUR needs a calculation over many columns. Their effective cost thus equals the billed cost (section 5.1.3). For this reason, the setup helper creates a FOCUS export.

**AWS CUR 2.0 profile.** The new file `mappings/aws-cur-2.yaml` reads the column names of CUR 2.0. CUR 2.0 has no column with the product name, so the service name is the product code, for example `AmazonEC2`.

| Field | Column |
|---|---|
| `ChargePeriodStart`, `ChargePeriodEnd` | `line_item_usage_start_date`, `line_item_usage_end_date` |
| `BilledCost` | `line_item_unblended_cost` |
| `ListCost` | `pricing_public_on_demand_cost` |
| `BillingCurrency` | `line_item_currency_code` |
| `ServiceName` | `line_item_product_code`. A tax row gets `Tax` (section 5.1.3). |
| `ProviderName` | The constant `AWS` |
| `ChargeCategory` | `line_item_line_item_type`, with the list of values of section 5.1.3 |
| `BillingAccountId`, `SubAccountId` | `bill_payer_account_id`, `line_item_usage_account_id` |
| `ResourceId` | `line_item_resource_id` |
| `RegionId` | `product_region_code` |
| `SkuId`, `SkuPriceId` | `product_sku`, `line_item_usage_type` |
| `ConsumedQuantity`, `ConsumedUnit` | `line_item_usage_amount`, `pricing_unit` |
| `BillingPeriodStart` | `bill_billing_period_start_date` |
| `Tags` | `resource_tags`, a JSON object. The profile setting `remove_tag_prefix: user_` deletes the prefix of user tags (section 5.1.5). |
| `x_LineItemId` | `identity_line_item_id` |

#### 5.12.2 Billing periods

A billing export holds one set of files, or one set of table rows, for each billing period. The cloud provider writes the current period again during the month. It can also write an earlier period again, for example for a refund or for the final invoice. Each billing connector reads whole billing periods only. In this section, a month is one billing period.

**Watched months.** The field `history_months` (label "History", in months) is a whole number from 0 to 36. The default is 3.

1. The connection watches the current month and the `history_months` months before it. The current month is the calendar month of the fetch start in UTC. Thus in November 2026, the default watches August to November 2026.
   Until day 15 of a month, the watched months also include the month before. AWS changes the previous month for about two weeks, and Azure runs the export of the previous month again in its first days.
2. The first fetch reads each watched month that has data.
3. A later fetch reads a watched month again only when the export of the month changed.
4. A month that leaves the watched months keeps its data. The connection does not read it again.
5. A larger value makes the next fetch read the older months. A smaller value deletes no data.

**Change check.** Each connector compares the export with the state of the connection:

| Connector | A month changed when |
|---|---|
| AWS | The manifest of the month has another key or another ETag. |
| Azure | The newest manifest of the month has another blob name or another ETag. |
| BigQuery | The row count or the newest `export_time` of the month differs. |

`connection.state` holds one item for each month that the connection imported. The item has the month, the values of the change check, the import ID, and the import fingerprint. The fetch stores the state with `fetched_to` in one transaction (section 5.9.3, step 5). A fetch that fails keeps the earlier state. Thus the next fetch reads the month again.

**Import of a month.** Each changed month becomes one import:

1. The AWS and Azure connectors download the data files of the month to one folder in `Dir`. Ingestion receives the folder as one import (section 5.1.1). The BigQuery connector writes one gzip CSV file.
2. The import uses the profile and the time zone of the mapping table in section 5.12.1.
3. The conflict choice is `replace_all` (section 5.1.7). The import replaces each source partition that it has rows for, also when no row has a conflict.
4. Each source partition of the import must have the billing period of the month. Else the fetch cancels the import and fails with "September 2026 has charges of another billing period." The fix is "Import this month as a file." The import flow then asks before it replaces data (section 5.1.7).

The files of a month are all the data of that month. A restated month can change rows, add rows, and remove rows. The choice `replace` replaces only partitions with a conflict, so a removed row would stay. `replace_all` makes the month equal to the export. Thus `replace_all` also replaces each partition of the same billing period that has active records of the connection and no rows in the import. An example is an account that the provider removed from the month.

**User files and connections.** A source partition is the cloud provider, the billing account, and the billing period. The export and the matching profile for a user file give the same partition for the same month:

| Source | `ProviderName` | `BillingAccountId` | `BillingPeriodStart` |
|---|---|---|---|
| AWS FOCUS export | `AWS` | The payer account | `BillingPeriodStart` |
| AWS CUR 2.0 and legacy CUR | `AWS` | `bill_payer_account_id` or `bill/PayerAccountId` | `bill_billing_period_start_date` or `bill/BillingPeriodStartDate` |
| Azure FOCUS export | `Microsoft` | `BillingAccountId` | `BillingPeriodStart` |
| BigQuery, and the Google Cloud profile | `Google Cloud` | `billing_account_id` | The invoice month |

Thus these rules prevent double counting:

- A fetch replaces a partition also when a user file holds it. The note gives the change of the totals, for example "The fetch replaced September 2026 of the file billing-sep.csv. Totals changed by −1,204.10 USD." The change is in effective cost, for each currency. A rise has a plus sign, for example "+69.60 USD". A change of 0 has no sign.
- A fetch never replaces a partition whose active records come from another billing connection. It cancels the import and fails with "September 2026 of account 111122223333 comes from the connection AWS CUR." The fix is "Delete one of the two connections."
- A deleted billing connection does not hold its partitions. Its imports are the same as user files, so a fetch of another connection replaces them with the note. The note names the import, for example "the file AWS CUR, September 2026". A text never uses the connection type as a name.
- A fetch replaces the totals of a quick start (section 5.12.11).
- A user file with rows in a partition of a billing connection gets the question of section 5.1.7.

The origin rule of section 5.1.8 applies only to metric samples.

**Earlier versions of a month.** AWS can write the current month three times a day. Without a limit, the workspace would keep a full copy of the month for each fetch. Thus a connection keeps at most two imports of each month: the active import and the import that it replaced. After the commit of a month, storage does these steps in the same transaction:

1. It finds each earlier import X of the same connection with these conditions. X has no active records. The import that superseded the records of X also has no active records.
2. Take each partition P of X. Each record that X superseded in P gets the `superseded_by_import` of the records of X in P. X can have no records in P. Then the record gets the `superseded_by_import` of the records of X in the billing period. Thus a later deletion still restores the correct records. A deletion of an import uses the same rule.
3. It deletes the records of X. It sets X to `deleted` with the note "Replaced by a later fetch".
4. After the transaction, it deletes the archive copy of X.

This cleanup never applies to imports of user files. A deletion of the active import restores the import before it (section 5.1.7).

**Deletion of a fetch import.** The state keeps the month, the same as `fetched_to` in section 5.9.3. Thus the next fetch reads the month again only when the export of the month changes. A deletion can leave the partitions of the month with no active records. An example is the deletion of the only fetch import of the month, or of the user file that holds the month. Then the state removes the month in the same transaction, and the next fetch reads the month again. The state of a quick start obeys the same rule. The delete job gives the months that the state removes as its summary, for example "The next fetch reads September 2026 again." This is also true for the deletion of a user file. The dialog and `ccd imports delete` say what the next fetch does (section 13.5.9).

#### 5.12.3 Fetch of a billing connection

A billing connection uses the fetch of section 5.9.3 with these differences:

1. **Period.** The fetch examines each watched month (section 5.12.2). `fetched_to` is the start time of the newest committed fetch, the same as for Kubernetes. The period of the `fetch_run` row is the watched months. It starts on the first day of the oldest month and ends on the first day of the next month.
2. **Read.** The connector reads the changed months, the oldest month first. The job message names the month and the file, for example "Reading AWS billing export: September 2026, file 3 of 12".
3. **Import.** Each month is one import (section 5.12.2). The name of the import is the name of the connection and the month, for example "AWS billing, September 2026". The job message is, for example, "Importing billing: September 2026". The fetch skips the file-level check of section 5.1.7. It compares the fingerprint with the fingerprint of the month in the state.
4. **Rows.** The rows of the fetch count the active records that its imports wrote. A replacement writes all rows of the month, also the rows that did not change.
5. **Analysis.** The fetch starts one analysis run after its imports, also for many months (section 5.9.3, step 6).

**Source files.** `SourceFile` (section 5.9.1) gets three fields for the billing connectors. `Profile` is the ID of a built-in profile. `TimeZone` is the source time zone. `Month` is the billing month that the import replaces in full. A file of an M6 connector leaves these fields empty. Then the rules of section 5.9.3 apply with no change. `Path` can be a folder. `Rows` is -1 when the connector does not count the rows.

**No new data.** In these cases, the fetch makes no import, and the UI and the CLI show "No new data.":

- No watched month changed.
- A changed month has the fingerprint of the month in the state. The provider wrote the same bytes again.
- The rows of a changed month equal the active records of its partitions. All these records come from the connection. The import has no new row and no conflict, and its duplicates equal the active records. Another import can have some of these records, for example a user file with the same rows. Then the fetch imports the month and gives the note.

In the last two cases, the fetch cancels the import, deletes it, and stores the new values of the change check. Thus a fetch with no new data adds no import to the list of imports.

**Notes.** A fetch that succeeds can give these notes. A failed fetch keeps no notes. Its row has only the error and the fix.

- "The fetch replaced September 2026 of the file billing-sep.csv. Totals changed by −1,204.10 USD." The same for the totals of a quick start (section 5.12.2).
- "September 2026 has the cost of the account 222233334444 only. If the export is in a member account, create it in the management account." AWS gives this note when all rows of a month have one sub-account that is not the billing account.
- "AWS changed September 2026 during the fetch. The next fetch reads it." The note names the cloud provider. The month gets no import, and the state keeps its earlier values.
- "No export files yet. AWS writes the first files up to 24 hours after you create the export." This note shows when the export has no month.
- "No export data yet. Google Cloud writes the first rows some hours after you create the export." BigQuery gives this note when the table has no rows in the watched months.
- "The export has no data before September 2026. Import older months as files." Only the first fetch gives this note. It shows when the oldest watched months have no data. When other imports hold each of these months for an account of the fetch, the note does not show. Examples are a quick start and user files.

**Limits.** These limits replace the limits of section 5.9.3 for the billing connectors:

- The read phase has a time limit of 60 minutes.
- AWS and Azure: the data files of one fetch have at most 10 GB. The sizes come from the list before the download.
- BigQuery: one fetch has at most 20,000,000 rows. The change query gives the count of each month. The credit rows add rows, so the writer also stops at this limit.
- Before the download of a month, the fetch examines the free space on the disk of the workspace. It needs two times the size of the files: one for the download and one for the archive copy. Else the text is "The disk does not have 4.2 GB of free space for September 2026." The fix is "Make space on the disk, then fetch again."
- The body limit of 100 MB applies to lists, manifests, and BigQuery pages. A data file goes to the disk as a stream.
- A data file must have the size of the list. A file with another size shows that the month changed during the fetch.
- For a data file, the time limit of 30 seconds applies to the first byte and to each pause.
- A retry of a data file starts the file again.

**Months and limits.** The rules of section 5.9.3 ("Days and limits") apply to months:

1. When the next month would pass the size limit or the row limit, the fetch stops the read phase. The fetch also stops when the time limit ends during a month. It drops the files of that month.
2. The fetch imports the months that it read. The state gets only these months.
3. The summary has the note "The fetch continues at the next run."
4. When the first changed month alone passes a limit, the fetch fails with the fix of the connector.

| Connector | Text | Fix |
|---|---|---|
| AWS | "One month of the export has more than 10 GB." | "Use the Parquet format for the export. If the problem stays, report it." |
| Azure | "One month of the export has more than 10 GB." | "Use the Parquet format for the export. If the problem stays, report it." |
| BigQuery | "One month has more than 20,000,000 rows." | "Report this problem. The tool reads at most 20,000,000 rows in one fetch." |
| All | "One month took more than 60 minutes." | "Fetch again when the network is faster." |

**Schedule.** The default interval of a billing connection is 24 hours. The settle window hides the newest 2 days, so more fetches each day add no settled day. Each fetch examines all watched months. Thus a daily fetch gets both the daily updates and the restatements after the end of a month. A change check costs a few list requests or one small query. The interval choices of section 13.5.10 apply. A fetch that fails or that the user cancels runs again after 1 hour, not after 24 hours (section 5.9.4). A test that fails only because of the status 429 or 5xx, a network error, or a time limit keeps the connection ready (section 5.9.2).

**Cancel.** A cancel works as in section 5.9.3. In the read phase, the connector stops its downloads and deletes its files. The state keeps its earlier values.

#### 5.12.4 Credentials

Each billing connector has the field `auth`. Its default is the sign-in of this computer.

| Connector | `auth` | Credential | Where the credential is | Server on `127.0.0.1` |
|---|---|---|---|---|
| AWS | `profile` (default) | A profile of the shared AWS config. The field `profile` names it. Its default is `default`. | `~/.aws/config` and `~/.aws/credentials`, the SSO cache in `~/.aws/sso/cache/`, or the output of a `credential_process` command | Necessary |
| AWS | `access_key` | The field `access_key_id` and the secret access key | The secret store | Not necessary |
| Azure | `azure_cli` (default) | The token from `az account get-access-token --resource https://storage.azure.com/ --output json` | The Azure CLI | Necessary |
| Azure | `sas` | A SAS token for the container | The secret store | Not necessary |
| Google Cloud | `adc` (default) | The application default credentials of `gcloud` | The file `~/.config/gcloud/application_default_credentials.json` (`%APPDATA%\gcloud\` on Windows) | Necessary |
| Google Cloud | `key` | The JSON key of a service account | The secret store | Not necessary |

These rules apply to the billing connectors and to the quick-start connectors of section 5.12.11:

1. **Local only.** `profile`, `azure_cli`, and `adc` read local files or run a command with the permissions of the user. Thus they follow the rule of section 5.9.2 ("Local server only"), the same as `kubeconfig` and `ca_file`. With a server that does not bind to `127.0.0.1`, they give 403 with the type `local-files-off`. On such a server, a new connection gets `access_key`, `sas`, or `key` as its default.
2. **No copies.** The tool reads these files at each test and each fetch. It never copies them or their credentials into the workspace. It keeps a token in memory only, for one test or one fetch.
3. **AWS profile.** The connector names the profile each time that it loads the config. The config never uses the metadata service of an EC2 instance (section 5.12.5, "Client"). Thus the AWS environment variables for keys and `AWS_PROFILE` do not change the connection. The connector reads `AWS_CONFIG_FILE` and `AWS_SHARED_CREDENTIALS_FILE`, the same as the AWS CLI. The region of the requests is the field `region`, not the region of the profile. With `access_key`, the connector reads no shared file.
   The profile, or the profile of its `source_profile`, must get its credentials from access keys, from AWS IAM Identity Center (SSO), or from `credential_process`. A profile with no credentials gives "The profile dev has no credentials." with the fix "Run aws configure --profile dev, or use an access key." Without this rule, the SDK would read the container variables `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI` and `AWS_CONTAINER_CREDENTIALS_FULL_URI`. Other sources give "The tool cannot use the credential source of the profile dev." with the fix "Use a profile with access keys, AWS IAM Identity Center, or credential_process. Or use an access key." Examples are `credential_source`, `web_identity_token_file`, and `login_session`. The connector runs a `credential_process` command with no input and discards its error output.
4. **Azure CLI.** The connector runs `az` with a fixed list of arguments and no shell. The command has a time limit of 30 seconds. The connector reads `accessToken` and `expires_on` from the output. Without `expires_on`, it reads `expiresOn`. It runs `az` again when the token expires in less than 5 minutes. It never shows the output.
5. **Google credentials.** The connector never calls `FindDefaultCredentials`, because it can use the metadata service of a Google Cloud host. With `adc`, it reads the file of the table above, only on this computer. It ignores `GOOGLE_APPLICATION_CREDENTIALS`. It accepts only the types `authorized_user` and `service_account`, and calls `CredentialsFromJSONWithType` with that type. The guarded HTTP client of the token goes in the context with `oauth2.HTTPClient`. Other types, for example `external_account` and `impersonated_service_account`, run commands or call other services. They give the text "The Google credentials have the type external_account." with the fix "Run gcloud auth application-default login, or use a service account key."
6. **Google token.** The token request asks for the scope `https://www.googleapis.com/auth/bigquery.readonly`. It goes only to `https://oauth2.googleapis.com/token`. A key with another `token_uri` is not valid. With `key`, the token has only this scope. With `adc` and the type `authorized_user`, the token comes from the refresh token of `gcloud auth application-default login`. Google does not document a smaller scope for a refresh. Thus the token can have all the scopes of that login, for example `cloud-platform`. The guards of section 5.12.8 still permit only the requests of the connector. For the smallest access, use a service account key. Or use a Google account with only the roles of section 5.12.10.
7. **Secrets.** Each connection has one secret, the same as in section 5.9.2. `PUT /connections/{id}/secret` examines the form of the secret. The secret has at most 16 KB.
   - AWS: the secret access key. It must not be empty.
   - Azure: the SAS token, with or without `?` at the start. It must have the parameters `sig`, `sp`, and `se`. It must have `sr=c`, or be an account SAS with `b` in `ss`. Each parameter must be a SAS parameter, and only one time. The SAS parameters are `sv`, `ss`, `srt`, `sp`, `se`, `st`, `spr`, `sig`, `sr`, and `si`. They are also `sip`, `skoid`, `sktid`, `skt`, `ske`, `sks`, `skv`, `sdd`, and `ses`. Another parameter can change the requests of the connector, for example `comp`, `prefix`, or the response overrides `rscd` and `rsct`. It gives "The SAS token has the parameter comp." with the fix "Paste only the SAS token from the Azure portal." A repeated parameter gives "The SAS token has the parameter sp more than one time." with the same fix. The CLI fix is "Run ccd connections set-secret NAME with only the SAS token from the Azure portal on standard input." The secret can also be a SAS URL of the Azure portal, for example `https://ccdbilling.blob.core.windows.net/exports?sv=...`. The store then keeps only its query. A URL with a host other than `<account>.blob.core.windows.net` is not valid. When the connection has an account, the save gives "The SAS URL is for another storage account." with the fix "Make a SAS token for the storage account ccdbilling." The test and the fetch examine the token again.
   - Google Cloud: a JSON key with the type `service_account`, `client_email`, `private_key`, and the `token_uri` of rule 6.
8. **Delete of the secret.** A change of `auth` deletes the stored secret. A change of `access_key_id` (AWS), or of `account` or `container` (Azure), also deletes it. The secret belongs to these values. Thus a SAS token never goes to another storage account.
9. **No secrets in texts.** Logs, errors, `fetch_run` rows, and the AI provider never get a secret or a token. This includes a SAS token, a signed URL, and an `Authorization` header. The error of a `net/http` request contains the full URL, and an Azure URL contains the SAS token. Thus the clients never show the text of such an error. They make their own text with the host only. The output of `az` and of `credential_process` never shows either.
10. **Proxy.** These clients also ignore the proxy environment variables (section 10.1, item 11).

#### 5.12.5 AWS billing export

| Field | Default | Rules |
|---|---|---|
| `bucket` | Empty | The name of the S3 bucket: 3 to 63 lowercase letters, digits, dots, and hyphens. |
| `prefix` | Empty | The S3 path prefix of the export, with no slash at the start or the end. It can be empty. It has the character set of `export` and slashes. No part between two slashes can be empty, `.`, or `..`. |
| `export` | Empty | The name of the data export or of the Cost and Usage Report. It has 1 to 256 characters of the AWS character set: letters, digits, and `! - _ . * ' ( )`. Another value gives "The export name can have only letters, digits, and the characters ! - _ . * ' ( ). It must not be . (a dot) or .. (two dots)." The AWS console accepts a smaller set for a new data export: letters, digits, `-`, and `_`, up to 128 characters. The field accepts the larger set, because earlier exports and legacy reports can have these characters. |
| `region` | `us-east-1` | The region of the bucket, for example `eu-west-1`. |
| `auth` | `profile` | `profile` or `access_key` (section 5.12.4). |
| `profile` | `default` | The UI shows it with `profile` only. |
| `access_key_id` | Empty | The UI shows it with `access_key` only. |
| Secret | None | The secret access key. |
| `history_months` | 3 | 0 to 36 (section 5.12.2). |

A save accepts empty `bucket` and `export` fields. The test then fails and names the field. The export path is `<prefix>/<export>/`, or `<export>/` with an empty prefix. The `target` is the S3 address, for example "s3://my-billing/billing/ccd-focus".

**Client.** The connector configures the SDK so that only its fields decide where the requests go:

- The config loads with `config.WithEC2IMDSClientEnableState(imds.ClientDisabled)`. Thus the SDK never asks the metadata service of an EC2 instance for credentials.
- The options of the S3 client set `BaseEndpoint` to nil after the config loads. Thus `endpoint_url` in the shared config, `AWS_ENDPOINT_URL`, and `AWS_ENDPOINT_URL_S3` have no effect. The transport guard also blocks each other host.
- The options disable the dual-stack and FIPS endpoints. The region is the field `region`.
- The options set `UsePathStyle` when the bucket name has a dot. The certificate of the virtual host does not cover such a name.

**Layout.** The first request is `ListObjectsV2` on the export path with the delimiter `/`. Its common prefixes give the layout:

| Common prefix | Layout |
|---|---|
| `metadata/` | Data Exports (FOCUS and CUR 2.0) |
| A date range, for example `20260901-20261001/` | Legacy Cost and Usage Report |
| `<export>/`, with an object under `<export path><export>/year=` | Legacy report in the Parquet form for Athena. The connector does not read it. |

**Manifests.** The connector finds the manifest of each month in this way:

- **Data Exports.** `ListObjectsV2` on `<export path>metadata/`, with pages of 1,000 keys and the continuation token. The manifest of a month is the object directly in `metadata/BILLING_PERIOD=2026-09/` whose name ends with `Manifest.json`. The month is the value of `BILLING_PERIOD`.
- **Create-new mode.** The file versioning "Create new data export file" writes a manifest for each run. Each one is in a subfolder of the period folder. The connector does not read these manifests. When a period folder has no manifest of its own, the test fails with "The export makes new files at each update." The fix is "Edit the export and select Overwrite existing data export file."
- **Legacy report.** The manifest of a month is `<export path>20260901-20261001/<export>-Manifest.json`. `ListObjectsV2` on the date folder with the delimiter `/` gives it. The manifests in the assembly folders, for example `20260901-20261001/<assembly ID>/`, are not used. The manifest of the date folder names the newest assembly.

The list gives the key, the ETag, the size, and `LastModified` of each object. Thus the connector needs no `HeadObject`. The change check of a fetch costs one list request for Data Exports. For a legacy report, it costs one list request and one for each watched month.

**Manifest fields.**

- Data Exports: `dataFiles`, the `s3://` addresses of the data files, and `columns[].name`, the column names.
- Legacy report: `reportKeys`, the keys of the data files, and `columns`. Each column has a `category` and a `name`, for example `lineItem` and `UnblendedCost`. The connector also reads `compression`: `GZIP`, `ZIP`, or `Parquet`.

Each data file must be in the bucket and under the export path. Its name must end with `.csv.gz` or `.parquet`. Else the fetch fails with "The manifest of September 2026 names a file outside the export." The fix is "Report this problem."

**Format.** The columns of the manifest of each month give the format:

| Column in the manifest | Format | Profile |
|---|---|---|
| `BilledCost` | FOCUS (1.0 or 1.2) | Generic FOCUS |
| `line_item_unblended_cost` | CUR 2.0 | AWS CUR 2.0 |
| `lineItem/UnblendedCost` | Legacy report | AWS Cost and Usage Report |

The columns that Generic FOCUS reads have the same names in FOCUS 1.0 and 1.2. FOCUS 1.2 adds columns, for example `InvoiceId` and `PricingCurrency`. The profile ignores them. A legacy report with the compression `ZIP` or `Parquet` is not valid. The Parquet form of a legacy report has one tag column for each tag key, and the profile cannot read these columns.

**Read of a month.** In overwrite mode, AWS writes the new files of a month in the place of the old files. These steps make sure that the connector reads one complete version:

1. `ListObjectsV2` on each folder of the data files gives their ETag, size, and `LastModified`. Each data file of the manifest must be in this list.
2. The `LastModified` of each data file must be the same as or earlier than the `LastModified` of the manifest. Else AWS writes the month now. The connector drops the month with the note of section 5.12.3.
3. `GetObject` reads the manifest and each data file with the header `If-Match` and the listed ETag. A 412 answer or `NoSuchKey` drops the month with the same note.
4. Each data file goes into `<Dir>/2026-09/` with its name. The connector writes the bytes with no change and does not decompress them.
5. After the last file, a list of the manifest key gives its current ETag. A changed ETag drops the month with the same note.

The same steps apply to a legacy report that overwrites its files.

**Test.**

1. **Fields.** An empty `bucket` gives "Add the bucket of the export." with the fix "Type the name of the bucket." An empty `export` gives "Add the name of the export." The CLI fix is, for example, "Run ccd connections set NAME bucket BUCKET." With `access_key` and no secret, the text is "Add the secret access key." The fix is "Store the secret access key, then test again."
2. **Sign-in.** An unknown profile gives "No AWS profile with the name dev." with the fix "Use one of these profiles: default, prod." An expired SSO sign-in gives "The AWS sign-in of the profile dev expired." with the fix "Run aws sso login --profile dev. Then test again." A failed `credential_process` gives "The credential_process command of the profile dev failed." with the fix "Run the command in a terminal to see the error."
3. **Bucket.** `ListObjectsV2` on the export path with the delimiter `/`. Success: "Connected to the bucket my-billing in us-east-1." These answers give a failure:

   | Answer | Text | Fix |
   |---|---|---|
   | 403 `AccessDenied` | "AWS refused the list of s3://my-billing/billing/ccd-focus/ (403)." | "Give this identity the read policy. Select Show the policy, then apply it." |
   | 404 `NoSuchBucket` | "The bucket my-billing does not exist." | "Check the name of the bucket." |
   | 301, or 400 `AuthorizationHeaderMalformed`, with the header `x-amz-bucket-region` | "The bucket my-billing is in eu-west-1." | "Change the region to eu-west-1." |
   | `InvalidAccessKeyId` or `SignatureDoesNotMatch` | "AWS refused the access key." | "Check the access key ID and the secret access key." |

4. **Export.** With no manifest, the warning is "No export files yet. AWS writes the first files up to 24 hours after you create the export." Thus the connection is ready, and its fetches give "No new data." until the files arrive. Else `GetObject` reads the newest manifest. Success: "Found a FOCUS export with 4 months: July 2026 to October 2026."
5. **Format.** A legacy report with `ZIP` gives "The Cost and Usage Report uses ZIP files." The Parquet form for Athena gives "The Cost and Usage Report uses the Parquet form for Athena." Both have the fix "Create a FOCUS export. Select How to create the export, then do the steps." Unknown columns give "The files are not a FOCUS export or a Cost and Usage Report." with the same fix. A CUR 2.0 export or a legacy report gives the warning "This export has no effective cost, so purchases are not spread." with the fix "Create a FOCUS export to get the effective cost."
6. **Same export.** Another billing connection can have the same bucket and export path. The warning is then "Another connection reads the same export: AWS billing." The fix is "Delete one of the two connections."

**Errors.** The texts of section 5.9.3 apply, with the host of the bucket. Examples are "Nothing answers at my-billing.s3.us-east-1.amazonaws.com." and "AWS had an error (503)." with the fix "Try again later." A 403 in a fetch gives the text and the fix of test step 3. The billing and quick-start connectors of all three cloud providers use the same fixes for the network. "Nothing answers" has the fix "Check the network of this computer. Then test again." A certificate that is not trusted has the fix "Check the network of this computer. A proxy or a firewall can change the certificate."

#### 5.12.6 Azure billing export

| Field | Default | Rules |
|---|---|---|
| `account` | Empty | The name of the storage account: 3 to 24 lowercase letters and digits. |
| `container` | Empty | The name of the container: 3 to 63 lowercase letters, digits, and hyphens. |
| `folder` | Empty | The directory of the export in the container, with no slash at the start or the end. It can be empty. No part between two slashes can be empty, `.`, or `..`. |
| `export` | Empty | The name of the export in Cost Management. It has no slash, and it is not `.` or `..`. |
| `auth` | `azure_cli` | `azure_cli` or `sas` (section 5.12.4). |
| Secret | None | The SAS token. |
| `history_months` | 3 | 0 to 36 (section 5.12.2). |

The folder path is empty when `folder` is empty, else `<folder>/`. The export path is `<folder path><export>/`. The host is `https://<account>.blob.core.windows.net`. The connector supports only the global Azure cloud. The `target` is the account, the container, and the export path, for example "ccdbilling/exports/billing/focus-daily". Each request has the header `x-ms-version: 2023-11-03`. With `sas`, the connector adds the SAS token to the query of each request. With `azure_cli`, it sends `Authorization: Bearer <token>`.

**Layout.** An export writes each run to `<export path><YYYYMMDD-YYYYMMDD>/<run ID>/`. The run folder holds the data files and `manifest.json`.

1. List Blobs on the prefix `<export path>` reads pages of up to 5,000 blobs with the marker. The connector keeps each blob of the form above whose name ends with `/manifest.json`.
2. The date folder gives the month. Its first date must be the first day of a month. Its last date must be the last day of that month. For the current month, the last date can be earlier. The connector ignores other date folders, because they hold only part of a month.
3. The connector reads these fields of each manifest: `exportConfig.type`, `exportConfig.resourceId`, `runInfo.submittedTime`, `deliveryConfig.fileFormat`, and `blobs` with `blobName` and `byteCount`.
4. It keeps only the manifests with the `exportConfig.type` `FocusCost`.
5. For each month, the newest of these manifests wins. The newest manifest has the latest `runInfo.submittedTime`. For an equal time, the latest `Last-Modified` wins.
6. Each blob of the manifest must be under the export path, in the list, and of the listed size.

**Scope.** `exportConfig.resourceId` is the ID of the export itself, for example `/providers/Microsoft.Billing/billingAccounts/1234567/providers/Microsoft.CostManagement/exports/focus-daily`. The scope of the export is this ID without the end `/providers/Microsoft.CostManagement/exports/<name>`.

**Read of a month.** Get Blob reads each data file into `<Dir>/2026-09/`. After the last file, List Blobs with the manifest name as the prefix gives the current ETag. A changed ETag or a data file that Get Blob does not find (404) drops the month, with the note of section 5.12.3.

**Late charges.** In a Microsoft Customer Agreement, the export of a month can have late charges with the `BillingPeriodStart` of the next month. The period check of section 5.12.2 then fails the fetch of that month with its text and fix.

**Test.**

1. **Fields.** An empty `account` gives "Add the storage account." An empty `container` gives "Add the container." An empty `export` gives "Add the name of the export."
2. **Azure CLI.** No `az` command in `PATH` gives "The tool cannot find the az command in PATH." with the fix "Add the folder of az to PATH in the cron job, or use a SAS token." A failed command gives "The Azure CLI did not give a token." with the fix "Run az login. Then test again."
3. **SAS token.** No secret gives "Add the SAS token." These problems give a failure:
   - `sp` has other letters than `r` and `l`: "The SAS token permits more than read and list." The fix is "Make a SAS token with only the permissions Read and List."
   - `sr` is not `c`, and the token is not an account SAS with `b` in `ss`: "The SAS token is not for a container." The fix is "Make a SAS token for the container exports."
   - `se` is in the past: "The SAS token expired on Oct 1, 2026." The fix is "Make a new SAS token, then store it."
   - A parameter that is not a SAS parameter, or a repeated parameter: the text of section 5.12.4, rule 7. A token from before that rule can have one.
   - A SAS URL for another storage account: "The SAS URL is for another storage account." The fix is "Make a SAS token for the storage account ccdbilling."

   An `se` in the next 2 days gives the warning "The SAS token expires on Nov 16, 2026." with the fix "Make a new SAS token before that date, or use the Azure CLI sign-in."
4. **Container.** List Blobs on the export path with `maxresults=1`. Success: "Connected to the container exports in the storage account ccdbilling." These answers give a failure:

   | Answer | Text | Fix |
   |---|---|---|
   | 403 | "Azure refused the list of the container exports (403)." | With `azure_cli`: "Give your account the role Storage Blob Data Reader on the container. Select Show the policy, then give the role." With `sas`: "Make a SAS token for this container with the permissions Read and List." |
   | 404 `ContainerNotFound` | "The container exports does not exist in ccdbilling." | "Check the name of the container." |
   | The host name does not resolve | "The storage account ccdbilling does not exist." | "Check the name of the storage account." |

   With no network, the DNS can also say that the host does not exist. Thus the connector then resolves `management.azure.com`. When this name also does not resolve, the text is "Nothing answers at ccdbilling.blob.core.windows.net." with the network fix of section 5.12.5.

5. **Export.** With no manifest, the warning is "No export files yet. Azure writes the first files after the first run of the export." Success: "Found a FOCUS export with 2 months: October 2026 to November 2026." Manifests of other types only give "The export focus-daily is not a FOCUS export." with the fix "Create an export with the template Cost and usage (FOCUS)."
6. **Scope.** A scope that is not a billing account or a billing profile gives a warning. An example is "The export focus-daily has the scope of a subscription. Its months replace the months of the full billing account." The fix is "Create the export at the scope of the billing account or the billing profile."
7. **Same export.** The warning of section 5.12.5, test step 6, for the same account, container, and export path.

#### 5.12.7 Google Cloud billing export

| Field | Default | Rules |
|---|---|---|
| `table` | Empty | The full table ID: `<project>.<dataset>.<table>`, with no backticks, for example `billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9`. The project must match `^[a-z][a-z0-9-]{4,28}[a-z0-9]$`. The dataset and the table must match `^[A-Za-z0-9_]{1,1024}$`. Another form gives "The table must have the form project.dataset.table." The tool does not support projects with a domain, for example `example.com:billing`. |
| `auth` | `adc` | `adc` or `key` (section 5.12.4). |
| Secret | None | The JSON key of the service account. |
| `query_limit_gb` | 100 | A whole number from 1 to 10,000. The help is "BigQuery stops a query that would read more. The tool reads one month with one query." |
| `history_months` | 3 | 0 to 36 (section 5.12.2). |

The `target` is short, and the part that tells two tables apart comes first, because the UI cuts a long target at the end. For a table of the billing export, it is "BigQuery, billing account 01A2B3-C4D5E6-F7A8B9, detailed export", or "standard export" for the table `gcp_billing_export_v1_<ID>`. For another table, it is "BigQuery table costs in billing-admin.billing_export". The field `table` keeps the full table ID. The queries run in the project of the table, in the location of the table.

**Requests.** The host is `bigquery.googleapis.com`. `<p>`, `<d>`, and `<t>` are the parts of `table`.

1. `GET /bigquery/v2/projects/<p>/datasets/<d>/tables/<t>` gives the schema, the location, and `timePartitioning`. The partition column is `timePartitioning.field`. Without this field, it is `_PARTITIONTIME`.
2. The change query gives the row count and the newest `export_time` of each invoice month. `@month_start` is a DATE: the first day of the oldest watched month in UTC. A row can arrive before its invoice month starts, for example usage of the last days of the previous month. Thus the filter starts one month earlier. For a partition column of the type TIMESTAMP, for example `_PARTITIONTIME`, the filter is `<partition column> >= TIMESTAMP(DATE_SUB(@month_start, INTERVAL 1 MONTH))`. For a column of the type DATE, it is `<partition column> >= DATE_SUB(@month_start, INTERVAL 1 MONTH)`. BigQuery does not compare a TIMESTAMP with a DATE.

   ```sql
   SELECT invoice.month AS month, COUNT(*) AS row_count, UNIX_MICROS(MAX(export_time)) AS last_export
   FROM `<p>.<d>.<t>`
   WHERE _PARTITIONTIME >= TIMESTAMP(DATE_SUB(@month_start, INTERVAL 1 MONTH))
   GROUP BY month
   ```

3. The month query reads one changed month. It filters on `invoice.month = @month` and on the partition filter of the change query. Here `@month_start` is the first day of that month. It also stops before the second month after that month, for example `_PARTITIONTIME < TIMESTAMP(DATE_ADD(@month_start, INTERVAL 2 MONTH))`. Google closes the invoice of a month in the first days of the next month. Thus a later partition has no rows of that invoice month. Without this limit, the query of an old month would read all partitions up to the current day. It gives one row for each table row, and one credit row for each item of `credits` (`UNION ALL` over `UNNEST(credits)`). It ends with `ORDER BY` all output columns, so the same rows give the same file.
4. Each query is `POST /bigquery/v2/projects/<p>/queries`. The body has only these fields:
   - `query`, `useLegacySql` (false), `parameterMode` (`NAMED`), and `queryParameters`.
   - `location`, `maxResults` (10000), `timeoutMs` (20000), `requestId`, and `dryRun`. `timeoutMs` is lower than the time limit of 30 seconds of a request. Thus BigQuery answers before the client stops the request.
   - `maximumBytesBilled`: `query_limit_gb` × 10^9, as text.

    `requestId` is a new UUID for each query. Thus a retry of the request runs no second query.
5. When `jobComplete` is false, or the answer has a `pageToken`, the connector sends `GET /bigquery/v2/projects/<p>/queries/<job ID>` with `location`, `pageToken`, `maxResults`, and `timeoutMs`.
6. The test runs the month query of the oldest watched month with `dryRun: true`. With the partition limits of request 3, no month query reads more partitions. A dry run is free and gives `totalBytesProcessed`.

**Columns of the month query.** The connector writes the rows as a gzip CSV file in the generic billing format.

| Column | Value |
|---|---|
| `ChargePeriodStart`, `ChargePeriodEnd` | `FORMAT_TIMESTAMP('%Y-%m-%dT%H:%M:%E6SZ', usage_start_time, 'UTC')`, and the same for `usage_end_time`. |
| `BilledCost` | `cost`. A credit row: the `amount` of the credit. |
| `BillingCurrency` | `currency` |
| `ServiceName` | `service.description` |
| `ProviderName` | `Google Cloud` |
| `BillingAccountId` | `billing_account_id` |
| `SubAccountId` | `project.id`. Empty for a charge with no project, for example tax. |
| `ResourceId` | `resource.name` in the detailed export. Empty in the standard export. |
| `RegionId` | `location.region` |
| `SkuId` | `sku.id` |
| `ConsumedQuantity`, `ConsumedUnit` | `usage.amount` and `usage.unit`. Empty for a credit row. |
| `ChargeCategory` | `usage` for the `cost_type` `regular`, `tax` for `tax`, and `adjustment` for the other types. A credit row: `credit`. |
| `BillingPeriodStart` | The first day of `invoice.month` as a plain date: `FORMAT_DATE('%Y-%m-%d', PARSE_DATE('%Y%m', invoice.month))`. |
| `Tags` | `TO_JSON_STRING(JSON_OBJECT(ARRAY(SELECT key FROM UNNEST(labels) WITH OFFSET o ORDER BY o), ARRAY(SELECT value FROM UNNEST(labels) WITH OFFSET o ORDER BY o)))`. `WITH OFFSET` and `ORDER BY` keep the keys and the values in the same order. |

The table stores amounts as FLOAT64. The query casts each amount to NUMERIC and then to text. Thus the text has 9 decimal places at most and no exponent. The Google Cloud profile for user files reads no credits (section 5.1.3). Thus the totals of a connection include credits, and the totals of the same file do not.

**Test.**

1. **Fields.** An empty `table` gives "Add the table of the billing export."
2. **Sign-in.** With `adc` and no file, the text is "No Google sign-in on this computer." The fix is "Run gcloud auth application-default login. Then test again." With `key` and no secret, the text is "Add the service account key." A refused token gives "Google refused the sign-in." For `adc`, the fix is "Run gcloud auth application-default login again." For `key`, the fix is "Make a new key for the service account, then store it." The oauth2 library gives a network error of the token request as text only. Thus the connector keeps the last error of its token transport. A network error then gives "Nothing answers at oauth2.googleapis.com." with the network fix of section 5.12.5, not a text about the credentials.
3. **Table.** `tables.get`. Success: "Connected to the table billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9 in the location US." A 404 gives "The table does not exist, or this account cannot see it." A 403 gives "Google refused access to the table (403)." Both have the fix "Give this account the role BigQuery Data Viewer on the dataset."
4. **Schema.** The table must have these columns: `billing_account_id`, `service`, `sku`, `usage_start_time`, `usage_end_time`, `project`, and `labels`. It must also have `location`, `cost`, `currency`, `usage`, `credits`, `invoice`, `cost_type`, and `export_time`. Else the text is "The table is not a Cloud Billing export." The fix is "Use the table that the billing export makes, for example gcp_billing_export_resource_v1_<ID>." A table with no `resource` column is the standard export. It gives the warning "This is the standard export. It has no resource IDs, so resource rules cannot run." The fix is "Use the detailed export."
5. **Query.** The dry run. Success: "One month reads about 2.4 GB." A 403 gives "This account cannot run queries in the project billing-admin (403)." with the fix "Give this account the role BigQuery Job User on the project billing-admin." A size above the limit gives "One month reads about 140 GB. The query limit is 100 GB." with the fix "Increase the query limit, or use the standard export."
6. **Same table.** The warning of section 5.12.5, test step 6, for the same table: "Another connection reads the same table: Google Cloud billing."

**Errors.** In a fetch, a status 400 with the reason `bytesBilledLimitExceeded` gives "The query of September 2026 reads more than 100 GB." with the fix "Increase the query limit in Settings." A 400 with another reason, or with no reason, gives "BigQuery refused the query of September 2026 (400)." with the fix "Report this problem." An error never shows the SQL text or the error message of BigQuery, because these can contain table data.

#### 5.12.8 Operation guards

| Connector | Guard | Allowed operations |
|---|---|---|
| AWS | A middleware in the `Initialize` step of the S3 client, and an `http.RoundTripper` on its HTTP client | `ListObjectsV2` and `GetObject` on the bucket and under the export path |
| Azure | An `http.RoundTripper` | `GET /<container>?restype=container&comp=list`, `GET /<container>/<export path><blob>` |
| BigQuery | An `http.RoundTripper` | `GET /bigquery/v2/projects/<p>/datasets/<d>/tables/<t>`, `POST /bigquery/v2/projects/<p>/queries` with a fixed query text, `GET /bigquery/v2/projects/<p>/queries/<job ID>` |
| BigQuery sign-in | An `http.RoundTripper` on the HTTP client of the token source | `POST /token` on `oauth2.googleapis.com` |

`AllowedOperations()` of the AWS connector gives the names of the SDK operations as the path, for example `{GET, ListObjectsV2}`. The rules 1, 3, 6, and 7 of section 5.9.5 apply to each guard.

**AWS.**

1. The middleware goes in the `Initialize` step with `middleware.After`. It runs before the SDK signs or sends the request.
2. It uses a type switch on `in.Parameters`. It permits only `*s3.ListObjectsV2Input` and `*s3.GetObjectInput`. It blocks each other type, also a request with an empty operation name.
3. The `Bucket` of the input must be the field `bucket`. The `Prefix` of `ListObjectsV2` and the `Key` of `GetObject` must start with the export path. A `GetObject` must have `IfMatch`.
4. The transport permits only GET. The host must be `<bucket>.s3.<region>.amazonaws.com`. For a bucket name with a dot, the connector sets the path style (section 5.12.5). Then the host is `s3.<region>.amazonaws.com` and the path starts with `/<bucket>/`. Rule 1 of section 5.9.5 applies to the full path, also to the bucket part. It applies to the decoded form and to the escaped form. Thus no `.` or `..` part leaves the computer.
5. The SDK credential providers send their own requests to the AWS sign-in services: STS, SSO, and SSO OIDC. They use the HTTP client of the config, not the guarded client. The connector gives the config a client that ignores the proxy environment variables (section 5.12.4, rule 10). The clients of these services ignore the endpoint settings, the same as the S3 client. Examples are `endpoint_url` in the shared config, `AWS_ENDPOINT_URL`, and `AWS_ENDPOINT_URL_STS`. The same applies to `AWS_ENDPOINT_URL_SSO` and `AWS_ENDPOINT_URL_SSO_OIDC`. The region alone gives their AWS address. These requests only get or refresh credentials. The S3 client is the only client that reads data.

**Azure.**

1. The transport permits only GET on the host `<account>.blob.core.windows.net`.
2. A request on the container path must have `restype=container` and `comp=list`. Its other parameters can be `prefix`, `marker`, and `maxresults`. With `sas`, they can also be the parameter names of the stored token, and only these names.
3. A request on a blob path must start with `/<container>/<export path>` and must not have the parameter `comp`.
4. A log entry never has the query, because the query holds the SAS token.

**BigQuery.**

1. The host is `bigquery.googleapis.com`.
2. The body of a POST has at most 64 KB. The guard reads the JSON body. It then gives the body unchanged to the next transport.
3. The body has only the fields of request rule 4 of section 5.12.7. The guard decodes the body into the request type of the connector, with no unknown field, and encodes it again. The result must be equal to the body, byte for byte. Thus another field, a duplicate key, or another order of the keys blocks the request.
4. `query` must equal one of the two query texts of the connector. The connector makes these texts from the table ID only. All other values go in `queryParameters`. Thus no other SQL can pass, also no DML or DDL.
5. `useLegacySql` must be false. `maximumBytesBilled` must be present and at most the query limit.
6. The token transport permits only `POST /token` on `oauth2.googleapis.com`.

The roles of section 5.12.10 also stop writes. BigQuery Data Viewer gives no write permission on the dataset. Thus a query cannot write, also with a defect in the guard.

**Write-call scan.** Section 10.1, item 5 adds these rules:

- The rule "only GET" of the M6 packages also applies to `awsexport`, `azureexport`, and `billing`.
- In `bigquery`, the rule "only GET" applies with one exception: one `http.MethodPost` in the function `postQuery`. The string literals of the package must not contain these SQL words in capitals: `INSERT`, `UPDATE`, `DELETE`, `MERGE`, `CREATE`, `DROP`. The same applies to `ALTER`, `TRUNCATE`, `GRANT`, `REVOKE`, `CALL`, and `EXPORT`.
- In `awsexport`, the scan fails on a method call with these name prefixes: `Put`, `Delete`, `Copy`, `Create`, `Upload`. The same applies to `Restore`, `Abort`, `Complete`, `Write`, and `Select`. An import of `github.com/aws/aws-sdk-go-v2/feature/s3/manager` also fails.

#### 5.12.9 Setup helper

A change to the cloud account is a write action. Thus the tool never creates the export or the access. The setup helper writes the steps and the policy texts for the fields of a connection. The user does the steps with their own permissions. The helper reads no cloud system and writes nothing in it.

- **UI.** The panel of a billing connection has the section "How to create the export", closed at first. It shows the steps for the current values of the fields. A step with a command or a policy has "Copy". An empty field shows as a placeholder in capitals, for example `BUCKET`.
- **API.** `POST /connectors/{id}/setup` takes `config` and returns `steps` and `files` (section 8.2).
- **CLI.** `ccd connections setup NAME [--out DIR]` prints the steps (section 9). With `--out`, it writes `steps.md` and the files of the connector into the folder. It never replaces a file.

The steps use the values of the fields. The examples below use the values of section 13.5.10.

**AWS steps.** The file is `aws-read-policy.json` (section 5.12.10).

1. "Sign in to the management account of your AWS organization. Only an export in this account has the cost of all accounts."
2. "Open Billing and Cost Management, then Data Exports. Select Create export."
3. "Select the export type Standard data export. Type the export name ccd-focus. A new export name can have only letters, digits, - and _, up to 128 characters."
4. "Select the table FOCUS 1.2 with AWS columns."
5. "Select the file versioning Overwrite existing data export file and the file format Parquet."
6. "Select the S3 bucket my-billing in us-east-1, and type the S3 path prefix billing. If the console asks to change the bucket policy, accept. AWS needs this policy to write the files."
7. "Select Create. AWS writes the first files in up to 24 hours."
8. "Give the identity of the tool the read policy in aws-read-policy.json. For an IAM user, use this command:" The step has the command `aws iam put-user-policy --user-name USER --policy-name ccd-billing-read --policy-document file://aws-read-policy.json` in "Copy" only.
9. "Test the connection."

**Azure steps.**

1. "Open Cost Management in the Azure portal, at the scope of your billing account. Select Exports, then Create."
2. "Select the template Cost and usage (FOCUS) and the frequency Daily export of month-to-date costs. Type the export name focus-daily."
3. "Select the storage account ccdbilling, the container exports, and the directory billing."
4. "Select the format Parquet with Snappy compression, and select Overwrite data. Select Create, then Run now."
5. "For each earlier month that you want, open the export, select Export selected dates, and select the month." Azure accepts up to 13 earlier months.
6. With `azure_cli`: "Give your account the role Storage Blob Data Reader on the container. Use this command:" The step has the command `az role assignment create --assignee USER --role "Storage Blob Data Reader" --scope /subscriptions/SUBSCRIPTION/resourceGroups/GROUP/providers/Microsoft.Storage/storageAccounts/ccdbilling/blobServices/default/containers/exports` in "Copy" only.
7. With `sas`: "Make a user delegation SAS token for the container with only Read and List. The token is valid for at most 7 days. For a longer time, use the Azure CLI sign-in. Use this command, then store the token as the secret:" The step has the command `az storage container generate-sas --account-name ccdbilling --name exports --permissions rl --https-only --expiry 2026-11-21 --as-user --auth-mode login --output tsv` in "Copy" only. The expiry is 7 days after the current day.
8. "Test the connection."

**Google Cloud steps.**

1. "Make a BigQuery dataset for the export with this command:" The step has the command `bq mk --dataset --location=US billing-admin:billing_export` in "Copy" only. Each command of these steps is in "Copy" only.
2. "Open Billing in the Google Cloud console and select the billing account. Select Billing export, then BigQuery export."
3. "Under Detailed usage cost, select Enable detailed usage cost export. Select the project billing-admin and the dataset billing_export. Select Save."
4. "Google Cloud makes the table gcp_billing_export_resource_v1_<billing account ID>. Set Table (table) to its full name."
5. "Give the account of the tool the role BigQuery Job User on the project with this command:" The command is `gcloud projects add-iam-policy-binding billing-admin --member=user:EMAIL --role=roles/bigquery.jobUser`. With `key`, the member is `serviceAccount:EMAIL`.
6. "Give the account the role BigQuery Data Viewer on the dataset. In BigQuery, open billing_export and select Sharing, then Permissions."
7. With `adc`: "Sign in on this computer with this command:" The command is `gcloud auth application-default login`. With `key`: "Make a key for the service account, then store it as the secret."
8. "With the location US or EU, the table also gets the previous month, in up to 5 days. Import older months as files."
9. "Test the connection."

#### 5.12.10 Permission policies

Section 5.9.11 adds these files to `docs/permissions/`:

| File | Content |
|---|---|
| `aws-export.md` | The two S3 operations and their IAM actions. Why the policy has no `s3:PutObject`, no `s3:DeleteObject`, and no Cost Explorer action. A bucket with a customer KMS key also needs `kms:Decrypt` on that key. The steps of the setup helper. |
| `aws-export.json` | The IAM policy below, with the placeholders `BUCKET` and `EXPORT_PATH`. |
| `azure-export.md` | The role Storage Blob Data Reader on the container, or a user delegation SAS token with only Read and List. Why the tool does not accept the account key: the key gives write access to the full storage account. Why a SAS without `--as-user --auth-mode login` is not good. The account key signs it, so the user needs the permission to list the keys. It fails when shared key access is off. Only a new account key stops it. |
| `bigquery.md` | The role BigQuery Data Viewer on the dataset and the role BigQuery Job User on the project. The two fixed queries and the query limit. Why the account needs no BigQuery Data Editor role. |

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ListTheExport",
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::BUCKET",
      "Condition": { "StringLike": { "s3:prefix": "EXPORT_PATH*" } }
    },
    {
      "Sid": "ReadTheExport",
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": "arn:aws:s3:::BUCKET/EXPORT_PATH*"
    }
  ]
}
```

`EXPORT_PATH` is the export path with a slash at the end, for example `billing/ccd-focus/`. The setup helper puts in the values of the connection. It writes them as JSON text. It writes the characters `*`, `?`, and `$` as `${*}`, `${?}`, and `${$}`. Thus IAM reads them as plain characters, not as wildcards or variables. A test reads `aws-export.json` and compares its actions with `AllowedOperations()`. `ListObjectsV2` needs `s3:ListBucket`, and `GetObject` needs `s3:GetObject`.

#### 5.12.11 Quick start from cost APIs

An export gives its first files up to 24 hours after the user creates it, and it often has no earlier months. The cost APIs of AWS and Azure give daily totals at once, with no export. A quick-start connection reads these totals. It fills the months that no export and no user file has yet. An export of the same account then replaces the totals month by month.

| Connector | Name in the UI | What it reads | Client |
|---|---|---|---|
| `aws_cost_api` | AWS cost totals | `GetCostAndUsage` of the AWS Cost Explorer API: daily totals by service and by account | AWS SDK for Go v2: the modules `config` and `service/costexplorer` |
| `azure_cost_api` | Azure cost totals | The Cost Management Query API at a billing scope: daily totals by service and by subscription | `net/http` |

The descriptions in the UI are "Daily totals from Cost Explorer, with no export" and "Daily totals from Cost Management, with no export". The UI shows the label "Quick start" next to them (section 13.5.10).

**Google Cloud.** A quick start for Google Cloud is not possible. Google Cloud has no API that gives spend outside the BigQuery export. The Cloud Billing API gives billing accounts, the billing state of projects, and the price catalog. The Budget API gives budgets and their limits, not the spend. Budget alerts through Pub/Sub give one month-to-date amount for each budget, from estimated data, not daily totals by service. The cost reports exist only in the console. Thus the Google Cloud billing export of section 5.12.7 is the only source of Google Cloud cost.

**Words.** A quick-start connection is a connection of section 5.9. It is not a billing connection: the rules of sections 5.12.2 and 5.12.3 for billing connections apply to it only where this section says so. The UI calls it a quick start.

**Data of a quick start.**

A quick-start connection writes one gzip CSV file in the generic billing format for each month. The import uses the profile Generic FOCUS and the time zone UTC. The rows have no resource ID, no SKU, and no region.

| Column | AWS | Azure |
|---|---|---|
| `ChargePeriodStart`, `ChargePeriodEnd` | The `TimePeriod` of the result: one UTC day | `UsageDate` and the next day |
| `BilledCost` | `UnblendedCost` | The amount of the query of the type `ActualCost` |
| `EffectiveCost` | `AmortizedCost` | The amount of the query of the type `AmortizedCost` |
| `BillingCurrency` | The `Unit` of the metric, for example `USD` | `Currency` |
| `ServiceName` | The group key `SERVICE` | The group key `ServiceName` |
| `SubAccountId` | The group key `LINKED_ACCOUNT` | The group key `SubscriptionId` |
| `ProviderName` | `AWS` | `Microsoft` |
| `BillingAccountId` | The field `payer_account_id` | The last ID of the field `scope`: the billing profile (MCA) or the enrollment (EA) |
| `ChargeCategory` | `tax` for the service `Tax`, `credit` for a negative amount, else `usage` | `credit` for a negative amount, else `usage` |
| `BillingPeriodStart` | The first day of the calendar month of the day | The same |
| `x_CostKind` | `actual` | `actual` |

- The amounts are actual amounts from the bill, so the cost kind is `actual`. A new cost kind would split the totals of one account in the UI. The source partition keeps the totals and the line items apart (see "Partitions" below).
- The connector reads each amount as text and adds nothing. It decodes JSON with `json.Decoder.UseNumber` and keeps the digits. A number with an exponent becomes a plain decimal text with `apd.Decimal`.
- For Azure, the connector joins the rows of the two query types. The join keys are the day, the service, and the subscription. A row that one type does not have gets 0 for that amount.
- The connector sorts the rows of a file by day, account, and service. Thus the same totals give the same bytes, and the fingerprint of section 5.12.3 finds them.

**Use in the rules.** The rows have no resource ID. Thus the optimization rules and resource-level findings cannot use them, and their notes say so (section 5.4.3). The anomaly rules of section 5.4.2 use the daily rollup. The quick-start totals give the same daily account totals as the line items. Service names can differ, so service rules do not compare totals with line items. The origin kind of section 5.4.2 enforces this. Thus the user gets findings on the first day, and no false finding at the change to an export.

**Partitions.**

A quick start uses the source partitions of section 5.1.7: the cloud provider, the billing account, and the billing month. The `BillingAccountId` of the quick start must equal the value of the export of the same account (section 5.12.2). The test fails when it does not (see "Test" below). These rules make sure that each month has the totals or the line items, never both:

1. **An export replaces the totals.** A billing connection imports a month with `replace_all` (section 5.12.2). Its import thus supersedes the totals of that partition. The note says "The fetch replaced September 2026 of the quick start AWS cost totals."
2. **A user file replaces the totals.** Validation counts each partition of a quick start as a conflict partition. The commit replaces it with each choice, also with "Skip", and asks no question. The validation summary says "September 2026 replaces the totals of the quick start AWS cost totals."
3. **A quick start never replaces other data.** Before its requests, the fetch examines each month that it would read. A month whose partition has an active record from another import is held. The quick start skips a held month and sends no request for it. Another import is a user file, an import of a billing connection, or an import of another quick start. The note says "The quick start skips September 2026, because the connection AWS billing has it."
4. **The end of a quick start.** When other imports hold each month of the fetch, it sends no request. It succeeds with "No new data." When all watched months are held, the note is "Other imports have all watched months. This quick start sends no requests. You can delete it." Else the note names the watched months that only the quick start has, for example "Other imports have the months that this quick start reads now, so it sends no requests. It keeps the totals of August 2026." The deletion of the quick start keeps its imports, so the months that only it has stay.

The import of a quick-start month uses `replace_all`, the version cleanup, and the deletion rules of section 5.12.2. A deletion of an export import makes the totals of the quick start active again.

**Months and fetch.**

- `history_months` is a whole number from 0 to 12. The default is 3. Cost Explorer gives 13 months before the current month. The cap of 12 is safe for both APIs.
- The first fetch reads each watched month that is not held.
- On the first UTC day of a month, the fetch does not read the current month. The end of a period is exclusive, so the period would be empty.
- Each later fetch reads the current month and the month before it, if they are not held. The providers change these months until the invoice is final. The fetch does not read older months again, because each read of AWS has a cost.
- A later fetch also reads each watched month that is not held and that is not in the state. For example, the request limit stopped the earlier fetch before that month. Thus "The fetch continues at the next run." is true for a quick start.
- The fetch compares the fingerprint of the file of a month with the state, as in section 5.12.3. The same totals give "No new data."
- A month that is not held and that has no totals gives no file. The note is "Cost Explorer has no totals for August 2026." or "Cost Management has no totals for August 2026." Thus "No new data." has a reason.
- The default interval is 24 hours. The settle window applies, so the newest 2 days of the totals are provisional.
- `fetched_to`, the `fetch_run` period, the rows, the analysis run, and the cancel follow section 5.12.3.

**Limits and cost.**

- One fetch sends at most 20 requests to the API. A page of a result counts as a request. For AWS, each retry also counts, because AWS bills each one.
- The fetch reads the oldest month first. When the limit ends during a month, the fetch drops that month and imports the months that it read. The note is "The fetch continues at the next run."
- When the first month alone needs more than 20 requests, the fetch fails with "One month needs more than 20 requests." The fix is "Report this problem."
- AWS bills each Cost Explorer request, about 0.01 USD. Each AWS fetch thus gives the note "The fetch sent 3 requests to Cost Explorer. AWS bills about 0.01 USD for each request." The note counts only the requests that got a response, with each status. A request that stops before a response, for example on a DNS or a connection error, does not reach AWS. A first fetch with 3 months sends about 4 to 8 requests. A daily fetch sends about 2 to 4 requests, so a month of daily fetches costs about 1 USD.
- Cost Explorer limits the requests of an account. The error `LimitExceededException` (400) makes the connector try again after 1 second and after 4 seconds. After the last try, the fetch fails with "Cost Explorer limits the requests now." The fix is "Fetch again in one hour."
- The Azure Query API has no charge, but it limits the queries of each scope. A 429 answer makes the connector wait. The wait is the longest time of the headers `x-ms-ratelimit-microsoft.costmanagement-qpu-retry-after`, `x-ms-ratelimit-microsoft.costmanagement-entity-retry-after`, `x-ms-ratelimit-microsoft.costmanagement-tenant-retry-after`, and `Retry-After`. It waits at most 60 seconds and tries at most 3 times. After the last try, the fetch fails with "Azure limits the cost queries of this scope." The fix is "Fetch again in one hour."

**AWS cost totals.**

| Field | Default | Rules |
|---|---|---|
| `payer_account_id` | Empty | The ID of the management account: 12 digits. The label is "Management account". The help is "The ID of the management account of your AWS organization, for example 111122223333." A save accepts an empty value. The test then fails and names the field. Another value gives "The management account must be an AWS account ID of 12 digits." |
| `auth`, `profile`, `access_key_id`, secret | As in section 5.12.5 | As in section 5.12.5. `profile` needs a server on `127.0.0.1` (section 5.12.4). |
| `history_months` | 3 | 0 to 12. |

The `target` is "Cost Explorer, account 111122223333". The endpoint is `https://ce.us-east-1.amazonaws.com`, the only endpoint of Cost Explorer outside China.

**Request.** Each request is `GetCostAndUsage` with this fixed shape. Only `TimePeriod` and `NextPageToken` change.

```json
{
  "TimePeriod": { "Start": "2026-09-01", "End": "2026-10-01" },
  "Granularity": "DAILY",
  "Metrics": ["UnblendedCost", "AmortizedCost"],
  "GroupBy": [
    { "Type": "DIMENSION", "Key": "SERVICE" },
    { "Type": "DIMENSION", "Key": "LINKED_ACCOUNT" }
  ]
}
```

- `TimePeriod` is one month. `End` is exclusive. For the current month, `End` is the current UTC day.
- The connector reads `ResultsByTime`: for each day, the `Groups` with their `Keys` and `Metrics`. A `NextPageToken` gives the next page. A day with `Estimated: true` can still change. The settle window and the next fetch handle it.
- The API gives the cost of all accounts only in the management account. In another account, it gives the cost of that account only.

**Test.**

1. **Fields.** An empty `payer_account_id` gives "Add the ID of the management account." The sign-in checks of section 5.12.5, test step 2, apply.
2. **Request.** One request for the last full UTC day. Success: "Connected to Cost Explorer. This test request costs about 0.01 USD." A 403 gives "AWS refused the cost request (403)." with the fix "Give this identity the policy of this connection. Select Show the policy, then apply it." The error `DataUnavailableException` gives the warning "Cost Explorer has no data yet." with the fix "Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data."
3. **Same account.** A billing connection of the provider AWS with data of another billing account gives a failure. An example is "The export AWS billing has the account 111122223333, and this quick start has 222233334444." The fix names the account, for example "Use 111122223333, the account of the export AWS billing."

The test does not repeat the request, so each test costs one request.

**Azure cost totals.**

| Field | Default | Rules |
|---|---|---|
| `scope` | Empty | A billing scope: `/providers/Microsoft.Billing/billingAccounts/<ID>`, or the same with `/billingProfiles/<ID>` at the end. For a Microsoft Customer Agreement (MCA), the scope must be a billing profile. For an Enterprise Agreement (EA), it must be the billing account, the enrollment. An MCA billing account ID has a colon, for example `1a2b...:3c4d..._2019-05-31`. Thus an MCA billing account without a billing profile gives "For a Microsoft Customer Agreement, use the scope of a billing profile." Another form gives "The scope must be a billing account or a billing profile, for example /providers/Microsoft.Billing/billingAccounts/1234567." |
| `auth` | `azure_cli` | `azure_cli` only. It needs a server on `127.0.0.1` (section 5.12.4). |
| `history_months` | 3 | 0 to 12. |

The `target` is short, because the UI cuts a long target at the end. It is "Cost Management, billing profile AB12-CD34-EF5-GH6", or "Cost Management, billing account 1234567" for an EA scope. The field `scope` keeps the full scope. The token comes from `az account get-access-token --resource https://management.azure.com/ --output json` (section 5.12.4, rule 4).

**Why a billing scope only.** The partition needs the `BillingAccountId` of the FOCUS export. For an MCA, this is the billing profile ID. For an EA, it is the enrollment. A subscription scope gives neither. Its totals would thus stay next to the line items of the export and count two times.

**Why only the Azure CLI.** A service principal would need a client secret and a second token service. A quick start is for a first look on this computer, so the sign-in of the Azure CLI is enough. On a server that does not bind to `127.0.0.1`, the connector is not available.

**Request.** `POST https://management.azure.com<scope>/providers/Microsoft.CostManagement/query?api-version=2026-06-01`. The body has this fixed shape. Only `type`, `timePeriod`, and the aggregated column change. `type` is `ActualCost` or `AmortizedCost`, so each month needs two queries. The aggregated column is `Cost` for an MCA billing profile and `PreTaxCost` for an EA billing account.

```json
{
  "type": "ActualCost",
  "timeframe": "Custom",
  "timePeriod": { "from": "2026-09-01T00:00:00Z", "to": "2026-09-30T23:59:59Z" },
  "dataset": {
    "granularity": "Daily",
    "aggregation": { "totalCost": { "name": "Cost", "function": "Sum" } },
    "grouping": [
      { "type": "Dimension", "name": "ServiceName" },
      { "type": "Dimension", "name": "SubscriptionId" }
    ]
  }
}
```

- The answer has `properties.columns` and `properties.rows`. The connector finds each value by the name of its column, not by its place. The amount column has the name of the aggregated column. `Currency` is a separate column. The connector reads numbers as text.
- `UsageDate` is a number such as `20260901`.
- `properties.nextLink` gives the next page. The connector makes the next URL itself: the scope path, its own `api-version`, and only the `$skiptoken` value from `nextLink`. It sends the same body.

**Test.**

1. **Fields and sign-in.** An empty `scope` gives "Add the billing scope." The Azure CLI checks of section 5.12.6, test step 2, apply.
2. **Query.** One query of the type `ActualCost` for the last full UTC day. Success: "Connected to Cost Management for the billing account 1234567." A 401 or 403 gives "Azure refused the cost query (403)." with the fix "Give your account a reader role on this billing scope. Select Show the policy, then give the role of your agreement." A 429 gives the warning "Azure limits the cost queries of this scope now." with the fix "Test again in one hour."
3. **Same account.** An Azure billing connection with data of another `BillingAccountId` gives a failure. An example is "The export Azure billing has the billing account AB12-CD34-EF5-GH6, and this quick start has 1234567." The fix is "Use the scope of the export: the billing profile for an MCA, the enrollment for an EA."

**Guards.**

| Connector | Guard | Allowed operations |
|---|---|---|
| AWS cost totals | A middleware in the `Initialize` step of the Cost Explorer client, and an `http.RoundTripper` | `GetCostAndUsage` with the fixed shape |
| Azure cost totals | An `http.RoundTripper` | `POST <scope>/providers/Microsoft.CostManagement/query` with the fixed body |

**AWS.**

1. The middleware works as in section 5.12.8. Its type switch permits only `*costexplorer.GetCostAndUsageInput`. Thus it blocks the write operations of Cost Explorer, for example `CreateAnomalyMonitor` and `UpdateCostAllocationTagsStatus`.
2. The input must have the fixed `Granularity`, `Metrics`, and `GroupBy`. It must not have `Filter`. `TimePeriod` must be inside the watched months.
3. The transport permits only POST to the path `/` on `ce.us-east-1.amazonaws.com`. The header `X-Amz-Target` must be `AWSInsightsIndexService.GetCostAndUsage`.
4. The credential providers follow rule 5 of the AWS guard in section 5.12.8. The client settings of section 5.12.5 ("Client") also apply.

**Azure.**

1. The transport permits only POST on `management.azure.com`. The path must be the scope of the connection and `/providers/Microsoft.CostManagement/query`. Thus it blocks other POST operations, for example the run of an export.
2. The parameters must be `api-version=2026-06-01` and, on a next page, `$skiptoken`.
3. The body has at most 16 KB. Its JSON must equal the fixed shape. `type` is `ActualCost` or `AmortizedCost`. The aggregated column is the column of the scope. `timePeriod` is inside the watched months. Another field blocks the request.

**Write-call scan.** The packages are `awscostapi` and `azurecostapi`. In `awscostapi`, the scan fails on a method call with these name prefixes: `Create`, `Update`, `Delete`, `Start`, `Provide`. The same applies to `Tag` and `Untag`. In `azurecostapi`, the rule "only GET" applies with one exception: one `http.MethodPost` in the function `postQuery`.

**Setup helper and permissions.**

**AWS steps.** The file is `aws-cost-api-policy.json`.

1. "Sign in to the management account of your AWS organization. Its Cost Explorer has the cost of all accounts."
2. "Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data."
3. "Give the identity of the tool the policy in aws-cost-api-policy.json. For an IAM user, use this command:" The step has the command `aws iam put-user-policy --user-name USER --policy-name ccd-cost-read --policy-document file://aws-cost-api-policy.json` in "Copy" only.
4. "Set Management account (payer_account_id) to the ID of the management account."
5. "Test the connection. Each test request costs about 0.01 USD."

**Azure steps.**

1. "Find the ID of your billing account with this command:" The step has the command `az billing account list --output table` in "Copy" only.
2. "For a Microsoft Customer Agreement, also find the ID of the billing profile with this command:" The command is `az billing profile list --account-name ACCOUNT --output table`.
3. "Give your account a reader role on the billing scope. For a Microsoft Customer Agreement, use Billing profile reader on the billing profile. For an Enterprise Agreement, use Enterprise Administrator (read only)."
4. "Sign in on this computer with this command:" The command is `az login`.
5. "Test the connection."

**Policies.** `docs/permissions/` gets these files:

| File | Content |
|---|---|
| `aws-cost-api.json` | One statement: the action `ce:GetCostAndUsage` on the resource `*`. Cost Explorer has no resource-level permission. |
| `aws-cost-api.md` | The one operation, its cost of about 0.01 USD for each request, and the request limit. Why the policy has no other `ce:` action. |
| `azure-cost-api.md` | The billing reader roles of the steps above. Why the tool does not use a subscription scope. Why the role Cost Management Reader does not apply: it is a role for subscriptions, not for billing scopes. |

A test compares the actions of `aws-cost-api.json` with `AllowedOperations()`.

#### 5.12.12 Risks

- Cloud providers change the names, the layouts, and the manifests of their exports. The golden files of the fakes are in the documented shape of the current exports. Before implementation, compare each manifest field and each path form with the current provider documentation. Before the release, replace the golden manifests with manifests from real exports.
- AWS writes the first files of an export in up to 24 hours. Azure writes them after the first run. The test gives a warning, not a failure, so the schedule fetches the files when they arrive.
- BigQuery bills each query by the bytes that it reads. The query limit and the dry run of the test show and limit this cost.
- A CUR has no effective cost. The setup helper thus creates a FOCUS export.
- The service names differ between formats, for example `AmazonEC2` in CUR 2.0 and "Amazon Elastic Compute Cloud" in FOCUS. A change of the format thus splits the trend of a service.
- CUR 2.0 changes the tag keys in `resource_tags`, for example `user_cost_center`. A legacy report keeps the original keys, for example `user:Cost Center`. A change of the format can thus change the tag keys of a month.
- The BigQuery queries read partitions from one month before the invoice month. A row that arrives earlier would not count. Google does not document such a case.
- The Azure CLI gives a token of its default tenant. A storage account in another tenant needs `az login --tenant <tenant>`.
- The workspace keeps two versions of each month of a connection (section 5.12.2). The disk use of the archive is thus up to two times the size of the export.
- A quick start and an export must use the same billing account ID for the same account. The test of the quick start fails when they do not (section 5.12.11). The form of the Azure ID comes from a golden FOCUS file. Compare it with a real export before the release.
- The service names of the cost APIs differ from the names of the exports. The origin kind of section 5.4.2 keeps the service rules from comparing them.
- Each Cost Explorer request costs about 0.01 USD. The request limit and the notes of each fetch limit and show this cost.

## 6. Data model

All tables are in the workspace DuckDB file. Money columns use `DECIMAL(38, 10)`. Instants use `TIMESTAMP` in UTC. Charge dates use `DATE`.

```mermaid
erDiagram
    IMPORT ||--o{ COST_RECORD : contains
    IMPORT ||--o{ METRIC_SAMPLE : contains
    IMPORT ||--o{ INVENTORY_RECORD : contains
    IMPORT ||--o{ IMPORT_EVENT : has
    IMPORT ||--o{ STAGED_ROW : stages
    IMPORT ||--o{ STAGED_METRIC : stages
    IMPORT ||--o{ STAGED_INVENTORY : stages
    IMPORT ||--o{ COST_RECORD : supersedes
    MAPPING_PROFILE ||--o{ IMPORT : "used by"
    CONNECTION ||--o{ IMPORT : makes
    CONNECTION ||--o{ FETCH_RUN : has
    FETCH_RUN }o--o{ IMPORT : commits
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
| `import` | `id`, `source_name`, `fingerprint`, `kind` (billing, metrics, or inventory), `input_method` (upload, path, sample, or connector), `connection_id` (NULL for a file of the user), `connector` (NULL for a file of the user), `connection_added_at` (the `created_at` of the connection, NULL for a file of the user), `mapping_profile_id`, `source_time_zone`, `state`, `created_at`, `rows_new`, `rows_duplicate`, `rows_conflict`, `rows_rejected`, `conflict_choice` (replace, skip, or replace_all), `partitions` (JSON), `currency_set` |
| `import_event` | `import_id`, `at`, `from_state`, `to_state`, `note` |
| `staged_row` | `import_id`, `source_row`, `row_key`, `row_fingerprint`, `result` (new, duplicate, conflict, or rejected), `values` (JSON), `problems` (JSON) |
| `mapping_profile` | `id`, `name`, `version`, `built_in`, `definition` (YAML text), `plugin` (the plugin name, NULL for a built-in or user profile) |
| `cost_record` | Identity: `id`, `import_id`, `source_row`, `row_key`, `row_fingerprint`, `line_item_id`, `occurrence`, `superseded_by_import`. Account: `provider`, `billing_account_id`, `sub_account_id`, `billing_period_start`. Time: `charge_period_start`, `charge_period_end`, `charge_date`. Dimensions: `service_category`, `service_name`, `resource_id`, `resource_name`, `region_id`, `sku_id`, `sku_price_id`, `pricing_category`. Usage: `consumed_quantity`, `consumed_unit`. Charge: `charge_category`, `charge_frequency`, `charge_frequency_inferred`, `cost_kind`. Amounts: `billed_cost`, `effective_cost`, `list_cost`, `currency`. Other: `tags` (MAP), `tags_raw` (MAP), `missing_fields` (LIST). |
| `daily_cost` | `charge_date`, `provider`, `billing_account_id`, `sub_account_id`, `billing_period_start`, `origin_kind` (totals or line_items, M8), `service_category`, `service_name`, `resource_id`, `region_id`, `sku_id`, `charge_category`, `charge_frequency`, `pricing_category`, `cost_kind`, `currency`, `tag_1` to `tag_8`, `billed_cost`, `effective_cost`, `list_cost`, `consumed_quantity`, `consumed_unit`, `record_count` |
| `staged_metric` | `import_id`, `ordinal`, `source_file`, `source_row`, `row_key`, `result` (new, duplicate, differs, or rejected), `values` (JSON), `problems` (JSON) |
| `staged_inventory` | `import_id`, `ordinal`, `source_file`, `source_row`, `row_key`, `result` (new, duplicate, differs, or rejected), `values` (JSON), `problems` (JSON) |
| `metric_sample` | `import_id`, `source_file`, `source_row`, `alias`, `ts`, `metric_name`, `value` (DOUBLE), `unit`, `labels` (MAP), `label_key` (the sorted labels as text, for the row key) |
| `inventory_record` | `import_id`, `source_file`, `source_row`, `alias`, `resource_type`, `state`, `attached_to`, `size_bytes`, `instance_type`, `retention_days`, `labels` (MAP), `observed_at` |
| `resource_identity` | `alias_source` (metrics or inventory), `alias`, `billing_resource_id`, `match_method`, `reason`, `candidates` (JSON), `updated_at`. The key is `alias_source` and `alias`. |
| `analysis_run` | `id`, `started_at`, `reference_date`, `engine_version`, `rules` (JSON with ID, version, parameters, status), `coverage` (JSON) |
| `finding` | `key`, `rule_id`, `rule_version`, `scope` (JSON), `event_start`, `event_end`, `title`, `observation` (JSON), `confidence`, `confidence_reasons`, `risk`, `risk_reasons`, `missing_data`, `next_steps`, `currency`, `impact`, `impact_label`, `priority`, `status`, `detection_state`, `no_longer_detected_at`, `ended_by_limits`, `suppression_id`, `first_seen_run`, `last_seen_run` |
| `evidence_item` | `finding_key`, `evidence_id`, `label`, `value`, `unit`, `query_ref` (JSON), `value_is_total`, `no_records_expected` |
| `savings_estimate` | `finding_key`, `baseline_cost`, `avoidable_low`, `avoidable_expected`, `avoidable_high`, `formula`, `assumptions` (JSON), `price_source`, `price_source_detail`, `status`, `resolved_on`, `before_from`, `before_to`, `after_from`, `after_to`, `measured_status` (waiting, measured, or not_measurable), `measured_reason`, `measured_value`, `measured_value_per_unit`, `measured_unit`, `measured_confidence`, `measured_caveats` (JSON), `measured_at` |
| `assumption_override` | `finding_key`, `assumption_id`, `value` (text), `created_at` |
| `user_price` | `id`, `provider`, `sku_or_type`, `region_id` (NULL for all regions), `unit`, `amount`, `currency`, `note`, `created_at` |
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
| `plugin_state` | `name`, `type` (yaml_rule, wasm_rule, or connector_program), `version`, `sha256` (the pinned plugin hash), `enabled`, `enabled_at`, `disabled_reason` (NULL or `changed`), `updated_at` |
| `connection` | `id`, `connector` (prometheus, opencost, kubernetes, docker, aws_export, azure_export, bigquery, aws_cost_api, azure_cost_api, or `custom.<name>` for a connector program), `name`, `config` (JSON, no secrets), `interval_hours`, `test_result` (JSON), `tested_at`, `fetched_to`, `state` (JSON), `created_at`, `updated_at`, `deleted_at` |
| `fetch_run` | `id`, `connection_id`, `job_id`, `trigger` (manual, schedule, or cli), `started_at`, `finished_at`, `status` (the job status), `period_from`, `period_to`, `import_ids` (JSON), `rows` (JSON with the rows of each kind), `notes` (JSON), `error` (JSON with the title, the detail, and the fix) |

The migration `0007_ai.sql` adds the AI tables and `report.ai_text`. The `pseudonym` table does not change. The `setting` table holds the AI settings under the key `ai` (section 5.8.1) and the accepted endpoints under the key `ai_consent` (section 5.8.3).

The migration `0008_metrics.sql` adds these tables: `staged_metric`, `staged_inventory`, `metric_sample`, `inventory_record`, `resource_identity`, `savings_estimate`, `assumption_override`, and `user_price` (section 5.2). `metric_sample.value` is a DOUBLE, because metrics are not money. Percentiles use `quantile_disc`, so the results stay exact. The `setting` table holds the identity patterns under the key `identity_patterns` (section 5.1.10).

The migration `0009_connectors.sql` adds the tables `connection` and `fetch_run`, and the columns `import.connection_id`, `import.connector`, and `import.connection_added_at`. It changes no data. The three columns stay after the permanent delete of a connection. Thus the tie order of the origin rule (section 5.1.8) and confidence point 5 of section 5.4.3 still work. `fetched_to` is the exclusive end of the newest committed period of a connection. For Kubernetes, Docker, and the billing connectors, it is the start time of the newest committed fetch. `state` holds the CPU counters of the Docker connector and the imported months of a billing connection (section 5.12.2). It is empty for the other connectors. The tool keeps all `fetch_run` rows of a connection until the permanent delete of the connection.

The migration `0010_origin_kind.sql` adds `daily_cost.origin_kind` with the default `line_items`. The rollup sets `totals` for the records of a quick-start import (section 5.4.2). A workspace before M8 has no quick-start import, so the migration does not rebuild the rollup. Milestone M8 adds no other migration. A billing source is a connection with the connector `aws_export`, `azure_export`, or `bigquery`. A quick start is a connection with the connector `aws_cost_api` or `azure_cost_api`. Their months are in `connection.state`, so the tool needs no table for them. `import.conflict_choice` gets the value `replace_all` (section 5.1.7). A mapping profile gets the setting `remove_tag_prefix` in its YAML text (section 5.1.5).

The migration `0011_plugins.sql` adds the table `plugin_state` and the column `mapping_profile.plugin`. It changes no data. A row of `plugin_state` exists for each rule plugin and program that the user enabled or disabled in the workspace. No row means `off`. A mapping plugin has no row, because it needs no enable. The trust state is in the workspace database for three reasons. The server owns this database. The CLI already sends its commands to the server. An analysis run and the plugin state are then in one database. Thus each workspace enables its plugins separately. The `rules` JSON of `analysis_run` gets the status `failed` (section 5.11.7). The version of a plugin rule contains its plugin hash (section 5.11.4).

## 7. Main data flows

### 7.1 First run with sample data

1. The user installs the tool with one command, for example `brew install cloud-cost-detective`. Other methods are a downloaded executable and the container image.
2. The user runs `ccd start`.
3. The server starts on `127.0.0.1:8740` and opens the browser with the access token in the URL.
4. The UI shows an empty workspace with two actions: "Try with sample data" and "Import a billing file".
5. The user selects "Try with sample data".
6. A job imports the synthetic data set.
7. Detection runs. The UI shows the overview with findings.

**Sample data set.** The generator is deterministic. It uses a fixed random seed. The tests use the same data set. It has 120 days, 3 billing accounts, 2 currencies (USD and EUR), 15 services, a metrics file, an inventory file, and 2 Kubernetes files. The third billing account is the Kubernetes cluster `prod-eks` (milestone M6). It contains these planted scenarios:

| Scenario | Expected result |
|---|---|
| Log bucket in Object Storage grows each week and has no retention setting | `anomaly.sustained_growth` (no savings estimate) and `optimize.log_retention` on `logs-archive` |
| One-day spike in data transfer | `anomaly.spike`, one-time impact |
| New Vector DB service in the last month | `anomaly.new_cost` |
| Price per unit of one SKU increases 15 % | `anomaly.unit_rate_change` |
| Annual commitment purchase on day 40 | No anomaly, because effective cost spreads it |
| Support fee on the first day of each month | No anomaly, because it is recurring |
| Lower cost on weekends | No anomaly |
| GPU nodes idle at night | `optimize.gpu_utilization`, one finding for `gpu-node-1` and one for `gpu-node-2`. `anomaly.off_schedule` needs hourly cost and a schedule, so its status is `missing_data`. |
| Instance with a p95 CPU of 18 % | `optimize.oversized` on `i-web-2` |
| Server in EUR with a p95 CPU of 2 % | `optimize.idle_compute` on `i-eu-1`. The potential savings totals then show 2 currencies. |
| Volume with no attachment in 2 observations | `optimize.unattached_storage` on `vol-orphan-1`, confidence `high` |
| Inference endpoint with 20 % fewer requests at the same cost | `optimize.inference_unit_cost` on `chat-prod`, unit cost +25 % |
| Metrics with Prometheus-style instance names | Resource identity: 3 pattern links, 1 suffix link, the exact links, and 1 alias with no link |
| Kubernetes workload with a CPU p95 of 25 % and a memory maximum of 40 % of its requests | `optimize.k8s_requests` on `checkout`, confidence `medium` |
| Kubernetes workload that uses most of its requests | No finding on `cart` |
| Second September file with 18 restated rows | Conflict and replacement flow |
| Last 2 days with partial data | Provisional days, no anomaly |

The file `expected_findings.yaml` lists the expected findings. The rule tests compare the results with this file.

**Missing parts.** The sample has four parts: the billing files, the metrics file, the inventory file, and the Kubernetes files. `ccd sample` and `POST /imports/sample` import only the parts that the workspace does not have, and add the identity pattern if it is missing. The workspace has a part when it has a committed sample import of each file of the part. If an earlier sample import stopped in a part, the import adds only the files that are missing. A billing sample from an older version stays, because the user can have reviewed its findings already. The job gives a summary of what it added, for example "Added the sample metrics and inventory."

- The summary names the parts that the workspace has, for example "The billing sample is already in the workspace."
- An older billing sample adds "The billing sample in the workspace is from an older version. The tool keeps it."

If the workspace has all parts, the request fails with 409.

**Sample metrics and inventory (milestone M5).** The sample import adds these items:

1. **Inference endpoint.** Milestone M5 adds one usage series to the billing data. The account is `prod-main`, and the service is `AI Inference`. The resource ID is `arn:sample:inference:us-east-1:111122223333:endpoint/chat-prod`. The SKU is `endpoint-hours`, with 24 hours each day at 0.5000 USD an hour and the tags `env=prod;team=ml`. All other billing rows stay the same. This series changes the golden totals of the sample from milestones M1 to M4. The commit that adds the series also updates these goldens.
2. **`sample-metrics.csv`.** One sample each hour, for the 70 days that end at the last date of the data:
   - `i-web-1:9100`: CPU p95 about 55 % and memory p95 about 60 %. No finding.
   - `i-web-2:9100`: CPU p95 18 %, CPU maximum 45 %, and memory p95 30 %.
   - `i-eu-1:9100`: CPU p95 2 %, CPU maximum 9 %, and memory p95 12 %.
   - `gpu-node-1` and `gpu-node-2`: GPU utilization below 5 % from 20:00 to 08:00 UTC, and about 70 % at other hours.
   - `logs-archive`: `storage_used_bytes` that grows 6 % each week, and `log_ingested_bytes`.
   - `chat-prod`: `inference_requests` and `inference_tokens`. The last 30 days have 20 % fewer requests and tokens than the 30 days before.
   - `10.0.3.4:9100`: CPU samples. This alias has no link, so the manual flow has data.
3. **`sample-inventory.csv`.** One observation on Sep 24 and one on Oct 3. `vol-orphan-1` is a volume with no `AttachedTo`. `vol-db-1` is a volume attached to `i-db-host`. `i-web-2` is an instance with the type `vm-standard-4`. `logs-archive` is a bucket with the label `purpose=logs` and no `RetentionDays`.
4. **Pattern.** The sample adds the pattern from `*:9100` to `*` for metrics. It links the 3 compute aliases. The alias `chat-prod` proves the suffix method, and the GPU aliases and `logs-archive` match exactly.
5. **Expected findings.** `expected_findings.yaml` adds the M5 findings above with their savings ranges. It also adds the expected links: 3 pattern, 1 suffix, the exact links, and 1 alias with no link.

**Sample Kubernetes data (milestone M6).** Milestone M6 adds a fourth part to the sample: the Kubernetes data. The part has 2 files in the formats that the OpenCost connector writes (section 5.9.7). The sample has no connection. The files of the other parts do not change. Thus a billing sample of milestone M5 stays current. For a workspace with the M5 sample, `ccd sample` adds only this part. Its summary is "Added the sample Kubernetes data. The billing, metrics, and inventory samples are already in the workspace."

1. **`sample-kubernetes-cost.csv`.** A billing file with the columns of the OpenCost billing file (section 5.9.7). The import uses the profile "Generic FOCUS". The file has one row for each workload, SKU, and day of the 120 days of the sample. Each row has the same amount and quantity on all days, also on weekends and on the last 2 days.
   - The currency is USD. `ProviderName` is `Kubernetes`. `BillingAccountId` is the cluster `prod-eks`, and `SubAccountId` is the namespace `shop`.
   - `ServiceName` is `Kubernetes`, and `ServiceCategory` is `Compute`.
   - `ChargeCategory` is `usage`, `ChargeFrequency` is `usage_based`, and `x_CostKind` is `allocated`.
   - `ResourceId` is the workload ID, and `ResourceName` is the controller name.
   - `x_LineItemId` is `<workload ID>|<SkuId>|<day>`, the same as in a fetch.
   - `Tags` are `app=<controller name>;env=prod;team=shop`.

   | `ResourceId` | `SkuId` | `ConsumedQuantity` each day | `ConsumedUnit` | Cost each day |
   |---|---|---|---|---|
   | `prod-eks/shop/deployment/checkout` | `cpu` | 96 | `core-hours` | 3.84 USD |
   | `prod-eks/shop/deployment/checkout` | `memory` | 240 | `GiB-hours` | 1.20 USD |
   | `prod-eks/shop/deployment/cart` | `cpu` | 24 | `core-hours` | 0.96 USD |
   | `prod-eks/shop/deployment/cart` | `memory` | 48 | `GiB-hours` | 0.24 USD |

   The price is 0.04 USD for each core-hour and 0.005 USD for each GiB-hour. Each quantity is the request × 24 hours. OpenCost charges the request when the request is more than the use.
2. **`sample-kubernetes-metrics.csv`.** A generic metrics file. The import uses the profile "Generic metrics". Each workload has the 4 Kubernetes metric names of section 5.1.8, with one sample each hour. The days are the 70 days of `sample-metrics.csv`. The time is the start of the hour, and the labels are empty. Thus the file has 13,440 rows.

   | Workload | `k8s_cpu_request_cores` | `k8s_cpu_usage_cores` | `k8s_memory_request_bytes` | `k8s_memory_usage_bytes` |
   |---|---|---|---|---|
   | `checkout` | 4 in each hour | 0.4 to 0.9 in 22 hours of each day, 1.0 in 1 hour, and 1.1 to 1.4 in 1 hour | 10737418240 (10 GiB) in each hour | 4294967296 (4 GiB) in 1 hour of Sep 20, and 2.5 to 3.5 GiB in the other hours |
   | `cart` | 1 in each hour | 0.6 to 0.7 in 22 hours of each day, 0.8 in 1 hour, and 0.9 in 1 hour | 2147483648 (2 GiB) in each hour | 1610612736 (1.5 GiB) in 1 hour of Sep 20, and 1.2 to 1.4 GiB in the other hours |

   The CPU usage values have one decimal place. The memory values are whole numbers of bytes. The CPU usage uses the method of the M5 CPU levels. Each day has 22 hours below the p95 value, 1 hour at it, and 1 hour above it. Thus the p95 of each whole number of days is that value.
3. **Workloads.** `checkout` requests much more than it uses. Its Pc is 1.0 ÷ 4 = 25 %, and its Mm is 4 ÷ 10 = 40 %. Both are at or below the limits of 50 %. `cart` uses most of its requests. Its Pc is 80 %, and its Mm is 75 %. Thus `cart` gives no finding.
4. **Expected finding.** The data of `prod-eks` ends on Oct 10, so its reference date is Oct 8. The window is Sep 9 to Oct 8.
   - Title: "Workload checkout may request too much CPU and memory".
   - Confidence: `medium`. The CPU pairs cover 30 days and all 720 hours, and memory pairs exist. The hourly samples lower the confidence one level (section 5.4.3).
   - Cost: the window has 115.20 USD of CPU cost and 36.00 USD of memory cost. Thus Bc = 115.20 × 30.44 ÷ 30 = 116.89 USD.
   - In the same way, Bm = 36.53 USD, and B = 153.42 USD.
   - Shares: both conditions pass. With m = 30 %, rc = min(1, 0.25 × 1.3) = 32.5 %. rm = min(1, 0.40 × 1.3) = 52 %.
   - Expected: 116.8896 × 0.675 + 36.528 × 0.48 = 96.43 USD.
   - Low: 96.43392 × 0.5 = 48.22 USD.
   - High: 116.8896 × 0.75 + 36.528 × 0.6 = 109.58 USD.
   - The price source is `allocated_cost`. The USD total then has node and workload findings, with `optimize.oversized` on `i-web-2`. Thus the total shows "Node and workload savings can overlap." (section 5.5).
5. **No anomalies.** Anomaly rules do not read allocated cost (section 5.4.2). Thus the rows of `prod-eks` give no anomaly finding. Each row also has the same amount, quantity, and price on all 120 days. The rows of the service `Kubernetes` in `prod-main` do not change.
6. **Identity.** The alias of each metric sample is the resource ID of its cost rows. Thus the 2 workloads get exact links.
7. **Goldens.** The commit that adds the 2 files also updates these goldens:
   - The sample has 3 accounts: `prod-main`, `eu-prod`, and `prod-eks`. The currencies stay USD and EUR.
   - The services stay 15, because `prod-main` already has the service `Kubernetes`.
   - The actual cost totals do not change, because totals keep allocated amounts apart (section 5.3.1).
   - The allocated total is 6.24 USD each day and 748.80 USD for the 120 days.
   - A full sample import makes 6 imports. Its summary is "Imported the sample data: 120 days of made-up costs, metrics, inventory, and Kubernetes data."
   - In `expected_findings.yaml`, the finding of item 4 with its savings range replaces the entry with `needs: [kubernetes]`.
   - `expected_findings.yaml` also adds `prod-eks` to the accounts, `cart` to `not_expected`, and the 2 exact links.
   - "Rules that did not run" of the sample has no Kubernetes line.
   - The USD potential savings total adds the range of the finding and the line about the overlap.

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
2. **Errors.** Errors use the Problem Details format (RFC 9457). Each error has `type`, `title`, and `detail`. The extra field `fix` contains a sentence that tells the user how to fix the problem. A request with fields that are not valid lists each field in `errors`. The list has the problems of all fields at once, also when the check of a connector finds them. An example is a wrong sign-in together with a wrong table. The `message` of each field is a plain sentence, for example "request_timeout_seconds must be 5 or more.", "Add the field connector.", or "trigger must be manual or cli." The `detail` has the sentences of all fields. The CLI shows this text. A request that the schema rejects has the type `request-invalid`. Examples are a missing field and a value of the wrong type. An error never repeats a value of the request. Thus a field that the schema does not have gets "The request has a field that is not known.", without its name.
3. **Long tasks.** Endpoints that start a job return `202 Accepted` and a job ID (section 5.10).
4. **Versions.** The UI, the CLI, and the server ship in one executable, so they always have the same version. A breaking change to the API needs a new prefix, for example `/api/v2`. Plugins and scripts can then keep the old version for one minor release.
5. **Access.** Each request needs the access token (section 10.1).
6. **Unknown paths.** A path under `/api/` with no endpoint gets 404 and a Problem with the text "No API endpoint has this path." This includes a path with the wrong version, for example `/api/findings`. It never gets the page of the UI. A path with an endpoint for another method gets 405 with the header `Allow`.
7. **Request checks.** A request with no body, where the operation needs one, gets 400 with "The request has no body." A period whose `to` is before its `from` gets 422 with the type `request-invalid` and "period.to must not be before period.from."

### 8.2 Endpoints

| Group | Endpoints |
|---|---|
| Workspace | `GET /workspace`, `GET /coverage` |
| Jobs | `GET /jobs`, `GET /jobs/{id}`, `GET /jobs/{id}/events`, `POST /jobs/{id}/cancel` |
| Imports | `POST /imports`, `POST /imports/from-path`, `POST /imports/sample`, `GET /imports`, `GET /imports/{id}`, `POST /imports/{id}/mapping`, `POST /imports/{id}/validate`, `POST /imports/{id}/commit`, `POST /imports/{id}/cancel`, `DELETE /imports/{id}`, `GET /imports/{id}/rejected.csv`, `GET /imports/{id}/changed.csv` |
| Mapping profiles | `GET /mappings`, `POST /mappings`, `PUT /mappings/{id}`, `DELETE /mappings/{id}`, `GET /mappings/{id}/export`, `POST /mappings/import` |
| Resources | `GET /resources/unlinked`, `GET /resources/identity`, `PUT /resources/identity`, `GET /resources/billing`, `GET /resources/patterns`, `PUT /resources/patterns`, `POST /resources/patterns/preview` |
| Analytics | `POST /query/summary`, `POST /query/breakdown`, `POST /query/trend`, `POST /query/compare`, `POST /query/contributors`, `POST /query/records`, `POST /query/records.csv`, `POST /query/unit-cost`, `POST /query/metric-summary`, `POST /query/metric-samples`, `POST /query/metric-samples.csv`, `POST /query/metric-daily`, `POST /query/inventory-records` |
| Saved views | `GET /views`, `POST /views`, `PUT /views/{id}`, `DELETE /views/{id}` |
| Analysis | `POST /analysis-runs`, `GET /analysis-runs`, `GET /rules`, `PUT /rules/{id}/params` |
| Findings | `GET /findings`, `GET /findings/{key}`, `POST /findings/{key}/review`, `DELETE /findings/{key}/review/{event}`, `PUT /findings/{key}/assumptions/{assumption_id}`, `DELETE /findings/{key}/assumptions/{assumption_id}` |
| Suppressions | `GET /suppressions`, `DELETE /suppressions/{id}`, `POST /suppressions/{id}/restore` |
| Prices | `GET /prices`, `POST /prices`, `PUT /prices/{id}`, `DELETE /prices/{id}` |
| Reports | `POST /reports`, `POST /reports/preview`, `GET /reports`, `GET /reports/{id}/download`, `DELETE /reports/{id}`, `POST /reports/{id}/restore` |
| AI | `GET /ai/status`, `GET /ai/settings`, `PUT /ai/settings`, `PUT /ai/key`, `DELETE /ai/key`, `POST /ai/provider/test`, `POST /ai/preview`, `POST /ai/conversations`, `POST /ai/conversations/{id}/ask`, `GET /ai/conversations`, `GET /ai/conversations/{id}`, `GET /ai/log`, `GET /ai/log/{id}`, `DELETE /ai/log`, `POST /ai/log/restore` |
| Settings | `GET /settings`, `PUT /settings`, `GET /schedules`, `PUT /schedules/{id}` |
| Plugins | `GET /plugins`, `GET /plugins/{name}`, `PUT /plugins/{name}`, `DELETE /plugins/{name}` |
| Connectors | `GET /connectors`, `GET /connectors/{id}/policy`, `POST /connectors/{id}/setup` |
| Connections | `GET /connections`, `POST /connections`, `GET /connections/{id}`, `PUT /connections/{id}`, `DELETE /connections/{id}`, `POST /connections/{id}/restore`, `PUT /connections/{id}/secret`, `DELETE /connections/{id}/secret`, `POST /connections/{id}/test`, `POST /connections/{id}/fetch`, `GET /connections/{id}/fetches` |

The API has no endpoint that changes external systems.

**Metrics, savings, and prices endpoints.**

- `POST /imports` and `POST /imports/from-path` return the detected `kind` (section 5.1.8). `POST /imports/{id}/mapping` accepts `kind`. A new kind returns a new mapping proposal.
- `GET /resources/unlinked` returns one row for each alias with no link. The fields are `alias_source`, `alias`, `samples`, `last_sample`, `match_method` (`none` or `none_manual`), `reason`, and `candidates`.
- `GET /resources/identity` returns the links: `alias_source`, `alias`, `billing_resource_id`, and `match_method`.
- `GET /resources/unlinked` and `GET /resources/identity` sort the rows by source, metrics first, and then by alias in natural order. A number in an alias sorts by its value, so `10.1.0.5` comes before `10.1.0.10`.
- `PUT /resources/identity` takes `{"changes": [{"alias_source", "alias", "method", "billing_resource_id"}]}`. The `method` is `manual` (with a billing resource ID), `none_manual` (no link), or `automatic` (deletes the manual decision). The answer gives the earlier state of each alias in the same form. The UI sends it back to undo the change. An unknown alias gives 422 with the type `unknown-alias`. An unknown billing resource ID gives 422 with the type `unknown-billing-resource`. The request starts matching and an analysis run, and returns the job ID.
- `GET /resources/billing?search=&limit=` returns billing resource IDs and names for the manual link. Each row has the service, the account, and the cost of the last 30 days for each currency. The rows sort by cost, the largest first. The default limit is 20. The field `total` gives the number of all billing resources that match the search.
- `GET /resources/patterns` and `PUT /resources/patterns` read and replace the full list of patterns. These patterns give 422:
  - A text without exactly one `*`. The fix is "Use exactly one * in each text."
  - A new or changed pattern with the same name pattern and billing ID pattern. The fix is "Use a billing ID pattern that is different from the name pattern."
  - A new or changed pattern that is equal to an earlier pattern. The fix is "Use other texts in pattern N."
  The error names the pattern by its number and never repeats its texts. Stored patterns that stay unchanged do not give 422, so a delete always works.
- `POST /resources/patterns/preview` takes one pattern. It returns the aliases that the pattern would link, each with its billing resource ID. The field `manual_decisions` counts the aliases that the pattern would link but that have a manual decision. The decision stays.
- `POST /query/metric-samples` takes `resource`, `metric`, `period`, and `limit`. Each row has `ts`, `alias`, `metric_name`, `value`, `unit`, `labels`, `source_file`, and `source_row`. The `.csv` path gives the same rows as a file. `POST /query/inventory-records` takes `resource` and returns its records with the source file and row.
- `POST /query/metric-daily` takes `resource`, `metric`, `period`, and the optional `idle_below`. It returns `kind`, `unit`, and one point for each day with samples. Each point has `date` and `samples`. The `kind` tells the other values of a point:
  - `levels` for a gauge metric: `p95`, `max`, and `average`.
  - `total` for a count metric: `total`, the sum of the samples of the day.
  - `idle_share` for a request with `idle_below`: `idle_share`, the percent of the hours with samples whose average is below `idle_below`.

  The `chart` of the observation of an optimization finding is this query. Its `chart_limit` is the limit of the rule (section 13.5.6). The chart can have another unit than the observed value. Then `chart_limit` is in the unit of the chart. `limit` gives the limit of the rule in the unit of the observed value.
- `GET /findings/{key}` of an oversized finding also has `type_suggestions` in `savings`. These are the SKUs of the bill with the consumed unit of the resource, in the services of the resource. They also include the types of the user prices with that unit.
- `GET /findings` adds `savings_totals`: one item for each currency, with `low`, `high`, `findings_counted`, `not_estimated`, and `overlap` (section 5.5). The totals use the same filters as the list. `has_savings` is true when the workspace has optimization findings in some list. The filter `type` accepts `increase` and `savings`.
- `GET /findings/{key}` adds `savings` for an optimization finding. It has `baseline_cost`, `low`, `expected`, `high`, `formula`, `assumptions`, `price_source`, `price_source_detail`, and `measured`. Each assumption has `id`, `text`, `value`, `unit`, `min`, `max`, `default`, and `source`. `measured` has `status`, `value`, `value_per_unit`, `unit`, `confidence`, `caveats`, `reason`, `needs_data_to`, and the two windows.
- `PUT /findings/{key}/assumptions/{assumption_id}` takes `{"value": "30"}`. It returns the new `savings`, `impact`, and `priority` at once. A value outside the range gives 422 with the fix "Use a value from 7 to 3650." An anomaly finding gives 404. `DELETE` on the same path resets the assumption and returns the same fields.
- `POST /prices` and `PUT /prices/{id}` take `provider`, `sku_or_type`, `region_id` (optional), `unit`, `amount` (a money object), and `note` (optional). A currency that is not ISO 4217, or an amount of 0 or less, gives 422. A second price with the same provider, SKU or type, region, unit, and currency gives 409. The fix is "Edit the price that exists." Each change starts an analysis run.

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
- The evidence labels use plain words and dates, for example "Compute, Sep 1 to 30, 2026, in EUR". The query reference keeps the exact selection. A total of a scope names the scope, for example "Storage cost, Oct 1 to 31, 2026" and not "Total cost".
- `DELETE /ai/log` deletes the AI log and all conversations. `POST /ai/log/restore` undoes the delete. With `?permanent=true`, the user cannot undo the delete.
- The result of an `ai_answer` job is the field `ai_answer` of the job. It has the answer and the evidence list with E-IDs and F-IDs. It also has the number of statements that answer validation removed.
- An error of the AI provider gives status 502. A missing consent gives 409 with the type `consent-required`. An assistant that is not ready gives 409 with the type `ai-not-ready`. An endpoint that is not valid gives 422 with the type `ai-endpoint-invalid`.
- A report export with an answer that is not valid gives 502 and stores nothing (section 5.7).
- `PUT /settings` replaces all settings except the AI settings.

**Connector and connection endpoints.**

- `GET /connectors` returns each connector with `id`, `name`, `description`, `permissions`, `allowed_operations`, `produces`, and `policy_file`. It also returns `fields`: each field has `name`, `label`, `type`, `default`, `help`, `required`, and `local_path`. The `type` is `text`, `url`, `path`, `select`, `list`, `queries`, `number`, or `secret`. A `select` field also has `options`. A `number` field has `min` and `max`. A field with `when` shows only for some values of another field, for example `{"auth": ["access_key"]}` for `access_key_id`. Each connector also has `group`. It is `billing` for the export connectors of section 5.12, and `quick_start` for the connectors of section 5.12.11. Else it is `usage`. The field `history_months` is not required for each connector, and its default is 3. `local_auth` lists the values of `auth` that need a server on `127.0.0.1` (section 5.12.4). `available` is false with a `reason` for Docker on Windows. It is also false for Kubernetes and Docker when the server does not bind to `127.0.0.1` (section 5.9.2).
- `GET /connectors/{id}/policy` returns the policy file of section 5.9.11 as text.
- `POST /connectors/{id}/setup` takes `{"config": {...}}` and returns `steps` and `files` for a billing or quick-start connector (sections 5.12.9 and 5.12.11). Each step has `text` and an optional `copy`, the command or the policy to copy. Each file has `name` and `text`. A missing key of `config` gets its default, and an empty field becomes a placeholder in capitals. An unknown key gives 422 with the type `connection-invalid`. A connector of milestone M6 gives 404. The request reads no external system and saves nothing.
- `POST /connections` takes `connector`, and the optional `name`, `interval_hours`, and `config`. Each missing field and each missing key of `config` gets its default. An unknown key of `config` gives 422. The answer is the saved connection. The request does not run a test.
- `PUT /connections/{id}` replaces `name`, `interval_hours`, and `config`. A missing field keeps its value. Thus a change of only the name keeps the config and the secret. A missing key of a present `config` gets its default. An unknown key gives 422. A change of `config` clears the test result. A change of the address, or of `auth` between `basic` and `bearer`, deletes the stored secret. The answer then has `secret_removed: true` (section 5.9.2).
- `GET /connections` and `GET /connections/{id}` return `id`, `connector`, `name`, `config`, `interval_hours`, `ready`, `tested_at`, `test_result`, `secret_set`, and `secret_store`. They also return `target`, `fetched_to`, `next_fetch_at`, and `last_fetch`. `target` is the place in plain words, for example "127.0.0.1:9090", "Context prod-eks", "/var/run/docker.sock", "s3://my-billing/billing/ccd-focus", or "Cost Explorer, account 111122223333". For a Kubernetes connection with an empty context, the tool reads the current context of the kubeconfig. If it cannot read the kubeconfig, `target` is "Current context". `last_fetch` has the status, the times, the rows, and the error. A billing or quick-start connection also has `watched_months`, for example `["2026-08", "2026-09", "2026-10", "2026-11"]` (section 5.12.2). The list does not include deleted connections. `available` is false with a `reason` for a connection that this server cannot use (section 5.9.2). `connector_name` is the name of the connector, for example "Prometheus".
- `PUT /connections/{id}/secret` takes `{"secret": "..."}`, and `DELETE /connections/{id}/secret` removes it. A secret from the environment gives 409. A connector with no secret gives 422. A billing connection examines the form of the secret (section 5.12.4, rule 7). A wrong form gives 422. The text does not repeat the secret, for example "The secret is not a SAS token." The fix is, for example, "Copy the SAS token of the container: the text after ?."
- For a billing connection, `PUT /connections/{id}` deletes the stored secret on a change of `auth`, `access_key_id`, `account`, or `container`. The answer then has `secret_removed: true` (section 5.12.4, rule 8).
- `POST /connections/{id}/test` runs the test and returns `ready` and `checks`. Each check has `state`, `text`, and `fix`. The status is 200 also when a check fails. The test does not wait in the job queue, because it writes no data.
- `POST /connections/{id}/fetch` returns `202 Accepted` with a job of kind `connector_fetch`. With a fetch of the connection in the queue or running, it returns that job.
- `GET /connections/{id}/fetches?limit=` returns the `fetch_run` rows, the newest first. The default limit is 20. Each row has the imports with their kind. The import of a billing connection also has its `month`, for example `2026-09`. An import of the cleanup of section 5.12.2 has `state: deleted`.
- `POST /imports/{id}/commit` does not accept `replace_all` (section 5.1.7). In `GET /imports/{id}`, a partition of a billing connection has `connection_name` (section 5.1.7, "Partitions of a billing connection"). The field `connection_kind` is `billing_connection`, or `quick_start` for a partition of a quick start. A partition with `connection_kind` `billing_connection` needs a conflict choice, also when `rows_conflict` is 0. Its rows keep their results, so `rows_conflict`, `conflict_examples`, and `changed.csv` have only the real conflicts. A committed import of a fetch can have the `conflict_choice` `replace_all`.
- In `GET /coverage`, each account has `totals_months`, for example `2026-09`. These months have daily totals of a quick start (section 5.12.11). `totals_connection` is the name of that quick start, for example "AWS cost totals". It is empty after the permanent delete of the quick start. The Data screen shows them on the coverage row (section 13.5.9).
- `DELETE /connections/{id}` marks the connection as deleted and cancels its fetch that waits or runs. `POST /connections/{id}/restore` undoes the latest delete. A name in use by a connection that is not deleted gives 409 with the type `connection-name-taken`.
- `GET /imports` adds `connection_id` and `connection_name` to each import. An import of a fetch also has `fetch_id` and `fetch_started_at`. `GET /imports/{id}` has the same fields. The filter `connection` takes a connection ID, or `none` for the files of the user.
- A field that is not valid gives 422 with the type `connection-invalid` and `errors` for each field (section 8.1). Each text names the field with its label and the rule, never the value. Each text has a fix. An example is "The address must not contain a user name or a password."
- A name in use gives 409 with the type `connection-name-taken` and the fix "Use another name." Only the connections that are not deleted count. The undo of a delete gives the text "Another connection has this name." with the fix "Rename that connection, then undo the delete again." An unknown connector gives 422. An `interval_hours` of more than 2 for Docker gives 422 with the text "The interval must be 0, 1, or 2 hours for Docker."
- A server that does not bind to `127.0.0.1` rejects a Kubernetes or Docker connection and a non-empty `ca_file`. It also rejects a billing connection with `auth` set to `profile`, `azure_cli`, or `adc`. Create, change, test, and fetch then give 403 with the type `local-files-off` (section 5.9.2).
- A deleted or unknown connection gives 404.

**Plugin endpoints (M7).**

- `GET /plugins` scans the plugin folder (section 5.11.1). It returns `folder`, `plugins`, and `problems`. `folder` is the path of the plugin folder. `problems` lists the items of the folder that are not plugins, each with `path`, `text`, and `fix`. Each plugin has these fields:
  - `name`, `type`, `version`, `description`, and `state` (`on`, `off`, `changed`, or `invalid`).
  - `reason`: the reason of `changed`, or the first problem of `invalid`. Empty for the other states.
  - `problems`: each problem of an invalid plugin, with `text` and `fix`.
  - `sha256`: the current plugin hash. The enable sends it back. Empty for an invalid plugin.
  - `enabled_at`: the time of the last enable, or empty.
  - `rule_id` for a rule, `connector_id` and `permissions` and `produces` for a program, and `profile_id` and `profile_name` for a mapping.
  - `trust_text`: the text of the enable dialog (section 10.6). Empty for a mapping.

  The plugins sort by name.
- `GET /plugins/{name}` returns one plugin with the same fields. A YAML rule also has `query` and `params`. A WASM rule has `params`.
- `PUT /plugins/{name}` takes `{"enabled": true, "sha256": "<hash>"}` or `{"enabled": false}`. It returns the plugin, and `job` when the change starts an analysis run (section 5.11.2). A request that does not change the state starts no analysis run. The comparison of the hashes ignores case. These errors apply:
  - An unknown name gives 404 with the type `plugin-not-found`.
  - An enable with a hash that is not the current hash gives 409 with the type `plugin-changed`. The text is "The plugin files changed after you opened this dialog." The fix is "Read the new details, then enable the plugin again."
  - An enable with no `sha256` gives 422 with the field error "Add the field sha256."
  - An invalid plugin gives 422 with the type `plugin-invalid` and its first problem.
  - A mapping gives 422 with the type `plugin-no-enable`. The text is "A mapping profile is always on." The fix is "Imports can use the profile. To stop the profile, remove the plugin."
  - A program on a server that does not bind to `127.0.0.1` gives 403 with the type `local-files-off`.
  - A program whose `Info` fails gives 422 with the type `plugin-start-failed` and the text of section 5.11.6. The plugin stays off.
- `DELETE /plugins/{name}` removes the plugin (section 5.11.1). It returns `deleted_connections`, the number of connections that it marked as deleted, and `job` when it starts an analysis run.
- The path parameter `name` has the pattern `^[a-z][a-z0-9_]{0,47}$`. Another name gives "name must have 1 to 48 characters: a lowercase letter, then lowercase letters, digits, or _." No error repeats a value of the request.
- `GET /rules` gives `plugin` (the plugin name) and `plugin_state` for each plugin rule. `PUT /rules/{id}/params` of a plugin rule works in each plugin state.
- `GET /connectors` gives each program that is `on`, with `group` `program` and `program: true`. The other fields come from `Info` (section 5.11.6).
- `GET /connectors`, `GET /connections`, and `GET /connections/{id}` scan the plugin folder first. Thus a program whose files changed leaves the connector list at once.
- A connection of a program that is not on gets these values. `connector_name` is the name of the last `Info` of the program in this server process, else the plugin name. `target` is empty when this server process did not start the program. `reason` is the text and the fix of section 5.11.2, "Program that is not on".
- A test or a fetch of a connection whose program is not on gives 409. Section 5.11.2 gives the types and the texts, for example `plugin-off` and "Needs the plugin cmdb." Before a test or a fetch, the host calculates the hash of the program. Thus the first test after a change of the files also gives 409.
- `GET /mappings` gives `plugin` for a plugin profile. `PUT /mappings/{id}` and `DELETE /mappings/{id}` of such a profile give 409 with the type `profile-from-plugin` and the fix "Change the plugin file, then install it again."

## 9. CLI

The CLI calls the same core functions as the API. When the server runs, the CLI sends its commands to the server (section 5.2). A command without a server shows only the errors of the log. It shows the warnings as reasons in its output. Each command can write JSON with `--json`. A command that waits for a job shows its progress line only on a terminal. In a script or a log, the line is not useful.

| Command | Action |
|---|---|
| `ccd start [--host H] [--port P]` | Start the local server and open the browser. |
| `ccd sample` | Import the synthetic sample data: the 2 billing files, the metrics file, the inventory file, and the 2 Kubernetes files (section 7.1). The command imports only the parts that the workspace does not have and prints what it added. |
| `ccd import PATH [--kind billing\|metrics\|inventory] [--mapping NAME] [--time-zone TZ] [--on-conflict replace\|skip\|cancel]` | Import a file or a folder. Without `--kind`, the command detects the kind from the header row (section 5.1.8). A mapping that cannot read the file gives the fix "Run the command again with the right --kind, or with --mapping and a profile that fits the file." Counts have a comma between the groups of thousands, for example 600,000. Before the first billing import, a metrics or inventory result says "Import a billing file. The tool links the resources after the import." A file with rows in a month of a billing connection needs `--on-conflict`. The error names the month and the connection, for example "September 2026 of account 111122223333 comes from the connection AWS billing." The result has a line for each month of a quick start that the file replaces, for example "September 2026 replaces the totals of the quick start AWS cost totals." When more rows have errors than are valid, the command imports nothing and stops with exit code 2 (section 5.1.6), for example "2 of 3 rows have errors, so the tool imported nothing." |
| `ccd resources [unlinked\|linked\|link ALIAS BILLING_ID\|unlink ALIAS\|reset ALIAS] [--source metrics\|inventory]` | Show and change resource links. `unlink` stores "no link". `reset` deletes the manual decision, so the automatic methods apply again. The default source is `metrics`. An unknown name gives an error that names it, for example `No metrics resource has the name "nosuch". Run "ccd resources" to see the names.` A wrong number of arguments gives an example of the command. The count column is `SAMPLES` for metrics and `RECORDS` for inventory. Before the first billing import, the lists say "Import a billing file. The tool links the resources after the import." |
| `ccd resources patterns [list\|add FROM TO\|delete NUMBER] [--source metrics\|inventory]` | Show and change the identity patterns (section 5.1.10). `list` with `--source` shows only the patterns of that source, with their numbers in the full list. The JSON output also has these numbers. `add` prints the aliases that the pattern links. An error of `add` starts with "Cannot add the pattern:". |
| `ccd prices [list\|add --provider P --sku S --unit U --amount A --currency C [--region R] [--note N]\|delete ID]` | Show and change user prices (section 5.5). A second price with the same provider, SKU or type, region, unit, and currency gives the fix "Delete it with "ccd prices delete ID", then add it again." with the ID of the price that exists. All errors of the values are usage errors with exit code 1. |
| `ccd imports [list [--connection NAME]\|show ID\|delete ID]` | List, show, or delete imports. `list --connection NAME` lists only the imports of that connection. A committed import whose records later imports replaced in full has the state "replaced". `show` uses the words of the kind, for example "Samples: 365 new", and lists the samples of each metric name. `show` names the mapping profile, for example "Mapping profile: Generic FOCUS", or "a deleted profile". Each problem is full sentences, for example "1 sample has an error. The value is too large. The import skips it." Two problems are true for the whole file. They are an optional field that is empty in each row, and a charge category that the mapping does not have. Each one is one note with no example rows, the same as in section 13.5.2, for example "Resource name is empty in this file." Up to 5 example rows follow each problem, with the columns of section 13.5.9. For an import of a fetch, `show` gives the connection, the start time of the fetch, and the billing month. Its example rows name the month, for example "a row of September 2026", not a row number. The fetch writes the files of the import, so a row number does not help the user. A deleted import gives the cause, for example "deleted. Replaced by a later fetch." Each partition is in words, for example "AWS, account 111122223333, September 2026, replaced". `delete` of an import of a connection adds the text of the dialog of section 13.5.9, for example "The next fetch reads September 2026 again." |
| `ccd mappings [list\|export ID FILE\|import FILE]` | Manage mapping profiles. `list` has the column FROM: "built in", "the plugin acme_billing", or "saved by you". |
| `ccd summary [--period P] [--by DIMENSION] [--measure M]` | Print a spend summary. |
| `ccd compare --from P1 --to P2 [--by DIMENSION]` | Print a period comparison with the price and volume split. Each change is the exact difference, rounded (section 10.3). The price and volume split shows only when both periods have data on the same share of their days. This is the same as in the UI. It names the part without usage quantity and its reason. Thus the sum of the parts is equal to the change. If the later period is not complete, the changes use only its settled days and the same days of the earlier period. The command then shows the note of the report (section 13.5.8). An account whose changes show only its total gives the note of the report, for example "September 2026 has totals only, from AWS cost totals. The changes show only the total of account 111122223333." (section 5.3.3, rule 8). A missing value has the words of the UI, for example "(no tag)" or "(no resource ID)". |
| `ccd analyze` | Start an analysis run. The result gives the days of the lookback window that the rules examined and the days of data in all. A rule with the status `failed` gives "Failed: NAME (plugin P). REASON". Another rule that did not run gives "Did not run: NAME. REASON", with "(plugin P)" after the name of a plugin rule. |
| `ccd findings [--status open] [--min-confidence medium] [--offset N] [--fail-on CONDITION]` | List findings. The impact has the label of section 5.4.4, for example "a month if it continues". A list with more than 500 findings ends with "The list shows findings 1 to 500 of 812. To see the next findings, add --offset 500." |
| `ccd findings show KEY` | Show one finding with its evidence, next steps, and history. An optimization finding also shows the savings range, the formula, the assumptions with their sources, and the measured savings. The command cannot change an assumption. The UI and the API can. The values use the number format of the finding page, for example "5.1 TB" and "1,234,567 tokens". The scope uses the words of the finding page, for example "cloud provider is AWS, account is prod-main". A number from the `#` column gives the error "3 is the number of the finding in the list. Use the key from the KEY column of "ccd findings"." (exit code 1). The history lines use the words of the finding page, for example "Found by analysis run 14", not the codes of the API. |
| `ccd review KEY ack\|dismiss REASON\|resolve\|undo` | Review a finding. `reopen` is the same as `undo`. A dismissal with the reason `expected` says until when future findings stay hidden. `--suppress` with another reason is a usage error. |
| `ccd rules [list\|set ID PARAM VALUE]` | Show or change rule parameters. `set` accepts a negative value, for example -1. A value out of range gives "Minimum daily cost of rule custom.nat_gateway_cost is out of range." with the range as the fix. `list` shows "plugin off", "plugin files changed", or "plugin not valid" for a plugin rule whose plugin is not on. |
| `ccd settings [get KEY\|set KEY VALUE\|export FILE\|import FILE]` | Show or change settings. The AI settings are not part of this command. |
| `ccd report [--period P] [--compare P] [--status open,acknowledged,resolved] [--format html\|md\|csv\|json] [--out FILE] [--redact] [--ai] [--yes]` | Export a report. The defaults are the same as in the Reports screen. The default format is HTML. The default file is `report-<period>.<extension>` in the current folder. With `--redact`, `-ids-hidden` comes before the extension, for example `report-2026-09-ids-hidden.html`. The command makes the empty file before it stores the report. If the file exists or the command cannot write it, the command stops with exit code 1 and stores no report. It never replaces a file. A period with no cost data stops with exit code 2. A `--compare` period that does not end before the period, and `--ai` with `--format csv`, are usage errors with exit code 1. |
| `ccd ask "QUESTION" [--yes] [--conversation ID] [--json]` | Ask the AI assistant. The command prints the four answer sections and then the evidence list: E-ID, label, value, and query. Each call starts a new conversation, unless `--conversation` gives one. The line "Data used" names the periods with the dates of the UI, for example "September 2026 compared with August 2026". The amounts of the evidence have a comma between the groups of thousands. If the endpoint needs consent, a terminal shows the preview and asks "Send? [y/N]". With no terminal, the command stops with exit code 4 and the fix "Run it in a terminal or add --yes." A workspace with no cost data stops the command with exit code 2. |
| `ccd ai [status\|test\|set KEY VALUE\|set-key\|delete-key\|log\|delete-log]` | Show or change the AI settings, test the model, and manage the API key and the AI log. `set-key` reads the key from standard input, never from an argument. `set` takes the JSON name of a setting, for example `ccd ai set model llama3.1:8b`. A list setting takes values separated by commas. `test` prints the mode and the result of each test prompt. When the mode is `not_available`, `test` stops with exit code 4. `delete-log` deletes the AI log permanently. |
| `ccd connections [list\|show NAME\|add TYPE [--name N]\|set NAME FIELD VALUE\|set-secret NAME\|test NAME\|setup NAME [--out DIR]\|delete NAME]` | Show and change connections (section 5.9). The CLI says "type" for a connector, for example `ccd connections add prometheus`. The help of `add` lists the types, also the program types of the installed plugins. The help of `set` lists the fields of each type. `show` gives the type with its name, for example "prometheus (Prometheus)". For a connection whose program is not on, `show` gives the stored fields with their JSON names. It also gives the reason with the command that fixes it. `show` uses the labels of the fields, for example "Address", and prints the name of the environment variable for the secret, for example `CCD_SECRET_CONNECTION_<ID>_SECRET`. An empty path field shows the path that it uses, for example "$KUBECONFIG or ~/.kube/config". `add` saves a connection with the default fields and runs the test. `set` takes the JSON name of a field, for example `ccd connections set Prometheus url https://prom.example.com`. A list field takes values separated by commas. The field `queries` takes `@FILE`, a YAML file with the list of queries. An error in the file names the number of the query and the field. A value that the connection already has gives "No change." After a change that clears the stored test, `set` tells the user to run `ccd connections test NAME`. The interval 0 for Docker gives the help of section 5.9.4. `set-secret` reads the secret from standard input and does not show it in a terminal. An empty standard input, for example `/dev/null`, gives "Standard input has no secret." A connection with the sign-in type `none` stores the secret with a warning, because the tool does not send it. `test` prints each check with its fix. A fix names the command that fixes the problem, for example `ccd connections set-secret NAME`. A fix that names a screen of the UI becomes a command, for example "Run ccd connections setup NAME to see the policy.", "Run ccd connections set NAME region eu-west-1.", or "Run ccd connections set NAME query_limit_gb N with a larger limit N." A fix that says more than where to type a value stays before the command, for example "Use 111122223333, the account of the export AWS billing. Run ccd connections set NAME payer_account_id 111122223333." A fetch that fails on an empty field gives the same command as the test. `show` shows only the fields that apply to the other fields, for example no profile with the sign-in `access_key`. `list` shortens a target of more than 48 characters with "…" in the middle, for example an Azure billing scope. `show` gives the full target. With no connection, `list` gives "No connections yet. Add one, for example "ccd connections add prometheus" or "ccd connections add aws_export"." A connection name that does not exist gives exit code 2. `set` accepts a negative value, for example `ccd connections set NAME query_limit_gb -5`, and then gives the range of the field. After `set` deletes the stored secret, it names `set-secret` only when the new sign-in needs a secret. `delete` deletes the connection and its secret permanently. Its imports stay. The output names the secret only when the connection has a stored secret. The output of `list` and `show` never contains a secret. With `--json`, `add` writes `id`, `name`, `connector`, `ready`, and `checks`, and `delete` writes `id`, `name`, and `deleted`. The billing types are `aws_export`, `azure_export`, and `bigquery` (section 5.12). The quick-start types are `aws_cost_api` and `azure_cost_api` (section 5.12.11). `test` of `aws_cost_api` names the cost only when it sends its request, in the check "Connected to Cost Explorer. This test request costs about 0.01 USD." Their `add` saves empty required fields, and the test names them, for example "Add the bucket of the export." with the fix "Run ccd connections set NAME bucket BUCKET." `set-secret` also reads a Google key file, for example `ccd connections set-secret "Google billing" < key.json`. Its help names the secret of each type: the password or the token, the secret access key, the SAS token, and the key file. Its texts never say "paste", because the command reads standard input. `setup` prints the numbered steps of the setup helper for the stored fields (section 5.12.9). With `--out DIR`, it writes `steps.md` and the files of the connector, for example `aws-read-policy.json`. In `steps.md`, each text to copy is a fenced code block. A path of a file gives "The path is a file. Use a folder." It never replaces a file. A file that exists stops the command with exit code 1 and the text "The file aws-read-policy.json already exists." with the fix "Use another folder." `setup` for a type of milestone M6 gives "Prometheus has no setup steps." with exit code 1. |
| `ccd fetch [NAME...]` | Fetch from connections. With no name, the command fetches from each ready connection. Each other connection gives a line with the reason and the command that fixes it, for example "AWS billing: skipped. The last test failed. Run ccd connections test 'AWS billing'." or "AWS billing: skipped. Not tested. Run ccd connections test 'AWS billing'." A ready connection that the server cannot use gives, for example, "Docker: skipped. Needs a server on 127.0.0.1." When the command skips a connection, it exits with code 5. This is also true when no connection can fetch: "No connection is ready." or "No connection can fetch on this server." A name that occurs two times gives one fetch. The command waits for each fetch and prints its summary, for example "Prometheus: 86,400 samples from Nov 6, 10:00 to Nov 7, 09:50." A period of whole UTC days shows the days, for example "OpenCost: 12 cost records from Sep 9 to Nov 7." A billing connection names the months that it imported, for example "AWS billing: 1,204,332 cost records for September and October 2026." A quick start counts daily totals, for example "AWS cost totals: 2,340 daily totals for October and November 2026." The notes of the fetch and the problem lines of its imports follow the summary. Each line shows one time. A failed fetch prints its error and fix. Then the command continues with the next connection. After the last fetch, the command starts one analysis run if a fetch imported data. It waits for the analysis run. A scheduler such as `cron` can run the command (section 5.9.4). Ctrl+C or SIGTERM cancels the fetch that runs, and the fetch deletes its temporary files. When the server runs and cannot cancel the fetch, the command says "The fetch of Prometheus continues on the server. Run "ccd jobs cancel ID" to stop it." Each start of the server and each command without a server deletes the temporary files of fetches that stopped with their process. With `--json`, the command writes an object with the list `fetches`, the same as `connections list` with the list `connections`. |
| `ccd jobs [list\|cancel ID]` | Show or cancel jobs. |
| `ccd workspace [list\|create NAME\|use NAME\|delete NAME]` | Manage workspaces. With `--workspace`, the list marks that folder as the current workspace. The tool keeps the name `plugins` for the plugin folder (section 5.11.1). `--workspace` with the plugin folder gives "plugins is a reserved name. Use another name." |
| `ccd plugins [list\|show NAME\|install PATH [--replace]\|enable NAME [--yes]\|disable NAME\|remove NAME]` | Show and change the plugins of section 5.11. See "Plugins command" below. |

**Plugins command.** The types show as "Mapping profile", "YAML rule", "WASM rule", and "Connection program". The states show as "On", "Off", "Off: the files changed", and "Not valid". A fix that names Settings > Plugins becomes a command, for example "Run ccd plugins enable cmdb."

- `list` prints the columns NAME, TYPE, VERSION, and STATE. A plugin in the state `changed` or `invalid` has a second line with the reason. The problems of the folder follow the table. With no plugin, the text is "No plugins yet. Put a plugin folder in ~/.cloud-cost-detective/plugins, or run ccd plugins install PATH."
- `show NAME` prints the fields of `GET /plugins/{name}`, the first 12 characters of the hash, and each problem with its fix. For a YAML rule, it also prints the query. Each limit shows its label and its value with the unit. A plugin that is not on shows "Last enabled". The output also has the text of the enable dialog.
- `install PATH [--replace]` follows section 5.11.1. It works with no server. The result is, for example, "Installed nat_gateway_cost 1.0.0 (YAML rule). Enable it with: ccd plugins enable nat_gateway_cost". For a mapping, the result is "Installed acme_billing 1.0.0 (Mapping profile). Imports can use the profile Acme billing now." A plugin with problems prints "Cannot install the plugin:" and then each problem with its fix. The exit code is 1. A plugin with the same name gives exit code 2. With `--replace` and the same files, the result is "Installed nat_gateway_cost 1.0.0 (YAML rule). The files did not change, so the plugin keeps its state in each workspace."
- `enable NAME [--yes]` prints the type and the version. For a rule, it prints the first 12 characters of the hash. For a program, it prints the full hash (section 10.6). It also prints the permissions of a program and the text of section 10.6. Then a terminal asks "Enable? [y/N]". With no terminal, the command stops with exit code 1 and the fix "Run it in a terminal or add --yes." An answer other than y or yes prints "The plugin stays off." and the exit code is 0. The command sends the hash that it printed. A plugin that is on gives "nat_gateway_cost is already on." and starts no analysis run. The result is "Enabled nat_gateway_cost. An analysis run starts now." For a program with no connection, the result is "Enabled cmdb. Add a connection with: ccd connections add custom.cmdb". For a program with a connection, it is "Enabled cmdb."
- `disable NAME` prints "Disabled nat_gateway_cost. Its findings stay in the list." For a program, it prints "Disabled cmdb. Its connections do not fetch until you enable it again."
- `remove NAME` prints "Removed nat_gateway_cost. Its findings stay in the list." For a program, it adds "Deleted 2 connections. Their imports stay." The help says that the command deletes the plugin folder and the trust of the plugin. For a program, it also deletes its connections. Findings and imports stay.
- A NAME that is not a plugin name is a usage error with exit code 1.
- When the server runs, `enable`, `disable`, and `remove` use the API. `list` and `show` also use the API. Without a server, all subcommands work directly. The API errors give the exit codes of section 9. 404 and 409 give 2. 422 and 403 give 1.

**Exit codes.** Scripts and CI pipelines can use these codes.

| Code | Meaning |
|---|---|
| 0 | Success. |
| 1 | Usage error, for example an unknown option or a value that is not valid, such as a rule limit out of range. |
| 2 | Data error, for example a file with no valid rows. |
| 3 | Another process holds the workspace lock. |
| 4 | The AI assistant gave no answer. Possible causes: AI is off, the model is not ready, consent is missing, the AI provider failed, or no answer is valid. `ccd ai test` also gives 4 when the mode is `not_available`. |
| 5 | A connection test has a failed check, a fetch failed, `ccd fetch` skipped a connection, or Ctrl+C stopped a fetch. |
| 10 | A finding matched the `--fail-on` condition, for example `--fail-on "confidence>=high and impact>=100"`. The operators are `>=`, `<=`, `>`, `<`, `=`, `==`, and `!=`. |

**Codes of API errors.** A command gives an error of the API these codes. A field that is not valid (422) gives 1. A missing item or a conflict (404 or 409) gives 2, for example a secret that an environment variable sets. A connection that needs a server on `127.0.0.1` (403 `local-files-off`) gives 1 for `add` and `set`, and 5 for `test` and `fetch`. A command that cannot get the workspace lock gives 3 and the fix "Wait for the other command to end, then run this command again."

**Times.** The CLI shows times in the reporting time zone, with the zone, for example "2026-10-01 14:03 CEST". This includes `jobs list`, `imports list`, `imports show`, `connections list`, and `connections show`.

**Savings condition.** The condition `savings>=N CUR`, for example `savings>=100 USD`, compares the expected savings of the optimization findings in the currency CUR. The tool never compares amounts in different currencies, so the currency is necessary.

A condition with no currency is a usage error. A currency that no finding uses is also a usage error. An example is "No finding is in UDS. The findings use USD, EUR." A workspace with no findings accepts each currency, because no finding can match. The comparison uses the shown value, rounded to the minor units of the currency. Thus `savings<=321.45 USD` matches a finding that shows 321.45 USD.

## 10. Cross-cutting rules

### 10.1 Security and read-only design

1. **Access token.** The server makes a random access token at each start. It opens the browser with the token in the URL. The UI then changes the token into an `HttpOnly`, `SameSite=Strict` cookie. Each API request needs the cookie or an `Authorization: Bearer` header. The CLI reads the token from `server.json`.
2. **Host validation.** The server rejects each request with a `Host` header other than `127.0.0.1:<port>`, `localhost:<port>`, or a host that the user configured. This stops DNS rebinding attacks from web pages.
3. **No CORS.** The server sends no CORS headers. Other web origins cannot read API responses.
4. **Bind address.** The server binds to `127.0.0.1` by default. If the user binds it to another address, the server shows a warning and disables imports from local paths. The warning also says that Kubernetes connections, Docker connections, and connections with a CA file do not work (item 11). The same is true for billing connections with the sign-in of this computer.
5. **No write APIs.** The codebase has no client call that writes to an external system. The operation guard (section 5.9.5) enforces this at run time. The guard of each connector lists its methods. A CI test searches the source for write operations of cloud SDKs and fails on a match. In `internal/connectors`, the test also fails on these calls of each client: `Create`, `Update`, `UpdateStatus`, `Patch`. The same applies to `Apply`, `ApplyStatus`, `Delete`, and `DeleteCollection`, for example of `client-go`. The only exception is `sourcefile.Create`, which writes a local file of a fetch. In the packages of the M6 connectors, the test also fails on each HTTP method other than GET. The same is true for the packages `awsexport`, `azureexport`, and `billing` of milestone M8. The packages `bigquery` and `azurecostapi` have one exception each: the POST of a query in the function `postQuery`. Their guards permit only fixed request shapes. In these packages, the test also examines the field `Method` of each request literal and each assignment to `.Method`. The value must be `http.MethodGet`, or `http.MethodPost` in `postQuery`. The guard operation lists (`Operation`) are not requests, so the test does not examine them. The package `awscostapi` must not make a `net/http` request, because the AWS SDK makes its requests. In all packages, the test fails on `FindDefaultCredentials`, `ComputeTokenSource`, `DefaultTokenSource`, `google.DefaultClient`, and an import of `cloud.google.com/go/compute/metadata`. These can use the credentials of the computer or of the metadata service. Each folder of `internal/connectors` must have an entry in the rule list of the test. Else the test fails, so a new package always gets its rules. Sections 5.12.8 and 5.12.11 give the other scan rules of milestone M8.
6. **Secrets.** The tool reads a secret from these sources, in this order:
   1. The environment variable with the prefix `CCD_SECRET_`, for example `CCD_SECRET_AI_API_KEY`.
   2. The OS keychain. The service is `cloud-cost-detective`. The account is `<absolute workspace folder>/<secret name>`, for example `<absolute workspace folder>/ai_api_key`. Section 5.9.2 gives the names of connection secrets.
   3. The file `<workspace>/secrets.yaml`. The tool refuses to read it if its permission is broader than `0600`.

   A save from the UI or the CLI writes to the keychain. If no keychain is available, the save writes to `secrets.yaml` with the permission `0600`. A keychain is not available when the first keychain call fails, for example on Linux with no Secret Service. With `CCD_SECRET_STORE=file`, the tool uses only the file store. The tests and the container image set this variable.

   The deletion of a workspace with `ccd workspace delete` also deletes its keychain items. This includes the secret of each connection, also of a deleted connection (section 5.9.2). A save of a key to the keychain removes an older copy from `secrets.yaml`. A delete of a key fails when the keychain gives an error other than "not found". Each keychain call has a time limit of 5 seconds.

   A key that is too long for the macOS keychain goes to `secrets.yaml`, and `api_key_note` in the AI status says so. `CCD_SECRET_STORE` accepts only `file`. Another value is an error. `ccd ai set-key` does not show the key as the user types it in a terminal.

   **API key and endpoint.** The tool stores the endpoint with the API key. It never sends a stored key to another endpoint. Two endpoints are the same when their scheme, host, port, and path are the same. Scheme and host ignore case.

   If the endpoint is different, the test and the questions fail. The reason is "The stored API key is for <endpoint>", and the fix is "Type the API key for this AI provider". The AI status shows this reason and its fix, and the field `api_key_other_host` is true.

   A key from the environment variable goes to each endpoint, because the user sets it for the process. An API error never repeats a value of the request, so it never repeats a key. A save to `secrets.yaml` in place of the keychain first deletes an older keychain item. The save fails if the keychain still gives the older key. An error about `secrets.yaml` never quotes the file.

   The UI shows which store holds each secret. The API never returns a secret. Logs never contain secrets, and the AI log stores no headers. Known limit: on macOS, `go-keyring` gives the secret to `/usr/bin/security` as a command argument. A process list can thus show it for a short time.
7. **Untrusted text.** The tool never trusts text from source files. This applies to every output: the UI (React escapes text), reports (section 5.7), and AI prompts (section 5.8.4).
8. **Container.** The image binds to `0.0.0.0` inside the container. The documented command publishes the port on the host loopback only:

   ```text
   docker run -p 127.0.0.1:8740:8740 -v ~/.cloud-cost-detective:/data ghcr.io/pangan21/cloud-cost-detective
   ```

   The container prints the URL with the token at start. The server of the container binds to `0.0.0.0`, so imports from local paths are off (item 4). The user uploads each file in the browser, or sends it to `POST /imports` (section 8). `ccd import` reads a local path, so it does not work with the server of the container. This is true on the host and inside the container.
9. **Notice.** The UI shows the text "This tool does not change your infrastructure" next to each next-step list.
10. **AI provider connection.** An endpoint that is not local must use HTTPS. The validation of the AI settings rejects `http` for such an endpoint. The fix is "Use an https endpoint, or use an SSH tunnel to localhost." The HTTP client never follows a redirect to another host.
11. **Connections.** These rules apply to each connection of section 5.9:
    1. An address uses `http` or `https`. It must not contain a user name, a password, a query, or a fragment. The secret has its own field. The path of the address must not contain a double slash, the parts `.` or `..`, or `%2F`. The guard blocks such requests (section 5.9.5). The save refuses such an address. Each error has its own fix, for example "Remove the double slash from the address."
    2. An address that is not local must use `https`. The local rule is the rule of an AI endpoint (section 1). The fix is "Use an https address, or use kubectl port-forward or an SSH tunnel to localhost."
    3. The client checks the certificate against the system CAs and the optional CA file. The tool has no option to skip this check.
    4. The client follows no redirect.
    5. `kubeconfig`, `socket`, and `ca_file` are local paths. The Kubernetes and Docker connectors and a non-empty `ca_file` need a server that binds to `127.0.0.1`. The sign-in values `profile`, `azure_cli`, and `adc` of the billing and quick-start connectors also need it (section 5.12.4). This is the same as for imports from local paths (item 4). This is also true for empty path fields that use the default paths. Else create, change, test, and fetch return 403 with the type `local-files-off`, and the schedule skips the connection (section 5.9.2). A kubeconfig can run a login command, so this rule also stops a remote user from running a command.
    6. A path that starts with `~` starts in the home folder of the user.
    7. The secret store of item 6 holds the secrets. A change of the address, or of `auth` between `basic` and `bearer`, deletes the stored secret (section 5.9.2).
    8. Logs, errors, and fetch rows never contain a secret or a header. They also never contain a query string, an answer body, or the output of a login command. This includes a SAS token, a signed URL, an access token, and the output of `az` and `credential_process` (section 5.12.4).
    9. A new connection fetches nothing until the user saves it. The tool has no connection after its installation.
    10. A kubeconfig context must check the certificate of the cluster and must not use a proxy. An `http` cluster server must be local (section 5.9.8). The tool ignores the proxy environment variables (HTTP_PROXY, HTTPS_PROXY). Known limit: the error output of a login command goes to the terminal of `ccd start`, the same as with kubectl. The AWS connectors run a `credential_process` command with no input and discard its error output (section 5.12.4, rule 3). Known limit: the SDK runs the command of the `source_profile` of a role profile. Its error output goes to the terminal of `ccd start`.
12. **Plugins.** These rules apply to the plugins of section 5.11:
    1. Each rule plugin and each program is off in each workspace until the user enables it. The enable pins the plugin hash. A changed file disables the plugin (section 5.11.2).
    2. A YAML rule runs in a separate in-memory DuckDB database with external access off and a locked configuration. Only one `SELECT` statement runs. It can use only the rule tables, three table functions, and functions that give the same result in each run. The database is in a separate process with no environment variables. The host kills the process at the time limit. On Linux and macOS, it also kills the process above 2 GB of memory (section 5.11.4).
    3. A WASM rule has no file system, no network, no environment variables, and fixed clocks. It has 256 MB of memory and 10 seconds (section 5.11.5).
    4. A program gets no variable of the environment of the tool, except `PATH`, `HOME`, and the temporary folder. It gets only the configuration and the secret of its own connection. Its files must stay inside the fetch folder. On Unix, the host kills the process group of the program after each operation (section 5.11.6).
    5. A program is third-party code with the permissions of the user. No guard limits its requests. Thus section 2, goal 6 does not apply to it, and the UI says so (section 10.6).
    6. The read-only CI test of item 5 does not scan `internal/plugins`, `sdk/`, or `examples/plugins/`. The plugin host makes no request to an external system.
    7. The host deletes the control and format characters of the texts of plugin rule findings (sections 5.11.4 and 5.11.5). The CLI also deletes them from the finding texts that it writes to the terminal.

### 10.2 Privacy

1. The tool sends no telemetry.
2. The built-in code makes network calls only to configured connectors and to the configured AI provider. A billing connector also calls the sign-in service of its cloud provider to get a token (section 5.12.8). The host of an Azure storage account can fail to resolve. Then the Azure export connector also resolves `management.azure.com`. Thus it can tell a missing account from a missing network (section 5.12.6).
3. The AI assistant is off by default. A local AI provider keeps all data on the computer. Before data goes to a hosted endpoint, the user gives consent (section 5.8.3).
4. The user can delete a workspace. The deletion deletes the database, the archive, the AI log, the pseudonym map, the keychain items, and `secrets.yaml`.
5. Deletion of the AI log keeps the pseudonym map. The map never goes off the computer.
6. Connector data goes to the AI provider only as analytics results, with the redaction of section 5.8.3. A cluster is a billing account, a namespace is a sub-account, and a workload ID is a resource ID. Thus each one becomes a pseudonym when sharing is off. The tags of OpenCost cost records obey the tag allowlist. Metric and inventory labels never go to the AI provider. The AI provider never gets connection settings, addresses, test results, or fetch errors.

### 10.3 Money and numbers

1. The backend calculates all money with `apd.Decimal`. It rounds only when it shows a value, with the round-half-even method.
2. Shown amounts use the minor units of ISO 4217 for each currency. For example, USD has 2 decimal places, JPY has 0, and BHD has 3. Percentages have 1 decimal place.
3. The backend calculates totals from the exact values, not from the rounded values. A shown total can thus differ from the sum of its shown parts by one minor unit. The method appendix of each report gives this information.
4. A change is the exact difference, rounded. It can differ by one minor unit from the difference of the rounded amounts. The CLI, the reports, and the UI use this rule.
5. A savings range shows both ends with the minor units of the currency, for example `120.00–310.00 USD a month, potential`.
6. Metric values are not money. Percent metrics show 1 decimal place. Byte values show in GB or TB with 1 decimal place, for example "5.2 TB". A TB is 1,000 GB. The memory metrics of Kubernetes (`k8s_memory_request_bytes` and `k8s_memory_usage_bytes`) are the exception. They show in GiB with at most 1 decimal place, for example "10 GiB" or "3.5 GiB", the same as Kubernetes. A GiB is 2^30 bytes. The evidence, the samples drawer, and the charts use this rule. A value of exactly 1 core says "1 core".
7. The frontend never calculates money. It formats the decimal strings from the API. Charts change amounts to floating-point numbers only to draw the chart. Labels and tables use the decimal strings.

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
5. **Savings tests.** Tests show that each estimate is less than or equal to the baseline cost. They also show that no sum mixes currencies. In milestone M5, these tests are added:
   - A property test with random assumption values in their ranges shows 0 ≤ low ≤ expected ≤ high ≤ baseline.
   - The potential savings total counts each resource one time and only open, active findings.
   - An assumption override changes the estimate, the impact, and the priority at once, and never removes a finding.
   - A user price applies only under the conditions of section 5.5.
   - Measured savings: golden windows around R. Missing and provisional days give `not_measurable`. "Undo" of the resolve deletes the measurement. Anomaly findings get no measurement.
6. **Optimization rule tests.** Each optimization rule has the four rule tests of item 3. Fewer than 14 days of samples give `not_enough_history`. A finding of a resource that the rule omitted keeps its detection state. `optimize.k8s_requests` has these tests:
   - A true finding: CPU p95 share 25 % and memory maximum share 50 % give the example values of section 5.5.
   - A workload that uses 80 % of its requests gives no finding.
   - Pairs on 10 days give `not_enough_history`.
   - Replicas that change during the window give the same shares, because a share compares two sums of the same time.
   - Request and usage samples with different times give no pairs, and the rule omits the workload.
   - A request of 0 gives no pair. With no memory pairs, the memory part is 0 and the confidence is one level lower.
   - A memory maximum share of 70 % passes only the CPU condition. The memory part of the expected value and of the high value is 0. The next steps have only a CPU step.
   - Allocated cost gives no anomaly finding. The M5 optimization rules do not use it.
   - The alias `checkout` gets no link to the workload ID `prod-eks/shop/deployment/checkout`.
   - Hourly samples lower the confidence one level.
   - Samples with no allocated cost give `missing_data` with the line of the need `kubernetes`.
7. **Metrics and identity tests.**
   - A re-import of a metrics file and the deletion of an import never change the other samples.
   - Unit errors, values that are not numbers, negative counts, and timestamps with no time give errors.
   - A property test shows that the order of the imports (metrics first or billing first) gives the same links.
   - An alias with 2 or more candidates gets no link. A suffix match needs `/` or `:` before the alias.
   - Redaction: an alias with an IP address never reaches a recorded AI request. A redacted savings section has no real IDs.
   - The fake model calls `get_unit_cost` and `get_metric_summary`. Guided mode answers the unit cost and savings types.
8. **Time tests.** Tests use sources in UTC and in `America/Los_Angeles`, and periods across a daylight saving change.
9. **AI tests.** The tests use a fake model server, not a live model. The fake is in `internal/ai/aitest` and is compatible with the OpenAI chat-completions format. It records each request and plays a script of responses. A script can contain text, tool calls, JSON that is not valid, a 401 answer, or a slow answer.

   With sharing off, a test makes sure that no recorded request contains a real account or resource ID. The Go end-to-end tests use the same fake, and the Playwright tests start a small Node fake.
10. **Security tests.** Tests send requests with a wrong `Host` header and with no token. Tests export billing data that contains formulas and HTML. Tests run each connector guard against a write operation (section 5.9.5). Other tests prove these points:
    - An address with a user name or with `http` to a host that is not local gives 422.
    - With a server that does not bind to `127.0.0.1`, a Kubernetes or Docker connection gives 403 on create, test, and fetch. This is also true with empty path fields. A non-empty `ca_file` also gives 403. The schedule skips these connections.
    - A kubeconfig context with `insecure-skip-tls-verify`, a `proxy-url`, or an `http` server that is not local fails the test and the fetch.
    - A change of the address deletes the stored secret. A fake server at the new address gets no `Authorization` header. A change of `auth` between `basic` and `bearer` also deletes the stored secret.
    - The deletion of a workspace deletes the keychain item of each connection, also of a deleted connection.
    - An error answer never repeats a value of the request. The test sends a field with a known marker text and searches the answer for it.
    - Logs and `fetch_run` rows never contain the secret, the query string, or the output of a login command.
    - Milestone M8: with a server that does not bind to `127.0.0.1`, the values `profile`, `azure_cli`, and `adc` give 403. A change of `auth`, `access_key_id`, `account`, or `container` deletes the stored secret. A fake Azure server at a new account gets no SAS token. A SAS token with a known marker text never appears in logs, errors, or `fetch_run` rows. This is also true after a network error.
11. **UI tests.** Playwright tests run the sample-data flow from first start to report export. In milestone M5, they also open an optimization finding, change an assumption, and see the new estimate. Then they add a price and link the alias with no link on the Resource matching screen. In milestone M6, they add a Prometheus connection in Settings with a Node fake server, and the test passes. Then they use "Fetch now" on the Data screen. The page of the connection then shows the fetch and its import. They also open the Kubernetes requests finding of the sample and see its estimate. In milestone M8, they add an AWS billing export with an access key. They open "How to create the export" and copy the policy. Then "Save and test connection" passes against a Node fake of S3, and "Fetch now" imports the months of the fake. The Overview then shows the cost of the export. The server of these tests comes from a build with the tag `fakecloud`. Only this build reads `CCD_FAKE_CLOUD_URL`. It sends the requests of the three billing connectors and the two quick starts to that address. The Azure connectors get their token from the `az` command in `PATH`, so a test puts a fake `az` there. A release build has no such setting.
12. **Benchmarks.** A benchmark in CI measures the targets in section 10.5 on a generated data set of 5 million rows. A second data set has 10 million metric samples.
13. **Connector tests.** The tests never call a real external system. Each connector has a fake in `internal/connectors/fakes`:
    - **Prometheus.** An `httptest` server that answers `query` and `query_range` from golden JSON files. It records each request. A script can give the status 401 or 400, and a 503 before a 200. It can also give a slow answer, more than 2,000 series, two series for one alias, and `NaN` values.
    - **OpenCost.** An `httptest` server that answers `allocation` from golden JSON files for each hour. The files are answers in the documented shape of OpenCost 1.113, the minimum version (section 5.9.12). They have an `__unallocated__` workload, an `__unmounted__` volume, and one `null` value.
    - **Kubernetes.** An `httptest` API server that answers the three allowed paths from golden JSON files, with pages and `continue` tokens. A golden kubeconfig points to it. Thus the tests use the real `client-go` transport and the guard. A script can give 403 for one type, a failed login command, and a server path such as `/k8s/clusters/c-1`. The nodes list volumes in `status.volumesAttached`. One of these is a volume of the older AWS type with the name of the CSI driver. One volume has no node.
    - **Docker.** An HTTP server on a Unix socket in a temporary folder. It answers the four allowed paths from golden JSON files in the documented shape of Docker API 1.41. Its CPU counters change between two fetches. A script can restart a container or give empty stats.

    These tests use the fakes:
    - **Golden files.** Each fetch writes generic files that match golden CSV files byte for byte. Each import has the expected counts.
    - **Repeat.** A fetch of the same period two times adds no rows. A fetch that stops after its first import and then runs again gives the same data as one fetch. An OpenCost day with a new amount gives a conflict, and the fetch skips the row.
    - **Limits.** A fetch that reaches the row limit or the time limit imports the whole days that it read. It sets `fetched_to` to the end of the last day and gives the note "The fetch continues at the next run." One day above a limit fails with the fix of the connector.
    - **Jobs.** A fetch in its read phase does not stop an import of a file. A cancel in each phase keeps `fetched_to`, and the import that did not commit writes nothing. A delete of a connection cancels its fetch.
    - **Origins.** A metrics file and a connection with the same series give one origin for each day (section 5.1.8). The result does not depend on the import order. The deletion of either import selects the other origin.
    - **Same findings.** The fake Prometheus serves the sample metrics. A fetch then gives the same M5 findings as the sample metrics file.
    - **Docker values.** Two fetches give the expected CPU average. A restart and an interval of more than 2 hours give no CPU sample and the expected note.
    - **Schedule.** With a fake clock, a due connection starts one fetch, and a missed interval starts one fetch only. A second request returns the same job.
    - **Policies.** The rules of `docs/permissions/kubernetes.yaml` equal `AllowedOperations()` of the Kubernetes connector, with no rule for `GET /version` (section 5.9.11).
    - **End to end.** A Go end-to-end test runs `ccd connections add`, `ccd connections test`, and `ccd fetch` against each fake. A failed fetch gives exit code 5.

    The sample data set has Kubernetes files (section 7.1), but no connection. The fakes give each connector a full test, so a demo connection would add code and no test value.
14. **Billing connector tests.** The tests never call a real cloud account. They set `HOME`, `AWS_CONFIG_FILE`, and `AWS_SHARED_CREDENTIALS_FILE` to test folders and clear the other cloud variables. Each billing connector has a fake in `internal/connectors/fakes`:
    - **S3.** An `httptest` server that speaks the S3 REST API for `ListObjectsV2` and `GetObject`. The list is XML, with pages and continuation tokens. The golden folders are FOCUS 1.2 exports in CSV and Parquet, a FOCUS 1.0 export, and a CUR 2.0 export. A legacy report with assembly folders is also a golden folder. The connector uses the real SDK with the path style, static keys, and the address of the fake. Thus the tests use the real middleware and the real transport guard. The fake records the method, the path, and the operation of each request. A script can give 403, `NoSuchBucket`, a 301 with `x-amz-bucket-region`, and a 503 before a 200. It can also give a manifest that changes during the read and a missing data file. Other scripts give a ZIP report and a manifest with a file outside the export.
    - **Azure Blob.** An `httptest` server that answers List Blobs (XML, with `NextMarker`) and Get Blob. It examines `x-ms-version` and the SAS token or the bearer token. Its golden folders have two runs for one month and an earlier month from Export selected dates. They also have a date folder with part of a month and manifests of another type. A golden FOCUS file gives the form of `BillingAccountId` for an EA and an MCA. A script can give 403, `ContainerNotFound`, and a blob that disappears during the read. A fake `az` command prints a golden token, or fails.
    - **BigQuery.** An `httptest` server that answers `tables.get`, `jobs.query`, and `getQueryResults`. It compares each query text with the golden texts. It answers from golden JSON rows, with pages. Its first answer has `jobComplete: false`. A script can give a 403 for `jobs.create`, `bytesBilledLimitExceeded`, a 404 table, and the schema of the standard export. A fake token server answers `POST /token`. The golden credentials are a service account key with a test RSA key and an `authorized_user` file.

    These tests use the fakes:
    - **Golden files.** A fetch of each golden export gives the expected imports. Each import has the expected profile, time zone, and row counts. The totals of each account and month match. The CUR 2.0 tags lose the prefix `user_`. The BigQuery file matches a golden CSV file byte for byte, with credit rows and NUMERIC amounts.
    - **Months.** The first fetch reads the watched months only. A second fetch with no change gives "No new data." and sends only the list requests or the change query. A changed manifest replaces the month. A restated month with fewer rows lowers the totals. The same bytes with a new ETag make no import.
    - **Replacement.** A user file of a month, then a fetch of that month, give the totals of the export. A fetch, then a user file of that month, give the question of section 5.1.7. "Skip" keeps the totals of the export. "Replace" gives the totals of the file, and the next fetch with no change keeps them.
    - **Versions.** Four fetches of a changing month keep two imports of the month. The deletion of the active import restores the import before it. When the first fetch replaced a user file, the deletion of both fetch imports restores the file.
    - **Period check.** A month with charges of another billing period cancels the import and fails the fetch. The Azure fake has an MCA month with late charges of the next billing period.
    - **Other connections.** A fetch of a month that another billing connection holds fails with the text of section 5.12.2. A replaced user file gives the note with the change of the totals.
    - **Overwrite.** A data file newer than its manifest drops the month with the note. A 412 answer to `If-Match` and a changed manifest also drop it. A Data Exports folder with only manifests of the create-new mode fails the test. An object under `<export>/year=` gives the Athena text.
    - **BigQuery months.** A golden row has usage in August and the invoice month September. It arrives in August. It counts in September.
    - **Limits.** The size limit, the row limit, and the time limit stop at a whole month. The note is "The fetch continues at the next run." One month above a limit fails with the fix of the connector. Low limits in the tests replace the real limits.
    - **Guards.** The S3 middleware blocks `PutObject`, `DeleteObject`, and `CopyObject` through the SDK client. It also blocks another bucket and a key outside the export path. The Azure guard blocks a PUT, a DELETE, `comp=metadata`, and another container. The BigQuery guard blocks another query text, a DML text, and an unknown body field. It also blocks a missing or larger `maximumBytesBilled`, `POST .../jobs`, and `tabledata.list`. The token guard blocks another host. The fakes record no blocked request.
    - **Operations.** A full test and a full fetch send only allowed operations. The set of operations that each fake records equals `AllowedOperations()`.
    - **Policies.** The actions of `docs/permissions/aws-export.json` match `AllowedOperations()` of the AWS connector (section 5.12.10).
    - **Setup helper.** The steps and the policy of each connector match golden texts, with values and with placeholders.
    - **End to end.** A Go end-to-end test runs `ccd connections add`, `set`, `set-secret`, `setup --out`, `test`, and `fetch` against each fake.

    - **Quick start.** A fake Cost Explorer is an `httptest` server. It answers `GetCostAndUsage` in the JSON 1.1 protocol, with pages. It examines `X-Amz-Target`. A fake Cost Management server answers the Query API with `nextLink` pages, and can give 429 with the retry headers. These tests use them:
      - A fetch gives the golden CSV file of each month, with joined Azure amounts and sorted rows.
      - An export import of a month supersedes the totals. The next quick-start fetch skips the month and sends no request for it.
      - A user file of a month replaces the totals with no question, also with "Skip".
      - With all watched months held, a fetch sends no request and gives the note of the end.
      - The request limit stops at a whole month. The note gives the number of Cost Explorer requests.
      - The anomaly rules find a service spike in the totals. The optimization rules ignore the totals.
      - An export replaces the totals of October with other service names. No service finding occurs at the change (section 5.4.2, "Origin kind").
      - Golden Azure answers for an EA (`PreTaxCost`) and an MCA (`Cost`). A billing account ID that differs from the export fails the test.
      - The guards block `CreateAnomalyMonitor`, a `Filter`, another `GroupBy`, the POST of an export run, and another body field.

    The sample data set does not change. The golden exports of the fakes give each billing connector a full test.
15. **Plugin tests.** The tests use the examples in `examples/plugins/` and a test program in `internal/plugins/testdata/badprogram/`. Each test sets `HOME` to a test folder, so the plugin folder is a test folder. The tests build the WASM rule and the programs with `go build` into `t.TempDir()`.
    - **Examples.** Each example installs with no problem. The mapping profile reads its CSV file with the expected rows. The YAML rule and the WASM rule make the expected findings on a small golden data set in `internal/plugins/testdata/`. The same data with two run dates gives the same findings. `static_inventory` gives an import with the expected inventory records.
    - **Manifest.** Each problem of the table of section 5.11.1 gives its text. A loose file in the plugin folder gives a problem line. A symbolic link in a plugin folder makes it invalid. A name that is not the folder name makes it invalid. An install with an error leaves no folder. `--replace` changes the state `on` to `changed`.
    - **YAML escapes.** Each query below fails the validation or the run. The test proves that no file outside the sandbox changes and that a fake HTTP server records no request:
      - `read_csv` of a file in the test folder, `read_text('/etc/hosts')`, `glob('/*')`, and `FROM 'file.csv'`.
      - `read_parquet` of the URL of the fake HTTP server, and `INSTALL httpfs` and `LOAD httpfs`.
      - `ATTACH` of the workspace database file, and `ATTACH ':memory:'`.
      - `COPY daily_cost TO 'out.csv'` and `EXPORT DATABASE`.
      - `PRAGMA enable_external_access = true`, `SET enable_external_access = true`, `RESET enable_external_access`, and `SET lock_configuration = false`.
      - `SELECT 1; DROP TABLE daily_cost`, `CREATE TABLE`, and `PIVOT`.
      - `now()`, `current_date`, `random()`, `uuidv4()`, `uuidv7()`, `current_localtimestamp()`, `localtimestamp`, `current_query()`, `txid_current()`, `current_transaction_id()`, `nextval`, `ago`, and `USING SAMPLE`.
      - The table functions `enable_logging`, `enable_profiling`, `truncate_duckdb_logs`, `checkpoint`, `query`, `query_table`, `json_execute_serialized_sql`, `duckdb_settings`, and `duckdb_secrets`. Also `current_setting('secret_directory')`, `write_log`, `sleep_ms`, `pg_sleep`, the views `pg_settings` and `main.duckdb_tables`, a `WITH` table with the name `pg_settings`, and `DESCRIBE`.
      - A query of the AI log table, which the sandbox does not have.
      - A long query stops after 10 seconds with the reason of section 5.11.7. An example is a cross join of `range(1e9)` with itself. The next rule runs.
      - A query that needs more than 1 GB fails with the memory reason and writes no file.
      - `repeat('x', 4e9)` fails with the memory reason in less than 12 seconds, at the validation and at a run. A `regexp_replace` on 300 million characters fails with the time reason in less than 12 seconds. The host kills the rule process, and the next rule runs.
      - A second scan of the same plugin does not validate its rule again.
      - A kill of the rule process during a run gives "The rule sandbox stopped during the query." The next rule starts a new process, and the close of the session gives no error.
      - Control characters in a value of a template and in a WASM result text do not reach the finding. The CLI deletes them from the finding texts.
    - **WASM escapes.** Test modules in Go try these actions. Each one fails, and the host stays healthy:
      - Open `/etc/hosts` and a file in the workspace. The open gives an error.
      - Read `HOME` and `CCD_SECRET_AI_API_KEY`, which the test sets. Both are empty.
      - Read the clock in two runs on different days. The time is the same.
      - An endless loop stops after 10 seconds with "The rule took more than 10 seconds."
      - A loop that allocates memory stops at 256 MB with "The rule stopped with an error."
      - A module that imports `env.http_get` is not valid.
      - These results give `failed` with the check: no currency in a finding, 1,001 findings, and an unknown query function.
    - **Programs.** The test program has modes that its config selects:
      - A different protocol version gives the handshake text of section 5.11.6.
      - A crash during `Fetch` fails the fetch. `fetched_to` keeps its value.
      - A program that sleeps passes the time limit (a low limit in the test). The host stops the process, and no process of the program stays.
      - A program that starts `sleep 30` during `Fetch`. On Unix, the sleep process stops before the fetch returns.
      - A cancel of the fetch job stops the process in 2 seconds.
      - A path with `..` fails the fetch. An absolute path and a link to an outside file also fail it. The import phase does not start.
      - The program prints its environment to standard error. The log has no `CCD_SECRET_` variable and no secret of the connection.
      - A `state_json` that is not JSON fails the fetch.
    - **Trust.** A rule plugin and a program are off after the install. An enable with an old hash gives 409. A change of one byte of a file after the enable gives `changed`. The next analysis run gives the rule `turned_off` with the reason of section 5.11.2. A test of the program fails with the same text. A disable and a removal keep the findings of the rule and their detection state. A removal of a program marks its connections as deleted, and their imports stay.
    - **Runner.** A plugin rule gets the "Rule updated" history line after a new version. A failed plugin rule does not stop the analysis run.
    - **Generated code.** `make proto-check` passes on a clean tree.
    - **End to end.** A Go end-to-end test runs `ccd plugins install`, `enable --yes`, `ccd analyze`, `ccd findings`, `disable`, and `remove` for the YAML rule. It also adds a connection of `static_inventory` and runs `ccd fetch`.

### 10.5 Performance targets

| Operation | Target on a 2023 laptop |
|---|---|
| Import of 1 million rows | Less than 30 seconds |
| Overview query on 5 million rows | Less than 1 second |
| Explore query on a rollup tag key, 5 million rows | Less than 1 second |
| Full analysis run on 5 million rows | Less than 20 seconds |
| Import of 1 million metric samples | Less than 30 seconds |
| Full analysis run with 10 million metric samples | Less than 20 seconds |
| Fetch and import of 1 million metric samples from the fake Prometheus | Less than 60 seconds |
| Fetch and import of one month with 1 million cost records from the fake S3 (Parquet) | Less than 60 seconds |

The daily rollup makes these targets possible. A query that reads cost records directly has no target. The UI warns the user before such a query.

### 10.6 Extensibility and plugin trust

Section 5.11 describes the plugin types. The trust rules depend on the type:

1. **Mapping profiles** are data. The tool loads them with no warning and no enable.
2. **YAML rules and WASM rules** run in a sandbox. They cannot send data or read files. The user enables each one, because its findings appear in the UI. The enable dialog shows the name, the version, the first 12 characters of the hash, and the text: "This rule runs in a sandbox. It can read your cost data but cannot send it anywhere."
3. **Connector programs** run as separate processes with the permissions of the user. They can use the network and the files of the user. The user enables each one. The enable dialog shows the name, the version, the hash, the permissions list of the manifest, and the text: "This program is third-party code. It runs with your user permissions and can send data over the network. The tool cannot limit its requests."
4. The `plugin_state` table records each enable with the plugin hash (section 5.11.2). If a file changes, the host disables the plugin until the user enables it again. The reason is "The files of this plugin changed after you enabled it. Enable it again to trust the new files."
5. Milestone M7 has no signatures. The hash shows only that the files did not change after the enable. It does not show who wrote them (section 5.11.8, "Risks").
6. Built-in rules and connectors are part of the executable. They follow all rules in this document.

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
│   ├── connectors/         # connections, fetch, schedule, and the operation guard
│   │   ├── prometheus/     # one package for each built-in connector: also opencost/, kubernetes/, docker/
│   │   ├── awsexport/      # billing connectors (M8): also azureexport/, bigquery/
│   │   ├── awscostapi/     # quick-start connectors (M8): also azurecostapi/
│   │   ├── billing/        # watched months, change state, limits, and setup steps of the billing connectors
│   │   └── fakes/          # fake servers for connector tests
│   ├── plugins/            # plugin folder scan, manifests, trust state, YAML rule sandbox, WASM host (wazero), program host (go-plugin)
│   │   └── testdata/           # golden data set, test program, and test modules of the escape tests
│   ├── secrets/            # keychain, environment, and file stores
│   └── sample/             # synthetic data generator and expected findings
├── sdk/
│   ├── rule/               # Go SDK for WASM rules (ABI ccd-rule/1)
│   └── connector/          # Go SDK for connector programs (wraps go-plugin)
├── proto/
│   ├── buf.yaml            # buf module of the .proto files
│   ├── buf.gen.yaml        # code generation with fixed versions (make proto)
│   └── connector/v1/       # connector.proto and the generated Go code, kept in the repository
├── examples/
│   └── plugins/            # one example plugin of each type, used by the tests
├── web/                    # React app (see section 13), embedded in the executable
├── mappings/               # built-in mapping profiles (YAML)
├── docs/                   # user and developer documentation
│   └── permissions/        # minimum read-only policies for each connector, embedded in the executable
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
| M5: Metrics | Metrics and inventory import, resource identity, the optimization rules except `optimize.k8s_requests`, the savings component with user prices and assumption overrides, and measured savings. `optimize.k8s_requests` exists with the status `missing_data`, and its line names the Kubernetes and OpenCost connectors. Anomaly findings need no savings estimate, so the savings component comes with the first rules that make estimates. |
| M6: Connectors | Connections with secrets, tests, fetches, and a schedule (section 5.9). The operation guard. The Prometheus, OpenCost, Kubernetes, and Docker connectors, and the permission policies in `docs/permissions/`. The Kubernetes metric names, the origin rule of metric samples, and the rule `optimize.k8s_requests` with its savings estimate. The Kubernetes files of the sample data (section 7.1). Settings > Connections, the connections on the Data screen, `ccd connections`, and `ccd fetch`. |
| M7: Plugins | The plugin folder, the manifest, the install, and the removal (section 5.11.1). Plugin trust with the pinned hash (section 5.11.2). Mapping profiles, YAML rules in the DuckDB sandbox, WASM rules with the ABI `ccd-rule/1`, and connector programs over gRPC. The status `failed` of a rule. The Go SDK in `sdk/`, the `.proto` file and its generated code, and the examples in `examples/plugins/`. The migration 0011. Settings > Plugins, the plugin rules in Settings > Rules, the programs in Settings > Connections, `GET`, `PUT`, and `DELETE` on `/plugins`, and `ccd plugins`. No signatures. |
| M8: Automatic billing fetch | The billing connectors of section 5.12: AWS (FOCUS, CUR 2.0, and legacy CUR in S3), Azure (FOCUS in Blob Storage), and Google Cloud (BigQuery). The quick start from the cost APIs of AWS and Azure (section 5.12.11). Watched months, full replacement of changed months, and the cleanup of earlier versions. The partitions of a billing connection in the import flow. The AWS CUR 2.0 profile. The guards, the credentials, the setup helper, and the permission policies. They are connections with the schedule of milestone M6, in Settings > Connections and on the Data screen. The origin kind of the daily rollup (migration 0010). |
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
| Potential savings | Range bar with hatch | `120.00–310.00 USD a month, potential` |
| Measured savings | Solid `down` fill | `214.00 USD a month, measured` |

Every chart with more than one value type shows a legend with these marks.

The server writes its texts in English, for example the finding titles, the summaries, the savings formulas, and the assumptions. The UI shows the numbers in these texts in the number format setting. Each number keeps its decimals. An example is "rose 15,0 %" for the number format de-DE. Whole numbers, names, IDs, dates, and times do not change, for example "vm-standard-4" and "Sep 6".

Each number field of the UI uses the number format setting too: the rule limits, the assumptions of a savings estimate, and the prices. A field shows its value in this format, for example "12,5" for de-DE. The field accepts only the decimal separator of the format. It does not accept group separators, because "1.000" is 1000 in de-DE but 1 in en-US. The errors give their examples in the same format:

- A text that is not a number: "Enter a number, for example 20 or 3,5."
- A number with group separators: "Enter the number without thousands separators, for example 1000 or 3,5."
- A number with the decimal separator of another format, for example "12.5" in de-DE: "Use "," before the decimals, for example 3,5."

The API always receives the decimal with a point.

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
- **Findings.** It shows the ranked list of things to examine. The link shows the open count, for example "Findings (9)", only when findings are open. Thus no empty space follows the link.
- **Reports.** It lets the user export a report.
- **Data.** It shows the imports, the connections, the data coverage, and the mapping profiles.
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
- The export help link opens short guides for each cloud provider. Each guide ends with "The tool can also fetch this bill each day. Add a billing connection or a quick start in Settings." The link opens `/settings#connections`.
- The text link "Fetch your bill each day" opens `/settings#connections`. It is a link, so the sample stays the one primary action.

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
- The proposal can find no date column and no cost column. Then the step asks: "This file has no cost or date columns. Is it a billing export?" The action "Choose another file" cancels the import and returns to step 1. If the header fits a metrics or an inventory file, the step adds "It has the columns of a metrics file. Change the File type to Metrics." and the action "Change to Metrics" (section 5.1.8).
- The note "Picked because the column names match: …" stays while the profile of the proposal is the choice. It also stays when the user continues the import later or returns to this step.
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
- **Month of a billing connection (M8).** A partition of a billing connection (section 5.1.7) uses the same question. The question names the connection, and "Skip" is the default:

  ```text
  September 2026 for account 111122223333 comes from the connection AWS billing.
    (•) Keep the data of the connection and skip these 12,402 rows
    ( ) Replace September 2026 with this file
  ```

  The help text of "Replace" says "The connection replaces it again when the export of September changes." The commit takes one choice for all conflict partitions. Thus one question names all of them, the partitions with changed rows and the partitions of connections.

  "Keep" commits also when no row is new. Thus the import records the choice, and the file counts as imported. The button then names the rows that it skips, for example "Skip 12,402 rows". The result names the connection and the month, for example "Imported 0 rows. Kept the data of the connection AWS billing for September 2026." After "Replace", the result says "Replaced September 2026 of the connection AWS billing with this file."
- An optional field can be empty in every row. Then it is one note about the file, for example "Sub-account is empty in this file." The note has no rows to show.
- The user can keep the old data when no row is new. Then the button says "Nothing new to import" and is off. The button keeps the same width for both choices.
- "Cancel import" is in the page header from step 2. Before step 2, nothing has started, so the header has no action. After the cancellation, the flow goes to step 1 and says "Cancelled the import. The tool wrote nothing."
- Another tab or window can commit the same import. The flow then shows the real state when the window gets the focus again. It also shows it when its own commit fails: "This file is already imported (…)" with "Open that import".

**Step 4: Import.** The import runs as a job. A progress bar shows the step and the percent. "Cancel import" stops the job and writes nothing. The user can leave the page. The top bar then shows the progress.

At the end, a message says "Imported 12,402 rows. 3 new findings." with the actions "Open overview" and "See findings". If the analysis run detected ended findings again, the message adds "2 findings are back." The message shows one time, in the page. After a reload of this step, the count of new findings comes from the first analysis run that started after the commit.

- If the commit ends before the cancellation, the rows stay. The flow then says "The import finished before the tool could cancel it."

**Metrics and inventory files.** The same four steps apply, with these differences:

- **File type.** Step 2 shows "File type: [ Metrics ▾ ]" next to "Saved profile". The tool detects the type (section 5.1.8). A change of the type loads a new proposal. The selector keeps its place and its width, so a change does not move it.
- **Fields.** Step 2 shows the fields of the type. For metrics: "Required: Resource, Time, Metric name, Value. Optional: Unit, Labels." For inventory: "Required: Resource, Resource type, Observed at." The other inventory fields are optional.
- **Step 3 lines.** Examples are "84,000 samples are ready to import.", "6 metric resources have no link to the bill. Rules cannot use them. You can match them after the import.", and "1,200 samples are already in the workspace. The tool will skip them." The line "… samples differ from samples already in the workspace." follows that line. Metrics and inventory have no question about restated charges.
- **Example rows.** The columns of the example rows depend on the type. Billing rows show Row, Charge date, Service, and Cost. Metric samples show Row, Resource, Time, Metric, Value, and Unit. Inventory records show Row, Resource, Type, State, and Observed at. A field with a problem and no column of its own adds a column with its value, for example "Retention days". On a narrow screen, a metrics or inventory table shows the row, the resource, and the column with the problem. Step 3, the import detail, and `ccd imports show` use the same columns.
- **Duplicate file.** For metrics and inventory, the message counts the samples or the records of the earlier import. An example is "This file is already imported (Oct 2, 2026, 365 samples)."
- **Button.** The button names the count, for example "Import 84,000 samples" or "Import 1,920 records".
- **Step 4.** The message is "Imported 84,000 samples. 2 new findings." If some aliases have no link, the message adds the action "Match resources".
- The first start screen stays for billing files only.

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
│ What to check next                                  See all 9 findings in USD│
│                                                                              │
│ GPU gpu-node-1 is idle in 50 % of its hours   160.00–400.00 USD  High conf.  │
│ New service: Vector DB, 190.00 USD            Cost increase      High conf.  │
│ Logs in logs-archive-eu may be kept too long  95.75–395.96 USD   Medium conf.│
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

**Answer sentence.** The tool writes this sentence from analytics results with a fixed template. It is not AI text. Its variants include "less than", "about the same as" (change below 2 %), and "This month is not complete. It has 10 of 31 days." for partial periods. A past month with missing days gets "October has data on 6 of 31 days." in place of that note.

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
- Quick-start totals and bill line items can name a service differently (section 5.4.2, "Origin kind"). When the periods have both, the notes of the answer say "Service names of quick-start totals differ from the names in the bill." Explore has the same note. When an account has totals in one period only, its changes are one row "Total of account 111122223333". The note then says "November has totals only, from AWS cost totals. The changes show only the total of account 111122223333." This note takes the place of the general note. The row opens the records of the account.
- A month that is not complete compares its settled days with the same days of the earlier month. An example is October 1 to 8 and September 1 to 8. The caption names these days. A note says why: "October is not complete, so the bars compare its first 8 days with the same days of September." The answer sentence still compares the daily averages of the whole months.
- If the two periods have data on a different share of their days, the totals do not compare. The changes then have no `up` and `down` colors. The note adds "Thus the bars have no up or down colors."
- A value is "New" only when the earlier period has data on all its days. A value is "Removed" only when the later period has data on all its days. Otherwise a missing day can hold the cost of the value. The same rule applies to each account of the currency. An account with no data on some days of a period gets a note, for example "kunde-österreich has no data for August."

**Stable layout.** The answer sentence and its notes keep the room of the longest real answer at the width of the page. Thus a new answer does not move the bridge chart. List cost gets more room, for its note about the costs with no list cost. While a changed question loads, the previous answer stays, dimmed.

**What to check next.** This section shows the top three open findings by priority. Each row opens the finding detail. The link names the currency of the Overview, because the list has only the findings in that currency, for example "See all 11 findings in USD".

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
- **Partial periods.** If a period has missing or provisional days, the chart shows them. A note under the sentence also says so. The notes keep the room of the longest real notes at the width of the page. Thus a new period does not move the table. On a screen narrower than 390 px, the "Columns" menu has its own line below the breadcrumbs.
- **Slow views.** A tag key outside the daily rollup reads the cost records. Before the query runs, a note says "This view can be slow on large data."

#### 13.5.5 Findings list

The Findings list answers "What should we investigate or change next?".

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Findings                                                                     │
│ 9 open. Potential savings: 430.00–780.00 USD a month.    How we rank these ▾ │
│                                                                              │
│ [ Open 9 ] [ Acknowledged 2 ] [ Dismissed 4 ] [ Resolved 1 ] [ Ended 2 ]     │
│ Type: [ All ▾ ]  Confidence: [ Any ▾ ]  Currency: [ USD ▾ ]                  │
│                                                                              │
│    Finding                         Impact            Confidence  Change risk │
│ 1  GPU gpu-node-1 is idle in 50 %  160.00–400.00 USD High        High        │
│    of its hours                                                              │
│ 2  New service: Vector DB, 190.00  +190.00 USD       High        –           │
│    USD                                                                       │
│ 3  Logs in logs-archive-eu may be  95.75–395.96 USD  Medium      High        │
│    kept too long                                                             │
│ 4  Instance api-7 may be oversized 90.00–150.00 USD  Medium      Medium      │
│ 5  Object Storage grew 42 % in 3   +124.00 USD       Medium      –           │
│    weeks                                                                     │
│ ...                                                                          │
│                                                                              │
│ ▸ 4 rules did not run. Add data to run them.                                 │
└──────────────────────────────────────────────────────────────────────────────┘
```

- The numbers in the first column show the priority rank. The rank is a real order, so numbers are appropriate here.
- "How we rank these" expands to show the priority formula in plain words. The text is "Costs that continue, and events that ended in the last 30 days, come first. Events that ended more than 30 days ago come after them. In each group, the tool sorts by the impact, reduced for lower confidence and higher change risk." The formula line gives the factors of section 5.6.
- The risk column has the name "Change risk", because it is the risk of the change, not of the cost.
- **Potential savings total.** The line under the title gives the total of section 5.5 for the shown currency. It counts each resource one time, and only open, active findings. The total uses the same type, confidence, and currency filters as the list. Findings with no estimate add a note. An example is "3 findings are not estimated." With no optimization findings in the workspace, the line shows only the open count. With more than one currency, each currency table has its own line. The line is in the caption, under the name of the table. A table with no savings in the list says "No potential savings in this list.", so the tables do not move when a filter changes.
- **Address.** The currency in the address can be in lowercase, for example `?currency=usd`.
- **Type filter.** The values are "All", "Cost increases" (anomaly rules), and "Potential savings" (optimization rules). The address uses `type=increase` and `type=savings`.
- **Long titles.** A title wraps to a second line. The other cells stay on the first line.
- Anomaly findings show a cost increase, not savings. The column has the name "Impact", because it shows monthly amounts and one-time totals. Each cell shows its unit with the label from section 5.4.4. Examples are "+190 USD, a month if it continues" and "+64 USD, one-time, ended Aug 26". The date of a label stays on one line.
- **Currencies.** Each currency has its own table. The table of the main currency comes first (section 5.6).
- **Loading.** The page shows the list, the tabs, and the filters when it knows that the workspace has cost data. The section "Rules that did not run" shows after the list. Thus no part of the page shows and then moves or disappears. While a new filter loads, the earlier rows stay in place, dimmed. On a phone, the line under the title keeps the height of the savings text. Thus the tabs do not move when a filter hides it.
- **Ended.** An open finding that the latest analysis run did not reproduce moves to the Ended list. Its row says "Not detected since Oct 12". If the run used other limits, the row says "Ended: no longer passes the limits you set" (section 5.6). If a later run detects the condition again, the finding returns to Open.
- **Date line.** Each row has a date line under its title. An event shows its days. A finding of a continuous rule shows "First found Oct 2, 2026".
- **Rule that is off.** A rule that is off does not examine its findings again. Their rows show: "The Spikes rule is off in Settings, so the analysis does not check this finding again." A link opens the rule in Settings.
- **Dismissed with a suppression.** A dismissal can make a suppression. The row of that dismissal shows the expiry of the suppression. It also has the link "Manage the suppression in Settings".
- **No cost data.** A workspace with no cost data gets only this text: "No cost data yet. Import a billing file or try the sample data." The links are "Import a billing file" and "Try the sample data". The tabs, the filters, and "How we rank these" do not show.
- **Hidden by suppression.** The Dismissed list includes findings that a suppression hid. Each row names the finding whose dismissal made the suppression. It also gives the expiry date. An example is "Hidden until Jan 23, 2027 by the suppression from “Data Transfer cost in prod-main spiked on Aug 26”." The action "Delete suppression" has the color of a link. The undo message of the delete says how many findings the suppression hides again.
- **New analysis runs.** A run can start in another tab or in the CLI. A visible tab asks for the latest analysis run every 15 seconds. When a new run ends, the tab gets the findings again. A tab also gets the findings again when it gets focus.
- **Rules that did not run.** This section lists each rule with the status `turned_off`, `missing_data`, or `not_enough_history`. Each line says what data would let it run, with a direct action:

  > Idle compute: needs CPU metrics. [Import a metrics file]
  > Log retention: needs metrics or inventory with a link to the bill. [Match resources]
  > Spending outside working hours: needs hourly data and a schedule. [Set a schedule]
  > Spikes: needs 14 days of history. You have 9.
  > Kubernetes requests: needs Kubernetes requests, usage, and allocated cost. [Add an OpenCost connection]

  "Add an OpenCost connection" opens `/settings?add=opencost#connections`, with OpenCost chosen in the panel.

  A plugin rule with the status `failed` shows its reason and adds "Ask the author of the plugin, or disable it in Settings > Plugins." "Settings > Plugins" is a link to `/settings#plugins`.

- **Data that a rule did not examine.** The same section also lists evaluated rules that did not examine some data, with their notes (section 5.4.1). Its summary then says "N rules did not run or omitted some data."
- **Empty list.** The text is "No open findings. The last analysis ran on Oct 10 at 09:12 on 120 days of data." with the action "Run analysis again".

#### 13.5.6 Finding detail

The finding detail is a full page with its own URL. A user can link to it. It has a main column with the explanation, and a narrow margin column with the actions.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ ‹ Findings                                                                   │
│                                                                              │
│ Logs in logs-archive-eu may be kept too long           [ Acknowledge ]       │
│ Log retention rule. First found Oct 2. Open.             Dismiss...          │
│                                                          Mark resolved       │
│                                                          Ask about this      │
│ What we saw                                                                  │
│ Stored logs grew from 3.9 TB to 5.2 TB in 6 weeks.                           │
│ They grew in 5 of the last 6 weeks. New logs arrive                          │
│ at 31.0 GB each day. The inventory has no retention                          │
│ setting for this bucket.                                                     │
│ [Chart: daily stored size, growth weeks highlighted]                         │
│                                                                              │
│ Why it may matter                                                            │
│ Storage cost often continues to grow until someone sets                      │
│ a retention or lifecycle rule. At this rate it adds                          │
│ about 25.00 USD each week.                                                   │
│                                                                              │
│ Evidence                                                                     │
│ E1  Stored size, last 6 weeks       3.9 → 5.2 TB          See samples        │
│ E2  New logs each day               31.0 GB               See samples        │
│ E3  Retention setting               Not in inventory      See record         │
│ E4  Cost, last 30 days              413.20 USD            See records        │
│                                                                              │
│ How we estimated this                                                        │
│  baseline_cost      = 413.20 USD a month  (observed)                         │
│  avoidable_expected = 413.20 × (1 − 31.0 GB × 90 ÷ 5,200 GB)                 │
│                     = 191.50 USD                                             │
│  Assumptions                                                                 │
│   Keep logs for                     90 days     Default     Change           │
│   New logs each day                 31.0 GB     Observed                     │
│  Price: from your bill                                                       │
│  Potential savings  95.75 ────●──── 395.96 USD a month                       │
│                                                                              │
│ Confidence: Medium                                                           │
│  Stored size grew in 5 of the last 6 weeks. The inventory has no             │
│  retention setting, so the tool cannot tell if the growth is planned.        │
│                                                                              │
│ Risk: High                                                                   │
│  A retention rule deletes old logs. Make sure nothing reads them.            │
│  The tag env=prod raises the risk.                                           │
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
│  Oct 9   Updated by analysis run 17: savings went from 172.10 to 191.50 USD  │
│  Oct 12  Rule updated from version 1.2 to 1.3                                │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Evidence marks.** Each evidence item has a number (E1, E2, E3). The chart and the text mark the same data with `marker` and the same number.
- **Chart period.** The chart starts at the start of the baseline, so that it shows the baseline and the finding. If the rule gives a usual cost for one bar, the chart shows a dashed line at that value. While the chart loads, its place has the height of a chart. Thus the facts below it do not move.
- **How we estimated this.** Only optimization findings have this section. The formula shows in Mono with each input value. Each assumption shows its source: "Observed", "Your setting", or "Default".
  - "Change" opens a field in the same row, with the unit and the range, for example "Allowed: 7 to 3,650 whole days". The row keeps its height, so nothing below it moves. On a phone, the name, the value, and the actions each have their own line, and no word breaks.
  - "Save" sends the value. The range and the formula update at once, and the history gets a line. A value outside the range shows its error in the place of the range. The status message reads each successful save, also when its text is the same as the message before.
  - "Reset" shows for a value with the source "Your setting". It deletes the change.
  - "Smaller type" of an oversized finding is a text field. It suggests the SKUs of the bill and the types of the user prices. The current type is not a suggestion (section 5.5).
  - The range shows its unit one time: "95.75 ──●── 395.96 USD a month", under the label "Potential savings".
  - The price source shows in plain words: "Price: from your bill", "Price: your price for vm-standard-2", or "Price: list price in your bill".
- **Metric evidence.** An evidence item from metrics has the action "See samples". It opens the records drawer with the samples: time, metric, value, source file, and row, with "Download CSV". An inventory item has the action "See record" and shows the record with its file and row. A volume with no attachment says only "Not attached".
- **Chart of an optimization finding.** The chart shows the daily p95 and the daily maximum of the main metric. It covers the observation window. The limit of the rule is a dashed line. The scale shows the top, the middle, and 0, with a dotted line at the middle. For Kubernetes requests, the dashed line is the "CPU p95 limit" (section 5.4.3). For log retention, the chart shows the daily stored size. For idle GPUs, the chart shows the share of idle hours of each day. The "Minimum idle share" is the dashed line. For inference unit cost, the chart shows the daily total of requests or tokens of both windows, with no limit.
- **No price data.** If the price source is `none`, the section says: "Savings not estimated. The tool has no price data for this resource. Add a price in Settings to get an estimate."
- **Impact.** The impact line shows the label from section 5.4.4, for example "a month if it continues" or "one-time".
- **Confidence and risk** are words with a reason, never color alone.
- **Next steps** use the template for the cloud provider of the scope. If no template exists, the steps are generic, and the page says so.
- **Dismiss** opens a short menu with the reasons "Expected cost", "Not relevant", "Wrong finding", and "Other...". The reason "Expected cost" also asks for a duration: 30 days, 90 days (default), or no expiry. The note explains the effect: "Future findings from this rule for this scope stay hidden for 90 days. You can still see them in the Dismissed list."
- **Mark resolved** records the resolve date. On an optimization finding, the page then shows: "Measured savings need complete data up to Dec 6, 2026." The date is the resolve date plus 36 days (section 5.5). An anomaly finding shows no such line. After that, the impact line shows the measured value in `down` color. It also shows the value for each unit of usage and the caveats. An example caveat is "Usage grew 12 % in the same period". If the tool cannot measure the result, the line says why.
- **Undo.** Each review action shows an "Undo" message for 10 seconds. The History section can also reverse each action.
- **Review actions stay in place.** The first action is "Acknowledge" for an open finding and "Reopen" for a reviewed finding. The review status and its date, for example "Acknowledged on Oct 12.", show one time, on their own line under the title.

  The note of a dismissal gives the reason and until when future findings stay hidden. This note and the actions "Dismiss" and "Mark resolved" use the same place below the first action. The place keeps the height of the actions when they hide. Thus "Acknowledge", "Mark resolved", and "Reopen" do not move the actions or the explanation. A dismissal note with more lines than the actions makes the place taller. Then the content below the place moves by those lines.
- **Focus.** An action can remove the control that has focus. Focus then goes to the first review action. The page does not scroll when that action is in view.
- **Dismiss menu.** On a short screen, the open menu scrolls into view, so that its "Dismiss finding" button shows.
- **History.** A line of measured savings names the run one time. An example is "Analysis run 21: Measured savings: 12.00 USD a month." A dismissal that made a suppression says until when future findings stay hidden. If the user undid the dismissal, or the suppression no longer exists, the line does not say it. Undone review actions with the same text in a row show as one line with a count, for example "Acknowledged (3 times, each undone, last on Oct 12)".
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
- **Evidence chips.** `[E1]` opens the evidence in the records drawer, above the Ask panel. The view is the same as on the finding page. Evidence from metrics or inventory opens the samples or the inventory records of the resource. Other evidence opens the cost records of the query. `[F1]` opens the finding. Its label is the title of the finding, the same as on the Findings screen. Escape closes the records drawer and puts focus on the chip again. The URL state is then `?ask=1&records=<query_ref>`. The chips are buttons in the tab order.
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
- **Narrow screens.** Below 640 px, the panel covers the full screen. The question field stays above the on-screen keyboard. The back button closes the panel. Below 480 px, "Send" goes below the note under the field. Thus the note does not become a narrow column.
- **Conversation.** Follow-up questions use the earlier answers. "New conversation" starts again. It shows one time, in the header. The panel shows only the latest conversation, and the AI log keeps the earlier ones. The note under the field says "Question 3 of 10". A question with no answer does not count (section 5.8.5).

  After 10 questions, the note says "This conversation is full." in the same place, and the place of "Send" starts a new conversation. Thus the footer keeps its height. A change to the endpoint, the model, or the mode also ends the conversation (section 5.8.5). Its note shows below the suggested questions, so that a late note does not move them. The note shows only for a conversation that the panel showed. A new panel starts a new conversation with no note.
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

  In guided mode, "Show full data" shows the exact evidence bundle. In tool mode, the sheet lists the data that the model can ask for, one plain line for each kind. When the question has stand-in names, a note under the question says what they mean. After each answer, "What was sent" shows the exact requests. Each request is in a box that scrolls and is in the tab order. A local endpoint needs no consent.

- **Suggested questions.** The suggested questions are "Why did spending change last month?", "Which services explain the change?", "What should I check first?", and "What data is missing?". On a finding page, the panel offers "Why did this happen?" and "What should I check first?". From milestone M5, the list adds "Where can we save money?". On an optimization finding, the panel also offers "How did you estimate the savings?".
- **Errors.** The error text is "The model did not return a valid answer. The evidence is below. Try again or rephrase the question." An answer with no statements gets the same text (section 5.8.6). The evidence list below the error has E-links. "Try again" sends the question again.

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

  A CSV report has no answers. Thus the CSV format disables the option. The note under the option says: "A CSV report has no AI explanations. It has only one row for each finding." The note takes the place of the help text, so the form does not move.

  The preview never calls the model. It says "The model writes the AI explanations at export." An export with a failure of the AI provider stores nothing. An export with no valid answer of the model also stores nothing. The screen shows the fix of section 5.7.
- The report uses the same tokens, cost-kind marks, and print styles. It is a calm document that a manager can read.
- If the export takes more than 300 ms, the status line next to "Export report" says "Exporting…". After export, the same line says: "Exported report-2026-09.html.". Thus the message does not cover "Earlier reports". All messages of the screen end with a full stop.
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
│ File               Type       Imported Period    Rows     Skipped  Problems  │
│ billing-sep.csv    Billing    Oct 2    Sep 1–30  12,402   1,204    3 rejected│
│ billing-aug.csv    Billing    Sep 3    Aug 1–31  11,870   0        –         │
│ metrics-sep.csv    Metrics    Oct 3    Sep 1–30  84,000   0        –         │
│ inventory-oct.csv  Inventory  Oct 3    Oct 3     1,920    0        –         │
│                                                                              │
│ Connections                                                                  │
│ AWS billing s3://my-billing/…  Fetched 3 hours ago: No new data   Fetch now  │
│ Prometheus  127.0.0.1:9090  Fetched 2 hours ago: 86,400 samples   Fetch now  │
│ OpenCost    127.0.0.1:9003  Failed 1 hour ago: Nothing answers    Fetch now  │
│                                                                              │
│ Resource matching                                                            │
│ Metrics: 214 resources have a link, 6 do not.        Match resources         │
│                                                                              │
│ Mapping profiles                                                             │
│ Generic FOCUS (built-in), Sample data (built-in), My AWS export              │
└──────────────────────────────────────────────────────────────────────────────┘
```

- A click on an import opens its detail. The detail shows the source file, the fingerprint, the mapping profile, the source time zone, and all counts. It also shows these items:
  - The source partitions.
  - The records that a replacement superseded.
  - Rejected rows with reasons, and one "Download rejected rows" action for all of them.
  - A link to Explore for that import.
- **Resource matching** opens the Resource matching screen (see below). The line names each kind, for example "Metrics: 8 resources have a link, 105 do not. Inventory: All 4 resources have a link." With no cost data, no resource can have a link. The line then adds "Import a billing file. The tool links the resources after the import." and has no "Match resources" action.
- **Metrics coverage.** One line under the coverage bars gives the metrics and the inventory. An example is "Metrics: 220 resources, Sep 1 to Sep 30. Inventory: observed Oct 3." With none, the line says "No metrics or inventory yet. Optimization rules need them." with the action "Import a file". The line shows also when the workspace has no cost data. The sample dates and the observation date use only times that are not in the future. An import warns about a later time, so that time does not show here.
- **Metrics and inventory imports.** The "Type" column names the file type of each import. The "Period" column shows the dates of the samples or of the observations. "Rows" counts the samples or the records. The detail has no source partitions and no totals. It shows the count of samples for each metric name and the number of aliases with no link.
- **Delete of an import with no active records.** The dialog says "This import has no active records. Totals do not change." An example is a file whose months all stay with a billing connection.
- **Delete of a metrics or inventory import.** The dialog is "Delete metrics-sep.csv? This deletes 84,000 metric samples. Totals do not change. Findings update after the deletion." The dialog stays, because findings change.
- **Connections.** The section lists the connections of section 5.9, sorted by name. A row shows the name, the place, and the result of the last fetch. A failed fetch shows its text, for example "Failed 1 hour ago: Nothing answers at 127.0.0.1:9003." The time of the next fetch shows under the result, for example "Next fetch at 14:00". A connection that is not ready says "Not tested. Test it in Settings." with a link to the connection in Settings. After a failed test, the text is "The test failed. Test it in Settings." A connection that is not ready can have a failed last fetch. Its text then shows under this text, for example "Failed just now: Nothing answers at 127.0.0.1:9090." A connection that is not available on this server says "Needs a server on 127.0.0.1." and has no "Fetch now" (section 5.9.2). Each other row has "Fetch now". It is a text button, because "Import a file" stays the primary action of the screen. While a fetch of the connection waits or runs, the button says "Fetching", and the user cannot press it. The result then shows the message of the job, for example "Reading Prometheus: day 12 of 60". The name links to the page of the connection. The billing connections of milestone M8 show in the same list. Their place is the `target`, cut with "…" when it is too long. Their result counts cost records, for example "Fetched 3 hours ago: 1,204,332 cost records". A quick start counts daily totals, for example "Fetched 3 hours ago: 2,340 daily totals". The job message names the month, for example "Reading AWS billing export: September 2026, file 3 of 12".
- **Totals of a quick start.** A coverage row with months from a quick start says so, for example "August to October 2026: totals only, from AWS cost totals". The months have full names and the year, as on the connection page. The line under the bars counts the cost with no resource ID, so these months lower the resource ID share.
- **No connections.** The section says "No connections yet. A connection fetches billing data, metrics, inventory, or allocated cost with no files." with the link "Add connection". The link opens `/settings#connections`. Settings uses the same text (section 13.5.10).
- **Imports of connections.** The Imports table lists only the files of the user. A line under the table says "Imports of connections are on the page of each connection." Thus an hourly Docker fetch does not fill the table.
- **Delete of a connection import.** The dialog adds "The next fetch does not read these days again." (section 5.9.3). For a billing connection, it adds "The next fetch reads September 2026 again only when the export of that month changes." (section 5.12.2). For a quick start, it adds "The next fetch reads September 2026 again only when it is the current month or the month before it." (section 5.12.11). An import with active records that replaced no records leaves the month with no records. For this import of a billing connection or a quick start, the dialog adds "The next fetch reads September 2026 again." (section 5.12.2). An import can replace an earlier import. The dialog then names the records that the deletion restores, the same as for a user file.
- **Delete unfinished import.** An import that is not committed has "Continue import" and "Delete import" in the import list and in its detail. "Delete import" cancels the import with no dialog, because it changes no totals.
- **Delete import.** This is the only confirmation dialog in the tool:

  > Delete billing-sep.csv?
  > This deletes 12,402 cost records from Sep 1 to 30. Totals for September will drop by 4,812.40 USD. Findings update after the deletion.
  > Cancel   [ Delete import ]

  If the import replaced earlier records, the dialog adds: "This import replaced September 2026 for prod-main. The deletion restores the 12,380 earlier records. Totals will change by −22.18 USD." The change includes the restored records. A record that a later import replaced stays replaced.

- **Import that does not exist.** An address with an unknown import ID shows "This import does not exist" and a link to Data.

- **Mapping profiles.** A profile of a plugin shows as "Acme billing (from the plugin acme_billing)".
- While the coverage loads, the section shows gray bars in the form of the coverage rows. The sections "Imports" and "Mapping profiles" appear when all data of the page is available. Thus the content of the page does not move lower on the page.
- Coverage gaps link to Explore so the user can see their effect. Each account shows its date range and its missing days, for example "3 days missing: Sep 4 to Sep 6". A date range stays on one line.

  The link opens Explore by day for the account. The period starts 7 days before the first missing day. It ends 7 days after the last missing day. It stays inside the dates of the account.

  If the workspace has more than one currency, each account shows its currencies, for example "Sep 1 to Sep 30 · EUR". The resource ID share links to the cost with no resource ID. The tag share links to the cost with no value for that tag. A line under the bars gives the first and the last date.
- **Replaced imports.** A later import can replace the records of an import. Then the import list says so, for example "152 records replaced by billing-sep-restated.csv". When later imports replaced all its records, the import list and the import detail say "Replaced". The import detail links to the later import. Its list of source partitions shows "Replaced by billing-sep-restated.csv" for each partition that the later import replaced. "Skipped" counts only the rows that the commit did not write. A replace writes all rows of the replaced partitions, so the commit skips none of them.
- **Earlier attempts.** Cancelled, failed, and deleted imports are under "Earlier attempts", which is closed at first.
- **No data.** A workspace with no cost data shows "Import a billing file" and "Try the sample data". Findings and Reports show the same choices.

**Resource matching screen** (`/data/resources`). The screen answers "Which metrics and inventory can the rules use?".

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ ‹ Data                                                                       │
│                                                                              │
│ Resource matching                                                            │
│ 6 metric resources have no link to the bill. Rules cannot use them.          │
│                                                                              │
│ [ No link 6 ] [ Linked 214 ]                                 Add a pattern   │
│                                                                              │
│ Name           Source   Samples  Last seen  Reason         Billing resource  │
│ 10.0.3.4:9100  metrics  1,680    Oct 10     No match       [ Choose...  ▾ ]  │
│ 10.0.3.5:9100  metrics  1,680    Oct 10     No match       [ i-api-3    ▾ ]  │
│ api-cache      metrics  720      Oct 9      Matches 2      [ Choose...  ▾ ]  │
│ ...                                                                          │
│                                                                              │
│                                                          [ Save links (1) ]  │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **No link tab.** The tab has one row for each alias with no link. A row shows the name, the source, the sample count, the last sample, and the reason. The reasons are "No match", "Matches 2", and "Not linked by you". A click on "Matches 2" shows the candidates.
- **Order.** The rows sort by name in natural order, so `10.1.0.5` comes before `10.1.0.10`.
- **Billing resource picker.** Each row has a picker with a search field. It lists the billing resources with the service and the account. For a row with "Matches 2", the candidates come first. The other resources follow by their cost in the last 30 days, the largest first. The last item is "Not a billing resource". A row with "Not linked by you" also has "Use automatic matching".
  - The picker shows 20 resources. If more match, a note says "Showing 20 of 69. Type to see more."
  - While the results of a new search load, the list keeps its height and has no options to choose. Thus a fast Enter never chooses a result of an earlier search.
  - The picker opens above its button when the room below the button is too small. Its height stays inside the screen.
  - The picker keeps its place and its height while it is open. The results scroll between the search field and the last items. A new search does not move the last items.
- **Save links.** A choice in a picker does not save it, so the rows do not move. "Save links (N)" is the one filled button of the screen. N counts only the choices for rows in the table. While choices wait, the button stays at the bottom of the screen. At the end of the table, it stays under the last row. It saves all choices in one request. Then the message "Linked 3 resources. Findings update after the analysis." shows with "Undo". The saved rows then leave the table.
- **Linked tab.** One row for each link: the name, the source, the billing resource, and the method. The method words are "Same ID", "End of ID", "Name", "Pattern", and "By you". "Unlink" stores "no link". A link "By you" also has "Use automatic matching", which deletes the decision. An undo message shows after each change. Each change has its own "Undo". After an undo, the message of the change before it shows again.
- **Add a pattern.** The button opens a form in a panel, and the focus goes to the first field. The fields are the source, "Name pattern" (for example `*:9100`), and "Billing ID pattern" (for example `*`). A preview under the fields says "This links 4 resources" and lists them. Manual decisions stay. The preview counts them, for example "1 resource has your decision, so the pattern does not change it." For a pattern that is not valid, the preview says why. "Add pattern" is at the bottom of the panel and saves the pattern. The panel also lists the patterns with "Delete" for each one. A delete shows an undo message, not a dialog.
- **No metrics.** With no metrics or inventory, the screen shows "No metrics or inventory yet. Import a file to match resources."
- **No aliases without a link.** The No link tab then says "All resources have a link."

**Connection page** (`/data/connections/:id`). The page answers "What did this connection fetch, and did it work?".

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ ‹ Data                                                                       │
│                                                                              │
│ Prometheus                                              [ Fetch now ]        │
│ Prometheus at 127.0.0.1:9090. Every 24 hours. Next fetch Nov 8 at 10:00.     │
│ Edit in Settings                                                             │
│                                                                              │
│ Started        Result                     Period             Imports         │
│ Nov 7, 10:00   86,400 samples             Nov 6 to Nov 7     Metrics         │
│ Nov 6, 10:00   Failed: Nothing answers    –                  –               │
│                at 127.0.0.1:9090. Start                                      │
│                the server, then test it.                                     │
│ Nov 5, 10:00   No new data                Nov 5 to Nov 6     –               │
└──────────────────────────────────────────────────────────────────────────────┘
```

- "Fetch now" is the primary action. While the fetch waits or runs, the button says "Fetching", and the user cannot press it. The job line under the top bar shows the progress. The new row then shows at the top of the table.
- **Loading.** While the page loads, it shows the name line and gray rows in the form of the table. Thus the table does not move when the data arrives.
- Each row shows the start, the result, the period, and the imports. A link of an import opens the import detail. A failed row shows the text and the fix of the error. A row with notes shows them under the result.
- The table shows the 20 newest fetches. "Show more" adds the next 20.
- **No fetches.** The page says "No fetches yet. The first fetch starts after a test passes." with the link "Test it in Settings". When the name line already has this link, the text has no link.
- **Not ready.** For a connection that is not ready, the name line says "Not tested. Test it in Settings." or "The test failed. Test it in Settings." The Data screen uses the same text. It then shows no next fetch.
- **Rows of a fetch.** In a fetch import, each example row names its charge month, for example "A row of September 2026". The row number in an export file means nothing to the user.
- **Unknown connection.** An address with an unknown or deleted connection shows "This connection does not exist" and a link to Data.
- The import detail of a connection import names the connection and the fetch, for example "From the connection Prometheus, fetch of Nov 7 at 10:00". It has no mapping profile choice. A billing import also names its month and its profile, for example "From the connection AWS billing, fetch of Nov 14 at 10:00. September 2026, Generic FOCUS."
- **Billing connection page.** The page of a billing connection has the same table. The name line says what it watches, for example "AWS billing export at s3://my-billing/billing/ccd-focus. Watches July to October 2026. Every 24 hours." The period of a row is the watched months. The imports of a row name their months, for example "September 2026, October 2026". The notes show under the result, for example "The fetch replaced September 2026 of the file billing-sep.csv." An import of the cleanup of section 5.12.2 shows "Replaced by a later fetch" and has no link.

#### 13.5.10 Settings

Settings has one page with sections and a left list of anchors.

| Section | Contents |
|---|---|
| AI assistant | On or off (off by default). AI provider type: "On this computer" or "Hosted". Endpoint, model, and API key. What to share: "Share account IDs" (off), "Share resource IDs and names" (off), and tag keys (allowlist). "Ask before each new AI provider" (on). AI log: count, size, "View", and "Delete AI log". "View" opens `/settings/ai-log`. "Delete AI log" has an undo message, not a dialog. |
| Rules | One row for each rule, built-in rules first: on or off, its limits with the default shown next to each value, and "Reset to default". The switch label shows the state: "On" or "Off". A rule that is off has the note "Off. Its findings stay in the list." Each limit has a one-line explanation, for example "Minimum increase: smaller changes are normal noise." Each rule has its own "Save limits". While a limit shows an error, "Save limits" shows as not available. A press then moves the focus to that limit. The address `/settings#rule-<rule ID>` (with each dot changed to a hyphen) scrolls to the rule and puts focus on its switch. If the user did not save the limits, the page asks before the user leaves it. The optimization rules have the limits of section 5.4.3. A plugin rule has the label "Plugin nat_gateway_cost" next to its name. When its plugin is not on, the row has the note "Off. Enable the plugin in Plugins." with a link to `#plugins`, and the switch is not available. Its limits stay available. |
| Schedules | A weekly grid of working hours and a time zone. The off-schedule rule uses it. |
| Data | Settle window (default 2 days), lookback window (default 90 days), reporting time zone, and upload size limit (default 2048 MB). Each number field looks like a rule limit: a text field, its unit, and its default next to it. The default has no group separators, so the user can copy it into the field. The section has its own "Save data settings". |
| Suppressions | Active suppressions with their rule, scope, and expiry date. The column "Later findings hidden" counts the findings that the suppression hid. The dismissed finding that made the suppression is not one of them. "Delete" for each one. |
| Prices | Optional unit prices for savings estimates when the bill has no unit rate. A table shows the provider, the SKU or instance type, the region, the unit, the amount with its currency, and the note. "Add price" opens a form in a panel, with the focus in the first field. The provider and the SKU fields suggest values from the data. The currency list starts with the currencies of the workspace. The amount uses the number format setting (section 13.3.2). Thus a price with a decimal comma, such as "0,10", gets the error "Use "." before the decimals, for example 3.5." in en-US. The rows sort by provider, SKU or type, and region, with no difference between capitals and small letters. Each row has "Edit" and "Delete". A delete shows an undo message, not a dialog. The empty state says "No prices yet. Add a price when a finding says that savings are not estimated." |
| Connections | The connections of sections 5.9 and 5.12. A table shows the name, the type, the place, the schedule, and the test state. "Add connection" opens a panel. Each row has "Edit", "Test", and "Delete". A delete shows an undo message, not a dialog. See "Connections section" below. |
| Workspace | Folder location, workspace switcher, and "Delete workspace". |
| Plugins | The installed plugins with their type, version, and state. Each rule plugin and program is off until the user enables it. See "Plugins section" below. |
| Appearance | Theme: system, light, or dark. The page shows a new theme at once, with the note "Preview. Save to keep it." Number format. Language (English only in the first release). The section has its own "Save appearance settings". |

A fixed note at the top of Settings says: "This tool reads data only. It never changes your cloud infrastructure."

**AI assistant section.** It is the first section of Settings. The user can enable the assistant only after a test passes. The section shows the store that holds the key, the mode, and the test date. "Save and test model" saves the section and runs the capability test (section 5.8.1). The field errors of this section follow the rules below.

The AI provider type only sets a default endpoint. "On this computer" sets `http://127.0.0.1:11434/v1`. "Hosted" sets `https://api.openai.com/v1`. The hint under the choice and the help of the address follow the choice. Both hints keep their place, so a change of the choice moves nothing.

The key line says where the key is, for example "A file on this computer stores the key." The server can reject the address, for example for a password in it. Its error then shows at the address field, in the place of the help. The field gets focus.

A key for another address shows one message, at the key field. The test line then says "Add the key for this address, then test again." Tag keys can have commas or semicolons between them. A key with a space or with more than 128 characters is an error.

**Connections section.** The section has the anchor `#connections`.

```text
┌ Add connection ─────────────────────────────────────────────┐
│ What to connect                                             │
│ (•) Prometheus  CPU, memory, and GPU use of servers         │
│ ( ) OpenCost    Kubernetes requests, use, and cost          │
│ ( ) Kubernetes  Nodes and volumes                           │
│ ( ) Docker      CPU and memory use of containers on a host  │
│                                                             │
│ Name       [ Prometheus                      ]              │
│ Address    [ http://127.0.0.1:9090           ]              │
│            Prometheus on this computer, or a port forward.  │
│ Sign-in    [ None ▾ ]                                       │
│ Fetch      [ Every 24 hours ▾ ]                             │
│ ▸ Queries: CPU, memory, GPU                                 │
│                                                             │
│ What the tool reads                                         │
│ · Query results of the 3 queries, through GET only          │
│ The tool blocks every other request.   Show the policy      │
│                                                             │
│                           [ Save and test connection ]      │
└─────────────────────────────────────────────────────────────┘
```

- **Empty state.** The text is "No connections yet. A connection fetches billing data, metrics, inventory, or allocated cost with no files." The button is "Add connection". The Data screen uses the same text (section 13.5.9).
- **Table.** The columns are Name, Type, Place, Schedule, and Test. Place is the `target` of the API, for example "Context prod-eks". Schedule says "Every 24 hours", "Every hour", or "Only when you run it". Test says "Passed Nov 7", "Failed Nov 7", or "Not tested".
- **Panel.** "Add connection" opens a panel, and the focus goes to the first choice. The four choices have one line each. The panel disables a choice that is not available and shows its reason, for example "Not available on Windows." or "Needs a server on 127.0.0.1." The fields below the choice follow it. Each field has its default and a help line. "Save and test connection" is the one primary button of the panel.
- **Help lines.** The address help names the port forward, for example "kubectl port-forward -n opencost service/opencost 9003". The kubeconfig help says "Empty: the file that kubectl uses." The context help says "Empty: the current context." The currency help says "The currency of your OpenCost configuration."
- **Queries.** The Prometheus queries start closed, with their labels in the summary. When open, each query has four fields: label, metric, expression, and alias label. The metric field lists the names of section 5.1.8. The expression field uses a monospace font. "Add query" and "Remove" change the list. "Reset queries" restores the three default queries.
- **Secret.** With the sign-in "Password" or "Token", a password field shows. The line under it says where the secret is, for example "The keychain stores the password." After a change of the address, the line says "Add the password for this address."
- **What the tool reads.** The list shows the `permissions` of the connector in plain words before the first save. Each line names the data and ends with "through GET only", for example "The list of nodes, through GET only". "Show the policy" opens the policy file in the panel, with "Copy".
- **Schedule.** The choices are "Every hour", "Every 6 hours", "Every 24 hours", and "Only when you run it". For Docker, the choices are "Every hour" and "Only when you run it" (section 5.9.4). With "Only when you run it", the Docker help says "Run ccd fetch each hour, for example from cron. A CPU sample needs a fetch at most 2 hours after the previous fetch." A value from the CLI that is not on the list shows as an extra choice. Examples are "Every 12 hours" and "Every 2 hours".
- **Test in progress.** A test can take up to 60 seconds. While it runs, the button says "Testing…", and the user cannot press it. The panel locks its fields, so the test result matches the saved values.
- **Result.** The test lines show under the button. Each line starts with the word "Passed", "Warning", or "Failed", so that color is not the only sign. A failed line shows its fix. After a passed test, the message is "Saved and tested. The first fetch starts now." With "Only when you run it", the message is "Saved and tested. Fetch it from the Data screen." A connection with fetches gives the time of the next fetch, for example "Saved and tested. Next fetch Nov 9 at 10:00." When that time is in the past, the message is "Saved and tested. The next fetch starts now."
- **Edit and delete.** "Edit" opens the same panel with the stored values. "Test" opens the same panel and runs the test of the stored connection. The focus goes to the button. The lines show under the button, with no message, because the test saves nothing. Thus the rows below do not move when the result comes. "Delete" shows the message "Deleted Prometheus. Its imports stay." with "Undo". Until the message closes, the row keeps its place as an empty row. Thus "Undo" does not move the rows below. After "Undo", the focus goes to the restored row.

**Billing connections (M8).** The same panel adds the three billing connectors of section 5.12.

```text
┌ Add connection ─────────────────────────────────────────────┐
│ Billing data                                                │
│ (•) AWS billing export           Cost and usage files in S3 │
│ ( ) Azure billing export         FOCUS cost files in Azure  │
│ ( ) Google Cloud billing export  Billing table in BigQuery  │
│ Usage data                                                  │
│ ( ) Prometheus  ( ) OpenCost  ( ) Kubernetes  ( ) Docker    │
│                                                             │
│ Name         [ AWS billing                       ]          │
│ Bucket       [ my-billing                        ]          │
│ Path prefix  [ billing                           ]          │
│ Export name  [ ccd-focus                         ]          │
│ Region       [ us-east-1                         ]          │
│ Sign-in      [ AWS profile on this computer ▾ ]             │
│ Profile      [ default                           ]          │
│ History      [ 3 ] months before this month                 │
│ Fetch        [ Every 24 hours ▾ ]                           │
│ ▸ How to create the export                                  │
│                                                             │
│ What the tool reads                                         │
│ · The list of files of the export, through GET only         │
│ · The export files, through GET only                        │
│ The tool blocks every other request.   Show the policy      │
│                                                             │
│                           [ Save and test connection ]      │
└─────────────────────────────────────────────────────────────┘
```

- **Choices.** The panel shows the choices in two groups: "Billing data" and "Usage data". The group comes from `group` of the connector (section 8.2). With no connection, the first billing choice has the focus. The usage choices keep their one-line descriptions, as above.
- **Fields.** The fields follow sections 5.12.5 to 5.12.7. A field with `when` shows only for its sign-in value, for example "Profile" for "AWS profile on this computer".
- **Sign-in.** The choices are "AWS profile on this computer" and "Access key", "Azure CLI on this computer" and "SAS token", and "Google sign-in on this computer" and "Service account key". When the server does not bind to `127.0.0.1`, the choices of this computer are not available, with the reason "Needs a server on 127.0.0.1." The panel then selects the key. A key choice shows a password field with the line of the store, for example "The keychain stores the secret access key." Before the first save, the line says "The secret store of this computer keeps the secret access key." A choice with one value, for example the sign-in of Azure cost totals, shows as text, not as a list. The service account key field accepts a pasted key or a dropped JSON file. The file stays in the browser. Only its text goes to the secret store.
- **Help lines.** Bucket: "The S3 bucket of the export." Path prefix: "Empty when the export has no prefix." Export name: "The name of the data export or of the Cost and Usage Report." Folder (Azure): "The directory of the export in the container." Export name (Azure): "The name of the export in Cost Management." Table: "project.dataset.table, for example billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9." History: "The first fetch reads this month and these months before it. Later fetches read them again when they change." Query limit: "BigQuery stops a query that would read more. The tool reads one month with one query."
- **How to create the export.** The section starts closed. Open, it shows the numbered steps of section 5.12.9 for the current values. The steps change while the user types. Each command and each policy has "Copy". "Copy" changes to "Copied" for 2 seconds. The section has no button that changes the cloud account. The line under the steps says "The tool never changes your cloud account. You do these steps with your own permissions." A value that is not valid gets its placeholder in the steps. Above the steps, the text "The steps show a placeholder for each value that is not valid:" lists the error of each such value. This text is not an alert, because the user still types. Commands and policies use a monospace font. A word of a command breaks only when the line is too short for it. Thus a flag such as `--policy-name` stays on one line.
- **What the tool reads.** BigQuery has the lines "The schema of the table, through GET only" and "Two fixed SELECT queries, through POST, each with the query limit of the connection".
- **Schedule.** The default is "Every 24 hours".
- **Result.** The test lines follow the rules above. A warning line, for example "No export files yet.", keeps the connection ready. After the passed test, the message is "Saved and tested. The first fetch starts now."
- **Quick start.** The group "Billing data" ends with the choices "AWS cost totals" and "Azure cost totals", each with the label "Quick start". A selected quick start shows this text above its fields: "A quick start gives daily totals by service and account, with no export. Rules that need resource IDs cannot use them. When an export of the same account delivers a month, it replaces the totals of that month." For AWS, the text adds "Cost Explorer bills about 0.01 USD for each request. A daily fetch sends about 2 to 4 requests." Azure cost totals needs a server on `127.0.0.1`, because it signs in with the Azure CLI. "How to create the export" is "How to give access" for a quick start. Its "What the tool reads" line is "Daily totals by service and account, through one POST request type".
- **Table.** Type says "AWS billing export", "Azure billing export", "Google Cloud billing export", "AWS cost totals", or "Azure cost totals". Place is the `target`, for example "s3://my-billing/billing/ccd-focus".

**Plugins section (M7).** The section has the anchor `#plugins`.

```text
┌ Plugins ────────────────────────────────────────────────────────────┐
│ Plugins add mapping profiles, rules, and programs. Folder:          │
│ ~/.cloud-cost-detective/plugins                                     │
│                                                                     │
│ Name              Type                 Version  State               │
│ acme_billing      Mapping profile      1.0.0    On                  │
│ nat_gateway_cost  YAML rule            1.0.0    Off       [Enable]  │
│ weekend_cost      WASM rule            0.2.0    Off: the files      │
│                                                 changed   [Enable]  │
│   The files of this plugin changed after you enabled it.            │
│ cmdb              Connection program   1.2.0    On        [Disable] │
│                                                           [Remove]  │
└─────────────────────────────────────────────────────────────────────┘
```

- **Table.** The columns are Name, Type, Version, and State. The rows sort by name. Each row has "Enable" or "Disable", and "Remove". A mapping row has only "Remove". An invalid row has only "Remove", and its first problem and fix show under the row. A row in the state `changed` shows its reason under the row. The words of the types and the states are those of section 9, "Plugins command".
- **Empty state.** The text is "No plugins yet. Put a plugin folder in ~/.cloud-cost-detective/plugins, or run ccd plugins install PATH." The path is the `folder` of the API.
- **Folder problems.** The problems of the folder show under the table, each with its fix.
- **Enable dialog.** "Enable" opens a dialog with the title "Enable nat_gateway_cost?". The dialog shows the type, the version, the description, and "Fingerprint" with the first 12 characters of the hash. For a program, it shows the full hash. For a program, it also shows "The program says it reads:" and the permissions. Then it shows the trust text of section 10.6. The buttons are "Enable plugin" (primary) and "Cancel". The focus goes to "Cancel", because the enable trusts code. The dialog sends the hash that it shows. A 409 answer shows its text and fix in the dialog and loads the new details. The focus then goes to "Cancel", and a screen reader reads the message.
- **Result.** After an enable of a rule, the message is "Enabled nat_gateway_cost. An analysis run starts now." After an enable of a program with no connection, the message is "Enabled cmdb. Add a connection in Connections." with a link to `#connections`. When the program has connections, the message is "Enabled cmdb." "Disable" needs no dialog. Its message is "Disabled nat_gateway_cost. Its findings stay in the list."
- **Remove dialog.** "Remove" opens a dialog: "Remove nat_gateway_cost? The tool deletes the plugin folder. Its findings stay in the list." For a program, the second sentence is "The tool deletes its 2 connections. Their imports stay." The buttons are "Remove plugin" and "Cancel". A removal has no undo, because the tool deletes the files.
- **Connections panel.** An enabled program shows in the choices of "Add connection" in a third group, "Programs". Its line has the `name` and the `description` of `Info`. Under the choice, the panel shows "Third-party program. The tool cannot limit its requests." "What the tool reads" shows the permissions of the manifest with the title "The program says it reads:". It has no "Show the policy". The table shows `connector_name` of the connection as the type (section 8.2). Without it, the type is "Plugin static_inventory".
- **Connection of a program that is not on.** "Edit" opens the panel with the text "Needs the plugin static_inventory. Enable it in Settings > Plugins." If the plugin files changed, the text is "The plugin files changed. Enable the plugin again in Settings > Plugins." "Settings > Plugins" is a link to `#plugins`. "Delete" stays available.
- **Finding page.** A finding of a plugin rule shows "Rule from the plugin nat_gateway_cost, version 1.0.0" under its method. The method of a YAML rule only names its plugin. Thus a finding of a YAML rule shows only the line with the version. A finding of a removed plugin shows the rule ID as the rule name, with the note "The plugin nat_gateway_cost is removed. The analysis does not check this finding again." The note shows when neither the rule list nor the plugin list has the plugin.

**Field errors.** The error of a field shows in the place of its help text. Thus the fields below do not move. A press on Save with an invalid field saves nothing. This applies to each section and to each rule. Focus then moves to the first invalid field, and a live region says "Not saved." with the error. In the connection panel, this live region is the status box under "Save and test connection", so that the message covers no field on a phone. An error that is longer than the help text shows the same number of lines and ends with "…". The field with the focus shows all of the error. A change of the value removes the error of its field. A save that succeeds removes the "Not saved." message.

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
| Link | The tie of an alias to a billing resource | Mapping, join |
| Connection | A saved configuration that reads Prometheus, OpenCost, Kubernetes, Docker, a billing export of milestone M8, or a connection program | Integration, data source, connector |
| Plugin | An addition in the plugin folder: a mapping profile, a rule, or a program | Extension, add-on, module |
| Connection program | A third-party program that a connection runs to get data | Connector program, driver |
| Enable | Trust a plugin in this workspace and let it run | Activate, install, approve |
| Billing export | The files or the table with billing data that a cloud provider writes on a schedule | Feed, report, sync |
| Quick start | A connection that reads daily cost totals until an export replaces them | Preview, trial, demo |
| Fetch | Read new data from a connection and import it | Sync, pull, scrape |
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

Below 380 px, the top bar shows the short name "CCD" in place of the product name. Thus the bar keeps one row. The Findings link has no empty room for its open count (section 13.4.1).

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
| `/findings?status=&type=&confidence=&currency=` | Findings list. The status values include `ended`. The type values are `increase` and `savings`. |
| `/findings/:key` | Finding detail |
| `/reports` | Reports |
| `/data` | Data |
| `/data/imports/:id` | Import detail |
| `/data/resources` | Resource matching |
| `/data/connections/:id` | Connection page: the fetches of one connection |
| `/import` | Import flow |
| `/settings#section` | Settings. `?add=<connector>` opens the panel of a new connection with that connector chosen. |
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
| `RecordsDrawer` | Shows the cost records, the metric samples, or the inventory records, with provenance, for a query reference. |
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
| 1. Billing data import, generic CSV, column mapping | 5.1, 5.1.1, 5.1.3, 5.12, 5.12.11 | 13.5.1, 13.5.2, 13.5.10 "Billing connections" |
| Provenance and no double counting | 5.1.7, 5.2, 5.12.2 | 13.4.2, 13.5.2 steps 1 and 3, 13.5.9 |
| Missing fields, credits, refunds, adjustments, billing periods, currencies | 5.1.4, 5.1.6, 5.3.3, 5.3.4 | 13.3.3, 13.5.2 step 3, 13.5.3 |
| 2. Cost exploration by provider, account, service, resource, tags, time | 5.1.5, 5.3.2, 5.3.3 | 13.5.4 |
| Daily and monthly trends, period comparison, top contributors, explanation of changes | 5.3.2, 5.3.4, 5.3.5 | 13.5.3, 13.5.4 |
| Billed versus estimated versus allocated | 5.3.1 | 13.3.2 |
| No currency mixing | 5.3.3 rule 1, 5.5 rule 3, 10.3 | 13.3.3, 13.9.3 `Amount` |
| 3. Anomaly detection, including usage against a baseline | 5.4.2, 5.4.4 | 13.5.5, 13.5.6 |
| Insufficient history and normal variation | 5.3.4, 5.4.2 limits, rule status | 13.5.5 "Rules that did not run" |
| 4. Resource and workload optimization | 5.1.8 to 5.1.10, 5.4.3, 5.9 | 13.5.5, 13.5.6, 13.5.9 |
| Peaks, redundancy, missing evidence | 5.4.3 points 1 to 4 | 13.5.6 "Missing data" |
| 5. Transparent savings estimates | 5.5 | 13.5.6 "How we estimated this" |
| Potential versus verified savings | 5.5 "Measured savings" | 13.3.2, 13.5.6 |
| 6. AI-assisted investigation | 5.8 | 13.5.7 |
| AI optional, no invented numbers | 5.8.1, 5.8.6, 10.2 | 13.5.7, 13.5.10 |
| 7. Reports and recommendations | 5.6, 5.7 | 13.5.5, 13.5.6, 13.5.8 |
| 8. Optional integrations, small permissions | 5.9, 5.12, 10.1 item 11 | 13.5.9 "Connections" and "Connection page", 13.5.10 "Connections section" |
| Read-only by default | Section 2 goal 5, 5.9.5, 5.9.11, 5.12.8, 5.12.9, 5.12.10, 10.1 | 13.5.6 "Next steps", 13.5.10 |
| Privacy by design | 5.8.3, 5.8.4, 10.2, 10.6 | 13.5.1, 13.5.7 "First question", 13.5.10 |
| Deterministic financial calculations | Section 2 goals 2 and 3, 5.3, 5.5, 10.3 | 13.5.3 answer sentence, 13.5.6 |
| Evidence before explanations | 5.3.3 rule 5, 5.6 | 13.4.2, 13.5.6 evidence marks |
| Local trial without credentials | 7.1 | 13.5.1 |
| Extensible: plugins for formats, rules, and connectors | 5.11, 10.1 item 12, 10.6 | 13.5.10 "Plugins section" |
