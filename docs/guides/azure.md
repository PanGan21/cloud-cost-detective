# Azure

The tool reads three kinds of Azure billing data:

| Method | What you get | When to use it |
|---|---|---|
| Import a file | The line items of the months that you download | A first look, or a one-time analysis |
| Azure billing export connection (`azure_export`) | The FOCUS line items of each month, fetched each day | Daily use |
| Azure cost totals quick start (`azure_cost_api`) | Daily totals by service and subscription, from the Cost Management Query API | Results today, before the export has data |

All three methods use read-only access. The tool never changes your Azure account.

## Create the export

Cost Management writes a FOCUS export to a blob container each day. Create the export at the scope of your **billing account** or **billing profile**. An export at the scope of a subscription has only part of the cost, and its months replace the months of the full billing account.

1. Sign in to the [Azure portal](https://portal.azure.com). Search for **Cost Management**.
2. Select the billing scope. In the left menu, select **Exports**.
3. Select **+ Create**. On the **Basics** tab, select the template **Cost and usage (FOCUS)**. Select **Next**.
4. On the **Datasets** tab, type the export name, for example `focus-daily`. Select the frequency **Daily export of month-to-date costs**.
5. On the **Destination** tab, select the storage account, the container (for example `exports`), and the directory (for example `billing`).
6. For **Format**, select **Parquet** with the **Snappy** compression, or CSV. Keep **Overwrite data** on.
7. Select **Review + create**. Then open the export and select **Run now**.
8. For each earlier month that you want, open the export, select **Export selected dates**, and select the month. Azure gives up to 13 earlier months, one month at a time.

The export writes each run to `<container>/<directory>/<export>/<YYYYMMDD-YYYYMMDD>/<run ID>/`, with the data files and a `manifest.json`. A run can take up to 24 hours.

Official guide: [Create and manage Cost Management exports](https://learn.microsoft.com/azure/cost-management-billing/costs/tutorial-improved-exports).

!!! tip "Let the tool write the steps"
    Add an Azure billing export connection with your values. Then select **How to create the export**, or run `ccd connections setup NAME`. The steps then use your storage account, container, folder, and export name.

## Import the files

Download the files of one month and import the folder. The data files of a FOCUS export use UTC.

```bash
az storage blob download-batch --account-name ccdbilling --source exports \
  --pattern "billing/focus-daily/20260901-20260930/*" --destination ./azure-2026-09 \
  --auth-mode login
ccd import ./azure-2026-09/billing/focus-daily/20260901-20260930/
```

The tool reads the CSV and Parquet files of the folder with the profile Generic FOCUS. It ignores `manifest.json`, because the file is not CSV or Parquet. If the folder has more than one run, use only the newest run folder.

The tool also reads FOCUS exports of the version 1.0-preview. It does not read the other export types of Cost Management, for example **Cost and usage (actual)** or **Cost and usage (amortized)**. Their dates, for example `09/21/2026`, are not in a format that the tool reads. The import of such a file rejects each row, and `ccd imports show ID` gives this text:

```text
Charge date is not a valid date. The tool reads ISO 8601 dates, for example 2026-09-01 or 2026-09-01T10:00:00Z, or the date format of the mapping. For Azure, export the type Cost and usage (FOCUS).
```

## Connect the export

An **Azure billing export** connection reads the export each day. It reads only the months whose newest manifest changed. It watches the current month and the 3 months before it by default.

### Give the tool read access

Select one sign-in:

| Sign-in | Field `auth` | Access |
|---|---|---|
| Azure CLI on this computer | `azure_cli` (default) | Your account needs the role **Storage Blob Data Reader** on the container. The tool runs `az account get-access-token` for each test and fetch. It needs a server on `127.0.0.1`. |
| SAS token | `sas` | A user delegation SAS token for the container with only Read and List. The tool keeps it in its secret store. |

Give the role with the Azure CLI:

```bash
az role assignment create --assignee USER --role "Storage Blob Data Reader" \
  --scope /subscriptions/SUBSCRIPTION/resourceGroups/GROUP/providers/Microsoft.Storage/storageAccounts/ccdbilling/blobServices/default/containers/exports
```

Or make a SAS token that is valid for at most 7 days:

```bash
az storage container generate-sas --account-name ccdbilling --name exports \
  --permissions rl --https-only --expiry 2026-12-05 --as-user --auth-mode login --output tsv
```

The tool does not accept the account key, because the key gives write access to the full storage account. See [Azure billing export permissions](../permissions/azure-export.md).

### Add the connection in the browser

1. Open **Settings**, then **Connections**. Select **Add connection**.
2. Under **Billing data**, select **Azure billing export**.
3. Fill the fields:

    | Field | Default | Value |
    |---|---|---|
    | Storage account | Empty | The name of the storage account, for example `ccdbilling`. |
    | Container | Empty | The container, for example `exports`. |
    | Folder | Empty | The directory of the export in the container, for example `billing`. |
    | Export name | Empty | The name of the export in Cost Management, for example `focus-daily`. |
    | Sign-in | Azure CLI on this computer | Or **SAS token**. |
    | History | 3 | The months before this month that the first fetch reads. 0 to 36. |
    | Fetch | Every 24 hours | |

4. Select **Save and test connection**.

### Add the connection from the command line

```bash
az login
ccd connections add azure_export --name "Azure billing"
ccd connections set "Azure billing" account ccdbilling
ccd connections set "Azure billing" container exports
ccd connections set "Azure billing" folder billing
ccd connections set "Azure billing" export focus-daily
ccd connections test "Azure billing"
ccd fetch "Azure billing"
```

For a SAS token:

```bash
ccd connections set "Azure billing" auth sas
ccd connections set-secret "Azure billing" < sas.txt
```

The secret can be the SAS token or the SAS URL of the Azure portal. The tool keeps only the query of a URL.

### What the test checks

1. The fields and the sign-in.
2. The SAS token, if you use one. It must permit only Read and List. It must be for the container, and its expiry date must be in the future.
3. The container: "Connected to the container exports in the storage account ccdbilling."
4. The export: "Found a FOCUS export with 2 months: October 2026 to November 2026."
5. The scope of the export. A subscription scope gives a warning.

A new export has no files yet. The test then gives the warning "No export files yet. Azure writes the first files after the first run of the export." The connection stays ready.

!!! note "Azure CLI in a cron job"
    A cron job has a short `PATH`. If the test says "The tool cannot find the az command in PATH.", add the folder of `az` to `PATH` in the cron job, or use a SAS token. The Azure CLI gives a token of its default tenant. For a storage account in another tenant, run `az login --tenant TENANT`.

## Quick start: Azure cost totals

The **Azure cost totals** quick start reads daily totals by service and subscription from the Cost Management Query API. The API has no charge, but it limits the queries of each scope. When the export delivers a month, it replaces the totals of that month.

The totals have no resource IDs. Thus optimization rules and resource findings cannot use them.

1. Find the ID of your billing account:

    ```bash
    az billing account list --output table
    ```

2. For a Microsoft Customer Agreement (MCA), also find the ID of the billing profile:

    ```bash
    az billing profile list --account-name ACCOUNT --output table
    ```

3. Give your account a reader role on the billing scope. For an MCA, use **Billing profile reader** on the billing profile. For an Enterprise Agreement (EA), use **Enterprise Administrator (read only)**.
4. Sign in with `az login`.
5. Add the connection. The scope of an MCA is a billing profile. The scope of an EA is the billing account (the enrollment).

    ```bash
    ccd connections add azure_cost_api
    ccd connections set "Azure cost totals" scope /providers/Microsoft.Billing/billingAccounts/1234567
    ccd connections test "Azure cost totals"
    ```

For an MCA, the scope has the form `/providers/Microsoft.Billing/billingAccounts/ACCOUNT/billingProfiles/PROFILE`. The quick start signs in only with the Azure CLI, so it needs a server on `127.0.0.1`. See [Azure cost totals permissions](../permissions/azure-cost-api.md).

## Common problems

| Message | Fix |
|---|---|
| Azure refused the list of the container exports (403). | Give your account the role Storage Blob Data Reader on the container, or make a SAS token with Read and List. |
| The SAS token permits more than read and list. | Make a SAS token with only the permissions Read and List. |
| The SAS token expired on Oct 1, 2026. | Make a new SAS token, then store it with `ccd connections set-secret NAME`. |
| The export focus-daily is not a FOCUS export. | Create an export with the template Cost and usage (FOCUS). |
| Charge date is not a valid date. ... For Azure, export the type Cost and usage (FOCUS). | You imported an export of another type. Create an export with the template Cost and usage (FOCUS), and import its files. |
| The Azure CLI did not give a token. | Run `az login`. Then test again. |
| For a Microsoft Customer Agreement, use the scope of a billing profile. | Add `/billingProfiles/PROFILE` to the scope. |
| Azure limits the cost queries of this scope. | Fetch again in one hour. |

See [Troubleshooting](../troubleshooting.md) for more.
