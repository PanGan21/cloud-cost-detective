---
title: Home
description: See where your cloud money goes. A local, read-only tool that reads your cloud bills, explains the costs, and finds waste with evidence.
hide:
  - navigation
  - toc
---

# See where your cloud money goes

Cloud Cost Detective reads your cloud bills on your own computer. It tells you how much you spent, what changed, and why. It finds anomalies and waste, and it shows the billing records behind each number.

- **Local.** One program, `ccd`, runs on your computer. Your bills stay on it.
- **Read-only.** The tool never changes your cloud. A guard on each built-in connector blocks each request that is not a read. A connection program from a plugin is third-party code. See [Security](security.md).
- **Evidence for each claim.** Each finding shows its confidence, its evidence, and the next steps. A click on an amount opens the records that make it.
- **Many sources.** AWS, Azure, Google Cloud, FOCUS files, Prometheus, OpenCost, Kubernetes, and Docker.

## Try it in one minute

=== "Homebrew"

    ```bash
    brew install pangan21/tap/ccd
    ccd start
    ```

=== "Install script"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | sh
    ccd start
    ```

=== "Docker"

    ```bash
    docker run -p 127.0.0.1:8740:8740 -v ~/.cloud-cost-detective:/data ghcr.io/pangan21/cloud-cost-detective
    ```

    On Linux, run `mkdir -p ~/.cloud-cost-detective` first. Then add `--user "$(id -u):$(id -g)"` to the `docker run` command. Without these two steps, the container cannot write to `~/.cloud-cost-detective`. In the container, you upload each billing file in the browser.

`ccd start` opens your browser. With Docker, open the address that the container prints. Select **Try with sample data** to see 120 days of made-up costs with some problems in them. Then import your own bill.

[Get started](getting-started/index.md){ .md-button .md-button--primary }
[Install](getting-started/install.md){ .md-button }

![The Overview screen with the spend of the month, the change from the month before, and the contributors to the change](assets/screens/overview-light.png#only-light)
![The Overview screen with the spend of the month, the change from the month before, and the contributors to the change](assets/screens/overview-dark.png#only-dark)

## Find your way

<div class="grid cards" markdown>

-   **Getting started**

    ---

    Install the tool, try the sample data, and read your own bill.

    [Getting started](getting-started/index.md)

-   **Guides**

    ---

    Get the bill from AWS, Azure, or Google Cloud. Add Kubernetes, Docker, and metrics. Make reports and use the AI assistant.

    [Guides](guides/aws.md)

-   **Concepts**

    ---

    How findings, savings estimates, the data model, and redaction work.

    [Concepts](concepts/findings.md)

-   **Plugins**

    ---

    Add your own rules in YAML or WebAssembly, your own connection programs, and mapping profiles.

    [Plugins](plugins/index.md)

-   **Reference**

    ---

    All CLI commands, the local API, the configuration, the file formats, and the access of each connector.

    [Reference](reference/cli.md)

-   **Security**

    ---

    What the tool reads, what it never does, and how the tool isolates the plugins.

    [Security](security.md)

</div>

## What the tool does not do

- It does not change your cloud resources. Each next step is a suggestion for you.
- It does not send telemetry.
- It does not send data to an AI provider unless you enable the AI assistant. Then the assistant sends your questions to its provider. A local model keeps all data on your computer.
- It does not convert currencies. Each currency shows separately.
