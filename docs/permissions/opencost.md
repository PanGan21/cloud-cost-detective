# OpenCost connector: minimum access

The OpenCost connector reads the allocated cost and the CPU and memory use of each workload of a Kubernetes cluster. It reads the allocation API of OpenCost.

## The one request

| Request | Use |
|---|---|
| `GET <base>/allocation` | The test reads one day for the cluster. The fetch reads each hour for each workload. |

`<base>` is the path of the address of the connection. It is empty for an address with no path.

The tool sends only this request. A guard in the tool blocks each other request before it leaves the computer.

## Version

The connector supports OpenCost 1.113 and later. The API of OpenCost changes between versions. The tests of the connector use answers in the format of OpenCost 1.113.

## Port forward

OpenCost runs in the cluster and has no public address. Start a port forward on the computer of the tool:

```text
kubectl port-forward -n opencost service/opencost 9003
```

Then use the default address `http://127.0.0.1:9003`. The user of `kubectl` needs only the permission to make a port forward to this service. An address on this computer can use `http`. Each other address must use `https`.

## Settings of OpenCost

**Currency.** OpenCost does not send the currency of its amounts. Set the field `currency` of the connection to the currency of the prices in the configuration of OpenCost. The default is `USD`. A change of the field applies only to the days that the connection did not fetch yet.

**Cluster ID.** The setting `CLUSTER_ID` of OpenCost gives the cluster ID. The tool uses it as the billing account and as the first part of each workload ID, for example `prod-eks/shop/deployment/checkout`. Give each cluster its own ID, and do not change it later. A changed ID gives new workload IDs.
