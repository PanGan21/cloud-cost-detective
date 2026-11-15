// Package awsauth is the AWS sign-in of the AWS billing export and the AWS cost totals (section 5.12.4, rule 3).
// It also holds the parts of the AWS operation guards that both connectors share (sections 5.12.8 and 5.12.11).
package awsauth

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/processcreds"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Values of the field auth.
const (
	AuthProfile   = "profile"
	AuthAccessKey = "access_key"
)

// DefaultProfile is the default of the field profile.
const DefaultProfile = "default"

// SignIn holds the sign-in fields of a connection and the secret access key.
type SignIn struct {
	Auth        string
	Profile     string
	AccessKeyID string
	Secret      string
}

// Fields are the sign-in fields of an AWS connection (section 5.12.5).
func Fields() []connectors.Field {
	return []connectors.Field{
		{
			Name: "auth", Label: "Sign-in", Type: connectors.FieldSelect, Default: AuthProfile, Required: true,
			Options: []string{AuthProfile, AuthAccessKey}, SecretBound: true,
			Help: "An AWS profile on this computer, or an access key in the secret store.",
		},
		{
			Name: "profile", Label: "Profile", Type: connectors.FieldText, Default: DefaultProfile,
			Help: "A profile of the shared AWS config, for example default.", When: map[string][]string{"auth": {AuthProfile}},
		},
		{
			Name: "access_key_id", Label: "Access key ID", Type: connectors.FieldText, Default: "", SecretBound: true,
			Help: "The ID of the access key, for example AKIAIOSFODNN7EXAMPLE.", When: map[string][]string{"auth": {AuthAccessKey}},
		},
		{Name: "secret", Label: "Secret access key", Type: connectors.FieldSecret, When: map[string][]string{"auth": {AuthAccessKey}}},
	}
}

// LocalAuth are the values of auth that need a server on 127.0.0.1 (section 5.12.4, rule 1).
func LocalAuth() []string { return []string{AuthProfile} }

// CheckFields returns the problems of the sign-in fields.
func CheckFields(s SignIn) []connectors.FieldError {
	if s.Auth == AuthProfile && strings.TrimSpace(s.Profile) == "" {
		return []connectors.FieldError{{Field: "profile", Text: "The profile must not be empty.", Fix: "Type the name of a profile, for example default."}}
	}
	return nil
}

// CheckSecret examines the form of the secret access key (section 5.12.4, rule 7).
func CheckSecret(secret string) *connectors.FieldError {
	if secret == "" {
		return &connectors.FieldError{Field: "secret", Text: "The secret access key must not be empty.", Fix: "Paste the secret access key."}
	}
	return nil
}

// MissingFields returns the test line of a sign-in field that the test needs, or nil.
func MissingFields(s SignIn) *connectors.TestLine {
	switch {
	case s.Auth == AuthAccessKey && strings.TrimSpace(s.AccessKeyID) == "":
		return &connectors.TestLine{State: connectors.TestFailed, Text: "Add the access key ID.", Fix: "Type the access key ID.", Field: "access_key_id"}
	case s.Auth == AuthAccessKey && s.Secret == "":
		return &connectors.TestLine{State: connectors.TestFailed, Text: "Add the secret access key.", Fix: "Store the secret access key, then test again.", Field: "secret"}
	}
	return nil
}

