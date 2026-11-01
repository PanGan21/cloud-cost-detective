package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

// Problem types of the API that a client acts on (section 8.2).
const (
	ProblemConsentRequired = "consent-required"
	ProblemNotReady        = "ai-not-ready"
	// ProblemEndpoint is an endpoint that is not valid. The UI shows it at the address field.
	ProblemEndpoint = "ai-endpoint-invalid"
)

// Setting keys in the setting table (section 6).
const (
	settingKey = "ai"
	consentKey = "ai_consent"
)

// DefaultSettings are the AI settings of a new workspace (section 5.8.1).
func DefaultSettings() AssistantSettings {
	return AssistantSettings{
		Endpoint:              "http://127.0.0.1:11434/v1",
		TagKeys:               slices.Clone(redact.DefaultTagKeys),
		AskBeforeNewProvider:  true,
		ContextTokens:         8192,
		AnswerTokens:          1024,
		RequestTimeoutSeconds: 120,
	}
}

// stored is the JSON value of the setting "ai". It holds the settings, the result
// of the capability test, and the host that the stored API key is for.
type stored struct {
	AssistantSettings
	Test *ModelTest `json:"test,omitempty"`
	// KeyEndpoint is the endpoint when the user stored the API key. The key never goes to another endpoint.
	KeyEndpoint string `json:"key_endpoint,omitempty"`
}

// privacy is the text of the settings that decide what goes to the AI provider. A conversation keeps it.
func (st stored) privacy() string {
	keys := slices.Sorted(slices.Values(st.TagKeys))
	b, _ := json.Marshal(map[string]any{"share_account_ids": st.ShareAccountIDs, "share_resource_ids": st.ShareResourceIDs, "tag_keys": keys})
	return string(b)
}

// mode is the mode of the stored test result, or not_tested.
func (st stored) mode() AssistantMode {
	if st.Test == nil {
		return ModeNotTested
	}
	return st.Test.Mode
}

// ready reports whether the assistant can answer questions (section 5.8.1, "Ready").
func (st stored) ready() bool { return st.Enabled && st.Model != "" && st.mode().ready() }

func (s *Service) load(ctx context.Context) (stored, error) {
	values, err := s.store.Settings(ctx)
	if err != nil {
		return stored{}, err
	}
	st := stored{AssistantSettings: DefaultSettings()}
	if raw, ok := values[settingKey]; ok {
		if err := json.Unmarshal(raw, &st); err != nil {
			return stored{}, fmt.Errorf("read setting %s: %w", settingKey, err)
		}
	}
	return st, nil
}

func (s *Service) save(ctx context.Context, st stored) error {
	if err := s.store.PutSettings(ctx, map[string]any{settingKey: st}); err != nil {
		return err
	}
	// A change to the endpoint, the model, the mode, or the privacy settings ends the open conversations (section 5.8.5).
	return s.store.EndConversations(ctx, st.Endpoint, st.Model, string(st.mode()), st.privacy(), s.now())
}

// normalize trims the settings and makes the tag keys lowercase with no duplicates.
func normalize(in AssistantSettings) AssistantSettings {
	in.Endpoint = strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
	in.Model = strings.TrimSpace(in.Model)
	keys := make([]string, 0, len(in.TagKeys))
	for _, item := range in.TagKeys {
		// A person can type several keys in one item, separated by commas or semicolons, for example "env; team".
		for _, k := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ';' }) {
			if k = strings.ToLower(strings.TrimSpace(k)); k != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	in.TagKeys = keys
	return in
}

func invalid(fix, format string, args ...any) error {
	return domain.Errorf(domain.KindInvalid, fix, format, args...)
}

// validate checks the settings (sections 5.8.1 and 10.1).
func validate(in AssistantSettings) error {
	if _, err := parseEndpoint(in.Endpoint); err != nil {
		return err
	}
	if in.AnswerTokens*2 > in.ContextTokens {
		return invalid("Lower answer_tokens, or raise context_tokens.",
			"answer_tokens (%d) must be at most half of context_tokens (%d), so that the evidence fits.", in.AnswerTokens, in.ContextTokens)
	}
	for _, k := range in.TagKeys {
		if strings.ContainsFunc(k, unicode.IsSpace) {
			return invalid(tagKeyFix, "A tag key has a space. Separate the keys with commas.")
		}
		if utf8.RuneCountInString(k) > maxTagKeyLength {
			return invalid(tagKeyFix, "A tag key is longer than %d characters.", maxTagKeyLength)
		}
		if err := domain.TagDimension(k).Validate(); err != nil {
			return invalid(tagKeyFix, "%s", err.Error())
		}
	}
	return nil
}

// maxTagKeyLength is the longest tag key in the AI settings.
const maxTagKeyLength = 128

const tagKeyFix = "Use tag keys such as env or team, separated by commas."

