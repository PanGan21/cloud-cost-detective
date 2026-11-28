# Getting started

Cloud Cost Detective reads your cloud bill on your own computer. It shows where the money goes and what changed. It finds anomalies and waste, and it shows the evidence for each finding. It makes reports that you can send to your team.

The tool is one program, `ccd`. It has a web UI in your browser and a command line. It keeps all data in a local folder. It never changes your cloud infrastructure.

![The Overview screen with the sample data](../assets/screens/overview-light.png#only-light)
![The Overview screen with the sample data](../assets/screens/overview-dark.png#only-dark)

## What the tool does

- **Explains your costs.** The Overview answers "Where is our money going?" and "What caused the change?". A bridge chart shows how last month became this month.
- **Finds problems with evidence.** Rules find cost spikes, new services, price changes, idle servers, unattached volumes, and more. Each finding links to the cost records that make each number.
- **Estimates savings.** Each optimization finding has a savings range with its formula and assumptions. After you resolve a finding, the tool measures the real change.
- **Makes reports.** Export HTML, Markdown, CSV, or JSON. You can hide account and resource IDs.
- **Answers questions (optional).** A language model on your computer or a hosted model can answer questions about your costs. The tool checks each number of the answer against the evidence.

## The 5-minute path

1. Install the tool. See [Install](install.md). On macOS or Linux:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh | sh
    ```

2. Start the tool:

    ```bash
    ccd start
    ```

    Your browser opens the tool at `http://127.0.0.1:8740`.

3. Select **Try with sample data**. The tool imports 120 days of made-up costs with some problems hidden in them.
4. Read the Overview. Then open **Findings** and select the first finding. See [First run](first-run.md) for a tour of the screens.
5. When you are ready, import your own bill. See [Your own bill](your-own-bill.md).

!!! note "Everything stays on your computer"
    The tool sends no data off your computer unless you add a connection or a hosted AI provider. See [Security and privacy](../security.md).

## Next steps

- [Install](install.md) the tool with a script or a release archive.
- [First run](first-run.md): a tour of the screens with the sample data.
- [Your own bill](your-own-bill.md): import a billing file from AWS, Azure, Google Cloud, or a FOCUS file.
- [Guides](../guides/aws.md): fetch your bill each day from AWS, Azure, or Google Cloud.