// Load returns the AWS config of a connection for region. It never uses the metadata service of an EC2 instance.
// With a profile, it names the profile, so AWS_PROFILE and the key variables do not change the connection. It reads
// AWS_CONFIG_FILE and AWS_SHARED_CREDENTIALS_FILE, the same as the AWS CLI. With an access key, it reads no shared file.
// Each error is a *domain.Error with a text of section 5.12.5, test step 2.
func Load(ctx context.Context, s SignIn, region string) (aws.Config, error) {
	if s.Auth == AuthAccessKey {
		static := credentials.NewStaticCredentialsProvider(s.AccessKeyID, s.Secret, "")
		return aws.Config{Region: region, Credentials: aws.NewCredentialsCache(static)}, nil
	}
	sc, err := config.LoadSharedConfigProfile(ctx, s.Profile, sharedFiles)
	if err != nil {
		return aws.Config{}, signInError(s, err)
	}
	src := credentialSource(sc)
	switch src {
	case sourceNone:
		return aws.Config{}, domain.Errorf(domain.KindInvalid, "Run aws configure --profile "+s.Profile+", or use an access key.", "The profile %s has no credentials.", s.Profile)
	case sourceOther:
		return aws.Config{}, domain.Errorf(domain.KindInvalid, "Use a profile with access keys, AWS IAM Identity Center, or credential_process. Or use an access key.", "The tool cannot use the credential source of the profile %s.", s.Profile)
	}
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithSharedConfigProfile(s.Profile),
		config.WithRegion(region),
		config.WithEC2IMDSClientEnableState(imds.ClientDisabled),
		config.WithHTTPClient(signInClient()),
		config.WithAssumeRoleCredentialOptions(func(o *stscreds.AssumeRoleOptions) { o.Client = stsClient{o.Client} }),
		config.WithSSOProviderOptions(func(o *ssocreds.Options) { o.Client = ssoClient{o.Client} }),
		config.WithSSOTokenProviderOptions(func(o *ssocreds.SSOTokenProviderOptions) {
			o.ClientOptions = append(o.ClientOptions, func(o *ssooidc.Options) { o.BaseEndpoint = nil })
		}),
	)
	if err != nil {
		return aws.Config{}, signInError(s, err)
	}
	if src == sourceProcess && sc.Source == nil && sc.RoleARN == "" {
		cfg.Credentials = aws.NewCredentialsCache(processcreds.NewProviderCommand(quietCommand(sc.CredentialProcess)))
	}
	return cfg, nil
}

// signInClient is the HTTP client of the AWS sign-in services: STS, SSO, and SSO OIDC. It ignores the proxy environment
// variables (section 10.1, item 11).
func signInClient() *awshttp.BuildableClient {
	return awshttp.NewBuildableClient().WithTransportOptions(func(t *http.Transport) {
		t.Proxy = nil
		t.DialContext = signInDial
	})
}

// signInDial opens the connections of the sign-in client. The tests replace it, so that no request goes to AWS.
var signInDial = (&net.Dialer{Timeout: retry.ConnectTimeout}).DialContext

// The clients of the sign-in services ignore endpoint_url in the shared config, AWS_ENDPOINT_URL, and the variables of
// each service, the same as the S3 client (section 5.12.8, AWS rule 5). The region alone gives the AWS address.
type stsClient struct{ stscreds.AssumeRoleAPIClient }

func (c stsClient) AssumeRole(ctx context.Context, in *sts.AssumeRoleInput, optFns ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	return c.AssumeRoleAPIClient.AssumeRole(ctx, in, append(optFns, func(o *sts.Options) { o.BaseEndpoint = nil })...)
}

type ssoClient struct {
	ssocreds.GetRoleCredentialsAPIClient
}

func (c ssoClient) GetRoleCredentials(ctx context.Context, in *sso.GetRoleCredentialsInput, optFns ...func(*sso.Options)) (*sso.GetRoleCredentialsOutput, error) {
	return c.GetRoleCredentialsAPIClient.GetRoleCredentials(ctx, in, append(optFns, func(o *sso.Options) { o.BaseEndpoint = nil })...)
}

// quietCommand runs a credential_process command with no input and discards its error output. The SDK default
// connects both to the terminal of the server.
func quietCommand(command string) processcreds.NewCommandBuilderFunc {
	return func(ctx context.Context) (*exec.Cmd, error) {
		cmd, err := processcreds.DefaultNewCommandBuilder{Args: []string{command}}.NewCommand(ctx)
		if err != nil {
			return nil, err
		}
		cmd.Stdin, cmd.Stderr = nil, nil
		return cmd, nil
	}
}

type source int

const (
	sourceKeys source = iota
	sourceSSO
	sourceProcess
	sourceNone
	sourceOther
)

