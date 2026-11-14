# Minimum access of the connectors

Each connector of Cloud Cost Detective uses only read access. The files below give the minimum access for each connector.

| Connector | What it reads | File |
|---|---|---|
| Prometheus | The samples of PromQL queries, through the HTTP query API. | [prometheus.md](prometheus.md) |
| OpenCost | The allocated cost and the CPU and memory use of each workload, through the allocation API. | [opencost.md](opencost.md) |
| Kubernetes | The nodes and the persistent volumes of one cluster. | [kubernetes.md](kubernetes.md) and [kubernetes.yaml](kubernetes.yaml) |
| Docker | The CPU and memory use of the containers on one Docker host. | [docker.md](docker.md) |
| AWS billing export | The files of an AWS data export or of a Cost and Usage Report, in an S3 bucket. | [aws-export.md](aws-export.md) and [aws-export.json](aws-export.json) |
| Azure billing export | The FOCUS files of a Cost Management export, in a blob container. | [azure-export.md](azure-export.md) |
| Google Cloud billing export | The rows of the billing export table in BigQuery, through two fixed queries. | [bigquery.md](bigquery.md) |
| AWS cost totals | The daily totals by service and account, through the Cost Explorer API. | [aws-cost-api.md](aws-cost-api.md) and [aws-cost-api.json](aws-cost-api.json) |
| Azure cost totals | The daily totals by service and subscription, through the Cost Management Query API. | [azure-cost-api.md](azure-cost-api.md) |

## Read-only rule

The tool never changes an external system. The code has no client call that writes to an external system. A guard in the client of each connector permits only the operations that the connector needs. The guard rejects each other operation before it leaves the computer. A connector that needs write permission does not pass code review.
