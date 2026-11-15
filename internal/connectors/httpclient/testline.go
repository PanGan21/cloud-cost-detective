package httpclient

import (
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// SecretLine is the failed test line of a connection that needs a secret and has none (section 5.9.2).
// ok is true when the connection needs no secret or has one.
func SecretLine(auth, secret string) (line connectors.TestLine, ok bool) {
	if auth == AuthNone || secret != "" {
		return connectors.TestLine{}, true
	}
	if auth == AuthBearer {
		return connectors.TestLine{State: connectors.TestFailed, Text: "Add the token for this address.", Fix: FixStoreToken}, false
	}
	return connectors.TestLine{State: connectors.TestFailed, Text: "Add the password for this address.", Fix: FixStorePassword}, false
}

// ErrorLine is the failed test line of an error.
func ErrorLine(err error) connectors.TestLine {
	if e, ok := domain.AsError(err); ok {
		return connectors.TestLine{State: connectors.TestFailed, Text: e.Detail, Fix: e.Fix, Transient: connectors.IsTransient(err)}
	}
	return connectors.TestLine{State: connectors.TestFailed, Text: "The test had an error.", Fix: "Report this problem."}
}
