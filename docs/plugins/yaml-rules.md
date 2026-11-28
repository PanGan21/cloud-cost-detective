# YAML rules

A YAML rule finds a pattern in your cost data with one SQL query. Each row of the query result becomes one finding. You write no code: the rule is one `plugin.yaml` file.

Use a YAML rule when one query can find the pattern. For logic that one query cannot express, use a [WASM rule](wasm-rules.md).

## Tutorial: write your first rule

In this tutorial, you write a rule that finds message queues with a high daily cost. You test it on the sample data.

### Before you start

- Install `ccd`. See [Install](../getting-started/install.md).
- Make a workspace for your tests, and import the sample data into it. Thus your tests do not change the findings of your real workspace.

```bash
ccd workspace create plugin-test
ccd workspace use plugin-test
ccd sample
```

### Step 1: write the rule

Make a folder `queue_cost`. In it, make the file `plugin.yaml` with this content:

```yaml title="queue_cost/plugin.yaml"
format: ccd-plugin/1
name: queue_cost
type: yaml_rule
version: 1.0.0
description: Finds message queues with a high daily cost.
rule:
  name: Message queue cost
  description: Message queues that cost more than a limit each day.
  kind: continuous
  requires: [cost_daily, resource_id]
  window_days: 30
  params:
    - name: min_daily_cost
      label: Minimum daily cost
      explanation: Smaller daily costs are normal for a message queue.
      unit: currency_units
      default: 5
      min: 0
      max: 100000
  query: |
    SELECT provider, billing_account_id, currency, resource_id,
           sum(effective_cost) / $window_days AS daily_cost
    FROM daily_cost
    WHERE service_name = 'Message Queue'
      AND charge_category = 'usage'
      AND charge_date BETWEEN $period_start AND $reference_date
    GROUP BY ALL
    HAVING sum(effective_cost) / $window_days >= $min_daily_cost
  finding:
    scope: [resource_id]
    money: [daily_cost]
    title: "Queue {{resource_id}} costs {{daily_cost}} {{currency}} each day"
    observation: "The average daily cost in the last {{window_days}} days is {{daily_cost}} {{currency}}."
    why: "A queue that nobody reads still costs money for each request and each stored message."
    evidence:
      - label: Average daily cost
        column: daily_cost
    impact: { type: daily, column: daily_cost }
    confidence: medium
    confidence_reasons: ["The rule uses the cost only."]
    risk: low
    next_steps:
      investigate: ["Find the producers and consumers of {{resource_id}}."]
      change: ["Delete queues that no application uses."]
```

The parts of the file:

- `name` must be the same as the folder name.
- `rule.requires` says which data the rule needs. Without resource IDs in the bill, the rule does not run, and the tool says why.
- `rule.params` gives one limit. You can change it later in **Settings** > **Rules** or with `ccd rules set`.
- `rule.query` reads the table `daily_cost`. `$period_start`, `$reference_date`, and `$window_days` come from the tool. `$min_daily_cost` is the limit.
- The query must give the columns `provider`, `billing_account_id`, and `currency`, and each column of `finding.scope`.
- `finding` is the template of each finding. `{{resource_id}}` and `{{daily_cost}}` are columns of the query result.

### Step 2: install the rule

```bash
ccd plugins install queue_cost
```

```text
Installed queue_cost 1.0.0 (YAML rule). Enable it with: ccd plugins enable queue_cost
```

The install checks the rule. It runs the checks of the query on empty tables, so it finds syntax errors, unknown columns, and functions that are not allowed. If the rule has a problem, the command prints the problem and its fix. Correct the file and run the command again.

### Step 3: enable the rule

```bash
ccd plugins enable queue_cost
```

```text
Enable queue_cost?
Type: YAML rule
Version: 1.0.0
Fingerprint: 21292983de8f
This rule runs in a sandbox. It can read your cost data but cannot send it anywhere.
Enable? [y/N] y
Enabled queue_cost. An analysis run starts now.
```