// parseEndpoint reads the base URL of an AI provider. An endpoint that is not local must use https (section 10.1).
// No error repeats the endpoint, because it can hold a secret in any part.
func parseEndpoint(endpoint string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, endpointError("Use a URL such as http://127.0.0.1:11434/v1 or https://api.example.com/v1.", "The address is not an http or https URL.")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		// The database stores the settings, and it must never hold a secret.
		return nil, endpointError("Remove the user name, password, and anything after ? or # from the address. Type the API key in its own field.",
			"The address has a user name, a password, or text after ? or #.")
	}
	if u.Scheme == "http" && !isLocal(u.Hostname()) {
		return nil, endpointError("Use an https endpoint, or use an SSH tunnel to localhost.",
			"The address is not on this computer, so it must use https.")
	}
	return u, nil
}

func endpointError(fix, format string, args ...any) error {
	e := domain.Errorf(domain.KindInvalid, fix, format, args...)
	e.Type = ProblemEndpoint
	return e
}

// isLocal reports whether a host is localhost or a loopback address (section 1, "Local endpoint").
func isLocal(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// endpointHost is the host of the endpoint, with the port when it has one.
func endpointHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return endpoint
	}
	return u.Host
}

// consent is one endpoint that the user accepted (section 5.8.3).
type consent struct {
	Endpoint   string    `json:"endpoint"`
	AcceptedAt time.Time `json:"accepted_at"`
}

func (s *Service) consents(ctx context.Context) ([]consent, error) {
	values, err := s.store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := []consent{}
	if raw, ok := values[consentKey]; ok {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("read setting %s: %w", consentKey, err)
		}
	}
	return out, nil
}

// consentNeeded reports whether a question to the endpoint needs consent: the
// endpoint is hosted, the setting asks, and the user did not accept it yet.
func (s *Service) consentNeeded(ctx context.Context, set AssistantSettings) (bool, error) {
	u, err := parseEndpoint(set.Endpoint)
	if err != nil {
		return false, err
	}
	if isLocal(u.Hostname()) || !set.AskBeforeNewProvider {
		return false, nil
	}
	list, err := s.consents(ctx)
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(list, func(c consent) bool { return c.Endpoint == set.Endpoint }), nil
}

func (s *Service) recordConsent(ctx context.Context, endpoint string) error {
	list, err := s.consents(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(list, func(c consent) bool { return c.Endpoint == endpoint }) {
		return nil
	}
	return s.store.PutSettings(ctx, map[string]any{consentKey: append(list, consent{Endpoint: endpoint, AcceptedAt: s.now()})})
}

// checkConsent fails with the type consent-required when the endpoint needs
// consent and the user did not accept it now. Acceptance records the consent.
func (s *Service) checkConsent(ctx context.Context, set AssistantSettings, accept bool) error {
	needed, err := s.consentNeeded(ctx, set)
	if err != nil || !needed {
		return err
	}
	if !accept {
		e := domain.Errorf(domain.KindConflict, "Show what the question sends and accept it.",
			"The tool needs your consent before it sends data to %s.", endpointHost(set.Endpoint))
		e.Type = ProblemConsentRequired
		return e
	}
	return s.recordConsent(ctx, set.Endpoint)
}

// sameEndpoint compares two endpoints by scheme, host, port, and path. Scheme and host ignore case.
func sameEndpoint(a, b string) bool {
	canonical := func(e string) string {
		u, err := url.Parse(e)
		if err != nil {
			return e
		}
		return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimRight(u.EscapedPath(), "/")
	}
	return canonical(a) == canonical(b)
}

// keyMismatch says why the stored API key cannot go to the endpoint, or gives empty texts.
// A key from the environment is the choice of the user, so it goes to each endpoint.
func keyMismatch(st stored, store secrets.KeyStore) (string, string) {
	if (store != secrets.StoreKeychain && store != secrets.StoreFile) || (st.KeyEndpoint != "" && sameEndpoint(st.KeyEndpoint, st.Endpoint)) {
		return "", ""
	}
	where := st.KeyEndpoint
	if where == "" {
		where = "another AI provider"
	}
	return "The stored API key is for " + where + ". Add the key for this AI provider.",
		"Type the API key for this AI provider."
}

// errNotReady is the error of a question when the assistant is not ready.
func errNotReady(st stored) error {
	reason, fix := notReadyReason(st)
	return notReady(reason, fix)
}

func notReady(reason, fix string) error {
	e := domain.Errorf(domain.KindConflict, fix, "%s", reason)
	e.Type = ProblemNotReady
	return e
}

// notReadyReason says why the assistant is not ready and how to fix it.
func notReadyReason(st stored) (string, string) {
	switch {
	case !st.Enabled:
		return "The AI assistant is off.", "Enable it in Settings, AI assistant, after a passed model test. Everything else works without it."
	case st.Model == "":
		return "The AI settings have no model name.", "Open Settings, enter the model name, and press Save and test model."
	case st.Test == nil:
		return "The model is not tested.", "Open Settings and press Save and test model."
	case st.Test.Mode == ModeNotAvailable:
		reason := "This model cannot give answers in the required format."
		if st.Test.JSONTest.Reason != "" {
			reason += " " + st.Test.JSONTest.Reason
		}
		fix := st.Test.JSONTest.Fix
		if fix == "" {
			fix = "Use a model that supports JSON output, then test it again."
		}
		return reason, fix
	}
	return "", ""
}
