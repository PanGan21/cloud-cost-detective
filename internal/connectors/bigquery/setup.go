package bigquery

import (
	"encoding/json"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// Setup gives the Google Cloud steps of the setup helper (section 5.12.9). A table that is empty or not valid gives
// the placeholders PROJECT and DATASET. Setup reads no external system.
func (*Connector) Setup(config json.RawMessage, _ time.Time) connectors.Setup {
	cfg, err := ParseConfig(config)
	if err != nil {
		cfg = DefaultConfig()
	}
	ref, ok := ParseTable(cfg.Table)
	if !ok {
		ref = TableRef{Project: "PROJECT", Dataset: "DATASET"}
	}
	mk := "bq mk --dataset --location=US " + ref.Project + ":" + ref.Dataset
	member := "user:EMAIL"
	signIn := connectors.SetupStep{Text: "Sign in on this computer with this command:", Copy: "gcloud auth application-default login"}
	if cfg.Auth == AuthKey {
		member = "serviceAccount:EMAIL"
		signIn = connectors.SetupStep{Text: "Make a key for the service account, then store it as the secret."}
	}
	grant := "gcloud projects add-iam-policy-binding " + ref.Project + " --member=" + member + " --role=roles/bigquery.jobUser"
	return connectors.Setup{Steps: []connectors.SetupStep{
		{Text: "Make a BigQuery dataset for the export with this command:", Copy: mk},
		{Text: "Open Billing in the Google Cloud console and select the billing account. Select Billing export, then BigQuery export."},
		{Text: "Under Detailed usage cost, select Enable detailed usage cost export. Select the project " + ref.Project + " and the dataset " + ref.Dataset + ". Select Save."},
		{Text: "Google Cloud makes the table gcp_billing_export_resource_v1_<billing account ID>. Set Table (table) to its full name."},
		{Text: "Give the account of the tool the role BigQuery Job User on the project with this command:", Copy: grant},
		{Text: "Give the account the role BigQuery Data Viewer on the dataset. In BigQuery, open " + ref.Dataset + " and select Sharing, then Permissions."},
		signIn,
		{Text: "With the location US or EU, the table also gets the previous month, in up to 5 days. Import older months as files."},
		{Text: "Test the connection."},
	}}
}
