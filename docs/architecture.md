# Cloud Cost Detective: Architecture

This document describes the architecture of Cloud Cost Detective. It covers the components, the data model, the data flows, and the rules that every component must obey. The product description is in [cloud-cost-detective-project-description.md](cloud-cost-detective-project-description.md). Section 13 describes the user interface.

This document uses Simplified Technical English (ASD-STE100) structural rules. Sentences are short. Each term has one meaning. The glossary gives that meaning.

## 1. Glossary

Each term below has one meaning in this document and in the code.

| Term | Meaning |
|---|---|
| Workspace | One local folder that holds one database file, the settings file, and the import archive. |
| Source file | A billing CSV file or metrics CSV file that the user gives to the tool. |
| Import | One run of the import pipeline on one source file. Each import has an ID. |
| Mapping profile | A saved set of rules that maps the columns of a source file to the fields of the cost record. |
| Cost record | One normalized row of billing data. The schema is in section 6. |
| Cost kind | The type of a cost amount: `billed`, `estimated`, or `allocated`. |
| Charge category | The reason for a charge: `usage`, `purchase`, `tax`, `credit`, `refund`, or `adjustment`. |
| Metric sample | One measured value for one resource at one time, for example CPU utilization. |
| Scope | A set of filters that selects cost records, for example "service = Object Storage, account = prod". |
| Rule | A deterministic function that reads cost records and metric samples and makes zero or more findings. |
| Analysis run | One run of all enabled rules on the workspace. Each analysis run has an ID. |
| Finding | One result of a rule. A finding has a title, evidence, impact, confidence, risk, and next steps. |
| Evidence item | One fact that supports a finding. Each evidence item points to the query and the records that made it. |
| Savings estimate | A deterministic calculation of the money that a change can possibly save. It is a range, not one number. |
| Verified savings | The measured difference in cost after the user marks a finding as resolved. |
| Connector | A read-only module that gets data from an external system, for example Prometheus. |
| AI assistant | The optional module that sends a bounded evidence bundle to a language model and shows the answer. |
| Evidence bundle | The redacted, size-limited set of evidence that the AI assistant sends to a language model. |

## 2. Architecture goals

The product description gives the goals. This section changes each goal into a design constraint.

1. **Local first.** The tool runs on one computer. It does not need a cloud account, a hosted service, or an AI key.
2. **Deterministic numbers.** Application code calculates all totals, differences, baselines, and savings. The language model never calculates a number that the user sees as a fact.
3. **Traceable claims.** Each number in the user interface links to the query and the records that made it.
4. **Read-only.** No module has code that changes cloud infrastructure. The codebase has no write API for any external system.
5. **Private by default.** No data leaves the computer unless the user enables the AI assistant with an external provider.
6. **Honest uncertainty.** Each finding states its confidence, its missing data, and its assumptions.
7. **Extensible.** New source formats, rules, and connectors are plugins. A plugin does not need changes to the core.
8. **Easy to try.** One install command and one start command show the tool with sample data.

## 3. System context

The tool is one local process. The user operates it through a browser or a command line.

```mermaid
flowchart LR
    U[User] -->|browser| UI[Web UI]
    U -->|terminal| CLI[CLI]
    UI -->|HTTP on 127.0.0.1| API[Local API server]
    CLI --> CORE[Core engine]
    API --> CORE
    CORE --> DB[(Workspace database)]
    F[Billing and metrics CSV files] --> CORE
    CORE -. optional, read-only .-> CON[Connectors: Prometheus, Kubernetes, OpenCost, Docker, cloud billing exports]
    CORE -. optional, off by default .-> LLM[Language model provider]
```

Dashed lines show optional connections. Both optional connections are off when the user installs the tool.

## 4. Technology choices

| Area | Choice | Reason |
|---|---|---|
| Core language | Python 3.12 | The data and analytics libraries are mature. Contributors know the language. |
| Analytics database | DuckDB, one file for each workspace | It reads CSV files fast. It runs SQL aggregations on millions of rows on a laptop. It needs no server. |
| Money type | Python `Decimal` and DuckDB `DECIMAL(38, 10)` | Floating-point numbers make rounding errors in money sums. |
| API server | FastAPI with Pydantic models | It makes an OpenAPI schema. The frontend makes its types from that schema. |
| CLI | Typer | The CLI and the API call the same core functions. |
| Web UI | React, TypeScript, Vite | The build makes static files. The Python package includes these files. |
| Charts | Observable Plot (SVG) | SVG patterns show the difference between billed and estimated costs. |
| Tables | TanStack Table | It supports sorting, grouping, and virtual rows for large tables. |
| Report templates | Jinja2 | One template set makes HTML and Markdown reports. |
| Secrets | OS keychain through the `keyring` library | The database and the settings file never contain API keys or tokens. |
| Packaging | PyPI package and a container image | `pipx install cloud-cost-detective` or `docker run` both work. |

## 5. Components

The core engine has nine components. Each component has one job. The arrows show the direction of calls.

```mermaid
flowchart TB
    subgraph Interfaces
        CLI[CLI]
        API[API server]
    end
    subgraph Core
        ING[Ingestion]
        STO[Storage]
        ANA[Analytics]
        DET[Detection]
        SAV[Savings]
        FIN[Findings]
        REP[Reports]
        AI[AI assistant]
        CON[Connectors]
    end
    CLI --> ING & ANA & FIN & REP & AI
    API --> ING & ANA & FIN & REP & AI
    ING --> STO
    CON --> ING
    DET --> ANA
    DET --> SAV
    FIN --> DET
    FIN --> STO
    REP --> ANA & FIN
    AI --> ANA & FIN
    ANA --> STO
```

### 5.1 Ingestion

Ingestion reads a source file and writes cost records or metric samples. Ingestion does these seven steps in sequence.

1. **Read.** Ingestion reads the file as text. It detects the delimiter, the encoding, and the header row.
2. **Fingerprint.** Ingestion calculates a SHA-256 hash of the file bytes. If an earlier import has the same hash, ingestion stops and tells the user.
3. **Map.** Ingestion applies a mapping profile. If no profile fits, ingestion proposes a mapping from the header names. The user accepts or edits it.
4. **Validate.** Ingestion examines each row against the schema. It sorts problems into errors and warnings (see section 5.1.2).
5. **Normalize.** Ingestion converts dates to UTC, amounts to `Decimal`, and currency codes to ISO 4217. It sets the charge category and the cost kind.
6. **Deduplicate.** Ingestion calculates a row fingerprint for each row. It compares the fingerprints with the stored records (see section 5.1.3).
7. **Commit.** Ingestion writes all rows of the import in one database transaction. A failure writes no rows.

Ingestion copies each source file into the workspace import archive. The user can delete the archive copy. The cost records keep the import ID and the source row number after the deletion.

#### 5.1.1 Generic billing CSV format

The tool documents one generic CSV format. The column names follow the FinOps Open Cost and Usage Specification (FOCUS) where a FOCUS column exists. This choice makes later support for FOCUS exports from AWS, Azure, and Google Cloud easier.

| Column | Required | Notes |
|---|---|---|
| `ChargePeriodStart` | Yes | ISO 8601 date or date-time. |
| `ChargePeriodEnd` | No | If it is empty, ingestion uses the start plus one day. |
| `BilledCost` | Yes | Decimal number. Credits and refunds can have a negative value. |
| `BillingCurrency` | Yes | ISO 4217 code. If the whole file has no currency column, the user must select one currency for the import. |
| `ServiceName` | Yes | Free text. |
| `ServiceCategory` | No | If it is empty, a lookup table gives a value from the service name. |
| `ProviderName` | No | If it is empty, the user sets one value for the import. |
| `BillingAccountId` | No | |
| `SubAccountId` | No | Project, subscription, or linked account. |
| `ResourceId` | No | Resource findings need this column. |
| `ResourceName` | No | |
| `RegionId` | No | |
| `SkuId` | No | |
| `ConsumedQuantity` | No | Unit cost calculations need this column. |
| `ConsumedUnit` | No | |
| `ChargeCategory` | No | `usage`, `purchase`, `tax`, `credit`, `refund`, or `adjustment`. If it is empty, ingestion uses `usage` for positive amounts and `adjustment` for negative amounts. It also records a warning. |
| `CostKind` | No | `billed`, `estimated`, or `allocated`. The default is `billed`. |
| `BillingPeriodStart` | No | Invoice month. If it is empty, ingestion uses the calendar month of the charge. |
| `Tags` | No | JSON object or `key=value;key=value` text. Columns with the prefix `tag:` are also tags. |

