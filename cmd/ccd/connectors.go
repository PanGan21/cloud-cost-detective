package main

import (
	"log/slog"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awscostapi"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsexport"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azurecostapi"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azureexport"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/bigquery"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/docker"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/kubernetes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/opencost"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/prometheus"
)

// builtInConnectors are the connectors of milestones M6 (section 5.9) and M8 (section 5.12), in the order of the UI.
func builtInConnectors(log *slog.Logger) []connectors.Connector {
	return []connectors.Connector{
		prometheus.New(log), opencost.New(log), kubernetes.New(log), docker.New(log),
		awsexport.New(log), azureexport.New(log), bigquery.New(log), awscostapi.New(log), azurecostapi.New(log),
	}
}
