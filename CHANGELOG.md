# Changelog

This file lists the important changes of each release of Cloud Cost Detective.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). The version numbers follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.1] - 2026-11-28

### Fixed

- The count of open findings in the top bar now updates on each screen after an import. Before, it stayed empty until a reload.

### Changed

- The README is shorter. The documentation site has the details.

## [0.1.0] - 2026-11-28

This is the first public release. The program `ccd` runs on your computer. It reads your cloud bill and explains it. It never changes your cloud infrastructure.

### Added

#### Billing analysis

- Import of billing files in CSV, compressed CSV, and Parquet format, by upload or from a local path.
- Mapping profiles for FOCUS, the AWS Cost and Usage Report (legacy and CUR 2.0), and Google Cloud billing exports.
- A mapping step for other column names, with time zones, tags, and validation of each row.
- Detection of duplicate rows, so a second import of the same data never counts a cost two times.
- A separate total for each currency. The tool never adds amounts in different currencies.
- The Overview, Explore, and Data screens, with the records behind each amount.
- A period comparison that splits a change into price and volume.
- Synthetic sample data, so you can try the tool without a bill.
- An access token and host validation for the local server.

#### Findings

- Anomaly rules for spikes, new costs, period changes, sustained growth, and changes of unit price or usage.
- A rule for spending outside working hours.
- Evidence, impact, confidence, risk, and next steps for each finding.
- Review actions: acknowledge, dismiss, resolve, and undo.
- Suppressions and a "What to check next" list on the Overview.
- The `--fail-on` option of `ccd findings`, which gives exit code 10 for a match in a CI pipeline.

#### Reports

- Reports in HTML, Markdown, CSV, and JSON format. The HTML report prints to PDF.
- Stand-in names in place of account IDs, resource IDs, and resource names, on request.
- Stored report snapshots, the Reports screen, and the `ccd report` command.

#### AI assistant

- An optional AI assistant. It is off by default.
- Support for local models, for example with Ollama or llama.cpp, and for hosted APIs in the OpenAI chat-completions format.
- Stand-in names for identifiers in both directions, and consent before the first question to a new hosted endpoint.
- A check of each number in an answer against the evidence.
- An AI log of each question and the data that went to the AI provider.
- The Ask panel, `ccd ask`, `ccd ai`, and AI explanations in reports.
- A secret store that uses the keychain of the operating system, with a file as an alternative.

#### Metrics and savings

- Import of metrics and inventory files, and links between these resources and the bill.
- Optimization rules for idle compute, oversized instances, unattached storage, idle GPUs, log retention, and inference unit cost.
- Savings estimates with your own unit prices and assumptions, and measured savings after a change.

#### Connections

- Connections that fetch usage data from Prometheus, OpenCost, Kubernetes, and Docker, on a schedule or on request.
- An operation guard that permits only read operations.
- Minimum read-only permission policies for each connection type.
- The rule for Kubernetes requests, with its savings estimate.
- Settings > Connections, the connections on the Data screen, `ccd connections`, and `ccd fetch`.

#### Plugins

- A plugin folder with install, enable, disable, and removal of plugins.
- Plugin trust with a pinned hash. A changed plugin file disables the plugin.
- Custom mapping profiles, YAML rules in a DuckDB sandbox, and WASM rules.
- Connection programs over gRPC, with a Go SDK and examples.
- Settings > Plugins and `ccd plugins`.

#### Automatic billing fetch

- Billing connections that read the billing exports of AWS (Amazon S3), Azure (Blob Storage), and Google Cloud (BigQuery).
- Quick start connections that read daily totals from the cost APIs of AWS and Azure.
- Watched months, with a full replacement of a month when the cloud provider changes it.
- Setup steps and minimum read-only permission policies for each billing connection.

#### Installation

- Release archives for macOS (arm64 and amd64) and Linux (amd64 and arm64). On Windows, use WSL 2 with the Linux archive or the install script.
- SHA-256 checksums and build provenance attestations for each archive.
- An install script for macOS and Linux.

[Unreleased]: https://github.com/PanGan21/cloud-cost-detective/compare/v0.1.1...HEAD
[0.1.1]: https://github.com/PanGan21/cloud-cost-detective/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/PanGan21/cloud-cost-detective/releases/tag/v0.1.0
