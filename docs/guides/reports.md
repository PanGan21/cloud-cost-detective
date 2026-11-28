# Reports

A report is a calm document that a manager can read. It explains the spend of a period, the largest changes, and the findings with their evidence.

![Reports](../assets/screens/reports-light.png#only-light)
![Reports](../assets/screens/reports-dark.png#only-dark)

## Export a report in the browser

1. Open **Reports**. The form starts with good defaults.
2. Change the choices if you need to. The preview on the right changes with each choice.
3. Select **Export report**. The message says the file name, for example "Exported report-2026-09.html."

| Choice | Default | Values |
|---|---|---|
| Period | The last full month | A month or other period |
| Compare | The same number of whole months just before the period | Another period that ends before the period |
| Findings | Open, Acknowledged, and Resolved | Also Dismissed |
| Format | HTML, prints to PDF | Markdown, CSV (one row for each finding), or JSON (all data) |
| Hide account and resource IDs | Off | On replaces the IDs with stand-in names |
| Include AI explanations | Off | Shows only when the AI assistant is ready |

**Earlier reports** lists each stored report. **Download** makes the file again from the stored snapshot, so its numbers never change.

## Export a report from the command line

```bash
ccd report
```

```text
Exported report-2026-09.html
```

| Option | Default | Use |
|---|---|---|
| `--period` | The last full month | `last-30-days`, `this-month`, `last-month`, `2026-09`, `2026-09-15`, or `2026-09-01..2026-09-30` |
| `--compare` | The same number of whole months just before the period | A period in the same form |
| `--status` | `open,acknowledged,resolved` | The review statuses, separated by commas |
| `--format` | `html` | `html`, `md`, `csv`, or `json` |
| `--out` | `report-<period>.<format>` in the current folder | The file to write |
| `--redact` | Off | Replace account IDs, resource IDs, and resource names with stand-in names |
| `--ai` | Off | Add one AI paragraph for each currency |
| `--yes` | Off | With `--ai`, accept to send the evidence to a hosted endpoint |

Examples:

```bash
ccd report --period 2026-09 --format md
ccd report --period 2026-07-01..2026-09-30 --redact
ccd report --format json --out costs.json
```

The command never replaces a file. If the file exists, it stops with exit code 1 and exports nothing:

```text
Error: report-2026-09.html already exists. Delete it, or give another file with --out.
```

A period with no cost data stops with exit code 2.

Relative periods, such as `last-month`, end at the reference date of the workspace. The reference date is the last settled day of your data, not today. Thus the same data gives the same report on any day.

## What a report contains

1. The title, the comparison period, and the days with data.
2. One answer for each currency, for example "You spent 370.57 EUR in September 2026. That is 10.58 EUR less than August 2026 (−2.8 %), but about the same each day."
3. What to check next: the largest change of each currency, and the top five findings.
4. The spend summary of each currency.
5. The facts of the report: scope, measure, reference date, statuses, and analysis run.
6. The daily cost of each currency.
7. The top changes, with the usage and price split.
8. The findings with their evidence.
9. The savings estimates with formulas and assumptions, and the measured savings.
10. The rules that did not run, and why.
11. The finding keys, if the report is not redacted.
12. A method appendix.

The HTML report has two charts: the daily cost and a bridge chart of the top changes. It is one file with no scripts. It prints well to PDF. A CSV report has one row for each finding and starts with a byte order mark, so spreadsheet programs read the characters correctly.

## Hide account and resource IDs

With **Hide account and resource IDs** (`--redact`), the report replaces account IDs, resource IDs, and resource names with stand-in names, such as `account-1`. The file name gets `-ids-hidden`, for example `report-2026-09-ids-hidden.html`. Tags keep their values only for the tag keys of the AI allowlist. Other tag values become "hidden".

One ID always gets the same stand-in name, in all reports and in the AI assistant. The redacted report stores no real IDs. See [Redaction](../concepts/redaction.md).

## AI explanations

With **Include AI explanations** (`--ai`), the report gets one paragraph for each currency. The paragraph has the facts and the possible causes. Its label is "AI explanation (model <name>, not checked by a person)".

- The preview never calls the model. The model writes the paragraphs at export.
- A CSV report has no AI explanations.
- If the AI provider fails, the export stores nothing. `ccd report --ai` then stops with exit code 4.

See [AI assistant](ai-assistant.md).
