package bigquery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// scope is the only scope of the token (section 5.12.4, rule 6).
const scope = "https://www.googleapis.com/auth/bigquery.readonly"

// credentialsFile holds the fields of a Google credentials file that the connector examines.
type credentialsFile struct {
	Type        string `json:"type"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// credentialsType is the form of a type in a text. Another value does not go into a text.
var credentialsType = regexp.MustCompile(`^[a-z_]{1,64}$`)

// adcPath is the file of the application default credentials of gcloud (section 5.12.4). The connector ignores
// GOOGLE_APPLICATION_CREDENTIALS and never calls FindDefaultCredentials, which can use the metadata service.
func adcPath() (string, error) {
	if runtime.GOOS == "windows" {
		dir := os.Getenv("APPDATA")
		if dir == "" {
			return "", errors.New("APPDATA is not set")
		}
		return filepath.Join(dir, "gcloud", "application_default_credentials.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "gcloud", "application_default_credentials.json"), nil
}

var errNoKey = domain.Errorf(domain.KindInvalid, "Store the service account key, then test again.", "Add the service account key.")

// credentialsJSON reads the credentials of the connection: the gcloud file with adc, the secret with key. The tool
// keeps them in memory only (section 5.12.4, rule 2).
func credentialsJSON(cfg Config, secret string) ([]byte, google.CredentialsType, error) {
	var data []byte
	if cfg.Auth == AuthKey {
		if secret == "" {
			return nil, "", errNoKey
		}
		data = []byte(secret)
	} else {
		p, err := adcPath()
		if err == nil {
			data, err = os.ReadFile(p)
		}
		if err != nil {
			return nil, "", domain.Errorf(domain.KindInvalid, "Run gcloud auth application-default login. Then test again.", "No Google sign-in on this computer.")
		}
	}
	var f credentialsFile
	if json.Unmarshal(data, &f) != nil {
		return nil, "", domain.Errorf(domain.KindInvalid, renewFix(cfg.Auth), "The Google credentials are not valid JSON.")
	}
	t := google.CredentialsType(f.Type)
	if t != google.ServiceAccount && (t != google.AuthorizedUser || cfg.Auth == AuthKey) {
		fix := "Run gcloud auth application-default login, or use a service account key."
		if cfg.Auth == AuthKey {
			fix = "Make a key for the service account, then store it."
		}
		if !credentialsType.MatchString(f.Type) {
			return nil, "", domain.Errorf(domain.KindInvalid, fix, "The Google credentials have no known type.")
		}
		return nil, "", domain.Errorf(domain.KindInvalid, fix, "The Google credentials have the type %s.", f.Type)
	}
	// An empty token_uri gives the default of the library, which is tokenURL.
	if f.TokenURI != "" && f.TokenURI != tokenURL {
		return nil, "", domain.Errorf(domain.KindInvalid, renewFix(cfg.Auth), "The Google credentials use a token address other than %s.", tokenURL)
	}
	return data, t, nil
}

// renewFix is the fix of credentials that Google refused or that are not valid.
func renewFix(auth string) string {
	if auth == AuthKey {
		return "Make a new key for the service account, then store it."
	}
	return "Run gcloud auth application-default login again."
}

// tokenSource makes the token source of the connection. client is the guarded HTTP client of the token requests.
// ctx must stay valid while the source is in use, because the source sends its requests with ctx.
func tokenSource(ctx context.Context, cfg Config, secret string, client *http.Client) (oauth2.TokenSource, error) {
	data, t, err := credentialsJSON(cfg, secret)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	creds, err := google.CredentialsFromJSONWithType(ctx, data, t, scope)
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, renewFix(cfg.Auth), "The Google credentials are not valid.")
	}
	return creds.TokenSource, nil
}

// CheckSecret examines the form of a service account key (section 5.12.4, rule 7). The texts never repeat the key.
func (*Connector) CheckSecret(secret string) *connectors.FieldError {
	var f credentialsFile
	if json.Unmarshal([]byte(secret), &f) != nil || f.Type != string(google.ServiceAccount) || f.ClientEmail == "" || f.PrivateKey == "" {
		return &connectors.FieldError{
			Field: "secret", Text: "The secret is not the JSON key of a service account.",
			Fix: "Paste the full JSON key file of the service account.",
		}
	}
	if f.TokenURI != tokenURL {
		return &connectors.FieldError{
			Field: "secret", Text: "The key must have the token address " + tokenURL + ".",
			Fix: "Make a new key for the service account in the Google Cloud console.",
		}
	}
	return nil
}
