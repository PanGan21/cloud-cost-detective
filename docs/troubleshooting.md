# Troubleshooting

Each error of the tool says what happened and how to fix it. This page collects the common errors with more context. The exit codes of the CLI are in [CLI and automation](guides/cli-automation.md#exit-codes).

## Installation

| Message | Cause | Fix |
|---|---|---|
| version `GLIBC_2.xx' not found | The Linux system has a glibc older than 2.28. The install script shows this text after "ccd does not start on this system". | Use a Linux system that meets the [system requirements](getting-started/install.md#system-requirements), or use the Docker image. |
| macOS blocks `ccd`, or says that Apple cannot verify it. | A browser downloaded the archive, so Gatekeeper blocks the program. | Run `xattr -d com.apple.quarantine ccd` in the folder of the program. Homebrew and the install script do not need this step. |
| You cannot write to /usr/local/bin. Set CCD_INSTALL_DIR to another folder, or run this command: ... | The install script cannot write to the install folder. | Run `curl -fsSL https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/scripts/install.sh \| sudo CCD_INSTALL_DIR=/usr/local/bin sh`. Put `CCD_INSTALL_DIR` after `sudo`, because `sudo` removes the variables before it. |
| CCD_DOWNLOAD_URL must start with https://. | The mirror address uses `http`. | Set `CCD_DOWNLOAD_URL` to an `https` address, then run the script again. |
| The checksum of ccd_linux_amd64.tar.gz is not correct. | The download has damage or changes. The script installs nothing. | Run the script again. |

## Start and access

| Message | Cause | Fix |
|---|---|---|
| listen on 127.0.0.1 port 8740: ... address already in use. Use --port to choose another port. | Another program, or another `ccd start`, uses the port. | Stop the other program, or run `ccd start --port 8741`. |
| No access to this app. Open this app from the address that ccd start printed. | The server makes a new access token at each start. An old link or a bookmark has no valid token. | Open the address that `ccd start` printed in the terminal. |
| Cannot open the browser. Open the address above. | The computer has no default browser, for example on a server. | Copy the printed address into a browser. Use `--no-browser` to skip the browser. |
| Another ccd command uses this workspace. Wait for the other command to end, then run this command again. | Only one process can write to a workspace. Exit code 3. | Wait for the other command. If no other command runs, close each `ccd` process of this workspace. |
| Warning: the server binds to 0.0.0.0, so other computers can try to reach it. ... | `--host` is not `127.0.0.1`. | Use the default host. In a container, publish the port only on `127.0.0.1`. |

## Imports

| Message | Fix |
|---|---|
| This file is already imported (...). Nothing new to add. | No action. The tool found the same file from its hash. |
| NAME has a header row but no data rows. Export a period that has costs. | Export a period with data. |
| NAME is not a CSV, compressed CSV, or Parquet file. | Choose a file whose name ends with `.csv`, `.csv.gz`, or `.parquet`. |
| NAME is larger than the upload size limit. | Import it from a local path, or raise the limit in **Settings**, **Data**. |
| The file has no ProviderName column. Run the command again with --provider. | Add `--provider NAME`. For a file with no `BillingAccountId` column, also add `--account ID`. |
| The mapping cannot read this file: field ChargePeriodStart has no mapping ... | No profile fits the file. Run the command again with `--mapping` and a profile that fits the file, or with the right `--kind` for a metrics or inventory file. In the browser, match the field in **Match columns**. |
| 3,222 of 10,000 rows have errors, so the tool imported nothing. | More than half of the rows have errors. This usually shows a mapping that does not fit the file. Run `ccd imports show ID` to see the problems, then correct the file or the mapping. The browser can import only the valid rows. |
| Charge date is not a valid date. ... For Azure, export the type Cost and usage (FOCUS). | The dates are not ISO 8601 dates. For Azure, the file is an export of another type. Create an export of the type Cost and usage (FOCUS). See [Azure](guides/azure.md#import-the-files). |
| The column "service" holds nested data, ... The tool reads only flat columns. | You imported a download of the BigQuery table. Use the query of the [Google Cloud guide](guides/google-cloud.md#import-a-file), which gives flat columns. |
| The file writes empty values as NULL. The tool reads them as empty. | No action. This is information only. |
| Tags is not a JSON object ... The tool keeps the rows with no tags from this value. | A warning. The rows count in the totals. If you need the tags, export them as a JSON object or as `key=value` text. |
| 1 row changed since an earlier import. Run the command again with --on-conflict replace, skip, or cancel. | Select what to do with the restated rows. See [Your own bill](getting-started/your-own-bill.md#duplicates-and-restated-months). |
| September 2026 of account 111122223333 comes from the connection AWS billing. | A billing connection holds this month. Add `--on-conflict skip` to keep the data of the connection, or `--on-conflict replace` to use the file. |
| Choose the column that holds the charge date. Without it, the tool cannot place costs in time. | Select the date column in **Match columns**. |
| Metric samples need a time. Use ISO 8601 times, for example 2026-09-01T10:00:00Z. | Export the metrics with a date and a time. A Unix time is not valid. |
| Use percent for cpu_utilization_pct. The tool does not convert units. | Export the values in the unit of the metric name. |

### Amounts with a decimal comma

A file with amounts such as `5,41` needs the decimal separator "comma". The tool selects it for a file with the delimiter `;` or a tab. Otherwise, the problem lines tell you to change the separator. Change it in the step **Match columns**.

### The totals differ from my invoice

- The default measure is effective cost. Select **Billed cost** to compare with an invoice.
- The newest 2 days are provisional and can still change.
- Credits show apart from the gross cost. Compare the net cost.
- A Google Cloud file that you import has no credits. A Google Cloud billing connection includes them.
- Amounts in different currencies never add.
- Allocated cost, for example from OpenCost, is not part of the actual totals.

## Findings

| Situation | Cause and fix |
|---|---|
| "Spikes: needs 14 days of history. You have 9." | The rule needs more data. Import earlier months. |
| "Idle compute: needs CPU metrics." | Import a metrics file, or add a Prometheus or Docker connection. See [Metrics and inventory](guides/metrics-and-inventory.md). |
| "Log retention: needs metrics or inventory with a link to the bill." | Link the resource names to the bill on the Resource matching screen. |
| "Spending outside working hours: needs hourly cost data and a schedule." | This rule needs hourly cost data and a schedule of working hours. |
| "1 resource with CPU samples has no link to the bill, so the rule could not use it." | Run `ccd resources unlinked`, then link the name or add a pattern. |
| A finding moved to the Ended tab. | The latest analysis run did not find the condition again. If you changed the limits, the row says "Ended: no longer passes the limits you set". |
| "3 is the number of the finding in the list. Use the key from the KEY column of "ccd findings"." | `ccd findings show` and `ccd review` need the key, not the rank. |
| "Savings not estimated. The tool has no price data for this resource." | Add a price in **Settings**, **Prices**, or with `ccd prices add`. |

## Connections

`ccd connections test NAME` prints each check with its fix. A fix names the command that fixes the problem. A connection fetches only after a passed test.

| Message | Fix |
|---|---|
| Nothing answers at 127.0.0.1:9090. | Start the server, or start `kubectl port-forward` to it. Then test again. |
| 127.0.0.1:9090 did not answer in 30 seconds. | Try again later. |
| The certificate of prom.example.com is not trusted. | Add the CA file of the server. |
| The server refused the credentials (401). | Check the user name and the password, or the token. |
| The server sent a redirect to another address. | Use the final address of the server. |
| The address must use https for a host that is not local. | Use an https address, or use `kubectl port-forward` or an SSH tunnel to localhost. |
| Add the password for this address. | A change of the address deleted the stored secret. Run `ccd connections set-secret NAME`. |
| Needs a server on 127.0.0.1. | The connection reads local files or uses the sign-in of this computer. Start the server with the default host. |
| The tool blocked a request that this connection does not need. | Report this problem. It is an error in the tool. |
| AWS billing: skipped. The last test failed. Run ccd connections test 'AWS billing'. | `ccd fetch` fetches only ready connections. Fix the test first. |
| No connection is ready. | Add a connection and pass its test. |

See the guides for the errors of each source: [AWS](guides/aws.md#common-problems), [Azure](guides/azure.md#common-problems), [Google Cloud](guides/google-cloud.md#common-problems), [Kubernetes and Prometheus](guides/kubernetes.md#common-problems), and [Docker](guides/docker.md#common-problems).

### Fetch notes

| Note | Meaning |
|---|---|
| No new data. | The source has no new data since the last fetch. |
| The fetch continues at the next run. | The fetch reached a time or row limit. It imported the whole days or months that it read. |
| No export files yet. AWS writes the first files up to 24 hours after you create the export. | Wait. The connection stays ready and fetches the files when they arrive. |
| AWS changed September 2026 during the fetch. The next fetch reads it. | AWS wrote the month during the fetch. The next fetch reads it. |
| The fetch replaced September 2026 of the file billing-sep.csv. Totals changed by −1,204.10 USD. | The export replaced a month that you imported as a file. |
| The disk does not have 4.2 GB of free space for September 2026. | Make space on the disk, then fetch again. |

## AI assistant

| Message | Fix |
|---|---|
| The AI assistant is off. | Run `ccd ai set model NAME`, then `ccd ai test`, then `ccd ai set enabled true`. |
| JSON test: failed. Nothing answers at 127.0.0.1:11434. | Start the AI provider, or check the address. |
| Add the API key of this AI provider. | Run `ccd ai set-key`, or type the key in Settings. |
| The AI provider had an error (500). | Try again later. |
| The model did not return a valid answer. The evidence is below. Try again or rephrase the question. | Try again. A larger model often gives valid answers. |
| Run it in a terminal or add --yes. | A hosted endpoint needs consent. In a script, add `--yes`. |

## Reports

| Message | Fix |
|---|---|
| report-2026-09.html already exists. Delete it, or give another file with --out. | The command never replaces a file. |
| No cost data in January 2025. | Select a period with data. Exit code 2. |
| Export without AI explanations, or test the model in Settings. | The AI provider failed at export. The tool stored nothing. |

## Get help

If a message does not tell you enough, open an issue on [GitHub](https://github.com/PanGan21/cloud-cost-detective/issues). Add the command, the message, and the version from `ccd --version`. Remove account IDs and other private data first.
