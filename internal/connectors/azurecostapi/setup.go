package azurecostapi

import (
	"encoding/json"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// Setup gives the steps of section 5.12.11 to give access. They do not depend on the fields.
func (*Connector) Setup(json.RawMessage, time.Time) connectors.Setup {
	const (
		accounts = "az billing account list --output table"
		profiles = "az billing profile list --account-name ACCOUNT --output table"
	)
	return connectors.Setup{Steps: []connectors.SetupStep{
		{Text: "Find the ID of your billing account with this command:", Copy: accounts},
		{Text: "For a Microsoft Customer Agreement, also find the ID of the billing profile with this command:", Copy: profiles},
		{Text: "Give your account a reader role on the billing scope. For a Microsoft Customer Agreement, use Billing profile reader on the billing profile. For an Enterprise Agreement, use Enterprise Administrator (read only)."},
		{Text: "Sign in on this computer with this command:", Copy: "az login"},
		{Text: "Test the connection."},
	}}
}
