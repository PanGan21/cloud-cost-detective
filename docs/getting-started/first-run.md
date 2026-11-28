# First run

This page shows the screens of the tool with the sample data. The sample is 120 days of made-up costs for a small team, with some problems hidden in it.

## Import the sample data

Start the tool with `ccd start`. The first screen has one primary action: **Try with sample data**. Select it.

From the command line, the same result is:

```bash
ccd sample
```

```text
Imported the sample data: 120 days of made-up costs, metrics, inventory, and Kubernetes data. Run "ccd summary" to see them.
```

The sample has 3 billing accounts (`prod-main`, `eu-prod`, and the Kubernetes cluster `prod-eks`), 2 currencies (USD and EUR), and 15 services. It also has a metrics file, an inventory file, and Kubernetes data. After the import, the tool runs all rules and shows the Overview.

!!! tip "Use a separate workspace for the sample"
    To keep the sample apart from your own data, make a workspace for it: `ccd workspace create demo`, then `ccd workspace use demo`. See [Workspaces](../guides/workspaces.md).

## The top bar

The top bar has the screens **Overview**, **Explore**, **Findings**, **Reports**, and **Data**. It also has the link **Settings**. **Findings** shows the count of open findings, for example "Findings (12)" for the sample. The screenshots on this page show 14 findings, because they include the findings of the example plugins.

The coverage line shows the dates of your data and the number of accounts. If days are missing or still provisional, the line says so. A click opens Data.

**Ask** opens the AI assistant. The assistant is off until you configure it. See [AI assistant](../guides/ai-assistant.md).

## Overview

![Overview](../assets/screens/overview-light.png#only-light)
![Overview](../assets/screens/overview-dark.png#only-dark)

The Overview answers "Where is our money going?" and "What caused the change?".

- **The answer sentence.** For example: "You spent 4,607.45 USD in September 2026." The tool writes this sentence from the numbers with a fixed template. It is not AI text.
- **The bridge chart.** It goes from the total of the earlier month to the total of this month. Each row is one service that changed. Expand a row to see the usage effect and the price effect.
- **What to check next.** The top three open findings by priority.
- **Where the money goes.** The shares by service, by account, and by the most used tag key.
- **Daily cost.** The last 90 days. The newest days have a provisional mark, because cloud providers often add charges to them later.

The Overview shows the main currency, which has the most cost. A line at the bottom links to the overview of each other currency. The tool never adds amounts in different currencies.

!!! tip "Every amount is a link"
    Select any amount to open the records drawer. It shows the cost records that make the number, the source file and row numbers, and the query. **Download CSV** gives you the records.

## Explore

![Explore](../assets/screens/explore-light.png#only-light)
![Explore](../assets/screens/explore-dark.png#only-dark)

Explore answers any cost question. The query is a sentence that you can change, for example "Show cost by service for last 30 days per day, compared with previous 30 days".

- Select a row to add it as a filter. The dimension then changes to the next useful one: service, then resource, then SKU.
- The measure switch above the sentence selects effective cost, billed cost, list cost, net cost, or credits.
- The address of the page holds the full query. Bookmark it, or use **Save view**.

Press `/` to go to the sentence.

## Findings

![Findings](../assets/screens/findings-light.png#only-light)
![Findings](../assets/screens/findings-dark.png#only-dark)

The Findings list answers "What should we investigate or change next?". The sample gives findings such as these:

| Finding | Rule |
|---|---|
| GPU gpu-node-1 is idle in 50 % of its hours | Idle GPUs |
| New service: Vector DB in prod-main | New costs |
| Instance i-web-2 may be oversized | Oversized instances |
| Workload checkout may request too much CPU and memory | Kubernetes requests |
| Data Transfer cost in prod-main spiked on Aug 26 | Spikes |
| Volume vol-orphan-1 is not attached | Unattached storage |

The number in the first column is the priority rank. **How we rank these** shows the formula. The line under the title gives the potential savings of the open findings, for example "Potential savings: 506.51–1,258.18 USD a month".

The tabs **Open**, **Acknowledged**, **Dismissed**, **Resolved**, and **Ended** hold the findings by their state. At the bottom, a line such as "3 rules did not run" tells you which data would let each rule run.

See [Findings](../concepts/findings.md) for the details.

## Finding detail

![A finding](../assets/screens/finding-light.png#only-light)
![A finding](../assets/screens/finding-dark.png#only-dark)

Select a finding to open its page. The page has these parts:

- **What we saw** and **Why it may matter**, with a chart.
- **Evidence**: each fact with a number (E1, E2, ...) and a link to its records or samples.
- **How we estimated this** (optimization findings only): the formula and the assumptions. Select **Change** to change an assumption. The estimate updates at once.
- **Confidence**, **Risk**, and **Missing data**, each with its reasons.
- **Next steps**: steps to investigate and steps to make the change. The tool does not change your infrastructure.
- **History**: each analysis run and each review action.

The actions are **Acknowledge**, **Dismiss...**, **Mark resolved**, and **Ask about this**. Each action has **Undo** for 10 seconds.

## Reports

![Reports](../assets/screens/reports-light.png#only-light)
![Reports](../assets/screens/reports-dark.png#only-dark)

Reports has one form and a preview. The defaults give a useful report: the last full month, compared with the month before, as HTML. Select **Export report**. See [Reports](../guides/reports.md).

## Data

The Data screen answers "What data does the tool have, and where did it come from?". It shows the coverage of each account, the imports, the connections, the resource matching, and the mapping profiles. **Import a file** is the primary action.

## Settings

Settings has these sections: AI assistant, Rules, Data, Appearance, Suppressions, Prices, Connections, Workspace, and Plugins. A note at the top says: "This tool reads data only. It never changes your cloud infrastructure."

## Keyboard shortcuts

| Key | Action |
|---|---|
| `/` | Go to the Explore query sentence. |
| `g` then `o`, `e`, `f`, `r`, or `d` | Go to Overview, Explore, Findings, Reports, or Data. |
| `j` / `k` | Next or previous row in a list. |
| `Enter` | Open the selected row. |
| `a` | Open the Ask panel. |
| `?` | Show all shortcuts. |

## The same tour in the terminal

```bash
ccd summary                       # spend of the last 30 days
ccd compare --from 2026-08 --to 2026-09 --by service
ccd findings                      # open findings, highest priority first
ccd findings show KEY             # one finding with its evidence
ccd report                        # report-2026-09.html in this folder
```

The sample data ends on Oct 10, 2026. Thus "last month" is September 2026 for the sample. See [CLI and automation](../guides/cli-automation.md).
