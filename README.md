<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
  <img alt="Cloud Cost Detective" src="docs/assets/logo.svg" width="420">
</picture>

<p><strong>See where your cloud money goes, what changed, and why.<br>Every number links to the billing records that make it.</strong></p>

[![CI](https://github.com/PanGan21/cloud-cost-detective/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/PanGan21/cloud-cost-detective/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/PanGan21/cloud-cost-detective)](https://github.com/PanGan21/cloud-cost-detective/releases/latest)
[![License: MIT](https://img.shields.io/github/license/PanGan21/cloud-cost-detective)](LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/PanGan21/cloud-cost-detective)](go.mod)

[Documentation](https://pangan21.github.io/cloud-cost-detective/) ·
[Get started](#get-started) ·
[Features](#feature-tour) ·
[Sources](#supported-sources) ·
[Roadmap](#roadmap)

<img alt="The overview shows the biggest change of the month. A click opens the finding, its evidence, and the billing records of the evidence." src="docs/assets/demo.gif" width="860">

</div>

Cloud Cost Detective reads your cloud bills on your computer. It tells you how much you spent, what changed, and what to check next. It finds anomalies and waste, and it shows the evidence for each finding. It is one program, `ccd`, with a web UI and a command line.

## Why Cloud Cost Detective

- **Local.** The tool runs on your computer. Your billing data stays on your computer. The tool sends no telemetry.
- **Read-only.** The tool reads bills, metrics, and inventory. It never changes your cloud infrastructure. A guard on each built-in connector blocks each request that is not a read.
- **No account needed.** You need no sign-up, no hosted service, and no cloud credentials. A billing file is sufficient.
- **Every number has its evidence.** Each amount opens its billing records, with the source file and row.
- **Findings that you can act on.** Each finding has its evidence, impact, confidence, change risk, and next steps.
- **Private AI, off by default.** The optional AI assistant can use a model on your computer. All other parts work without AI.
- **Open plugins.** Add your own bill formats, rules, and data sources with YAML, WASM, or a program.

## Get started

### 1. Install

Use one of these methods:

```sh
# Homebrew (macOS and Linux)
brew install pangan21/tap/ccd

# Install script (macOS and Linux). It installs ccd in ~/.local/bin and needs no sudo.
curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | sh

# Docker. Then open the address with the token that the container prints.
docker run -p 127.0.0.1:8740:8740 -v ~/.cloud-cost-detective:/data ghcr.io/pangan21/cloud-cost-detective
```

On Linux, run `mkdir -p ~/.cloud-cost-detective` first. Then add `--user "$(id -u):$(id -g)"` to the `docker run` command. Without these two steps, the container cannot write to `~/.cloud-cost-detective`. In the container, you upload each billing file in the browser.

You can also download the archive for your system from the [latest release](https://github.com/PanGan21/cloud-cost-detective/releases/latest). Builds exist for macOS (arm64 and amd64), Linux (amd64 and arm64), and Windows (amd64). On Linux, ccd needs glibc 2.28 or later, for example Ubuntu 20.04, Debian 10, RHEL 8 or later. To build from source, refer to [CONTRIBUTING.md](CONTRIBUTING.md).

The [install guide](docs/getting-started/install.md) gives all the options, the checksum check, and the extra step for a macOS download in the browser.

### 2. Start

```sh
ccd start
```

The program starts a server on `127.0.0.1:8740` and opens your browser. Only this computer can open the address. To stop the program, press `Ctrl+C`.

### 3. Try with sample data

Select **Try with sample data**. The sample is 120 days of made-up costs for a small team, with metrics and Kubernetes data. You see a full overview and findings in a few seconds.

You can also load the sample from the terminal:

```sh
ccd sample
ccd summary
ccd findings
```

### 4. Use your own bill

Drop a billing file on the page, or select **Import a file**. The tool reads CSV, compressed CSV (`.csv.gz`), and Parquet files. It knows the AWS, Azure, Google Cloud, and FOCUS formats. For other formats, a mapping step matches the columns.

```sh
ccd import ~/Downloads/billing-2026-09.csv
```

To fetch new bills automatically, add a connection in **Settings**. The [getting started guide](docs/getting-started/index.md) shows each step.

## Feature tour

### Overview: the answer first

The first screen answers three questions: how much you spent, what changed, and what to check next. A bridge chart shows how last month became this month. A yellow mark shows each change that a finding explains.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/overview-dark.png">
  <img alt="Overview with the answer sentence and the bridge chart from August to September" src="docs/assets/screens/overview-light.png">
</picture>

### Explore: ask your own cost questions

Show cost by service, account, resource, region, tag, or period. Compare two periods, add filters, and save the view. The tool never adds amounts in different currencies.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/explore-dark.png">
  <img alt="Explore with the daily cost by service and the comparison table" src="docs/assets/screens/explore-light.png">
</picture>

### Findings: anomalies and waste, ranked

The rules find spikes, new costs, steady growth, higher unit prices, and spending outside working hours. With metrics and inventory, they also find idle servers, idle GPUs, oversized instances, unattached volumes, and Kubernetes requests that are too large. Each optimization finding gives a range of potential savings.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/findings-dark.png">
  <img alt="Findings list, ranked by impact, with confidence and change risk" src="docs/assets/screens/findings-light.png">
</picture>

### Evidence for each finding

A finding shows what the tool saw, why it matters, the evidence, the impact, and the next steps. Each evidence item opens its billing records. You can acknowledge, dismiss, or resolve a finding, and undo each action.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/finding-dark.png">
  <img alt="A spike finding with the daily cost chart, the usual cost line, and the evidence mark E1" src="docs/assets/screens/finding-light.png">
</picture>

### Ask: a private AI assistant

The AI assistant is optional and off by default. It can use a model on your computer, for example with Ollama or llama.cpp. It can also use a hosted provider with an OpenAI-compatible API. Each answer cites its evidence. The tool marks each number that is not in the evidence. Stand-in names replace account IDs and resource names before data goes to a hosted provider.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/ask-dark.png">
  <img alt="Ask panel with facts, possible causes, and next steps, each with its evidence ID" src="docs/assets/screens/ask-light.png">
</picture>

### Reports

Export a report of a period as HTML, Markdown, CSV, or JSON. The HTML report prints to PDF. A report can hide account IDs and resource IDs with stand-in names.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/reports-dark.png">
  <img alt="Reports screen with the options and a preview of the report" src="docs/assets/screens/reports-light.png">
</picture>

### Import with column matching

The import picks a mapping profile from the column names. You can change each match before the import. A second import of the same data never counts a cost two times.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/import-dark.png">
  <img alt="Match columns step of the import, with a profile from a plugin and sample values of each column" src="docs/assets/screens/import-light.png">
</picture>

### Connections

A connection fetches billing data, metrics, inventory, or allocated cost on a schedule. A built-in connection shows the permission policy that it needs, and a guard blocks every other request. A connection program from a plugin is third-party code. The tool cannot limit its requests.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/connections-dark.png">
  <img alt="Add connection panel with billing exports, cost totals, Prometheus, OpenCost, Kubernetes, Docker, and a connection program from a plugin" src="docs/assets/screens/connections-light.png">
</picture>

### Plugins

Plugins add mapping profiles for new bill formats, rules in YAML or WASM, and connection programs. A rule plugin or a connection program stays off until you enable it. A changed plugin file disables the plugin.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/plugins-dark.png">
  <img alt="Plugins section of Settings with a mapping profile, a YAML rule, a connection program, and a WASM rule" src="docs/assets/screens/plugins-light.png">
</picture>

### Command line

Each screen has a command. Add `--json` for JSON output. In a CI pipeline, `ccd findings --fail-on` gives exit code 10 when a finding matches:

```sh
ccd findings --fail-on "confidence>=high and impact>=100"
```

The [CLI reference](docs/reference/cli.md) lists all commands.

## Supported sources

| Source | Data | How |
|---|---|---|
| AWS | Cost and Usage Report (CUR), CUR 2.0, FOCUS | File import, or a billing connection to the export in S3 |
| AWS Cost Explorer | Daily cost totals | Quick start connection, with no export |
| Azure | FOCUS cost export | File import, or a billing connection to the export in Blob Storage |
| Azure Cost Management | Daily cost totals | Quick start connection, with no export |
| Google Cloud | Billing export in BigQuery | Billing connection, or file import of the export |
| FOCUS files | Billing data from each provider that writes FOCUS | File import |
| Other billing files | CSV, `.csv.gz`, or Parquet | File import with column matching or a mapping plugin |
| Prometheus | CPU, memory, and GPU use | Connection |
| OpenCost | Kubernetes requests, use, and allocated cost | Connection |
| Kubernetes | Nodes and volumes | Connection |
| Docker | CPU and memory use of containers | Connection |
| Your own source | Billing data, metrics, or inventory | Connection program plugin, for example in Go with the SDK |

The [guides](docs/guides/) explain each source.

## How it compares

| | Cloud Cost Detective | Cloud consoles | Spreadsheets | Hosted FinOps services | OpenCost |
|---|---|---|---|---|---|
| Where it runs | Your computer | The cloud provider | Your computer | The servers of a vendor | Your Kubernetes cluster |
| New account needed | No | No | No | Yes | No |
| Scope | Bills of AWS, Azure, Google Cloud, and FOCUS files | One cloud | Each bill, by hand | Many clouds | Kubernetes workloads |
| Number to billing record | Each number | No | By hand | Varies | No |
| Anomaly and waste findings with evidence | Yes | Some recommendations and anomaly alerts | No | Yes | No |
| Budgets and forecasts | Not yet | Yes | By hand | Yes | No |
| Team features | Not yet | Yes | Shared files | Yes | Shared in the cluster |

- **Cloud consoles** have budgets, forecasts, and native recommendations. Examples are AWS Cost Explorer, Azure Cost Management, and Google Cloud billing reports. Each one shows one cloud only.
- **Spreadsheets** are flexible. But you do the mapping, the duplicate checks, and the anomaly search by hand.
- **Hosted FinOps services** have team workflows, budgets, and alerts. They need access to your billing data and an account with the vendor.
- **OpenCost** allocates Kubernetes cost inside the cluster. Cloud Cost Detective reads OpenCost as a source, so the two tools work together.

Cloud Cost Detective is for developers and small teams who want clear answers from their bill, with no new service to trust.

## Privacy and security

- The server binds to `127.0.0.1`. Each start makes a new access token.
- The tool sends no telemetry. It calls only the connections and the AI provider that you configure.
- A guard on each built-in connector blocks each request that is not a read. A CI test fails on write calls of cloud SDKs.
- The BigQuery connector sends query jobs, which only read. Each Cost Explorer request costs about 0.01 USD.
- A connection program from a plugin is third-party code. It stays off until you enable it.
- When you enable the AI assistant, it sends your questions to its provider.
- Secrets go to the keychain of the operating system, or to a file with the permission `0600`.
- Before the first question to a new hosted AI provider, the tool shows what it sends and asks you.

The [security page](docs/security.md) gives the details. To report a vulnerability, follow [SECURITY.md](SECURITY.md).

## Documentation

The full documentation is at **[pangan21.github.io/cloud-cost-detective](https://pangan21.github.io/cloud-cost-detective/)**.

- [Getting started](docs/getting-started/index.md): install, first run, and your own bill.
- [Guides](docs/guides/): AWS, Azure, Google Cloud, FOCUS files, Kubernetes, Docker, the AI assistant, reports, and automation.
- [Plugins](docs/plugins/index.md): mapping profiles, YAML rules, WASM rules, and connection programs.
- [Reference](docs/reference/cli.md): commands, configuration, file formats, the API, and permissions.
- [Architecture](docs/architecture.md): the full design of components, data model, and UI.

## Roadmap

We plan these items after the first release. Each one needs its own design document first.

- Budgets and notifications.
- Forecasts with ranges.
- Before-and-after comparisons of a change.
- A Python SDK for connection programs, if users ask for it.
- Translations of the UI.
- Optional hosting for teams.
- Approval-based change workflows, as a separate and optional component. The read-only design of the tool stays.

To ask for a feature or a new billing source, [open an issue](https://github.com/PanGan21/cloud-cost-detective/issues/new/choose).

## Contributing

Contributions are welcome: bug reports, billing sources, plugins, and code. [CONTRIBUTING.md](CONTRIBUTING.md) tells you how to build the project, run the tests, and send a change. Please follow the [code of conduct](CODE_OF_CONDUCT.md).

## Support the project

If Cloud Cost Detective helps you, give it a star on GitHub. A star helps other people find the project.

## License

The code is under the [MIT License](LICENSE). The bundled third-party components keep their own licenses. [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) lists them.
