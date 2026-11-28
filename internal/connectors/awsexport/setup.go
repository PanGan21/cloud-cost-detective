package awsexport

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// PolicyFile is the name of the file of the read policy that the setup helper gives (section 5.12.9).
const PolicyFile = "aws-read-policy.json"

// policyTemplate is the IAM policy of docs/permissions/aws-export.json (section 5.12.10).
const policyTemplate = `{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ListTheExport",
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::BUCKET",
      "Condition": { "StringLike": { "s3:prefix": "EXPORT_PATH*" } }
    },
    {
      "Sid": "ReadTheExport",
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": "arn:aws:s3:::BUCKET/EXPORT_PATH*"
    }
  ]
}
`

// newExportNameRule is the rule of AWS for the name of a new data export. The field also accepts the larger
// character set of earlier exports and of legacy reports, because the tool reads exports that exist.
const newExportNameRule = "A new export name can have only letters, digits, - and _, up to 128 characters."

// Setup gives the steps of section 5.12.9 for the fields. An empty field shows as a placeholder in capitals.
func (*Connector) Setup(config json.RawMessage, _ time.Time) connectors.Setup {
	cfg, err := ParseConfig(config)
	if err != nil {
		cfg = DefaultConfig()
	}
	bucket := orPlaceholder(cfg.Bucket, "BUCKET")
	export := orPlaceholder(cfg.Export, "EXPORT")
	location := "Select the S3 bucket " + bucket + " in " + cfg.Region + ", and leave the S3 path prefix empty."
	if cfg.Prefix != "" {
		location = "Select the S3 bucket " + bucket + " in " + cfg.Region + ", and type the S3 path prefix " + cfg.Prefix + "."
	}
	command := "aws iam put-user-policy --user-name USER --policy-name ccd-billing-read --policy-document file://" + PolicyFile
	exportPath := Config{Prefix: cfg.Prefix, Export: export}.exportPath()
	return connectors.Setup{
		Steps: []connectors.SetupStep{
			{Text: "Sign in to the management account of your AWS organization. Only an export in this account has the cost of all accounts."},
			{Text: "Open Billing and Cost Management, then Data Exports. Select Create export."},
			{Text: "Select the export type Standard data export. Type the export name " + export + ". " + newExportNameRule},
			{Text: "Select the table FOCUS 1.2 with AWS columns."},
			{Text: "Select the file versioning Overwrite existing data export file and the file format Parquet."},
			{Text: location + " If the console asks to change the bucket policy, accept. AWS needs this policy to write the files."},
			{Text: "Select Create. AWS writes the first files in up to 24 hours."},
			{Text: "Give the identity of the tool the read policy in " + PolicyFile + ". For an IAM user, use this command:", Copy: command},
			{Text: "Test the connection."},
		},
		Files: []connectors.SetupFile{{Name: PolicyFile, Text: Policy(bucket, exportPath)}},
	}
}

// Policy is the read policy for a bucket and an export path with a slash at the end. The IAM forms ${*}, ${?}, and
// ${$} keep the characters *, ?, and $ of a name as plain characters, not as wildcards or variables.
func Policy(bucket, exportPath string) string {
	return strings.NewReplacer("BUCKET", policyText(bucket), "EXPORT_PATH", policyText(exportPath)).Replace(policyTemplate)
}

var iamLiteral = strings.NewReplacer("*", "${*}", "?", "${?}", "$", "${$}")

// policyText is a value for a JSON string of the policy.
func policyText(v string) string {
	b, _ := json.Marshal(iamLiteral.Replace(v)) // The encoding of a string never fails.
	return string(b[1 : len(b)-1])
}

func orPlaceholder(v, placeholder string) string {
	if v == "" {
		return placeholder
	}
	return v
}
