# Connection permissions

Each built-in connection uses read access only. The pages below give the minimum access of each connection type. Give the tool this access and no more.

| Connection | Type | What it reads | Access |
|---|---|---|---|
| Prometheus | `prometheus` | The samples of PromQL queries, through the HTTP query API | [Prometheus](../permissions/prometheus.md) |
| OpenCost | `opencost` | The allocated cost and the CPU and memory use of each workload | [OpenCost](../permissions/opencost.md) |
| Kubernetes | `kubernetes` | The nodes and the persistent volumes of one cluster | [Kubernetes](../permissions/kubernetes.md), [kubernetes.yaml](../permissions/kubernetes.yaml) |
| Docker | `docker` | The CPU and memory use of the containers on one Docker host | [Docker](../permissions/docker.md) |
| AWS billing export | `aws_export` | The files of an AWS data export or of a Cost and Usage Report, in an S3 bucket | [AWS billing export](../permissions/aws-export.md), [aws-export.json](../permissions/aws-export.json) |
| Azure billing export | `azure_export` | The FOCUS files of a Cost Management export, in a blob container | [Azure billing export](../permissions/azure-export.md) |
| Google Cloud billing export | `bigquery` | The rows of the billing export table in BigQuery, through two fixed queries | [Google Cloud billing export](../permissions/bigquery.md) |
| AWS cost totals | `aws_cost_api` | The daily totals by service and account, through the Cost Explorer API | [AWS cost totals](../permissions/aws-cost-api.md), [aws-cost-api.json](../permissions/aws-cost-api.json) |
| Azure cost totals | `azure_cost_api` | The daily totals by service and subscription, through the Cost Management Query API | [Azure cost totals](../permissions/azure-cost-api.md) |

The `.json` and `.yaml` files are policies that you can apply as they are.

For a billing connection, `ccd connections setup NAME` prints the setup steps with the policy for the fields of the connection. `ccd connections setup NAME --out DIR` writes the steps and the policy files to a folder. In the UI, the connection panel has the same steps.

## Read-only rule

The tool never changes an external system. A guard in the client of each connection permits only the operations that the connection needs. The guard rejects each other operation before it leaves your computer. A test in CI fails on each write call of a cloud SDK in the code of the connections.

A [connection program](../plugins/connector-programs.md) is not a built-in connection. The guard does not apply to it.
