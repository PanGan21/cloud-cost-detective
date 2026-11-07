package docker

import (
	"context"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Test runs the checks of section 5.9.9. It stops at the first failed check.
func (k *Connector) Test(ctx context.Context, c connectors.Connection) (connectors.TestResult, error) {
	cl, err := k.open(ctx, c)
	if err != nil {
		return failed(err)
	}
	h, err := cl.host(ctx)
	if err != nil {
		return failed(err)
	}
	running, err := cl.containers(ctx)
	if err != nil {
		return failed(err)
	}
	text := fmt.Sprintf("Connected to Docker %s on %s. %s.", cl.version, h.Name, plural(len(running), "container runs", "containers run"))
	return connectors.TestResult{Lines: []connectors.TestLine{{State: connectors.TestPassed, Text: text}}}, nil
}

func failed(err error) (connectors.TestResult, error) {
	e, ok := domain.AsError(err)
	if !ok {
		return connectors.TestResult{}, err
	}
	return connectors.TestResult{Lines: []connectors.TestLine{{State: connectors.TestFailed, Text: e.Detail, Fix: e.Fix}}}, nil
}
