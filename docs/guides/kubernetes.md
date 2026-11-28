# Kubernetes and Prometheus

Three usage connections give the data that the optimization rules need:

| Connection | What it reads | What the tool makes from it | Rules that use it |
|---|---|---|---|
| OpenCost | The allocation API of OpenCost | Requests and use of each workload, and the allocated cost | Kubernetes requests |
| Kubernetes | The nodes and the persistent volumes of one cluster | Inventory records | Unattached storage, Oversized instances (instance type) |
| Prometheus | PromQL queries | CPU, memory, and GPU metrics | Idle compute, Oversized instances, Idle GPUs |

All three use only GET requests. A guard in the tool blocks each other request before it leaves the computer. A new connection fetches nothing until you save it and its test passes.

!!! note "Connections need history"
    Prometheus and OpenCost read up to 60 days of history at the first fetch. The Kubernetes API keeps no history. Thus the Kubernetes connection gets its history from fetches over time. The rules need samples on 14 days of the last 30 days.

## OpenCost

[OpenCost](https://www.opencost.io/) gives the requests, the use, and the allocated cost of each workload. The tool supports OpenCost 1.113 and later.

1. OpenCost runs in the cluster. Start a port forward on your computer:

    ```bash
    kubectl port-forward -n opencost service/opencost 9003
    ```

2. Add the connection:

    ```bash
    ccd connections add opencost
    ```

    The default address is `http://127.0.0.1:9003`. A successful test says "Connected to OpenCost at 127.0.0.1:9003. It has data for the cluster prod-eks."

3. Set the currency of your OpenCost configuration. OpenCost does not send it. The default is `USD`:

    ```bash
    ccd connections set OpenCost currency EUR
    ```

The connection reads one request for each hour. It writes four metrics for each workload and hour, and one cost record for each workload, cost part, and day. The cost parts are `cpu`, `memory`, `gpu`, `storage`, `network`, and `load_balancer`. A workload ID has the form `<cluster>/<namespace>/<controller kind>/<controller name>`, for example `prod-eks/shop/deployment/checkout`.

| Field | Default | Value |
|---|---|---|
| `url` | `http://127.0.0.1:9003` | The address of OpenCost. |
| `auth` | `none` | `none`, `basic`, or `bearer`. |
| `username` | Empty | For `basic`. |
| `ca_file` | Empty | A PEM file with more CA certificates. |
| `currency` | `USD` | The currency of your OpenCost configuration. |
| `label_keys` | `app`, `application`, `team`, `env`, `environment`, `project` | The labels that become tags. At most 20. |

!!! info "Allocated cost"
    OpenCost gives each workload a share of the cost of its nodes. The tool shows this cost with the cost kind "allocated". Totals never add allocated cost to actual cost, because it is a share of the actual cost. Anomaly rules do not read allocated cost.

See [OpenCost permissions](../permissions/opencost.md).

## Kubernetes

The Kubernetes connection lists the nodes and the persistent volumes. It uses your kubeconfig, the same as `kubectl`.

```bash
ccd connections add kubernetes
```

| Field | Default | Value |
|---|---|---|
| `kubeconfig` | Empty: `$KUBECONFIG`, else `~/.kube/config` | The path of the kubeconfig file. |
| `context` | Empty: the current context | A context of the file. |

```bash
ccd connections set Kubernetes context prod-eks
ccd connections test Kubernetes
```

A successful test says "Connected to Kubernetes v1.31.2 with the context prod-eks." and "Nodes: the tool can list them."

- The tool reads the kubeconfig at each test and fetch. It never copies the file or its credentials.
- The context must check the certificate of the cluster and must not use a proxy. The tool refuses `insecure-skip-tls-verify` and `proxy-url`.
- A node becomes an inventory record with the instance ID from `spec.providerID`, for example `i-0abc12`. A volume uses its volume handle, for example `vol-0abc12`. A volume that no node lists is not attached.
- The connection needs a server on `127.0.0.1`, because a kubeconfig can run a sign-in command.

### A read-only role

The tool needs only the verb `list` on `nodes` and `persistentvolumes`. [kubernetes.yaml](../permissions/kubernetes.yaml) gives a `ClusterRole` named `ccd-reader` and a `ClusterRoleBinding` to the group `ccd-readers`:

```bash
kubectl apply -f https://raw.githubusercontent.com/PanGan21/cloud-cost-detective/master/docs/permissions/kubernetes.yaml
```

See [Kubernetes permissions](../permissions/kubernetes.md) for how to make a kubeconfig for a user of that group.

## Prometheus

The Prometheus connection reads the HTTP query API of Prometheus, or of a compatible server such as Thanos or VictoriaMetrics.

```bash
ccd connections add prometheus
```

The default address is `http://127.0.0.1:9090`. An address that is not on this computer must use `https`. For a server in a cluster, use a port forward, for example `kubectl port-forward -n monitoring service/prometheus 9090`.

### Default queries

| Label | Metric name | Expression | Alias label |
|---|---|---|---|
| CPU | `cpu_utilization_pct` | `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))` | `instance` |
| Memory | `memory_utilization_pct` | `100 * (1 - avg by (instance) (node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes))` | `instance` |
| GPU | `gpu_utilization_pct` | `avg by (Hostname) (DCGM_FI_DEV_GPU_UTIL)` | `Hostname` |

The CPU and memory queries need the node exporter. The GPU query needs the NVIDIA DCGM exporter. A GPU query with no series is normal without GPU nodes.

To change the queries, write a YAML file and set it with `@FILE`:

```yaml title="queries.yaml"
- label: CPU
  metric: cpu_utilization_pct
  expression: 100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle", job="node"}[5m])))
  alias_label: instance
- label: Memory
  metric: memory_utilization_pct
  expression: 100 * (1 - avg by (instance) (node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes))
  alias_label: instance
```

```bash
ccd connections set Prometheus queries @queries.yaml
```

Each query has the four fields `label`, `metric`, `expression`, and `alias_label`. The metric must be a metric name of the tool (see [Metrics and inventory](metrics-and-inventory.md)). A connection has 1 to 20 queries. For a count metric, use `increase(...[5m])`, so that each sample counts the events of one step.

The fetch reads one request for each query and each UTC day, with a step of 5 minutes. Each series must have its alias label, and one alias must have one series.

### Sign-in

| Field | Values |
|---|---|
| `auth` | `none` (default), `basic`, or `bearer` |
| `username` | For `basic` |
| `ca_file` | A PEM file with more CA certificates |

Store the password or the token with `ccd connections set-secret Prometheus`. A change of the address deletes the stored secret, so a secret never goes to another server. See [Prometheus permissions](../permissions/prometheus.md).

### Link the metrics to the bill

Prometheus names a server `10.0.3.4:9100` or `i-web-2:9100`. The bill uses an instance ID or an ARN. The rules use a metric only when its name has a link to a billing resource. Add a pattern such as `*:9100` to `*`, or link a name by hand. See [Metrics and inventory](metrics-and-inventory.md#resource-matching).

## Fetch and schedule

While the server runs, it fetches each ready connection at its interval. The default is every 24 hours. Change the interval in the panel of the connection, or with `ccd connections set NAME interval_hours N` (0 to 168). The value 0 means "only when you run it".

Without a server, run `ccd fetch` from a scheduler. See [CLI and automation](cli-automation.md).

## Common problems

| Message | Fix |
|---|---|
| Nothing answers at 127.0.0.1:9090. | Start the server, or start `kubectl port-forward` to it. Then test again. |
| The certificate of prom.example.com is not trusted. | Add the CA file of the server with `ccd connections set NAME ca_file PATH`. |
| Query 1 gives series with no alias label. | Group the query by its alias label, for example `avg by (instance) (...)`. |
| Query 2 gives more than 2,000 series. | Add a filter to the query, for example `{job="node"}`. |
| OpenCost has no allocation data yet. | OpenCost needs about 1 hour of data after its start. |
| No kubeconfig at ~/.kube/config. | Run `ccd connections set Kubernetes kubeconfig PATH` with the path of your kubeconfig. |
| Nodes: no access (403). | Give this user a ClusterRole that permits the verb list on nodes and persistentvolumes. |
| The kubeconfig skips the certificate check for this cluster. | Add the CA of the cluster to the kubeconfig. Then remove `insecure-skip-tls-verify`. |
| The login command of the kubeconfig failed. | Run `kubectl get nodes` in a terminal to get new credentials. Then test again. |
