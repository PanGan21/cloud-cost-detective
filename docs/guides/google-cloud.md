# Google Cloud

Google Cloud writes its billing data only to the BigQuery billing export. No other API gives the spend. Thus the tool reads Google Cloud cost from that export, in one of two ways:

| Method | What you get | When to use it |
|---|---|---|
| Import a file | The rows of a query that you run and save as CSV | A first look, or a one-time analysis |
| Google Cloud billing export connection (`bigquery`) | The rows of each invoice month, fetched each day with two fixed queries | Daily use |

Google Cloud has no quick start, because it has no cost API.

## Create the BigQuery billing export

You need the role **Billing Account Costs Manager** or **Billing Account Administrator** on the billing account. You also need the role **BigQuery User** on the project of the dataset.

1. Select a project for the export, for example `billing-admin`. A separate project for billing data is a good choice.
2. Make a dataset for the export. Use the multi-region `US` or `EU`:

    ```bash
    bq mk --dataset --location=US billing-admin:billing_export
    ```

    Or, in the console, open **BigQuery**, open the menu of the project, and select **Create dataset**. You cannot change the location later.

3. Open **Billing** in the Google Cloud console and select the billing account. Select **Billing export**, then the tab **BigQuery export**.
4. Under **Detailed usage cost**, select **Enable detailed usage cost export**. Select the project and the dataset. Select **Save**.

Google Cloud enables the billing export only in the console. It then makes these tables in the dataset:

| Table | Export | Resource IDs |
|---|---|---|
| `gcp_billing_export_resource_v1_<billing account ID>` | Detailed usage cost | Yes. Use this table. |
| `gcp_billing_export_v1_<billing account ID>` | Standard usage cost | No. Resource rules cannot run. |

The first rows arrive some hours after you enable the export. With the location `US` or `EU`, the table also gets the data of the previous month, in up to 5 days. A dataset in a single region gets data only from the day that you enable the export.

Official guide: [Cloud Billing data export to BigQuery](https://docs.cloud.google.com/billing/docs/how-to/export-data-bigquery-setup).

## Import a file

Run a query that flattens one invoice month into the columns of the profile "Google Cloud billing export". Then save the result as CSV.

```sql
SELECT
  billing_account_id,
  service.description AS service_description,
  sku.id AS sku_id,
  usage_start_time,
  usage_end_time,
  project.id AS project_id,
  resource.name AS resource_name,
  location.region AS location_region,
  cost,
  currency,
  usage.amount AS usage_amount,
  usage.unit AS usage_unit,
  invoice.month AS invoice_month,
  (SELECT value FROM UNNEST(labels) WHERE key = 'env') AS label_env,
  (SELECT value FROM UNNEST(labels) WHERE key = 'team') AS label_team
FROM `billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9`
WHERE invoice.month = '202609'
```

BigQuery bills the bytes that a query reads. Then import the file:

```bash
ccd import gcp-2026-09.csv
```

- The tool finds the profile from the column names. Columns with the prefix `label_` become tags.
- The profile uses the time zone `America/Los_Angeles`, because Google Cloud bills its days in Pacific time.
- The profile does not read credits. Thus the totals of the file do not include credits. A connection includes them.

The query must give flat columns. A download of the table itself has nested columns, for example `service` with `{"id": …, "description": …}`. The tool stops such an import and names the column:

```text
The column "service" holds nested data, for example {"id": …, "description": …}. The tool reads only flat columns.
```

Then use the query above, which gives each value its own column, for example `service.description AS service_description`.

## Connect the export

A **Google Cloud billing export** connection reads the table each day. For each invoice month, one change query counts the rows and finds the newest `export_time`. Only a month that changed gets the month query. Each query has a limit of bytes. BigQuery stops a query that would read more.

### Give the tool read access

The account of the tool needs two roles:

- **BigQuery Data Viewer** on the dataset. In BigQuery, open the dataset and select **Sharing**, then **Permissions**.
- **BigQuery Job User** on the project:

    ```bash
    gcloud projects add-iam-policy-binding billing-admin \
      --member=user:EMAIL --role=roles/bigquery.jobUser
    ```

    For a service account, use `--member=serviceAccount:EMAIL`.

The account needs no BigQuery Data Editor role. See [Google Cloud billing export permissions](../permissions/bigquery.md).

### Sign-in

| Sign-in | Field `auth` | How it works |
|---|---|---|
| Google sign-in on this computer | `adc` (default) | The tool reads the application default credentials of `gcloud`. Run `gcloud auth application-default login` first. It needs a server on `127.0.0.1`. |
| Service account key | `key` | The JSON key of a service account, in the secret store of the tool. This gives the smallest access. |

The tool ignores `GOOGLE_APPLICATION_CREDENTIALS`, and it never uses the metadata service of a Google Cloud host.

### Add the connection in the browser

1. Open **Settings**, then **Connections**. Select **Add connection**.
2. Under **Billing data**, select **Google Cloud billing export**.
3. Fill the fields:

    | Field | Default | Value |
    |---|---|---|
    | Table | Empty | `project.dataset.table`, for example `billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9`. No backticks. |
    | Sign-in | Google sign-in on this computer | Or **Service account key**. Paste the key, or drop the JSON file. |
    | Query limit | 100 | GB. A whole number from 1 to 10,000. |
    | History | 3 | The months before this month that the first fetch reads. 0 to 36. |
    | Fetch | Every 24 hours | |

4. Select **Save and test connection**.

### Add the connection from the command line

```bash
gcloud auth application-default login
ccd connections add bigquery --name "Google billing"
ccd connections set "Google billing" table billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9
ccd connections test "Google billing"
ccd fetch "Google billing"
```

For a service account key:

```bash
ccd connections set "Google billing" auth key
ccd connections set-secret "Google billing" < key.json
```

### What the test checks

1. The fields and the sign-in.
2. The table: "Connected to the table billing_export.gcp_billing_export_resource_v1_... in the location US."
3. The schema. A table with no `resource` column is the standard export. The test then gives a warning.
4. A free dry run of the month query: "One month reads about 2.4 GB."

## Common problems

| Message | Fix |
|---|---|
| No Google sign-in on this computer. | Run `gcloud auth application-default login`. Then test again. |
| The table must have the form project.dataset.table. | Type the full ID of the table with no backticks. |
| The table does not exist, or this account cannot see it. | Give this account the role BigQuery Data Viewer on the dataset. |
| This account cannot run queries in the project billing-admin (403). | Give this account the role BigQuery Job User on the project. |
| One month reads about 140 GB. The query limit is 100 GB. | Run `ccd connections set NAME query_limit_gb N` with a larger limit N, or use the standard export. |
| The Google credentials have the type external_account. | Run `gcloud auth application-default login`, or use a service account key. |
| No export data yet. | Google Cloud writes the first rows some hours after you enable the export. |
| The column "service" holds nested data, ... The tool reads only flat columns. | You imported a download of the table. Use the query of [Import a file](#import-a-file) and save its result as CSV. |

See [Troubleshooting](../troubleshooting.md) for more.
