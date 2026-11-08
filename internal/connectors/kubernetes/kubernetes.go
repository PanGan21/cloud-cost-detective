// Package kubernetes is the Kubernetes connector (section 5.9.8). It lists the
// nodes and the persistent volumes of one cluster with client-go and writes
// generic inventory records.
package kubernetes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/apimachinery/pkg/version"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ID is the connector ID.
const ID = "kubernetes"

// The fixes that the CLI changes into its own texts.
const (
	FixNoKubeconfig = "Enter the path of your kubeconfig file."
	FixNoAccess     = "Give this user the read role of the policy. Settings shows the policy of this connection."
)

var operations = []connectors.Operation{
	{Method: http.MethodGet, Path: "<base>/version"},
	{Method: http.MethodGet, Path: "<base>/api/v1/nodes"},
	{Method: http.MethodGet, Path: "<base>/api/v1/persistentvolumes"},
}

// Connector is the Kubernetes connector.
type Connector struct {
	log   *slog.Logger
	now   func() time.Time
	waits []time.Duration // the waits of the retries, short in tests
}

// New returns the Kubernetes connector.
func New(log *slog.Logger) connectors.Connector { return newConnector(log) }

func newConnector(log *slog.Logger) *Connector {
	return &Connector{log: log, now: time.Now, waits: retry.New(nil).Waits}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{
		"The version of the cluster, through GET only",
		"The list of nodes, through GET only",
		"The list of persistent volumes, through GET only",
	}
}

func (*Connector) AllowedOperations() []connectors.Operation { return operations }

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindInventory} }

// Config holds the fields of a Kubernetes connection (section 5.9.8). Empty fields use the defaults of kubectl.
type Config struct {
	Kubeconfig string `json:"kubeconfig"`
	Context    string `json:"context"`
}

// ParseConfig reads the stored fields. A missing key gets its default, and an unknown key is an error.
func ParseConfig(raw json.RawMessage) (Config, error) {
	var c Config
	if len(raw) == 0 {
		return c, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return Config{}, domain.Errorf(domain.KindInvalid, "Save the connection again.", "The configuration has an unknown key or a value of the wrong type.")
	}
	return c, nil
}

// clients are the clients of one cluster. Each request goes through the guard.
type clients struct {
	core corev1client.CoreV1Interface
	rest rest.Interface // for GET /version, which the typed clients send with no context
}

func (k *Connector) clients(cl *cluster, connectionID string) (*clients, error) {
	rc := k.restConfig(cl, connectionID)
	hc, err := rest.HTTPClientFor(rc)
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Run kubectl config view to find the error.", "The kubeconfig is not valid.")
	}
	core, err := corev1client.NewForConfigAndClient(rc, hc)
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Run kubectl config view to find the error.", "The kubeconfig is not valid.")
	}
	return &clients{core: core, rest: core.RESTClient()}, nil
}

// restConfig is the client-go config of the cluster with the limits, the retries, and the guard of the tool.
func (k *Connector) restConfig(cl *cluster, connectionID string) *rest.Config {
	rc := rest.CopyConfig(cl.rest)
	rc.Timeout = 0 // the retry transport limits each try
	rc.Dial = (&net.Dialer{Timeout: retry.ConnectTimeout}).DialContext
	rc.WarningHandler = rest.NoWarnings{}
	// The tool ignores the proxy environment variables (section 10.1, item 11).
	rc.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	if rc.ExecProvider != nil {
		// The server never gives its terminal to a login command.
		rc.ExecProvider.StdinUnavailable = true
	}
	rc.Wrap(func(rt http.RoundTripper) http.RoundTripper {
		r := retry.New(rt)
		r.Waits = k.waits
		return connectors.Guard(triesDone{r}, operations, cl.host, cl.base, k.log, ID, connectionID)
	})
	return rc
}

// triesDone hides a connection reset or an EOF after the last try of the retry transport. Else client-go
// sends the GET again up to 10 times, and the rule of 3 tries (section 5.9.3) is not true.
type triesDone struct{ next http.RoundTripper }

var errTriesDone = errors.New("the connection to the cluster failed 3 times")

