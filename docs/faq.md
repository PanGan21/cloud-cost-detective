# FAQ

## Does my billing data leave my computer?

No, unless you configure it. The tool sends no telemetry. A connection sends read requests to the source that you configure. A hosted AI provider gets redacted, aggregated evidence after your consent. See [Security and privacy](security.md).

## Can the tool change my cloud infrastructure?

No. The built-in connectors send only read requests, and a guard blocks each other request. The permission policies give read access only. A connection program from a plugin is third-party code. The tool cannot limit its requests. The next steps of a finding are text for you to read.

## Do I need a cloud account to try it?

No. Select **Try with sample data**, or run `ccd sample`. The sample is 120 days of made-up costs with problems hidden in them.

## Do I need an AI model?

No. The AI assistant is optional and off by default. All numbers, findings, savings estimates, and reports work without it.

## Which clouds does it support?

AWS, Azure, and Google Cloud, and any source that can export a FOCUS file. It also reads Kubernetes cost from OpenCost, metrics from Prometheus, and container use from Docker. Plugins can add more sources.

## Which files can I import?

CSV, compressed CSV (`.csv.gz`), and Parquet files, or a folder of such files. See [Your own bill](getting-started/your-own-bill.md).

## How large can my data be?

The tool uses DuckDB, which handles millions of rows on a laptop. On a 2023 laptop, the target for an import of 1 million rows is less than 30 seconds. The target for an Overview answer on 5 million rows is less than 1 second. The browser upload limit is 2 GB by default. Import larger files from a local path.

## Why does the total differ from my invoice?

The default measure is effective cost, which spreads commitment purchases. Select **Billed cost** to compare with an invoice. The newest 2 days can also still change. See [Troubleshooting](troubleshooting.md#the-totals-differ-from-my-invoice).

## Why is "last month" not the last calendar month?

Relative periods end at the reference date of your data, not at today. The reference date is the last settled day of your data. Thus the same data gives the same results on any day.

## Why does a rule not run?

Each rule needs some data. The Findings screen lists the rules that did not run, with the data that would let them run. For example, optimization rules need metrics or inventory with a link to the bill.

## Can I trust the savings numbers?

Each estimate is a range with its formula, its assumptions, and its price source. You can change the assumptions. After you resolve a finding, the tool measures the real change from your bill. See [Savings](concepts/savings.md).

## Does the tool convert currencies?

No. The tool has no exchange rates. It shows each currency apart and never adds amounts in different currencies.

## Can I use it in CI or cron?

Yes. `ccd fetch` fetches new data. `ccd findings --fail-on "confidence>=high and impact>=100"` exits with code 10 on a match. Each command writes JSON with `--json`. See [CLI and automation](guides/cli-automation.md).

## Can several people use one instance?

The tool is a local tool for one user. The server binds to `127.0.0.1`. To share results, export a report. A report with hidden IDs replaces account and resource IDs with stand-in names.

## Where does the tool keep my data?

In the workspace folder, by default `~/.cloud-cost-detective/default`. To delete all data, run `ccd workspace delete NAME`. See [Workspaces](guides/workspaces.md).

## How do I add my own rules?

Write a YAML rule with a SQL query, or a WASM rule. A rule plugin runs in a sandbox with no network. See [Plugins](plugins/index.md).

## Is it free?

Yes. The tool is open source under the MIT License.
