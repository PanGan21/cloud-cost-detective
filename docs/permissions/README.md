# Minimum access of the connectors

Each connector of Cloud Cost Detective uses only read access. The files below give the minimum access for each connector.

| Connector | What it reads | File |
|---|---|---|
| Prometheus | The samples of PromQL queries, through the HTTP query API. | [prometheus.md](prometheus.md) |
| OpenCost | The allocated cost and the CPU and memory use of each workload, through the allocation API. | [opencost.md](opencost.md) |
| Kubernetes | The nodes and the persistent volumes of one cluster. | [kubernetes.md](kubernetes.md) and [kubernetes.yaml](kubernetes.yaml) |
| Docker | The CPU and memory use of the containers on one Docker host. | [docker.md](docker.md) |

## Read-only rule

The tool never changes an external system. The code has no client call that writes to an external system. A guard in the client of each connector permits only the operations that the connector needs. The guard rejects each other operation before it leaves the computer. A connector that needs write permission does not pass code review.
