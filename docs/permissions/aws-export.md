# AWS billing export: minimum access

An AWS billing export connection reads the files that AWS writes to an S3 bucket. The export is an export of AWS Data Exports (FOCUS 1.0 or 1.2, or CUR 2.0), or a legacy Cost and Usage Report.

## The two operations

| Operation | IAM action | Use |
|---|---|---|
| `ListObjectsV2` | `s3:ListBucket` | The test and the fetch list the export path. The list gives the manifests and the data files with their ETag, size, and time of change. |
| `GetObject` | `s3:GetObject` | The test reads the newest manifest. The fetch reads the manifest and the data files of each changed month. Each read has the header `If-Match`. |

The tool sends only these two operations, on the bucket of the connection and under the export path. A guard in the tool blocks each other operation before it leaves the computer.

## The policy

[aws-export.json](aws-export.json) is the IAM policy. Replace `BUCKET` with the name of the bucket. Replace `EXPORT_PATH` with the export path and a slash at the end, for example `billing/ccd-focus/`. The export path is `<prefix>/<export name>/`, or `<export name>/` with no prefix. The setup helper of the connection gives the policy with these values.

The policy has no `s3:PutObject` and no `s3:DeleteObject`. AWS writes the export files with its own service permission, through the bucket policy. The tool only reads them, so it needs no write action.

The policy has no Cost Explorer action. The export holds the cost data, so the tool does not use the Cost Explorer API. The AWS cost totals connection uses that API (see [aws-cost-api.md](aws-cost-api.md)).

**Encryption.** A bucket with a customer managed KMS key also needs `kms:Decrypt` on that key. A bucket with the default encryption of S3 needs no more action.

## Sign-in

The connection signs in with a profile of the shared AWS config on this computer, or with an access key in the secret store. A profile can use SSO, a role, or `credential_process`. The tool never uses the metadata service of an EC2 instance.

## Steps

The setup helper gives these steps with the values of the connection. Settings shows them under "How to create the export". `ccd connections setup NAME` prints them.

1. Sign in to the management account of your AWS organization. Only an export in this account has the cost of all accounts.
2. Open Billing and Cost Management, then Data Exports. Select Create export.
3. Select the export type Standard data export. Type the export name, for example `ccd-focus`. A new export name can have only letters, digits, - and _, up to 128 characters.
4. Select the table FOCUS 1.2 with AWS columns.
5. Select the file versioning Overwrite existing data export file and the file format Parquet.
6. Select the S3 bucket and its region, and type the S3 path prefix. If the console asks to change the bucket policy, accept. AWS needs this policy to write the files.
7. Select Create. AWS writes the first files in up to 24 hours.
8. Give the identity of the tool the read policy in `aws-read-policy.json`. For an IAM user, use this command:

   ```sh
   aws iam put-user-policy --user-name USER --policy-name ccd-billing-read --policy-document file://aws-read-policy.json
   ```

9. Test the connection.

A FOCUS export has the effective cost. A CUR 2.0 export and a legacy report do not have it, so purchases are not spread over the months of their use.