func (t triesDone) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.next.RoundTrip(req)
	if err != nil && req.Context().Err() == nil && (utilnet.IsConnectionReset(err) || utilnet.IsProbableEOF(err) || utilnet.IsHTTP2ConnectionLost(err)) {
		return nil, errTriesDone
	}
	return res, err
}

func (c *clients) version(ctx context.Context) (string, error) {
	body, err := c.rest.Get().AbsPath("/version").Do(ctx).Raw()
	if err != nil {
		return "", err
	}
	var v version.Info
	if err := json.Unmarshal(body, &v); err != nil {
		return "", domain.Errorf(domain.KindUpstream, "Check the server address of the context.", "The cluster sent a version that is not valid.")
	}
	return v.GitVersion, nil
}

// problem changes the error of a request into a text of sections 5.9.3, 5.9.5, and 5.9.8.
// what names the objects of the request, for example "Nodes". The text never has the output of a login command.
func problem(ctx context.Context, err error, host, what string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, ok := domain.AsError(err); ok {
		return err
	}
	var status apierrors.APIStatus
	if errors.As(err, &status) {
		return statusProblem(int(status.Status().Code), what)
	}
	switch {
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError("Kubernetes")
	// client-go gives the error of a login command only as text.
	case strings.Contains(err.Error(), "getting credentials"):
		return domain.Errorf(domain.KindUpstream, "Run kubectl get nodes in a terminal to get new credentials. Then test again.", "The login command of the kubeconfig failed.")
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, "Report this problem. One page of 500 objects is more than 100 MB.", "The server sent more than 100 MB in one answer.")
	case errors.Is(err, retry.ErrRedirect):
		return domain.Errorf(domain.KindUpstream, "Use the final address of the server.", "The server sent a redirect to another address.")
	case errors.Is(err, retry.ErrTimeout):
		return domain.Errorf(domain.KindUpstream, "Try again later.", "%s did not answer in 30 seconds.", host)
	case retry.CertificateError(err):
		return domain.Errorf(domain.KindUpstream, "Add the CA of the cluster to the kubeconfig.", "The certificate of %s is not trusted.", hostname(host))
	}
	return domain.Errorf(domain.KindUpstream, "Start the cluster, or check the server address of the context. Then test again.", "Nothing answers at %s.", host)
}

func statusProblem(code int, what string) error {
	switch {
	case code == http.StatusForbidden:
		return domain.Errorf(domain.KindUpstream, FixNoAccess, "%s: no access (403).", what)
	case code == http.StatusUnauthorized:
		return domain.Errorf(domain.KindUpstream, "Run kubectl get nodes in a terminal to get new credentials. Then test again.", "The cluster refused the credentials (401).")
	case code >= 500 || code == http.StatusTooManyRequests:
		return domain.Errorf(domain.KindUpstream, "Try again later.", "The server had an error (%d).", code)
	}
	return domain.Errorf(domain.KindUpstream, "Check the server address of the context.", "The server rejected the request (%d).", code)
}

func hostname(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

// line changes the error of a check into a failed test line.
func line(err error) (connectors.TestLine, error) {
	if e, ok := domain.AsError(err); ok {
		return connectors.TestLine{State: connectors.TestFailed, Text: e.Detail, Fix: e.Fix}, nil
	}
	return connectors.TestLine{}, err
}

func passed(format string, args ...any) connectors.TestLine {
	return connectors.TestLine{State: connectors.TestPassed, Text: fmt.Sprintf(format, args...)}
}

// Describe gives the fields of a Kubernetes connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	return connectors.Description{
		Name:                 "Kubernetes",
		Description:          "Nodes and volumes",
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		LocalOnly:            true,
		Fields: []connectors.Field{
			{Name: "kubeconfig", Label: "Kubeconfig", Type: connectors.FieldPath, Default: "", LocalPath: true, Help: "Empty: the file that kubectl uses."},
			{Name: "context", Label: "Context", Type: connectors.FieldText, Default: "", Help: "Empty: the current context."},
		},
	}
}

// Check applies the rules of the connector. The kubeconfig and the context have no rules before the test.
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	if _, err := ParseConfig(config); err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	return nil
}

// Target is the context in plain words, for example "Context prod-eks".
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil {
		return ""
	}
	name := cfg.Context
	if name == "" {
		name = currentContext(cfg)
	}
	if name == "" {
		return "Current context"
	}
	return "Context " + name
}
