package kubernetes

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// Test runs the checks of section 5.9.8. It stops at the first failed check.
func (k *Connector) Test(ctx context.Context, c connectors.Connection) (connectors.TestResult, error) {
	var r connectors.TestResult
	fail := func(err error) (connectors.TestResult, error) {
		l, err := line(err)
		if err != nil {
			return connectors.TestResult{}, err
		}
		r.Lines = append(r.Lines, l)
		return r, nil
	}
	cfg, err := ParseConfig(c.Config)
	if err != nil {
		return fail(err)
	}
	cl, err := loadCluster(cfg)
	if err != nil {
		return fail(err)
	}
	cs, err := k.clients(cl, c.ID)
	if err != nil {
		return fail(err)
	}
	v, err := cs.version(ctx)
	if err != nil {
		return fail(problem(ctx, err, cl.host, "Version"))
	}
	r.Lines = append(r.Lines, passed("Connected to Kubernetes %s with the context %s.", v, cl.context))

	one := metav1.ListOptions{Limit: 1}
	checks := []struct {
		what string
		list func() error
	}{
		{"Nodes", func() error { _, err := cs.core.Nodes().List(ctx, one); return err }},
		{"Persistent volumes", func() error { _, err := cs.core.PersistentVolumes().List(ctx, one); return err }},
	}
	for _, ch := range checks {
		if err := ch.list(); err != nil {
			l, err := line(problem(ctx, err, cl.host, ch.what))
			if err != nil {
				return connectors.TestResult{}, err
			}
			r.Lines = append(r.Lines, l)
			continue
		}
		r.Lines = append(r.Lines, passed("%s: the tool can list them.", ch.what))
	}
	return r, nil
}