You can also enable it in **Settings** > **Plugins**.

### Step 4: see the findings

```bash
ccd findings
```

The list has a new finding:

```text
#   FINDING                                     IMPACT                                CONFIDENCE  CHANGE RISK  KEY
4   Queue queue-orders costs 7.89 USD each day  +240.19 USD, a month if it continues  medium      low          custom.queue_cost.5f089a51a36cc7f6
```

Use the key to see the full finding:

```bash
ccd findings show custom.queue_cost.5f089a51a36cc7f6
```

```text
Queue queue-orders costs 7.89 USD each day
Message queue cost rule. Status: open. First found 2026-11-28.
Scope: cloud provider is Sample Cloud, account is prod-main, resource is queue-orders, currency is USD

What we saw
The average daily cost in the last 30 days is 7.89 USD.

Why it may matter
A queue that nobody reads still costs money for each request and each stored message.

Evidence
E1  Average daily cost  7.89 USD

Impact: +240.19 USD, a month if it continues
...
```

The UI shows the same finding with a chart of the daily cost and a link to the cost records.

### Step 5: change the limit

```bash
ccd rules set custom.queue_cost min_daily_cost 10
```

```text
Changed min_daily_cost of custom.queue_cost to 10.
```

The change starts an analysis run. The queue costs less than 10 USD each day, so the run ends the finding. `ccd findings` does not show it now. The history of the finding gives the reason: "It no longer passes the limits you set."

A value outside `min` and `max` gives an error with the range:

```text
Error: Minimum daily cost of rule custom.queue_cost is out of range. Use a value from 0 to 100000.
```

### Step 6: change the rule

Each change of the files changes the fingerprint. Thus the tool disables the rule until you enable it again.

1. Change `plugin.yaml`, for example the version to `1.1.0`.
2. Install the new files:

    ```bash
    ccd plugins install --replace queue_cost
    ```

3. `ccd plugins list` shows the new state:

    ```text
    NAME        TYPE       VERSION  STATE
    queue_cost  YAML rule  1.1.0    Off: the files changed
      The files of this plugin changed after you enabled it. Enable it again to trust the new files.
    ```

4. Enable it again:

    ```bash
    ccd plugins enable queue_cost
    ```

