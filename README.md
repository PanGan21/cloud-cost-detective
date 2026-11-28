<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
  <img alt="Cloud Cost Detective" src="docs/assets/logo.svg" width="420">
</picture>

<p><strong>See where your cloud money goes, what changed, and why.<br>Every number links to the billing records that make it.</strong></p>

[![CI](https://github.com/PanGan21/cloud-cost-detective/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/PanGan21/cloud-cost-detective/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/PanGan21/cloud-cost-detective)](https://github.com/PanGan21/cloud-cost-detective/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
[![Go 1.25](https://img.shields.io/badge/go-1.25-00ADD8?logo=go&logoColor=white)](go.mod)

**[Read the documentation](https://pangan21.github.io/cloud-cost-detective/)**

<img alt="The overview shows the biggest change of the month. A click opens the finding, its evidence, and the billing records of the evidence." src="docs/assets/demo.gif" width="860">

</div>

Cloud Cost Detective reads your cloud bill on your computer. It tells you how much you spent, what changed, and what to check next.

- **Local and read-only.** Your billing data stays on your computer. The tool never changes your cloud.
- **No account needed.** No sign-up and no cloud credentials. A billing file is sufficient.
- **Evidence for each number.** A click on an amount opens the billing records that make it.
- **Findings that you can act on.** Spikes, new costs, and idle servers, each with its impact and next steps.

## Get started

```sh
# 1. Install on macOS or Linux
curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | sh

# 2. Start. Your browser opens.
ccd start
```

3. Select **Try with sample data** to see a full overview in a few seconds. Then drop your own billing file on the page.

The [install guide](https://pangan21.github.io/cloud-cost-detective/getting-started/install/) gives the other options: the release archives, Windows with WSL 2, and a build from source.

## A look inside

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/findings-dark.png">
        <img alt="Findings list, ranked by impact, with confidence and change risk" src="docs/assets/screens/findings-light.png">
      </picture>
      <p align="center">Findings, ranked by impact</p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/screens/finding-dark.png">
        <img alt="A spike finding with the daily cost chart, the usual cost line, and the evidence mark E1" src="docs/assets/screens/finding-light.png">
      </picture>
      <p align="center">The evidence of each finding</p>
    </td>
  </tr>
</table>

## Works with

AWS (CUR, CUR 2.0, FOCUS), Azure, Google Cloud, any FOCUS file, Prometheus, OpenCost, Kubernetes, and Docker. Plugins add other sources and rules. An optional AI assistant answers questions about your costs, with a model on your computer or a hosted provider.

## Learn more

- [Getting started](https://pangan21.github.io/cloud-cost-detective/getting-started/): the first run and your own bill
- [Guides](https://pangan21.github.io/cloud-cost-detective/guides/aws/): each cloud, Kubernetes, the AI assistant, and automation
- [Security and privacy](https://pangan21.github.io/cloud-cost-detective/security/): what leaves your computer, and when
- [Plugins](https://pangan21.github.io/cloud-cost-detective/plugins/): your own bill formats, rules, and data sources

## Contributing

Bug reports, billing sources, plugins, and code are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) and the [code of conduct](CODE_OF_CONDUCT.md). If the tool helps you, give it a star.

## License

[MIT](LICENSE). [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) lists the licenses of the bundled components.
