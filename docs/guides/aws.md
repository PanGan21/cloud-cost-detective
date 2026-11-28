# AWS

The tool reads three kinds of AWS billing data:

| Method | What you get | When to use it |
|---|---|---|
| Import a file | The line items of the months that you download | A first look, or a one-time analysis |
| AWS billing export connection (`aws_export`) | The line items of each month, fetched each day | Daily use |
| AWS cost totals quick start (`aws_cost_api`) | Daily totals by service and account, from Cost Explorer | Results today, while the export prepares its first files |

All three methods use read-only access. The tool never changes your AWS account. You make the export and the access yourself, with your own permissions.

## Create the export

AWS Data Exports writes your bill to an S3 bucket each day. Use the **management account** of your AWS organization. Only an export in this account has the cost of all accounts.

Select the export type:

| Export | Effective cost | Notes |
|---|---|---|
| FOCUS 1.2 with AWS columns | Yes | The best choice. Commitment purchases spread over the period that they cover. |
| FOCUS 1.0 with AWS columns | Yes | Also supported. |
| CUR 2.0 | No | Effective cost equals billed cost, so purchases are not spread. |
| Legacy Cost and Usage Report | No | Use gzip CSV files. The tool does not read the ZIP form or the Parquet form for Athena. |

### FOCUS or CUR 2.0 export in the console

