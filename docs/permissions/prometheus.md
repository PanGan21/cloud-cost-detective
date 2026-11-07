# Prometheus connector: minimum access

The Prometheus connector reads the samples of PromQL queries. It reads the HTTP query API of Prometheus or of a compatible server, for example Thanos or VictoriaMetrics.

## The two requests

| Request | Use |
|---|---|
| `GET <base>/api/v1/query` | The test. It runs the query `1` and each query of the connection at the current time. |
| `GET <base>/api/v1/query_range` | The fetch. It runs each query for one UTC day with a step of 5 minutes. |

`<base>` is the path of the address of the connection, for example `/prometheus`. It is empty for an address with no path.

The tool sends only these two requests. A guard in the tool blocks each other request before it leaves the computer. The tool needs no admin API. It does not read the configuration, the targets, the rules, or the alerts of Prometheus.

## A proxy that permits only these requests

Prometheus has no access control of its own. For a control outside the tool, put a proxy in front of Prometheus. This nginx configuration permits only the two requests. It needs a user name and a password. It refuses each other request with the status 403.

```nginx
server {
    listen 9091 ssl;
    ssl_certificate     /etc/nginx/prometheus.crt;
    ssl_certificate_key /etc/nginx/prometheus.key;

    auth_basic           "Prometheus";
    auth_basic_user_file /etc/nginx/ccd.htpasswd;

    location = /api/v1/query {
        limit_except GET { deny all; }
        proxy_pass http://127.0.0.1:9090;
    }

    location = /api/v1/query_range {
        limit_except GET { deny all; }
        proxy_pass http://127.0.0.1:9090;
    }

    location / {
        return 403;
    }
}
```

Do these steps:

1. Make the password file with `htpasswd -c /etc/nginx/ccd.htpasswd ccd`.
2. Enter `https://<host>:9091` as the address of the connection.
3. Set the sign-in to `basic`, the user name to `ccd`, and type the password.
4. If the certificate of the proxy does not come from a public CA, enter the CA file of the certificate in the CA file field.

The tool sends the password only to the address of the connection. A change of the address deletes the stored password.

## A server in a Kubernetes cluster

Prometheus often runs in a cluster with no public address. Start a port forward on the computer of the tool:

```text
kubectl port-forward -n monitoring service/prometheus 9090:9090
```

Change `monitoring` and `prometheus` to the namespace and the name of the Prometheus service. Then use the default address `http://127.0.0.1:9090`. An address on this computer can use `http`. Each other address must use `https`.
