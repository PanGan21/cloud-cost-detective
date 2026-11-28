# Your own bill

This page shows how to import a billing file from your cloud provider. To fetch the bill each day with no files, add a billing connection. See the guides for [AWS](../guides/aws.md), [Azure](../guides/azure.md), and [Google Cloud](../guides/google-cloud.md).

## Get a billing file

The tool reads CSV (`.csv`), compressed CSV (`.csv.gz`), and Parquet (`.parquet`) files. It also reads a folder of such files as one import. Cloud exports often have many files for one month.

| Source | File | Guide |
|---|---|---|
| AWS | A FOCUS export, a CUR 2.0 export, or a legacy Cost and Usage Report | [AWS](../guides/aws.md) |
| Azure | A Cost Management export of the type "Cost and usage (FOCUS)" | [Azure](../guides/azure.md) |
| Google Cloud | A query result of the BigQuery billing export | [Google Cloud](../guides/google-cloud.md) |
| Other | Any FOCUS file, or a CSV file with a date, a cost, a currency, and a service column | [FOCUS files](../guides/focus-files.md) |

!!! tip "Start with a new workspace"
    If you tried the sample data, make a workspace for your own data: `ccd workspace create mycompany`, then `ccd workspace use mycompany`. Then start the tool again. See [Workspaces](../guides/workspaces.md).

## Import in the browser

![The import flow](../assets/screens/import-light.png#only-light)
![The import flow](../assets/screens/import-dark.png#only-dark)

Drop the file on the first screen, or select **Import a file** on the Data screen. The import has four steps.

1. **Choose file.** Drop the file, or select **Choose a file**. You can also type the path of a file or a folder. A path is the better choice for a large file or a folder. The default upload limit is 2,048 MB.
2. **Match columns.** The tool selects a saved profile or proposes a match for each field. It shows three values from the file next to each field. Fix only what is wrong.
    - The required fields are the charge date, the cost, the currency, and the service.
    - Optional fields add detail. For example, "Resource ID" lets the tool make findings about single resources.
    - The time zone comes from the profile, for example `America/Los_Angeles` for Google Cloud. Change it only when the profile is wrong.
    - **Save as profile** keeps the mapping for the next file.
3. **Review problems.** The step shows a short summary, for example "3 rows have errors. The tool will skip them." Each line expands to show the rows. If rows changed since an earlier import, the tool asks what to do (see below).
4. **Import.** The import runs as a job. You can leave the page. At the end, the message gives the counts, for example "Imported 12,402 rows. 3 new findings."

Select **Cancel import** at any time before the last step. A cancelled import writes nothing.

## Import from the command line

```bash
ccd import ~/billing/2026-09.csv
```

```text
Imported 2026-09.csv: 122 new rows, 0 already in the workspace, 0 changed, 0 rejected.
```

The command finds the file type and the profile from the header row. These options help with special files:

| Option | Use |
|---|---|
| `--provider` | The cloud provider of all rows, for a file with no `ProviderName` column. |
| `--account` | The billing account of all rows, for a file with no `BillingAccountId` column. |
| `--time-zone` | The IANA time zone of the source, for example `America/Los_Angeles`. |
| `--mapping` | The name or ID of a mapping profile, in place of the proposed mapping. |
| `--kind` | `billing`, `metrics`, or `inventory`. Without it, the tool finds the type from the header row. |
| `--on-conflict` | `replace`, `skip`, or `cancel`, for rows that changed since an earlier import. |

### Rows with problems

The tool checks each row before the import. A row with an error stays out of the import. A row with a warning counts in all totals.

- **Empty values as `NULL`.** Some exports write `NULL` for an empty value. The tool reads `NULL`, in any letter case, as empty. One line says "The file writes empty values as NULL. The tool reads them as empty."
- **Tags that the tool cannot read.** This is a warning. The row counts in the totals with no tags from that value. The tag columns, for example `label_team`, still give tags.
- **Unknown values.** An unknown value in an optional field, for example the pricing category, is a warning. The row keeps its cost, and the field stays empty. For an unknown charge category, the tool treats positive amounts as usage and negative amounts as adjustments.
- **More than half of the rows have errors.** This usually shows a mapping that does not fit the file. The command `ccd import` then imports nothing and stops with exit code 2. Run `ccd imports show ID` to see the problems, then correct the file or the mapping. To import only the valid rows of such a file, use the browser.

## Mapping profiles

A mapping profile maps the columns of a file to the fields of the tool. The tool includes these profiles:

| Profile | Source | Time zone |
|---|---|---|
| Generic FOCUS | FOCUS exports and the generic billing format | UTC |
| AWS CUR 2.0 | The CUR 2.0 export of AWS Data Exports | UTC |
| AWS Cost and Usage Report | The legacy CUR | UTC |
| Google Cloud billing export | The BigQuery billing export with flat column names | `America/Los_Angeles` |
| Generic metrics | Metrics files | UTC |
| Generic inventory | Inventory files | UTC |
| Sample data | Only the sample data of `ccd sample` | UTC |

The profile that maps the most fields wins. List the profiles with `ccd mappings list`. Export a profile to YAML with `ccd mappings export ID FILE`, and save one from YAML with `ccd mappings import FILE`.

## Duplicates and restated months

The tool never counts a cost two times.

- **The same file again.** The tool finds it from its hash and stops: "This file is already imported (...). Nothing new to add."
- **Rows that are already in the workspace.** The tool skips them and counts them.
- **Rows that changed.** Cloud providers sometimes restate past charges. The tool asks what to do:
    - **Replace** replaces the full month of that account. The old rows stay in the workspace as replaced rows. If you delete the import later, the tool restores them.
    - **Skip** keeps the old data and skips the changed rows.
    - **Cancel** stops the import. It writes nothing.

In the command line, the import stops with exit code 2 and tells you to add `--on-conflict`:

```text
Error: 1 row changed since an earlier import. Run the command again with --on-conflict replace, skip, or cancel.
```

See [Data model](../concepts/data-model.md) for more about months and duplicates.

## What happens next

1. After each import, the tool runs all enabled rules. New findings show on the Overview and on the Findings screen.
2. The newest 2 days are provisional, because cloud providers often add charges to them later. Rules do not use provisional days. A closed month has no provisional days.
3. Some rules need more history. For example, Spikes needs 14 days of data. At the bottom of the Findings screen, a line such as "3 rules did not run" tells you what each rule needs.
4. Optimization rules need metrics or inventory with a link to the bill. See [Metrics and inventory](../guides/metrics-and-inventory.md).

## Delete an import

On the Data screen, select the import, then delete it. The dialog says how the totals change. The tool then restores the records that the import replaced and runs the rules again. From the command line:

```bash
ccd imports list
ccd imports delete ID
```
