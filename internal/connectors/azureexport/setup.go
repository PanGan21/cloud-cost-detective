package azureexport

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// sasDays is the validity of the user delegation SAS token of the setup steps. Azure permits at most 7 days.
const sasDays = 7

// Setup gives the steps of section 5.12.9 for the fields of a connection. An empty field is a placeholder in capitals.
func (*Connector) Setup(config json.RawMessage, now time.Time) connectors.Setup {
	cfg, err := ParseConfig(config)
	if err != nil {
		cfg = DefaultConfig()
	}
	account, container, export := or(cfg.Account, "ACCOUNT"), or(cfg.Container, "CONTAINER"), or(cfg.Export, "EXPORT")
	place := fmt.Sprintf("Select the storage account %s, the container %s, and the directory %s.", account, container, cfg.Folder)
	if cfg.Folder == "" {
		place = fmt.Sprintf("Select the storage account %s and the container %s.", account, container)
	}
	steps := []connectors.SetupStep{
		{Text: "Open Cost Management in the Azure portal, at the scope of your billing account. Select Exports, then Create."},
		{Text: "Select the template Cost and usage (FOCUS) and the frequency Daily export of month-to-date costs. Type the export name " + export + "."},
		{Text: place},
		{Text: "Select the format Parquet with Snappy compression, and select Overwrite data. Select Create, then Run now."},
		{Text: "For each earlier month that you want, open the export, select Export selected dates, and select the month."},
	}
	if cfg.Auth == AuthSAS {
		cmd := fmt.Sprintf("az storage container generate-sas --account-name %s --name %s --permissions rl --https-only --expiry %s --as-user --auth-mode login --output tsv",
			account, container, now.UTC().AddDate(0, 0, sasDays).Format("2006-01-02"))
		steps = append(steps, connectors.SetupStep{
			Text: "Make a user delegation SAS token for the container with only Read and List. The token is valid for at most 7 days. " +
				"For a longer time, use the Azure CLI sign-in. Use this command, then store the token as the secret:",
			Copy: cmd,
		})
	} else {
		cmd := fmt.Sprintf(`az role assignment create --assignee USER --role "Storage Blob Data Reader" --scope /subscriptions/SUBSCRIPTION/resourceGroups/GROUP/providers/Microsoft.Storage/storageAccounts/%s/blobServices/default/containers/%s`,
			account, container)
		steps = append(steps, connectors.SetupStep{
			Text: "Give your account the role Storage Blob Data Reader on the container. Use this command:",
			Copy: cmd,
		})
	}
	steps = append(steps, connectors.SetupStep{Text: "Test the connection."})
	return connectors.Setup{Steps: steps}
}

func or(v, placeholder string) string {
	if v == "" {
		return placeholder
	}
	return v
}
