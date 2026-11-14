# Google Cloud billing export: minimum access

A Google Cloud billing export connection reads the Cloud Billing export table in BigQuery. It reads the schema of the table and runs two fixed queries on it.

## Roles

Give the account of the tool these two roles:

| Role | Where | Use |
|---|---|---|
| BigQuery Data Viewer (`roles/bigquery.dataViewer`) | The dataset of the export, for example `billing_export` | The tool reads the schema and the rows of the table. |
| BigQuery Job User (`roles/bigquery.jobUser`) | The project of the table, for example `billing-admin` | The tool runs its queries as jobs in this project. |

The account can be your user account or a service account. Give the roles on the dataset and on the project only, not on the organization.

```text
gcloud projects add-iam-policy-binding billing-admin --member=user:EMAIL --role=roles/bigquery.jobUser
```

For a service account, use `--member=serviceAccount:EMAIL`. To give BigQuery Data Viewer on the dataset, open the dataset in BigQuery and select Sharing, then Permissions.

## Why no BigQuery Data Editor

The tool never writes to BigQuery. BigQuery Data Viewer gives no write permission on the dataset. Thus a query cannot change the table or make a new table, also with a defect in the tool. Do not give BigQuery Data Editor, BigQuery Admin, or Owner to the account of the tool.

## The requests

| Request | Use |
|---|---|
| `GET /bigquery/v2/projects/<p>/datasets/<d>/tables/<t>` | The schema, the location, and the partition column of the table. |
| `POST /bigquery/v2/projects/<p>/queries` | The two fixed queries below. The test runs the month query as a dry run, which is free. |
| `GET /bigquery/v2/projects/<p>/queries/<job ID>` | The next page of the rows of a query. |
| `POST /token` on `oauth2.googleapis.com` | The access token for the sign-in. |

`<p>`, `<d>`, and `<t>` are the project, the dataset, and the table of the field Table. The tool sends only these requests. A guard in the tool blocks each other request before it leaves the computer.

## The two fixed queries

The tool makes the text of each query from the table ID only. All other values go in query parameters. The guard permits only these two texts. Thus no other SQL can run.

1. **The change query.** It gives the row count and the newest `export_time` of each invoice month. A later fetch reads a month again only when these values change.
2. **The month query.** It reads the rows of one invoice month in the columns of the generic billing format. It gives one more row for each credit. It reads only the partitions from one month before the invoice month to the end of the month after it.

Both queries are `SELECT` queries. The guard also requires standard SQL.

## Query limit

Each query has the setting `maximumBytesBilled`. BigQuery stops a query that would read more than this limit, and the query costs nothing. The limit is the field "Query limit" of the connection. The default is 100 GB. The tool reads one month with one query. The test shows how much the oldest watched month reads. No other month reads more.

## Sign-in

- **Google sign-in on this computer.** The tool reads the file of `gcloud auth application-default login`: `~/.config/gcloud/application_default_credentials.json`, or `%APPDATA%\gcloud\application_default_credentials.json` on Windows. It ignores `GOOGLE_APPLICATION_CREDENTIALS`. It never uses the metadata service of a Google Cloud host. It accepts only the types `authorized_user` and `service_account`.
- **Service account key.** The secret store holds the JSON key of the service account. The key must use the token address `https://oauth2.googleapis.com/token`.

The tool asks for the scope `https://www.googleapis.com/auth/bigquery.readonly`. With a service account key, the token has only this scope. With the Google sign-in on this computer, the token comes from the refresh token of `gcloud auth application-default login`. Google does not limit such a token to a smaller scope. Thus it can have all the scopes of that sign-in, for example `cloud-platform`. The guard of the tool still permits only the requests above. For the smallest access, use a service account key. Or sign in with a Google account that has only the two roles above. The tool keeps the token in memory only, for one test or one fetch.