!!! tip "Use the days with data of each account"
    The query of the tutorial divides by `$window_days`. If the data of an account ends before the reference date, the average is too low. The example [nat_gateway_cost](https://github.com/PanGan21/cloud-cost-detective/blob/master/examples/plugins/nat_gateway_cost/plugin.yaml) joins the table `account_dates` to divide by the days with data of each account.

## Rule keys

| Key | Rules |
|---|---|
| `name` | 1 to 48 characters, in sentence case. The name in the UI. |
| `description` | 1 to 200 characters. |
| `kind` | `continuous` for a state that continues, for example a high daily cost. `event` for a change at a time, for example a spike. An event rule must give the columns `event_start` and `event_end`. |
| `requires` | 1 or more data needs (below). If a need is not available, the rule does not run, and the tool names the missing data. |
| `window_days` | A whole number from 1 to 400. The default is 30. It sets `$period_start`. |
| `min_history_days` | A whole number from 0 to 400. The default is 0. With fewer days of data, the rule does not run, and the status is "not enough history". |
| `params` | 0 to 10 limits (below). |
| `query` | One SQL `SELECT` statement of at most 20,000 characters. |
| `finding` | The finding template (below). |

### Data needs

| Need | The data is available when |
|---|---|
| `cost_daily` | The workspace has cost data. |
| `consumed_quantity` | The cost data has usage quantities. |
| `resource_id` | Some usage cost has a resource ID. |
| `metric_cpu` | The workspace has `cpu_utilization_pct` samples. |
| `metric_storage` | The workspace has `storage_used_bytes` samples. |
| `metric_gpu` | The workspace has `gpu_utilization_pct` samples. |
| `metric_inference` | The workspace has `inference_requests` or `inference_tokens` samples. |
| `identity_links` | Metrics or inventory have a link to a billing resource. |
| `kubernetes` | The workspace has Kubernetes request and usage samples and allocated cost. |

### Limits

Each item of `params` has these keys:

| Key | Rules |
|---|---|
| `name` | 1 to 48 characters: a lowercase letter, then lowercase letters, digits, or `_`. The query uses it as `$<name>`. |
| `label` | The label in **Settings** > **Rules**. |
| `explanation` | One line of help under the label. |
| `unit` | `number`, `percent`, `times`, `currency_units`, `days`, or `weeks`. `days` and `weeks` need a whole number. |
| `default` | The default value. It must be inside the range. |
| `min`, `max` | The optional range. |

A limit cannot have the name `reference_date`, `period_start`, or `window_days`. The tool uses these names.

A limit with the unit `currency_units` is a number with no currency. It applies in each currency of the data.

## Query

### Tables

The query reads copies of these four tables. The tables have only settled days: a day that can still change in the bill is not in them.

| Table | Rows | Columns |
|---|---|---|
| `daily_cost` | One row for each day and each combination of the other columns | `charge_date`, `provider`, `billing_account_id`, `sub_account_id`, `billing_period_start`, `service_category`, `service_name`, `resource_id`, `region_id`, `sku_id`, `charge_category`, `charge_frequency`, `pricing_category`, `cost_kind`, `currency`, `tag_1` to `tag_8`, `billed_cost`, `effective_cost`, `list_cost`, `consumed_quantity`, `consumed_unit`, `record_count`, `origin_kind` |
| `rollup_tag_keys` | One row for each tag column of `daily_cost` | `slot` (1 to 8), `tag_key` |
| `account_dates` | One row for each billing account and currency | `provider`, `billing_account_id`, `currency`, `first_date`, `data_end_date`, `reference_date` |
| `metric_daily` | One row for each linked resource, metric name, and UTC day of the last 400 days | `billing_resource_id`, `metric_name`, `day`, `unit`, `samples`, `average`, `p95`, `maximum` |

`tag_1` to `tag_8` hold the values of the eight most used tag keys. `rollup_tag_keys` gives the key of each slot. The amounts are `DECIMAL(38, 10)`.

### Parameters

| Parameter | Type | Value |
|---|---|---|
| `$reference_date` | `DATE` | The reference date of the workspace: the latest reference date of all accounts. The reference date of an account is its last settled day. |
| `$period_start` | `DATE` | `$reference_date` minus `window_days`, plus 1 day. |
| `$window_days` | `INTEGER` | `window_days` of the rule. |
| `$<limit name>` | `DECIMAL(38, 10)`, or `INTEGER` for `days` and `weeks` | The value of the limit in **Settings** > **Rules**, or its default. |

### What the query can use

The query runs in a separate DuckDB database with no file access and no network access. The tool checks the query at the install and before each run:

- The query is one `SELECT` statement. It can have a `WITH` clause.
- The query reads only the four tables above and the tables of its `WITH` clause.
- The only table functions are `range`, `generate_series`, and `unnest`.
- The query cannot use a function whose result changes between runs, for example `now()`, `random()`, or `current_date`. Use `$reference_date` in place of the current date. Thus the same data always gives the same findings.
- The query cannot use `USING SAMPLE`, `TABLESAMPLE`, `DESCRIBE`, `SHOW`, or `SUMMARIZE`.
- Each `$name` must be a parameter of the table above.

A query that fails a check gives a problem with a fix, for example:

```text
Error: Cannot install the plugin:
  The query uses now(). Use $reference_date in its place.
```

### Result columns

| Column | When | Type |
|---|---|---|
| `provider`, `billing_account_id`, `currency` | Always | Text. `currency` is an ISO 4217 code. |
| `event_start`, `event_end` | An `event` rule only | `DATE`. `event_start` must not be after `event_end`, and `event_end` must not be after `$reference_date`. |
| Each column of `finding.scope` | Always | Text. A NULL value selects the records with no value. |
| The column of `finding.impact` | Always | A number, 0 or more |
| The columns of `finding.money` and `finding.evidence` | Always | A number |

The columns of `finding.scope` are columns of `daily_cost`: `sub_account_id`, `service_category`, `service_name`, `resource_id`, `region_id`, `sku_id`, `charge_category`, `charge_frequency`, `pricing_category`, or `tag_1` to `tag_8`. The scope of each finding always has the provider, the billing account, and the currency of the row. Two rows with the same scope make the rule fail.

## Finding template

| Key | Use |
|---|---|
| `scope` | The scope columns. |
| `money` | The columns that hold money in the currency of the row. |
| `title` | 1 to 200 characters. The title of the finding. |
| `observation` | The "What we saw" text. |
| `why` | The "Why it may matter" text. |
| `evidence` | 1 to 10 items, each with `label` and `column`. A column that is not in `money` can have a `unit`, for example `GB`. |
| `impact` | `type` and `column` (below). |
| `confidence`, `risk` | `high`, `medium`, or `low`. |
| `confidence_reasons`, `risk_reasons` | 0 to 5 texts each. |
| `next_steps` | `investigate` and `change`, 0 to 10 texts each. At least one step in all. |

### Placeholders

A text can contain these placeholders. The tool has no other template logic.

| Placeholder | Value |
|---|---|
| `{{column}}` | The value of a result column. |
| `{{param.<name>}}` | The value of a limit. |
| `{{window_days}}` | `window_days` of the rule. |

The values have these forms:

- A column of `money`: the amount with the decimals of its currency, with no currency code, for example `12.40`.
- Another number: at most 2 decimal places, with a comma between the groups of thousands, for example `1,234.5`.
- A date: the date form of the UI, for example `Oct 3, 2026`.
- Text: the value as it is.
- NULL: `none`.

The tool removes control characters from the filled texts.

### Impact

| `impact.type` | Impact | Label |
|---|---|---|
| `daily` | The column × 30.44 | "a month if it continues" |
| `monthly` | The column | "each month" |
| `one_time` | The column | "one-time" |

A plugin rule makes no savings estimate. The findings list shows its findings with the cost increases.

## Limits of a run

| Limit | Value |
|---|---|
| Time of the query | 10 seconds |
| Memory | 1 GB for DuckDB. On Linux and macOS, the tool also stops the rule process above 2 GB. |
| Rows of the result | 1,000 |
| Text value of the result | 500 characters |
| Filled text of the template | 500 characters |
| Numbers of `impact`, `money`, and `evidence` | They must fit `DECIMAL(38, 10)`. |

A rule that passes a limit gets the status "failed". Its findings stay in the list with their state. The other rules continue. `ccd analyze` and the findings list name the rule and the reason:

| Cause | Reason |
|---|---|
| The query takes more than 10 seconds | "The query took more than 10 seconds. Make the query simpler or the window shorter." |
| The query gives more than 1,000 rows | "The query gave more than 1,000 rows. Make the limits of the rule stricter." |
| The query fails | "The query failed: <DuckDB error>." |
| The query uses too much memory | "The query used more than 1 GB of memory." |
| Two rows have the same scope | "Two rows of the query have the same scope." |
| A value is not valid | "The rule gave a result that is not valid: <check>." |

## Example

The repository has the example [nat_gateway_cost](https://github.com/PanGan21/cloud-cost-detective/blob/master/examples/plugins/nat_gateway_cost/plugin.yaml). It finds NAT gateways with a high daily cost, and it uses `account_dates` for the average.

```bash
ccd plugins install examples/plugins/nat_gateway_cost
ccd plugins enable nat_gateway_cost
```

The sample data has no NAT gateway, so the rule gives no finding on the sample data.
