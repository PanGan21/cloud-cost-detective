package ai

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Limits of the AI provider connection (section 5.8.1).
const (
	connectTimeout = 10 * time.Second
	// maxResponseBytes stops a response that would fill the memory.
	maxResponseBytes = 8 << 20
)

// message is one chat message in the OpenAI chat-completions format.
type message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function toolFunction `json:"function"`
}

type toolFunction struct {
	Name string `json:"name"`
	// Arguments is a JSON object. The format sends it as a JSON string, and some servers send the object itself.
	Arguments json.RawMessage `json:"arguments"`
}

// args returns the arguments of a call as JSON object text.
func (f toolFunction) args() string {
	var text string
	if json.Unmarshal(f.Arguments, &text) == nil {
		return text
	}
	return string(f.Arguments)
}

type toolDef struct {
	Type     string   `json:"type"`
	Function toolSpec `json:"function"`
}

type toolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatRequest struct {
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
	Tools    []toolDef `json:"tools,omitempty"`
	// Temperature is always 0, so that the same evidence gives the same answer as far as the model allows.
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	Stream         bool            `json:"stream"`
}

type chatResponse struct {
	Choices []struct {
		Message message `json:"message"`
	} `json:"choices"`
}

// reply returns the message of the first choice.
func (r chatResponse) reply() (message, error) {
	if len(r.Choices) == 0 {
		return message{}, errors.New("the response has no choices")
	}
	return r.Choices[0].Message, nil
}

// exchange is one request body and its response body, for the AI log. It never holds headers.
type exchange struct {
	Request  json.RawMessage
	Response json.RawMessage
}

// providerError is a failure of the AI provider in plain words. Status is the
// HTTP status, or 0 when no answer came. Raw is the technical error, for the AI log only.
type providerError struct {
	Status int
	Detail string
	Fix    string
	Raw    string
}

// errRedirect is the error of a redirect to another host, or from https to http.
var errRedirect = errors.New("the AI provider redirected to another host")

func (e *providerError) Error() string { return e.Detail }

// asUpstream changes a provider error into the error that the API answers with 502.
func asUpstream(err error) error {
	var p *providerError
	if errors.As(err, &p) {
		return domain.Errorf(domain.KindUpstream, p.Fix, "%s", p.Detail)
	}
	return err
}

// provider calls one AI provider with an API that is compatible with the OpenAI chat-completions format.
type provider struct {
	endpoint string
	model    string
	key      string
	timeout  time.Duration
	client   *http.Client
}

// newProvider returns the client of the endpoint of the settings. base is the
// transport to use, or nil for the default transport.
func newProvider(set AssistantSettings, key string, base http.RoundTripper) (*provider, error) {
	if _, err := parseEndpoint(set.Endpoint); err != nil {
		return nil, err
	}
	if base == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.DialContext = (&net.Dialer{Timeout: connectTimeout}).DialContext
		t.TLSHandshakeTimeout = connectTimeout
		base = t
	}
	client := &http.Client{
		Transport: base,
		// The HTTP client never follows a redirect to another host, and never from https to http (section 10.1).
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			first := via[0].URL
			if req.URL.Host != first.Host || (first.Scheme == "https" && req.URL.Scheme != "https") {
				return fmt.Errorf("redirect to %s: %w", req.URL.Host, errRedirect)
			}
			if len(via) >= 3 {
				return errors.New("the AI provider redirected too many times")
			}
			return nil
		},
	}
	return &provider{
		endpoint: set.Endpoint, model: set.Model, key: key, client: client,
		timeout: time.Duration(set.RequestTimeoutSeconds) * time.Second,
	}, nil
}

// chat sends one request. It returns the exchange also when the request fails, so that the AI log keeps it.
func (p *provider) chat(ctx context.Context, req chatRequest) (chatResponse, exchange, error) {
	req.Model, req.Temperature, req.Stream = p.model, 0, false
	body, err := json.Marshal(req)
	if err != nil {
		return chatResponse{}, exchange{}, fmt.Errorf("write the request to the AI provider: %w", err)
	}
	ex := exchange{Request: body}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return chatResponse{}, ex, fmt.Errorf("make the request to the AI provider: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.key)
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return chatResponse{}, ex, p.connectionError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return chatResponse{}, ex, p.connectionError(ctx, err)
	}
	ex.Response = logBody(data)
	if len(data) > maxResponseBytes {
		return chatResponse{}, ex, &providerError{Status: resp.StatusCode, Detail: "The AI provider sent a response larger than 8 MB.", Fix: "Lower answer_tokens in the AI settings."}
	}
	if resp.StatusCode >= 300 {
		return chatResponse{}, ex, statusError(resp.StatusCode, p.endpoint, p.key != "")
	}
	var out chatResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return chatResponse{}, ex, &providerError{Status: resp.StatusCode, Detail: "The AI provider sent a response that is not in the chat-completions format.",
			Fix: "Check that the endpoint is compatible with the OpenAI chat-completions format, for example http://127.0.0.1:11434/v1."}
	}
	return out, ex, nil
}