A mapping profile can map any source column to any field. It can also set a constant value, join two columns, or apply a date format. The tool includes mapping profiles for the sample data and for common export formats. Users can save and share their own profiles as YAML files.

#### 5.1.2 Validation

Validation never changes a value without a record of the change.

| Problem | Level | Action |
|---|---|---|
| Required field is empty | Error | Ingestion rejects the row. |
| Amount is not a number | Error | Ingestion rejects the row. |
| Date is not valid | Error | Ingestion rejects the row. |
| Currency code is not ISO 4217 | Error | Ingestion rejects the row. |
| Optional field is empty | Warning | Ingestion keeps the row. It adds the field name to `missing_fields`. |
| Charge category is missing on a negative amount | Warning | Ingestion sets `adjustment`. |
| Charge period is longer than one billing period | Warning | Ingestion keeps the row. Daily trends show it as spread across the days. |
| File contains more than one currency | Information | Ingestion keeps all rows. The UI shows the currencies separately. |

The user sees a validation summary before the commit step. The user can commit the valid rows, fix the mapping, or cancel. Ingestion writes rejected rows to a rejected-rows CSV file in the archive.

#### 5.1.3 Duplicate detection

Re-importing the same data must never double-count costs. Ingestion uses two levels of protection.

1. **File level.** The file hash finds an exact re-import. Ingestion stops and shows the date of the earlier import.
2. **Row level.** The row fingerprint is a SHA-256 hash of the normalized natural key and the amount. The natural key is: provider, billing account, sub-account, charge period start, charge period end, service, SKU, resource ID, charge category, currency, and sorted tags.

For each row, three results are possible:

- **New.** No stored record has the same natural key. Ingestion adds the row.
- **Duplicate.** A stored record has the same fingerprint. Ingestion skips the row and counts it.
- **Conflict.** A stored record has the same natural key but a different amount. Cloud providers sometimes restate past charges, so this case is normal.

If an import has conflicts, the user selects one of three options:

1. Replace the stored records for the affected billing periods.
2. Keep the stored records and skip the conflicting rows.
3. Cancel the import.

The import record stores the counts for new, duplicate, conflict, and rejected rows. The user can delete an import. The deletion deletes all cost records of that import and starts a new analysis run.

#### 5.1.4 Metrics CSV format

Optimization rules need usage metrics. Before connectors exist, the user can import a generic metrics CSV file. Its columns are `ResourceId`, `Timestamp`, `MetricName`, `Value`, `Unit`, and optional `Labels`. The tool documents a fixed list of metric names, for example `cpu_utilization_pct`, `memory_used_bytes`, `gpu_utilization_pct`, `k8s_cpu_request_cores`, and `inference_requests`. The same import pipeline applies to metrics files.

### 5.2 Storage

Storage owns the DuckDB database file and all schema migrations. Other components do not write SQL that changes tables. They call storage functions.

- Each workspace has one database file: `<workspace>/ccd.duckdb`.
- The default workspace is `~/.cloud-cost-detective/default`. The `--workspace` option selects a different folder.
- Storage applies numbered migrations at start. A migration never deletes user data without a backup copy.
- Storage writes a backup copy of the database before each migration.

### 5.3 Analytics

Analytics answers all cost questions with SQL on the cost records. It is the only component that calculates totals and differences. Detection, reports, the API, and the AI assistant all call analytics. This makes every number reproducible.

Analytics gives these functions:

| Function | Result |
|---|---|
| `summary(scope, period)` | Gross cost, credits, refunds, net cost, and record count for each currency and each cost kind. |
| `breakdown(scope, period, dimension, top_n)` | Cost for each value of one dimension. Values below the top N go into one "Other" row. |
| `trend(scope, period, grain)` | Cost for each day, week, or month. |
| `compare(scope, period_a, period_b, dimension)` | Cost in each period, absolute difference, relative difference, and share of the total change. |
| `contributors(scope, period_a, period_b)` | The changes of the largest absolute size across all dimensions, sorted. |
| `coverage(scope)` | First and last date, missing days, accounts, currencies, and the percent of cost with resource IDs and tags. |
| `records(scope, period, limit)` | The cost records that make a number. The UI uses this for drill-down. |

Analytics obeys these rules:

1. **No currency mixing.** Each result groups by currency. No function adds amounts in different currencies. The tool has no exchange rate conversion in the first release.
2. **Cost kinds stay separate.** Each result keeps billed, estimated, and allocated amounts in separate fields. The UI shows billed cost by default.
3. **Credits stay visible.** Results show gross cost, credits and refunds, and net cost as separate values.
4. **Dimensions.** The supported dimensions are provider, billing account, sub-account, service category, service, resource, region, SKU, charge category, and any tag key.
5. **Query reference.** Each result includes a query reference. The query reference is the function name and its parameters as JSON. The UI and the reports use it to repeat the query and show the records.
6. **Partial periods.** If a period has missing days, the result says so. Comparisons of a partial period with a full period include a warning.

### 5.4 Detection

Detection runs rules. A rule is a Python class with a fixed interface.

```python
class Rule(Protocol):
    id: str                       # for example "anomaly.spike"
    version: str                  # changes when the logic changes
    requires: set[DataNeed]       # for example {COST_DAILY, RESOURCE_ID, METRIC_CPU}
    default_params: dict

    def evaluate(self, ctx: RuleContext) -> RuleResult: ...
```

`RuleResult` contains zero or more findings. It also contains a status: `evaluated`, `not_enough_history`, or `missing_data`. The UI shows rules that did not run and the reason. Thus the user knows what the tool did not examine.

Each rule uses analytics functions to get its numbers. A rule never reads the database directly.

#### 5.4.1 Anomaly rules (first release)

All anomaly rules use explainable statistics. Each rule has a minimum history and a minimum amount. These limits stop the tool from calling every small change a problem.

| Rule ID | It detects | Method | Default limits |
|---|---|---|---|
| `anomaly.spike` | A sudden increase in total or service cost | Modified z-score of daily cost against the trailing 28-day median and median absolute deviation (MAD). If 8 or more weeks of history exist, the baseline uses the same weekday only. | z ≥ 3.5, increase ≥ 20 %, increase ≥ 1 % of monthly spend and ≥ 5 currency units. Minimum history 14 days. |
| `anomaly.new_cost` | A new service or resource with significant cost | First date with cost for the service or resource, inside the last 30 days | Cost since first date ≥ 2 % of monthly spend or ≥ 20 currency units |
| `anomaly.sustained_growth` | Steady growth in storage, logging, networking, or compute | Theil-Sen slope of weekly cost. The rule also counts the weeks with growth. | ≥ 6 weeks of history, growth ≥ 5 % each week, growth in ≥ 4 of the last 6 weeks |
| `anomaly.period_change` | A large change from the previous period | `compare` and `contributors` for the full month or week | Change ≥ 10 % and ≥ 1 % of spend |
| `anomaly.off_schedule` | Cost outside a user schedule | Cost per hour inside and outside the schedule | Needs hourly data and a user schedule. Else the status is `missing_data`. |

Users can change each limit in the settings. The finding shows the limits that the rule used.

#### 5.4.2 Optimization rules (need metrics or configuration)

These rules need metric samples or configuration data. If the data is missing, the status is `missing_data`. The UI then tells the user which data would let the rule run.