// credentialSource gives the source of the credentials of a profile, in the order of the SDK. sourceOther is a source
// outside section 5.12.4, for example credential_source, web_identity_token_file, or login_session. With sourceNone,
// the SDK uses the container variables AWS_CONTAINER_CREDENTIALS_*, so the tool refuses it too.
func credentialSource(sc config.SharedConfig) source {
	for sc.Source != nil {
		sc = *sc.Source
	}
	switch {
	case sc.Credentials.HasKeys():
		return sourceKeys
	case sc.CredentialSource != "", sc.WebIdentityTokenFile != "":
		return sourceOther
	case sc.SSOSession != nil, sc.SSOSessionName != "", sc.SSOStartURL != "", sc.SSOAccountID != "", sc.SSORoleName != "":
		return sourceSSO
	case sc.LoginSession != "":
		return sourceOther
	case sc.CredentialProcess != "":
		return sourceProcess
	}
	return sourceNone
}

// Retrieve gets the credentials once, so that a test and a fetch give the sign-in texts before the first request.
func Retrieve(ctx context.Context, cfg aws.Config, s SignIn) error {
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return signInError(s, err)
	}
	return nil
}

// signInError changes an error of the sign-in into a text for the user. The text never has the error of the SDK,
// because it can have the output of a credential_process command.
func signInError(s SignIn, err error) error {
	var notExist config.SharedConfigProfileNotExistError
	var load config.SharedConfigLoadError
	var process *processcreds.ProviderError
	p := s.Profile
	switch {
	case s.Auth == AuthAccessKey:
		return domain.Errorf(domain.KindUpstream, "Check the access key ID and the secret access key.", "AWS refused the access key.")
	case errors.As(err, &notExist):
		fix := "Run aws configure --profile " + p + ", or use an access key."
		if names := Profiles(); len(names) > 0 {
			fix = "Use one of these profiles: " + strings.Join(names, ", ") + "."
		}
		return domain.Errorf(domain.KindInvalid, fix, "No AWS profile with the name %s.", p)
	case errors.As(err, &load):
		return domain.Errorf(domain.KindInvalid, "Correct the files ~/.aws/config and ~/.aws/credentials.", "The tool cannot read the shared AWS config.")
	case ssoTokenError(err):
		return domain.Errorf(domain.KindUpstream, "Run aws sso login --profile "+p+". Then test again.", "The AWS sign-in of the profile %s expired.", p)
	case errors.As(err, &process):
		return domain.Errorf(domain.KindUpstream, "Run the command in a terminal to see the error.", "The credential_process command of the profile %s failed.", p)
	}
	return domain.Errorf(domain.KindUpstream, "Run aws sts get-caller-identity --profile "+p+" to see the error.", "The AWS sign-in of the profile %s failed.", p)
}

// ssoTokenError reports whether err is a missing or expired token of AWS IAM Identity Center. The errors of the token
// cache of an sso-session have no type of their own, so the text is the only sign.
func ssoTokenError(err error) bool {
	var invalid *ssocreds.InvalidTokenError
	return errors.As(err, &invalid) || strings.Contains(err.Error(), "cached SSO token")
}

func sharedFiles(o *config.LoadSharedConfigOptions) {
	o.ConfigFiles = []string{configFile()}
	o.CredentialsFiles = []string{credentialsFile()}
}

// Profiles returns the names of the profiles in the shared AWS config and credentials files, sorted.
func Profiles() []string {
	var names []string
	add := func(file string, prefixed bool) {
		f, err := os.Open(file)
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			section, ok := strings.CutPrefix(line, "[")
			if !ok {
				continue
			}
			section, ok = strings.CutSuffix(section, "]")
			if !ok {
				continue
			}
			section = strings.TrimSpace(section)
			if prefixed && section != DefaultProfile {
				// The config file names a profile "profile NAME". Other sections, for example sso-session, are not profiles.
				name, ok := strings.CutPrefix(section, "profile ")
				if !ok {
					continue
				}
				section = strings.TrimSpace(name)
			}
			if section != "" && !slices.Contains(names, section) {
				names = append(names, section)
			}
		}
	}
	add(configFile(), true)
	add(credentialsFile(), false)
	slices.Sort(names)
	return names
}

// configFile is the shared config file that the SDK reads, the same as the AWS CLI.
func configFile() string { return envOr("AWS_CONFIG_FILE", config.DefaultSharedConfigFilename()) }

// credentialsFile is the shared credentials file that the SDK reads.
func credentialsFile() string {
	return envOr("AWS_SHARED_CREDENTIALS_FILE", config.DefaultSharedCredentialsFilename())
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