// logBody returns the response body as JSON for the AI log: the body itself, or a JSON string when it is not JSON.
func logBody(data []byte) json.RawMessage {
	if json.Valid(data) {
		return json.RawMessage(data)
	}
	b, _ := json.Marshal(string(data))
	return b
}

// connectionError says in plain words why no answer came. The raw error goes to the AI log only.
func (p *provider) connectionError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	host := endpointHost(p.endpoint)
	out := &providerError{Raw: err.Error(), Detail: fmt.Sprintf("Cannot reach the AI provider at %s.", host),
		Fix: "Check that the AI provider runs and that the endpoint in the AI settings is right."}
	var dns *net.DNSError
	var netErr net.Error
	var unknownCA x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		out.Detail = fmt.Sprintf("The AI provider at %s did not answer in %d seconds.", host, int(p.timeout.Seconds()))
		out.Fix = "Try again, use a smaller model, or raise the time limit in the AI settings."
	case errors.Is(err, errRedirect):
		out.Detail = fmt.Sprintf("The AI provider at %s sent the request to another host.", host)
		out.Fix = "Use the final address of the AI provider as the endpoint."
	case errors.As(err, &dns):
		out.Detail, out.Fix = fmt.Sprintf("The name %s is not known.", dns.Name), "Check the address."
	case errors.Is(err, syscall.ECONNREFUSED):
		out.Detail, out.Fix = fmt.Sprintf("Nothing answers at %s.", host), "Start the AI provider, or check the address."
	case errors.As(err, &unknownCA), errors.As(err, &hostname), errors.As(err, &invalid), errors.As(err, &verify):
		out.Detail = fmt.Sprintf("The certificate of %s is not valid.", host)
		out.Fix = "Check the address. A hosted AI provider needs a valid certificate. For a provider on this computer, use http://127.0.0.1."
	case errors.As(err, &netErr) && netErr.Timeout():
		out.Detail = fmt.Sprintf("The AI provider at %s did not answer in time.", host)
		out.Fix = "Check that the AI provider runs, then try again."
	}
	return out
}

// statusError says in plain words what an error status of the AI provider means. keySent tells whether the request had an API key.
func statusError(status int, endpoint string, keySent bool) error {
	host := endpointHost(endpoint)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		if keySent {
			return &providerError{Status: status, Detail: fmt.Sprintf("The AI provider refused the API key (%d).", status),
				Fix: "Check the API key in Settings, or type it again."}
		}
		return &providerError{Status: status, Detail: fmt.Sprintf("The AI provider needs an API key (%d).", status),
			Fix: "Add the API key of this AI provider."}
	case status == http.StatusNotFound:
		return &providerError{Status: status, Detail: fmt.Sprintf("The AI provider at %s does not know the address or the model (404).", host),
			Fix: "Check the endpoint and the model name in the AI settings. The endpoint usually ends with /v1."}
	case status == http.StatusTooManyRequests:
		return &providerError{Status: status, Detail: fmt.Sprintf("The AI provider at %s has too many requests now (429).", host),
			Fix: "Wait a minute and try again."}
	case status >= 500:
		return &providerError{Status: status, Detail: fmt.Sprintf("The AI provider had an error (%d).", status), Fix: "Try again later."}
	case status >= 400:
		return &providerError{Status: status, Detail: fmt.Sprintf("The AI provider refused the request (%d).", status),
			Fix: "Check the model name in the AI settings, then test the model again."}
	}
	return &providerError{Status: status, Detail: fmt.Sprintf("The AI provider sent an answer that the tool cannot use (%d).", status),
		Fix: "Check that the endpoint is the API address of the AI provider, for example https://api.example.com/v1."}
}

// stripFence removes one Markdown code fence around a JSON text.
func stripFence(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "```") || !strings.HasSuffix(t, "```") || len(t) < 6 {
		return s
	}
	t = strings.TrimSuffix(strings.TrimPrefix(t, "```"), "```")
	// The first line can name the language, for example ```json.
	if i := strings.IndexByte(t, '\n'); i >= 0 && !strings.ContainsAny(t[:i], "{[") {
		t = t[i+1:]
	}
	return strings.TrimSpace(t)
}
