package httpclient

import (
	"net/url"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// Fields are the fields of a connection to an HTTP API: the address, the sign-in, the secret, and the CA file.
func Fields(defaultURL, urlHelp string) []connectors.Field {
	return []connectors.Field{
		{Name: "url", Label: "Address", Type: connectors.FieldURL, Default: defaultURL, Help: urlHelp, Required: true},
		{
			Name: "auth", Label: "Sign-in", Type: connectors.FieldSelect, Default: AuthNone, Required: true,
			Options: []string{AuthNone, AuthBasic, AuthBearer},
			Help:    "None, a password, or a token.",
		},
		{Name: "username", Label: "User name", Type: connectors.FieldText, Default: "", Help: "Necessary for the sign-in with a password."},
		{Name: "secret", Label: "Password or token", Type: connectors.FieldSecret, Help: "The password or the token of the sign-in."},
		{
			Name: "ca_file", Label: "CA file", Type: connectors.FieldPath, Default: "", LocalPath: true,
			Help: "A PEM file with more CA certificates. Leave it empty to use only the CA certificates of this computer.",
		},
	}
}

// CheckAuth applies the rule of the user name: the sign-in with a password needs one.
func CheckAuth(auth, username string) []connectors.FieldError {
	if auth == AuthBasic && username == "" {
		return []connectors.FieldError{{Field: "username", Text: "A sign-in with a password needs a user name.", Fix: "Add the user name."}}
	}
	return nil
}

// Target is the host and the port of an address, for example "127.0.0.1:9090".
func Target(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Host
}