| Rule ID | It detects | Evidence it needs |
|---|---|---|
| `optimize.idle_compute` | Compute with sustained low utilization | Daily cost by resource. CPU and memory metrics for 14 or more days, with p95 and maximum values. |
| `optimize.oversized` | Instances that may be too large | Same as above, plus the instance size and the observed unit rate. |
| `optimize.unattached_storage` | Storage volumes with no attachment | Volume cost and attachment state from configuration data. |
| `optimize.log_retention` | Log storage that grows faster than log ingestion | Logging cost by week, stored bytes, and the retention setting if available. |
| `optimize.k8s_requests` | Kubernetes requests much higher than usage | Requests and p95 usage for each workload, plus allocated cost from OpenCost or a metrics file. |
| `optimize.gpu_utilization` | GPU workloads with low utilization | GPU cost and GPU utilization metrics. |
| `optimize.inference_unit_cost` | AI inference with a high cost per request or per token | Inference cost and the request or token count for the same period. |

Low utilization alone never makes a high-confidence finding. Each optimization rule examines these points before it sets confidence:

1. Peak usage (p95 and maximum), not only the average.
2. The length of the observation window.
3. Tags that show production, redundancy, or disaster recovery, for example `env=prod` or `role=standby`.
4. Missing metrics for part of the window.

If a point is unknown, the finding lists it under "Missing data". The confidence then goes down.

### 5.5 Savings

The savings component calculates a savings estimate for each finding that can have one. A language model never makes or changes a savings estimate.

Each savings estimate contains these fields:

| Field | Meaning |
|---|---|
| `baseline_cost` | The current monthly cost of the scope, from analytics. |
| `avoidable_low`, `avoidable_expected`, `avoidable_high` | The range of monthly cost that the change can possibly avoid. |
| `formula` | The formula as text, with each input value. |
| `assumptions` | A list of assumptions. Each assumption has a text and a source: `observed`, `user_setting`, or `default`. |
| `price_source` | `observed_unit_rate`, `user_price`, or `none`. |
| `status` | `potential` or `verified`. |

Example: `optimize.oversized` on a resource that costs 300 USD each month.

```text
baseline_cost        = 300.00 USD   (observed, last 30 days)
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

**Verified savings.** When the user marks a finding as resolved, the tool records the date. After 30 days, the tool compares the cost of the scope in the 30 days before and after that date. The result is a verified savings value with its own evidence. The UI never shows potential savings as verified savings.

### 5.6 Findings

The findings component stores findings, gives them a stable identity, and sorts them.

**Identity.** The finding key is `rule_id + scope_key`. A new analysis run updates a finding with the same key. It does not make a new finding. Thus the review status of the user stays.

**Contents.** Each finding has these parts. They match section 7 of the product description.

| Part | Content |
|---|---|
| Title | One plain sentence, for example "Object Storage cost increased 42 % this week". |
| Observation | Observed value, baseline value, difference, period, and detection method. |
| Why it matters | A fixed text for each rule, with the numbers inserted. |
| Evidence | A list of evidence items. Each item has a label, a value, and a query reference. |
| Impact | The savings estimate, or the cost increase for anomaly findings. |
| Confidence | `high`, `medium`, or `low`, with the reasons. |
| Risk | `low`, `medium`, or `high`, with the trade-offs. |
| Missing data | Data that would increase confidence. |
| Next steps | Steps to investigate the finding. Then steps to make the change. |
| Review status | `open`, `acknowledged`, `dismissed`, or `resolved`. |

**Confidence.** A rule calculates confidence from the evidence. It starts at `high`. Each item of missing data or each short history lowers it one level. The finding lists each reason.

**Risk.** Each rule has a base risk. A production tag raises the risk one level. A rule that suggests deletion has a base risk of `medium` or higher.

**Priority.** The findings component sorts open findings by a priority score. The formula is public and the UI shows it.

```text
priority = monthly_impact × confidence_factor × risk_factor
confidence_factor: high 1.0, medium 0.6, low 0.3
risk_factor:       low 1.0,  medium 0.7, high 0.4
```

Findings in different currencies sort by score inside each currency group.

**Review.** The user can acknowledge, dismiss, or resolve a finding. A dismissal needs a reason: `expected`, `not_relevant`, `false_positive`, or a free text. The tool uses dismissals with the reason `expected` to suppress the same finding for the same scope in future runs. The user can undo each review action.

**Analysis runs.** Each analysis run stores the rule IDs, rule versions, parameters, and data coverage. A finding links to the analysis run that last updated it. Thus the user can reproduce each result.

The tool starts an analysis run after each import, after each deletion of an import, and after each change to rule settings. The user can also start one from the UI or the CLI.

### 5.7 Reports

The reports component makes a report from a snapshot of findings and analytics results.

- **Formats.** HTML (one self-contained file, with a print style for PDF), Markdown, CSV (one row for each finding), and JSON (the full snapshot).
- **Contents.** A report contains these sections:
  - Period, scope, and data coverage.
  - Spend summary for each currency, and the top changes.
  - The sorted findings with evidence.
  - The savings estimates with formulas and assumptions.
  - The rules that did not run, and the reasons.
  - A method appendix.
- **Snapshot.** The report stores the numbers at the time of generation. A later import does not change an exported report.
- **AI text.** A report includes AI text only if the user selects that option. The report then labels each AI paragraph.
- **Redaction.** The user can export a report with pseudonymized account IDs and resource IDs.

### 5.8 AI assistant

The AI assistant is optional. It is off by default. The core product works fully when it is off. The design has three parts: tools, evidence bundle, and answer validation.

#### 5.8.1 Providers

The assistant uses a provider adapter. The first adapter supports any HTTP API that is compatible with the OpenAI chat-completions format. This includes local servers such as Ollama and llama.cpp, and hosted providers. More adapters are plugins. The user sets the endpoint, the model name, and the API key. The API key goes into the OS keychain.

#### 5.8.2 Tools

The language model cannot read the database. It can only call a fixed set of read-only tools. Each tool calls an analytics or findings function.

| Tool | Calls |
|---|---|
| `get_summary` | `analytics.summary` |
| `compare_periods` | `analytics.compare` |
| `get_top_contributors` | `analytics.contributors` |
| `list_findings` | `findings.list` |
| `get_finding` | `findings.get`, with evidence and savings estimate |
| `get_coverage` | `analytics.coverage` |

Limits for each question: at most 6 tool calls, at most 50 rows for each tool result, and a fixed token budget. These limits make the evidence bundle small and bounded.

#### 5.8.3 Evidence bundle and redaction

Before a tool result goes to the provider, the redaction step applies the privacy settings:

1. Account IDs become stable pseudonyms, for example `account-1`.
2. Resource IDs become stable pseudonyms, for example `resource-17`, if the user disabled them.
3. Only tag keys on an allowlist go to the provider.
4. Raw cost records never go to the provider. Only aggregated results go.

The tool keeps the pseudonym map in local memory. It restores the real names in the answer before the UI shows it.

The first time the user asks a question, the UI shows the exact evidence bundle. The user must accept it. The tool writes each request and response to a local AI log. The user can read and delete this log.

#### 5.8.4 Answer format and validation

The language model must return JSON with four lists:

- `facts`: each item has text and one or more evidence IDs.
- `possible_causes`: each item has text, the evidence IDs that support it, and the data that would test it.
- `unknowns`: data that the answer needs but does not have.
- `next_steps`: suggested actions.

Answer validation runs before the UI shows the answer:

1. Answer validation rejects a fact with no evidence ID.
2. Answer validation finds each number in the text. Each number must match a value in the evidence bundle, with rounding tolerance. If a number does not match, the UI marks it "Not in evidence".
3. If the JSON is not valid, the tool asks the model one more time. If the second answer is also not valid, the UI shows an error and the evidence only.

The system prompt tells the model not to state prices, savings, metrics, or causes that the evidence does not contain. Answer validation is the control. The prompt is not the control.

### 5.9 Connectors

A connector gets data from an external system and gives it to ingestion. All connectors use read-only access. Connectors are a later milestone (see section 12).

```python
class Connector(Protocol):
    id: str                          # for example "prometheus"
    permissions: list[str]           # the read permissions it needs, shown to the user
    produces: set[DataNeed]

    def test(self, config) -> TestResult: ...
    def fetch(self, config, period) -> Iterable[SourceBatch]: ...
