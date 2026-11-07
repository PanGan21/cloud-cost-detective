package main

import (
	"log/slog"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/docker"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/kubernetes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/opencost"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/prometheus"
)

// builtInConnectors are the connectors of milestone M6 (section 5.9), in the order of the UI.
func builtInConnectors(log *slog.Logger) []connectors.Connector {
	return []connectors.Connector{prometheus.New(log), opencost.New(log), kubernetes.New(log), docker.New(log)}
}