1. Open the [Billing and Cost Management console](https://console.aws.amazon.com/costmanagement/). In the navigation pane, select **Data Exports**.
2. Select **Create export**. Under **Export type**, select **Standard data export**.
3. Type an **Export name**, for example `ccd-focus`.
4. Under **Data table configurations**, select **FOCUS 1.2 with AWS columns**. For CUR 2.0, select **CUR 2.0** and **Include resource IDs**.
5. Under **Column selection**, select all columns.
6. For **File versioning**, select **Overwrite existing data export file**. The tool does not read the files of "Create new data export file".
7. For **Compression type and file format**, select **Parquet** or **gzip**.
8. Under **Data export storage settings**, select **Configure** and select or create the S3 bucket. If the console asks to change the bucket policy, accept. AWS needs this policy to write the files.
9. Type an **S3 path prefix**, for example `billing`.
10. Select **Create**. AWS writes the first files in up to 24 hours.

Official guide: [Creating a standard export](https://docs.aws.amazon.com/cur/latest/userguide/dataexports-create-standard.html).

!!! tip "Let the tool write the steps"
    Add an AWS billing export connection with your bucket, prefix, and export name. Then select **How to create the export** in its panel, or run `ccd connections setup NAME`. The steps then use your values.

### FOCUS or CUR 2.0 export with the AWS CLI

The `bcm-data-exports` commands of the AWS CLI make the same export from a JSON definition:

```bash
aws bcm-data-exports list-tables
aws bcm-data-exports create-export --export file://export.json
```

The JSON gives the SQL query of the table, the S3 bucket, the prefix, the format, and `"Overwrite": "OVERWRITE_REPORT"`. See [create-export](https://docs.aws.amazon.com/cli/latest/reference/bcm-data-exports/create-export.html) for the format.

### Legacy Cost and Usage Report

1. In **Data Exports**, select **Create**. Under **Export type**, select **Legacy CUR export**.
2. Select **Include resource IDs**.
3. For **Report versioning**, select **Overwrite existing report**.
4. For **Compression type and file format**, select **gzip – text/csv**. Do not select an integration with Amazon Athena, because it selects Parquet.
5. Configure the S3 bucket and the path prefix, then select **Create report**.

Official guide: [Creating a Legacy CUR export](https://docs.aws.amazon.com/cur/latest/userguide/dataexports-create-legacy.html).

## Import the files

Download the files of one month and import the folder. A Data Exports export keeps the data of each month in `<prefix>/<export>/data/BILLING_PERIOD=YYYY-MM/`:

```bash
aws s3 cp --recursive \
  s3://my-billing/billing/ccd-focus/data/BILLING_PERIOD=2026-09/ ./aws-2026-09/
ccd import ./aws-2026-09/
```

The tool finds the profile from the columns: Generic FOCUS, AWS CUR 2.0, or AWS Cost and Usage Report. All three use UTC. See [Your own bill](../getting-started/your-own-bill.md).

## Connect the export

An **AWS billing export** connection reads the export from S3 each day. It reads only the months that changed. It watches the current month and the 3 months before it by default. Until day 15 of a month, it also watches the month before.

### Give the tool read access

The tool needs only `s3:ListBucket` and `s3:GetObject` on the export path. `ccd connections setup NAME --out DIR` writes the policy with your values to `aws-read-policy.json`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ListTheExport",
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::my-billing",
      "Condition": { "StringLike": { "s3:prefix": "billing/ccd-focus/*" } }
    },
    {
      "Sid": "ReadTheExport",
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": "arn:aws:s3:::my-billing/billing/ccd-focus/*"
    }
  ]
}
```

For an IAM user, attach it with this command:

```bash
aws iam put-user-policy --user-name USER --policy-name ccd-billing-read \
  --policy-document file://aws-read-policy.json
```

A bucket with a customer KMS key also needs `kms:Decrypt` on that key. See [AWS billing export permissions](../permissions/aws-export.md).

### Add the connection in the browser

![Connections](../assets/screens/connections-light.png#only-light)
![Connections](../assets/screens/connections-dark.png#only-dark)

1. Open **Settings**, then **Connections**. Select **Add connection**.
2. Under **Billing data**, select **AWS billing export**.
3. Fill the fields:

    | Field | Default | Value |
    |---|---|---|
    | Bucket | Empty | The S3 bucket of the export, for example `my-billing`. |
    | Path prefix | Empty | The S3 path prefix, for example `billing`. Empty when the export has no prefix. |
    | Export name | Empty | The name of the data export or of the Cost and Usage Report. |
    | Region | `us-east-1` | The region of the bucket. |
    | Sign-in | AWS profile on this computer | Or **Access key**. |
    | Profile | `default` | A profile of your AWS config. |
    | History | 3 | The months before this month that the first fetch reads. 0 to 36. |
    | Fetch | Every 24 hours | Or every hour, every 6 hours, or only when you run it. |

4. Select **Save and test connection**. After a passed test, the first fetch starts.

### Add the connection from the command line

```bash
ccd connections add aws_export --name "AWS billing"
ccd connections set "AWS billing" bucket my-billing
ccd connections set "AWS billing" prefix billing
ccd connections set "AWS billing" export ccd-focus
ccd connections set "AWS billing" region us-east-1
ccd connections test "AWS billing"
ccd fetch "AWS billing"
```

`ccd connections add` saves the connection with the default fields and runs the test at once. The first test fails until you set the bucket and the export. Each failed check gives the command that fixes it, for example:

```text
Failed: Add the bucket of the export. Run ccd connections set 'AWS billing' bucket BUCKET.
```

### Sign-in

| Sign-in | Field `auth` | How it works |
|---|---|---|
| AWS profile on this computer | `profile` (default) | The tool reads the profile of `~/.aws/config` and `~/.aws/credentials`. It supports access keys, AWS IAM Identity Center (SSO), and `credential_process`. It needs a server on `127.0.0.1`. |
| Access key | `access_key` | The field `access_key_id` and the secret access key in the secret store of the tool. |

The tool ignores `AWS_PROFILE` and the AWS key variables. Set the profile in the field `profile`. For an access key:

```bash
ccd connections set "AWS billing" auth access_key
ccd connections set "AWS billing" access_key_id AKIA...
ccd connections set-secret "AWS billing"
```

`set-secret` asks for the secret access key and does not show it. It can also read the key from standard input, for example `ccd connections set-secret "AWS billing" < secret.txt`.

### What the test checks

1. The fields and the sign-in.
2. The bucket: "Connected to the bucket my-billing in us-east-1."
3. The export: "Found a FOCUS export with 4 months: July 2026 to October 2026."

A new export has no files yet. The test then gives the warning "No export files yet. AWS writes the first files up to 24 hours after you create the export." The connection stays ready, and later fetches get the files when they arrive.

A CUR 2.0 export or a legacy report gives the warning "This export has no effective cost, so purchases are not spread."

## Quick start: AWS cost totals

The export gives its first files up to 24 hours after you create it. The **AWS cost totals** quick start gives results today. It reads daily totals by service and account from the Cost Explorer API.

!!! note "Limits of the quick start"
    - The totals have no resource IDs. Thus optimization rules and resource findings cannot use them.
    - AWS bills each Cost Explorer request, about 0.01 USD. A daily fetch sends about 2 to 4 requests. Each fetch says how many requests it sent.
    - When the export delivers a month, it replaces the totals of that month. The quick start then skips that month and sends no request for it.

1. Sign in to the management account. Its Cost Explorer has the cost of all accounts.
2. Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data.
3. Give the identity of the tool the policy with the one action `ce:GetCostAndUsage`. `ccd connections setup NAME --out DIR` writes it to `aws-cost-api-policy.json`. See [AWS cost totals permissions](../permissions/aws-cost-api.md).
4. Add the connection:

    ```bash
    ccd connections add aws_cost_api
    ccd connections set "AWS cost totals" payer_account_id 111122223333
    ccd connections test "AWS cost totals"
    ```

    In the browser, select **AWS cost totals** under **Billing data** in **Add connection**.

The test sends one request: "Connected to Cost Explorer. This test request costs about 0.01 USD." `history_months` of a quick start is 0 to 12.

## Common problems

| Message | Fix |
|---|---|
| No AWS profile with the name dev. | Use a profile that the message names, run `aws configure --profile dev`, or use an access key. |
| The AWS sign-in of the profile dev expired. | Run `aws sso login --profile dev`. Then test again. |
| AWS refused the list of s3://... (403). | Give the identity the read policy. Run `ccd connections setup NAME` to see the policy. |
| The bucket my-billing is in eu-west-1. | Run `ccd connections set NAME region eu-west-1`. |
| The export makes new files at each update. | Edit the export and select **Overwrite existing data export file**. |
| The Cost and Usage Report uses ZIP files. | Create a FOCUS export. |
| September 2026 has the cost of the account 222233334444 only. | The export is in a member account. Create it in the management account. |

See [Troubleshooting](../troubleshooting.md) for more.