```

Planned connectors:

| Connector | Data | Permission |
|---|---|---|
| FOCUS export | Billing data from AWS, Azure, or Google Cloud FOCUS exports | Read access to the export bucket or a local file |
| AWS Cost and Usage Report | Billing data | Read access to the report bucket only |
| Prometheus | CPU, memory, GPU, and custom metrics | Read access to the query API |
| Kubernetes | Requests, limits, and workload metadata | A read-only role for `get` and `list` on pods, deployments, and nodes |
| OpenCost | Allocated cost for each workload | Read access to the OpenCost API |
| Docker | Container resource usage | Read access to the Docker socket API |

The UI shows the `permissions` list before the user saves a connector. The project documents the minimum read-only policy for each connector. A connector that needs write permission does not pass code review.

## 6. Data model

All tables are in the workspace DuckDB file. Money columns use `DECIMAL(38, 10)`. Time columns use `TIMESTAMP` in UTC.

```mermaid
erDiagram
    IMPORT ||--o{ COST_RECORD : contains
    IMPORT ||--o{ METRIC_SAMPLE : contains
    MAPPING_PROFILE ||--o{ IMPORT : "used by"
    ANALYSIS_RUN ||--o{ FINDING : updates
    FINDING ||--o{ EVIDENCE_ITEM : has
    FINDING ||--o| SAVINGS_ESTIMATE : has
    FINDING ||--o{ REVIEW_EVENT : has
    REPORT }o--o{ FINDING : snapshots
```

| Table | Main columns |
|---|---|
| `import` | `id`, `source_name`, `file_sha256`, `kind` (billing or metrics), `mapping_profile_id`, `started_at`, `rows_new`, `rows_duplicate`, `rows_conflict`, `rows_rejected`, `currency_set`, `status` |
| `mapping_profile` | `id`, `name`, `version`, `definition` (YAML text) |
| `cost_record` | `id`, `import_id`, `source_row`, `row_fingerprint`, `natural_key`, `provider`, `billing_account_id`, `sub_account_id`, `billing_period_start`, `charge_period_start`, `charge_period_end`, `service_category`, `service_name`, `resource_id`, `resource_name`, `region_id`, `sku_id`, `consumed_quantity`, `consumed_unit`, `charge_category`, `cost_kind`, `billed_cost`, `currency`, `tags` (MAP), `missing_fields` (LIST) |
| `metric_sample` | `import_id`, `resource_id`, `ts`, `metric_name`, `value`, `unit`, `labels` (MAP) |
| `analysis_run` | `id`, `started_at`, `engine_version`, `rules` (JSON with ID, version, parameters, status), `coverage` (JSON) |
| `finding` | `key`, `rule_id`, `scope` (JSON), `title`, `observation` (JSON), `confidence`, `confidence_reasons`, `risk`, `risk_reasons`, `missing_data`, `next_steps`, `currency`, `monthly_impact`, `priority`, `status`, `first_seen_run`, `last_seen_run` |
| `evidence_item` | `finding_key`, `label`, `value`, `unit`, `query_ref` (JSON) |
| `savings_estimate` | `finding_key`, `baseline_cost`, `avoidable_low`, `avoidable_expected`, `avoidable_high`, `formula`, `assumptions` (JSON), `price_source`, `status`, `verified_value`, `verified_at` |
| `review_event` | `finding_key`, `at`, `action`, `reason`, `note` |
| `report` | `id`, `created_at`, `format`, `scope`, `snapshot` (JSON) |
| `schedule` | `id`, `name`, `timezone`, `weekly_hours` (JSON) |
| `ai_log` | `id`, `at`, `question`, `request` (JSON), `response` (JSON), `validation_result` |

The settings file `<workspace>/settings.yaml` stores rule parameters, privacy settings, the AI provider endpoint, and the UI preferences. It never stores secrets.

## 7. Main data flows

### 7.1 First run with sample data

1. The user runs `pipx install cloud-cost-detective`.
2. The user runs `ccd start`.
3. The server starts on `127.0.0.1:8740` and opens the browser.
4. The UI shows an empty workspace with two actions: "Try with sample data" and "Import a billing CSV".
5. The user selects "Try with sample data".
6. Ingestion imports the synthetic data set. The data set has 120 days, 2 accounts, 2 currencies, 14 services, and planted anomalies.
7. Detection runs. The UI shows the overview with findings.

The sample data generator is deterministic. It uses a fixed random seed. The tests use the same data set.

### 7.2 Import of a user file

```mermaid
sequenceDiagram
    actor User
    participant UI
    participant API
    participant Ingestion
    participant Storage
    participant Detection
    User->>UI: Drop CSV file
    UI->>API: POST /imports (file)
    API->>Ingestion: read, fingerprint, propose mapping
    Ingestion-->>UI: mapping proposal and 20 preview rows
    User->>UI: Accept or edit mapping
    UI->>API: POST /imports/{id}/validate
    Ingestion-->>UI: validation summary and duplicate counts
    User->>UI: Commit (and select conflict option if needed)
    UI->>API: POST /imports/{id}/commit
    Ingestion->>Storage: write rows in one transaction
    API->>Detection: start analysis run
    Detection-->>UI: run complete, new and changed findings
```

### 7.3 Question to the AI assistant

1. The user types a question.
2. The AI assistant sends the question and the tool list to the provider.
3. The model calls tools. Each call runs analytics or findings functions locally.
4. Redaction changes each tool result before it goes to the provider.
5. The model returns JSON.
6. Answer validation examines the JSON and the numbers.
7. The UI shows facts with evidence links, possible causes, unknowns, and next steps.

## 8. API

The API server binds to `127.0.0.1` by default. It serves the UI static files and a JSON API under `/api/v1`. The OpenAPI schema is at `/api/v1/openapi.json`.

| Group | Endpoints |
|---|---|
| Workspace | `GET /workspace`, `GET /coverage` |
| Imports | `POST /imports`, `GET /imports`, `GET /imports/{id}`, `POST /imports/{id}/mapping`, `POST /imports/{id}/validate`, `POST /imports/{id}/commit`, `DELETE /imports/{id}`, `POST /imports/sample` |
| Mapping profiles | `GET /mappings`, `POST /mappings`, `PUT /mappings/{id}`, `DELETE /mappings/{id}` |
| Analytics | `POST /query/summary`, `POST /query/breakdown`, `POST /query/trend`, `POST /query/compare`, `POST /query/contributors`, `POST /query/records` |
| Analysis | `POST /analysis-runs`, `GET /analysis-runs`, `GET /rules`, `PUT /rules/{id}/params` |
| Findings | `GET /findings`, `GET /findings/{key}`, `POST /findings/{key}/review`, `DELETE /findings/{key}/review/{event}` |
| Reports | `POST /reports`, `GET /reports`, `GET /reports/{id}/download` |
| AI | `GET /ai/status`, `POST /ai/preview`, `POST /ai/ask`, `GET /ai/log`, `DELETE /ai/log` |
| Settings | `GET /settings`, `PUT /settings`, `GET /schedules`, `PUT /schedules/{id}` |
| Connectors | `GET /connectors`, `POST /connectors/{id}/test`, `POST /connectors/{id}/fetch` |

The API has no endpoint that changes external systems.

## 9. CLI

The CLI calls the same core functions as the API. Each command can write JSON with `--json`.

| Command | Action |
|---|---|
| `ccd start` | Start the local server and open the browser. |
| `ccd sample` | Import the synthetic sample data. |
| `ccd import FILE [--mapping NAME] [--on-conflict replace\|skip\|cancel]` | Import a billing CSV or metrics CSV file. |
| `ccd imports [list\|delete ID]` | List or delete imports. |
| `ccd summary [--period P] [--by DIMENSION]` | Print a spend summary. |
| `ccd compare --from P1 --to P2 [--by DIMENSION]` | Print a period comparison. |
| `ccd analyze` | Start an analysis run. |
| `ccd findings [--status open] [--min-confidence medium]` | List findings. |
| `ccd report --format html\|md\|csv\|json [--out FILE] [--redact]` | Export a report. |
| `ccd ask "QUESTION"` | Ask the AI assistant. This command fails with a clear message if AI is off. |
| `ccd workspace [list\|create NAME\|use NAME]` | Manage workspaces. |

## 10. Cross-cutting rules

### 10.1 Security and read-only design

1. The server binds to `127.0.0.1`. If the user binds it to another address, the server needs an access token.
2. State-changing API requests need a session token that the server gives to the UI at start.
3. The codebase has no client library call that writes to a cloud provider. A CI test searches the dependency list and the source for write APIs of cloud SDKs and fails on a match.
4. Connectors use credentials from the OS keychain. Logs never contain credentials.
5. The UI shows the text "This tool does not change your infrastructure" next to each next-step list.

### 10.2 Privacy

1. The tool sends no telemetry.
2. The tool makes network calls only to configured connectors and to the configured AI provider.
3. The AI assistant is off by default. A local model provider keeps all data on the computer.
4. The user can delete a workspace. The deletion deletes the database, the archive, and the AI log.

### 10.3 Correctness and testing

1. **Golden data sets.** The test suite includes the sample data set and small hand-made data sets with known totals. Each analytics function has tests against these totals.
2. **Property tests.** Hypothesis tests show that a re-import never changes totals, and that an import followed by its deletion gives the original totals.
3. **Rule tests.** Each rule has three types of test:
   - A true finding.
   - A normal fluctuation that must not make a finding.
   - A short history that must give `not_enough_history`.
4. **Savings tests.** Tests show that each estimate is less than or equal to the baseline cost, and that no sum mixes currencies.
5. **AI tests.** Recorded model responses test answer validation. The tests do not need a live model.
6. **UI tests.** Playwright tests run the sample-data flow from first start to report export.

### 10.4 Performance targets

| Operation | Target on a 2023 laptop |
|---|---|
| Import of 1 million rows | Less than 30 seconds |
| Overview query on 5 million rows | Less than 1 second |
| Full analysis run on 5 million rows | Less than 20 seconds |

### 10.5 Extensibility

Plugins use Python entry points. Three plugin groups exist:

- `ccd.mappings`: mapping profiles for new billing formats.
- `ccd.rules`: new detection rules.
- `ccd.connectors`: new connectors.

The UI shows each installed plugin and its version in the settings.

## 11. Repository layout

```text
cloud-cost-detective/
├── backend/
│   └── cloud_cost_detective/
│       ├── cli/            # Typer commands
│       ├── api/            # FastAPI routes and schemas
│       ├── ingest/         # read, map, validate, normalize, deduplicate
│       ├── storage/        # DuckDB access and migrations
│       ├── analytics/      # summary, breakdown, trend, compare, contributors, coverage
│       ├── detection/      # rule runner and rule interface
│       │   └── rules/      # anomaly and optimization rules
│       ├── savings/        # savings estimates and verified savings
│       ├── findings/       # identity, priority, review
│       ├── reports/        # snapshots and Jinja2 templates
│       ├── ai/             # providers, tools, redaction, answer validation
│       ├── connectors/     # read-only connectors
│       └── sample/         # synthetic data generator
├── frontend/               # React app (see section 13)
├── mappings/               # built-in mapping profiles (YAML)
├── docs/                   # user and developer documentation
└── tests/                  # golden data sets, unit, property, and UI tests
```

## 12. Milestones

Each milestone gives a complete, usable product.

| Milestone | Scope |
|---|---|
| M1: Billing analysis | Generic CSV import with mapping, validation, and duplicate detection. Sample data. Analytics. Overview, Explore, and Data screens. CLI. |
| M2: Findings | Anomaly rules. Findings with evidence, confidence, risk, and review. Savings component. Findings screen. |
| M3: Reports | HTML, Markdown, CSV, and JSON reports with redaction. |
| M4: AI assistant | Provider adapter, tools, redaction, evidence preview, answer validation, Ask panel. |
| M5: Metrics | Metrics CSV import and the optimization rules. Verified savings. |
| M6: Connectors | FOCUS export, Prometheus, Kubernetes, OpenCost, and Docker connectors. |
| Later | Budgets and notifications, forecasts with ranges, before-and-after comparisons, custom rules in YAML, optional team hosting, and approval-based change workflows. |

M1 to M3 make the "Initial scope" of the product description. M4 adds item 8 of that scope.

The "Later" items need their own design documents. The approval-based change workflow must not weaken the read-only rule in section 10.1. It must be a separate, optional package.

## 13. User interface

This section describes the web UI: the design direction, the design tokens, each screen, and the frontend structure. The CLI in section 9 and the web UI call the same core functions.

### 13.1 Brief

**Subject.** A local tool that reads a cloud bill and explains it.

**Audience.** Developers and small teams who pay a cloud bill but have no FinOps specialist. They know Docker and Kubernetes. They do not know words like "amortized cost" or "blended rate".

**Primary job.** In less than one minute, the user must know three things:

1. How much they spent.
2. What changed, and why.
3. What to look at next.

After that, the user must be able to examine every number down to the billing rows that make it.

**Ease-of-use principles.**

1. **Answer first, evidence second.** Each screen starts with a plain sentence that answers the question of the screen. Charts and tables follow as proof.
2. **Every number is a link.** A click on any amount opens the cost records that make it, with the source file and row number.
3. **One primary action for each screen.** The screen shows one filled button only.
4. **Value before setup.** One click loads sample data. The user sees a full overview before they import their own file.
5. **Sensible defaults.** The default period is the last full month, compared with the month before it. The user changes nothing to get a useful first view.
6. **Undo, not "Are you sure?".** Review actions are reversible with one click. Only the deletion of an import asks for confirmation, because it changes totals.
7. **Plain words.** The UI uses the words of the user, not the words of a billing console.

### 13.2 Design direction: the marked statement

When people investigate a bank statement, they print it, take a highlighter, and mark the rows that matter. Then they write notes in the margin. Cloud Cost Detective uses this act as its visual idea.

- **The statement** is the base. Calm paper, dark ink, clear rows of figures. It looks like a document that you can trust.
- **The highlighter** is the one bold element. It marks evidence: the rows, bars, and numbers that support a finding. Nothing else uses this color.
- **The margin note** is the finding. It sits next to the data that proves it and points to it.

This idea has a function. The highlighter tells the user "this is the evidence" at a glance. It connects the explanation to the data, which is the central promise of the product.

### 13.3 Design tokens

#### 13.3.1 Color

| Token | Light | Dark | Use |
|---|---|---|---|
| `paper` | `#F5F6F8` | `#151A22` | Page background. A cool grey-white, like printed statement paper. |
| `sheet` | `#FFFFFF` | `#1C222C` | Tables, the chart area, and panels. |
| `ink` | `#1C2433` | `#E4E8EE` | Text, billed-cost bars, and primary buttons. A blue-black, like pen ink. |
| `graphite` | `#5B6475` | `#9AA3B2` | Secondary text, axes, and units. |
| `rule` | `#DCE0E6` | `#2C3440` | Table lines and borders. |
| `marker` | `#FFE45C` | `#E3C93F` | Highlighter. Evidence marks only. Text on `marker` is always `#1C2433`. |
| `up` | `#B23A2B` | `#F07F6E` | Cost increases. |
| `down` | `#23775A` | `#5FC49C` | Cost decreases and savings. |
| `focus` | `#2F5BD3` | `#7E9CF2` | Keyboard focus ring and text links. |

Color never carries meaning alone. Each increase has a "+" sign and the word "more". Each decrease has a "−" sign and the word "less". Each evidence mark also has an evidence number, for example "E2".

#### 13.3.2 Cost kinds and savings types

The product must never let an estimate look like a billed amount. The UI uses one visual rule everywhere: in charts, tables, and reports.

| Value type | Chart mark | Number format |
|---|---|---|
| Billed cost | Solid `ink` fill | `4,812.40 USD` |
| Estimated cost | 45° hatch in `ink` | `≈ 310.00 USD est.` |
| Allocated cost | Dotted outline, light fill | `1,200.00 USD alloc.` |
| Potential savings | Range bar with hatch | `120–310 USD a month, potential` |
| Verified savings | Solid `down` fill | `214.00 USD a month, verified` |

Every chart with more than one value type shows a legend with these marks.

#### 13.3.3 Currency rule

- Every amount shows its currency code, for example `412.00 EUR`. The UI never shows an amount with only a symbol.
- The UI never adds amounts in different currencies. If the workspace has two currencies, each summary repeats for each currency. Charts become one small chart for each currency.
- A note explains this at the first appearance: "The tool shows EUR costs separately. It does not convert currencies."

#### 13.3.4 Typography

One type family in two cuts, both from the Braille Institute: **Atkinson Hyperlegible Next** and **Atkinson Hyperlegible Mono**. The Braille Institute designed the family for maximum character recognition. It makes `0` and `O`, and `1`, `l`, and `I`, clearly different. In a tool that is full of resource IDs and amounts, this is a direct benefit.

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
- The Mono cut has one job: to align digits in columns and to show text that the user can copy into a terminal. It is not used for labels.
- Text columns are 72 characters wide or less.
- Labels use sentence case. The UI has no all-caps labels.

#### 13.3.5 Layout and space

- Spacing scale: 4, 8, 12, 16, 24, 32, 48, 64 px.
- Content width: 1200 px maximum, left-aligned. Text blocks align to the left edge of the content. Amounts align to the right in all tables.
- Corner radius has two values: 6 px for controls (buttons, inputs), and 0 px for data surfaces (tables, charts). Data surfaces look like a printed sheet. Controls look like things you press.
- Elevation: only drawers and menus have a shadow. Tables and sections use `rule` lines, not shadows.

#### 13.3.6 Motion

- **One orchestrated moment.** After the first import, the bridge chart on the Overview draws each contributor row in sequence, top to bottom. Then the highlighter mark sweeps across the largest contributor. The full sequence takes about 900 ms. It shows the user how the total changed, step by step.
- **Response motion only, after that.** A drawer slides in from the right. A table row expands to show detail. A dismissed finding leaves the list and an "Undo" message appears.
- When the system setting "reduce motion" is on, all motion stops. Elements appear in their final state.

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
│ Cloud Cost Detective   Overview  Explore  Findings (9)  Reports  Data          │
│                                    Data: Jun 3 to Oct 10, 2 accounts   Ask  ⚙ │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Overview.** Where the money goes, and what changed.
- **Explore.** Free questions about cost, by any dimension and period.
- **Findings.** The ranked list of things to look at.
- **Reports.** Export a report.
- **Data.** Imports, data coverage, and mapping profiles.
- **Coverage line.** It always shows the date range and the number of accounts. A click opens Data. If the data has gaps, the line says "Data: 3 days missing" in `up` color.
- **Ask.** It opens the Ask panel. If the AI assistant is off, the panel explains the feature and links to Settings. The rest of the product works the same.
- **⚙ Settings.** It has a text label "Settings" for screen readers and a tooltip.

#### 13.4.2 Records drawer

Every amount in the product is a link. A click opens the records drawer from the right.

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

### 13.5 Screens

#### 13.5.1 First start (empty workspace)

The first screen has one job: to show value with no setup.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Cloud Cost Detective                                                         │
│                                                                              │
│   See where your cloud money goes.                                           │
│                                                                              │
│   Everything runs on this computer. Nothing is sent anywhere.                │
│                                                                              │
│   [ Try with sample data ]     Import a billing CSV                          │
│                                                                              │
│   The sample is 120 days of made-up costs for a small team,                  │
│   with three problems hidden in it. Can you find them?                       │
│                                                                              │
│   ┌ Drop a CSV file here ─────────────────────────────────────────────────┐  │
│   │                                                                       │  │
│   └───────────────────────────────────────────────────────────────────────┘  │
│   Which file? See how to export your bill from AWS, Azure, or Google Cloud.  │
└──────────────────────────────────────────────────────────────────────────────┘
```

- "Try with sample data" is the primary button. It imports the sample and opens the Overview with the bridge chart animation.
- A file dropped anywhere on the page starts the import flow.
- The export help link opens short guides for each provider.

#### 13.5.2 Import flow

The import flow is a real sequence, so it shows numbered steps. It opens as a full page.

```text
 1 Choose file  ──  2 Match columns  ──  3 Review problems  ──  4 Import
```

**Step 1: Choose file.** A drop area and a file button. If the file hash matches an earlier import, the flow stops here:

> This file is already imported (Oct 2, 12,402 rows). Nothing new to add.
> [Open that import]  [Choose another file]

**Step 2: Match columns.** The tool proposes a match for each field. The user only fixes what is wrong.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Match columns                         Saved profile: [ Detect automatically ▾ ]│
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
│ Charge type       [ Not in file     ▾ ]  The tool guesses from the sign.     │
│ Cost type         [ All billed      ▾ ]                                      │
│ ...                                                                          │
│                                                                              │
│ Save as profile: [ My AWS export      ]                                      │
│                                                  Back   [ Continue ]         │
└──────────────────────────────────────────────────────────────────────────────┘
```

- Each field shows three sample values from the file. The user sees the result of a match before continuing.
- If a required field has no match, the field shows an error in words: "Choose the column that holds the charge date. Without it, the tool cannot place costs in time."
- If the file has no currency column, the field "Currency" changes to a selector for one currency for the whole file.
- Optional fields explain what they enable, for example "Resource ID: needed for findings about single resources".

**Step 3: Review problems.** A short summary. Each line expands to show the rows.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Review problems                                                              │
│                                                                              │
│ 12,402 rows are ready to import.                                             │
│                                                                              │
│ 3 rows have errors and will be skipped.                         Show rows ▾  │
│ 1,204 rows are already in the workspace and will be skipped.    Show rows ▾  │
│ 860 rows have no resource ID. They still count in all totals.   Show rows ▾  │
│ 2 currencies found: USD, EUR. They stay separate.                            │
│                                                                              │
│ 18 rows changed since the last import of September.             Show rows ▾  │
│ Cloud providers sometimes restate past charges. What should happen?          │
│   (•) Replace September with the new data                                    │
│   ( ) Keep the old data and skip these 18 rows                               │
│                                                                              │
│                                          Back   [ Import 12,402 rows ]       │
└──────────────────────────────────────────────────────────────────────────────┘
```

- The button label states the exact action and the count.
- "Cancel import" is in the page header, always available.

**Step 4: Import.** A progress bar, then a message: "Imported 12,402 rows. 3 new findings." with the actions "Open overview" and "See findings".

#### 13.5.3 Overview

The Overview answers "Where is our money going?" and "What caused the change?". The bridge chart is the memorable element of the product.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ [ September 2026 ▾ ] compared with [ August 2026 ▾ ]       Billed cost [▾]   │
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
│ What to look at next                                    See all 9 findings   │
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
│ ▁▁▂▁▂▂▁▂▃▂▂▃▃▂▃▃▄▃▄▄▅▄▅▅▆▅▆▆▇                                               │
│──────────────────────────────────────────────────────────────────────────────│
│ Also in this workspace: 820.00 EUR in account eu-prod. Shown separately.     │
│ Open EUR overview                                                            │
└──────────────────────────────────────────────────────────────────────────────┘
```

**Answer sentence.** The tool writes this sentence from analytics results with a fixed template. It is not AI text. Its variants include "less than", "about the same as" (change below 2 %), and "This month is not complete. It has 10 of 31 days." for partial periods.

**Bridge chart.** A horizontal waterfall chart from the previous total to the current total. Each row is one contributor from `analytics.contributors`.

- Rows read top to bottom, like a calculation.
- Increases use `up`, decreases use `down`, and totals use `ink`.
- The contributor that a finding explains carries the `marker` highlight and the evidence mark "E". A click on the mark opens that finding.
- A click on any row opens Explore, filtered to that contributor and the two periods.
- Below the chart, a "Show as table" control shows the same values as a table for screen readers and for copying.

**What to look at next.** The top three open findings by priority. Each row opens the finding detail.

**Where the money goes.** Share bars for service, account, and the most used tag key. A click on a segment opens Explore with that filter. If less than 50 % of the cost has tags, a note says so: "Only 34 % of costs have tags. Tag views may be incomplete."

**Multiple currencies.** The Overview shows the main currency (the one with the most cost). A line at the bottom links to the overview of each other currency.

#### 13.5.4 Explore

Explore answers any cost question. The query is a sentence with editable parts. Users read it as English. They do not need to learn a query builder.

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Show [ billed cost ▾ ] by [ service ▾ ] for [ last 30 days ▾ ] per [ day ▾ ] │
│ compared with [ previous 30 days ▾ ]   where [ + add filter ]                │
│                                                                              │
│ All costs  ›  Object Storage  ›  by resource                                 │
│                                                                              │
│ [Chart: stacked daily bars, top 6 values plus "Other"]                       │
│                                                                              │
│ Resource            This period   Previous    Change       Share   Trend     │
│ logs-archive-eu      1,140.20       702.10   +438.10 ▲      38 %   ▁▂▄▆█     │
│ media-uploads          612.00       598.30    +13.70        20 %   ▅▅▅▅▅     │
│ backups-daily          410.90       401.00     +9.90        14 %   ▄▄▄▅▅     │
│ (no resource ID)       212.00       220.40     −8.40        7 %    ▅▅▄▅▄     │
│ ...                                                                          │
│                                                Save view   Export CSV        │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Sentence parts.** Measure (billed, estimated, allocated, net, credits). Dimension (provider, account, sub-account, service category, service, resource, region, SKU, charge type, any tag key). Period (presets and a calendar). Grain (day, week, month). Comparison (none, previous period, same period last year, custom).
- **Drill-down.** A click on a row adds it as a filter. The dimension then changes to the next useful one: service, then resource, then SKU. The breadcrumb shows each step. A click on a breadcrumb goes back.
- **Change column.** It shows the absolute change, then an arrow for changes larger than 10 %. The sort order is by absolute change when a comparison is active.
- **Rows with missing values.** The row "(no resource ID)" or "(no tag)" is always visible. The user can see how much cost the tool cannot assign.
- **URL.** The full query is in the URL. A user can bookmark a view or share it with a teammate who has the same data.
- **Saved views.** Saved views appear in a menu next to the sentence.
- **Partial periods.** If a period has missing days, the chart shows the gap, and a note under the sentence says so.

#### 13.5.5 Findings list

The Findings list answers "What should we investigate or change next?".

```text
┌──────────────────────────────────────────────────────────────────────────────┐
│ Findings                                                                     │
│ 9 open. Up to 430–780 USD a month in potential savings.  How we rank these ▾ │
│                                                                              │
│ [ Open 9 ] [ Acknowledged 2 ] [ Dismissed 4 ] [ Resolved 1 ]                 │
│ Type: [ All ▾ ]  Confidence: [ Any ▾ ]  Currency: [ USD ▾ ]                  │
│                                                                              │
│    Finding                               Impact a month   Confidence  Risk   │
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
- "How we rank these" expands to show the priority formula in plain words: "Monthly impact, reduced for lower confidence and higher risk."
- The potential savings total counts each resource one time.
- Anomaly findings show a cost increase, not savings. Their impact column says "+190 USD cost".
- **Rules that did not run.** This section lists each rule with the status `missing_data` or `not_enough_history`. Each line says what data would let it run, with a direct action:

  > Idle compute: needs CPU and memory metrics. [Import a metrics file]
  > Spending outside working hours: needs hourly data and a schedule. [Set a schedule]
  > Spikes: needs 14 days of history. You have 9.

- Empty state: "No open findings. The last analysis ran on Oct 10 at 09:12 on 120 days of data." with the action "Run analysis again".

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
│ Storage cost often keeps growing until someone sets                          │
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
│  A retention rule deletes old objects. Make sure nothing reads them.       │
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
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Evidence marks.** Each evidence item has a number (E1, E2, E3). The chart and the text mark the same data with `marker` and the same number.
- **How we estimated this.** The formula shows in Mono with each input value. Each assumption shows its source: "Observed", "Your setting", or "Default". The user can change a default assumption. The estimate then updates at once, and the finding records the change.
- **No price data.** If the price source is `none`, the section says: "Savings not estimated. The tool has no price data for this resource. Add a price in Settings to get an estimate."
- **Confidence and risk** are words with a reason, never color alone.
- **Dismiss** opens a short menu with the reasons "Expected cost", "Not relevant", "Wrong finding", and "Other...". The note explains the effect: "Expected costs are not reported again for this scope."
- **Mark resolved** records the date. The page then shows: "Verified savings appear 30 days after this date." After 30 days, the impact line shows the verified value in `down` color.
- **Undo.** Each review action shows an "Undo" message for 10 seconds. The History section can also reverse each action.

#### 13.5.7 Ask panel (AI assistant)

The Ask panel opens from the right. It never covers the evidence that it talks about. The finding detail and Explore stay visible to the left.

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
│ [ Set up AI in Settings ]                │
│                                          │
│ Everything else works without it.        │
└──────────────────────────────────────────┘
```

**When AI is on.**

```text
┌──────────────────────────────────────────┐
│ Ask                     Local model: on  │
│                                          │
│ Why did spending increase this week?     │
│                                          │
│ Measured                                 │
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
│                                          │
│ What was sent    Copy answer             │
│──────────────────────────────────────────│
│ Try: Which services explain the increase?│
│      What are the safest savings?        │
│ [ Ask a question about your costs      ] │
└──────────────────────────────────────────┘
```

- **Four fixed sections.** "Measured", "Possible causes", "Not known", and "Next steps". They come from the answer JSON in section 5.8.4. The visual difference between facts and possible causes is constant: facts in normal text, causes in italic with a "Test it" line.
- **Evidence chips.** `[E1]` opens the evidence in the records drawer. `[F1]` opens the finding.
- **Number validation.** A number that answer validation cannot match to the evidence has a dotted underline and the note "Not in evidence".
- **Provider line.** The header always shows where the question goes, for example "Local model: on" or "Hosted: api.example.com".
- **First question.** Before the first question to a new provider, a sheet shows the exact evidence bundle:

  ```text
  Before you send
  This question sends the following to api.example.com:
    Aggregated costs by service for 2 weeks (14 rows)
    3 findings with their evidence
  Not sent: billing rows, account IDs (shown as account-1),
            resource IDs (shown as resource-1 to resource-6)
  [ Show full data ]
                                   Cancel   [ Send ]
  ```

- **Suggested questions.** The panel offers the questions from the product description. On a finding page, it offers questions about that finding.
- **Errors.** "The model did not return a valid answer. The evidence is below. Try again or rephrase the question."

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
│ Oct 1, September 2026, HTML        Download                                  │
└──────────────────────────────────────────────────────────────────────────────┘
```

- "Include AI explanations" shows only when AI is on. AI paragraphs in the report have the label "AI explanation".
- The report uses the same tokens, cost-kind marks, and print styles. It is a calm document that a manager can read.
- After export, the message says: "Exported report-2026-09.html".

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
│                                                                              │
│ Imports                                                                      │
│ File               Imported   Period          Rows     Skipped  Problems     │
│ billing-sep.csv    Oct 2      Sep 1–30        12,402   1,204    3 rejected   │
│ billing-aug.csv    Sep 3      Aug 1–31        11,870   0        –            │
│ metrics-sep.csv    Oct 3      Sep 1–30        84,000   0        –            │
│                                                                              │
│ Mapping profiles                                                             │
│ Generic (built-in), Sample data (built-in), My AWS export                    │
└──────────────────────────────────────────────────────────────────────────────┘
```

- A click on an import opens its detail. The detail shows the source file, file hash, mapping profile, and all counts. It also shows rejected rows with reasons, and a link to Explore for that import.
- **Delete import.** This is the only confirmation dialog in the product:

  > Delete billing-sep.csv?
  > This deletes 12,402 cost records from Sep 1 to 30. Totals for September will drop by 4,812.40 USD. Findings update after the deletion.
  > Cancel   [ Delete import ]

- Coverage gaps link to Explore so the user can see their effect.

#### 13.5.10 Settings

Settings has one page with sections and a left list of anchors.

| Section | Contents |
|---|---|
| AI assistant | On or off (off by default). Provider type: "On this computer" or "Hosted". Endpoint, model, and API key (stored in the OS keychain). What to share: account IDs (off), resource IDs (off), tag keys (allowlist). "Ask before each new provider" (on). AI log: view and delete. |
| Rules | One row for each rule: on or off, its limits with the default shown next to each value, and "Reset to default". Each limit has a one-line explanation, for example "Minimum increase: smaller changes are normal noise." |
| Schedules | A weekly grid of working hours and a time zone. The off-schedule rule uses it. |
| Prices | Optional unit prices for savings estimates when the bill has no unit rate. |
| Connections | Connectors (later milestone). Each connector shows the read permissions it needs before the user saves it. |
| Workspace | Folder location, workspace switcher, and "Delete workspace". |
| Plugins | Installed rules, connectors, and mapping profiles, with versions. |
| Appearance | Theme: system, light, or dark. Number format. |

A fixed note at the top of Settings says: "This tool reads data only. It never changes your cloud infrastructure."

### 13.6 Words

The UI uses one word for each idea. These words match the glossary in section 1.

| UI word | Meaning | Not |
|---|---|---|
| Import | Add a file to the workspace | Upload, ingest, load |
| Finding | A result of a rule | Insight, alert, issue |
| Rule | A test that reads the data and makes findings | Detector, alert rule |
| Evidence | Facts that support a finding | Proof, data points |
| Billed cost | Cost on the bill | Actual, real cost |
| Estimated cost | Cost that the tool calculated | Projected |
| Allocated cost | Cost that a tool split across workloads | Shared |
| Potential savings | A savings estimate | Savings opportunity |
| Verified savings | Measured savings after a change | Realized |
| Dismiss | Hide a finding with a reason | Ignore, archive |

**Writing rules for the UI.**

1. Buttons name the action and the object: "Import 12,402 rows", "Export report", "Delete import". The result message uses the same verb: "Imported", "Exported", "Deleted".
2. Error messages say what happened and how to fix it. They do not apologize.
3. Empty states say what will appear and give the action that makes it appear.
4. Hedges stay. If a rule says "may be oversized", the UI says "may be oversized". The UI never makes a claim stronger than the evidence.
5. Sentence case everywhere. No exclamation marks.

### 13.7 Responsive behavior

| Width | Layout |
|---|---|
| 1024 px and more | Full layout. The Ask panel and the records drawer are 420 px wide and sit next to the content. |
| 640 to 1023 px | One column. The margin column of the finding detail moves below the title. Drawers cover 80 % of the width. Wide tables scroll inside their own frame. |
| Less than 640 px | Top navigation becomes a menu button. Tables become stacked rows with the amount on the right. The bridge chart keeps its rows and shortens the labels. Drawers cover the full screen. Page gutter is 16 px. |

The page never scrolls horizontally.

### 13.8 Accessibility

- WCAG 2.2 level AA for contrast, focus, and target size (24 × 24 px minimum).
- Each chart has a "Show as table" control and a text summary for screen readers.
- Cost kinds use patterns and text, not only color.
- All drawers and dialogs trap focus and return focus to the trigger when they close.
- Status messages ("Imported 12,402 rows") use an ARIA live region.
- The UI respects "reduce motion" and the system color scheme.

### 13.9 Frontend structure

#### 13.9.1 Stack

React with TypeScript and Vite. Observable Plot for charts. TanStack Table for tables. TanStack Query for server data. TanStack Router for type-safe routes and URL state. A generator makes the API client from the OpenAPI schema of the server. CSS uses CSS custom properties for the tokens in section 13.3, and CSS modules for components.

#### 13.9.2 Routes

| Route | Screen |
|---|---|
| `/` | Overview, or First start when the workspace is empty |
| `/explore?measure=&by=&period=&grain=&compare=&filter=` | Explore |
| `/findings?status=&type=&confidence=&currency=` | Findings list |
| `/findings/:key` | Finding detail |
| `/reports` | Reports |
| `/data` | Data |
| `/data/imports/:id` | Import detail |
| `/import` | Import flow |
| `/settings#section` | Settings |

The records drawer and the Ask panel are URL state too (`?records=<query_ref>`, `?ask=1`). The browser back button closes them.

#### 13.9.3 Shared components

| Component | Job |
|---|---|
| `Amount` | Shows an amount with its currency, cost kind, and sign. Every amount is a link that opens the records drawer. It never accepts a number without a currency. |
| `SavingsRange` | Shows a potential range or a verified value with the matching mark from section 13.3.2. |
| `EvidenceMark` | The highlighter mark with its number. It links evidence in text, charts, and lists. |
| `QuerySentence` | The editable sentence of Explore. |
| `BridgeChart` | The waterfall chart of the Overview. |
| `RecordsDrawer` | Shows the cost records and provenance for a query reference. |
| `ConfidenceRisk` | Shows confidence and risk as words with reasons. |
| `CoverageBar` | Shows the days with data for each account. |
| `AskPanel` | The AI panel, its evidence preview, and its answer sections. |

The `Amount` component makes the currency rule and the cost-kind rule hard to break. Code that shows money must use it. A lint rule rejects formatted money outside it.

#### 13.9.4 Delivery

The build makes static files. The Python package includes them, and the local server serves them. The UI works with no internet connection: fonts and all assets are in the package.

## 14. Coverage of the product description

This table maps each capability and principle of the product description to the sections of this document.

| Product requirement | System design | User interface |
|---|---|---|
| 1. Billing data import, generic CSV, column mapping | 5.1, 5.1.1 | 13.5.1, 13.5.2 |
| Provenance and no double counting | 5.1.3, `import` table | 13.4.2, 13.5.2 step 1, 13.5.9 |
| Missing fields, credits, refunds, adjustments, billing periods, currencies | 5.1.2, 5.3 | 13.3.3, 13.5.2 step 3, 13.5.3 |
| 2. Cost exploration by provider, account, service, resource, tags, time | 5.3 | 13.5.4 |
| Daily and monthly trends, period comparison, top contributors | 5.3 | 13.5.3, 13.5.4 |
| Billed versus estimated versus allocated | 5.3 rule 2 | 13.3.2 |
| No currency mixing | 5.3 rule 1, 5.5 rule 3 | 13.3.3, 13.9.3 `Amount` |
| 3. Anomaly detection | 5.4.1 | 13.5.5, 13.5.6 |
| Insufficient history and normal variation | 5.4.1 limits, rule status | 13.5.5 "Rules that did not run" |
| 4. Resource and workload optimization | 5.4.2 | 13.5.5, 13.5.6 |
| Peaks, redundancy, missing evidence | 5.4.2 points 1 to 4 | 13.5.6 "Missing data" |
| 5. Transparent savings estimates | 5.5 | 13.5.6 "How we estimated this" |
| Potential versus verified savings | 5.5 | 13.3.2, 13.5.6 |
| 6. AI-assisted investigation | 5.8 | 13.5.7 |
| AI optional, no invented numbers | 5.8.4, 10.2 | 13.5.7, 13.5.10 |
| 7. Reports and recommendations | 5.6, 5.7 | 13.5.5, 13.5.6, 13.5.8 |
| 8. Optional integrations, small permissions | 5.9 | 13.5.10 "Connections" |
| Read-only by default | Section 2 goal 4, 10.1 | 13.5.6 "Next steps", 13.5.10 |
| Privacy by design | 5.8.3, 10.2 | 13.5.1, 13.5.7 "First question", 13.5.10 |
| Deterministic financial calculations | Section 2 goal 2, 5.3, 5.5 | 13.5.3 answer sentence, 13.5.6 |
| Evidence before explanations | 5.3 rule 5, 5.6 | 13.4.2, 13.5.6 evidence marks |
| Local trial without credentials | 7.1 | 13.5.1 |
