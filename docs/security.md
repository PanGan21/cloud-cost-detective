# Security and privacy

Cloud Cost Detective runs on your computer and reads data only. This page says what leaves your computer, and when.

## The short version

- The tool sends no telemetry.
- With no connection and no hosted AI provider, no data leaves your computer.
- The tool never changes your cloud infrastructure. The built-in connectors send only read requests, and a guard blocks each other request.
- The BigQuery connector sends query jobs. A query job only reads, but BigQuery bills the bytes that it reads. Each Cost Explorer request costs about 0.01 USD.
- The AI assistant is off by default. When you enable it, it sends your questions to its provider. A hosted AI provider gets data only after your consent, and only aggregated, redacted results.
- A connection program from a plugin is third-party code. The tool cannot limit its requests.

## What leaves the computer, and when

| Part | Off by default | Where data goes | What goes |
|---|---|---|---|
| File imports | Not applicable | Nowhere | Nothing. The tool reads the file locally. |
| Usage connections: Prometheus, OpenCost, Kubernetes, Docker | Yes. The tool has no connection after its installation. | The address of the connection | Read requests only. The answers stay on your computer. |
| Billing connections and quick starts | Yes | The storage or the API of the cloud provider, and its sign-in service | Read requests only. |
| AI assistant on this computer | Yes | Your local model | Redacted, aggregated evidence. It stays on your computer. |
| Hosted AI provider | Yes | The endpoint that you configure | Your question and redacted, aggregated evidence, after your consent. |
| YAML and WASM rule plugins | Yes. Each is off until you enable it. | Nowhere | Nothing. They run in a sandbox with no network. |
| Connection programs (plugins) | Yes. Each is off until you enable it. | Anywhere | The program has your user permissions. |

## The read-only design

The tool never makes a change to a cloud account, a cluster, or a host. These controls enforce it:

1. **No write code.** The connectors call only read operations. A CI test searches the source for write operations of cloud SDKs and fails on a match.
2. **An operation guard.** Each connector lists the exact operations that it needs. A guard in its client blocks each other request before it leaves the computer. For example, the Kubernetes guard permits only `GET` of the version, the nodes, and the persistent volumes. The BigQuery guard permits only the two fixed SELECT queries of the connector.
3. **Minimum access.** The permission policies give only read access. Even a defect in the guard cannot write with these policies.
4. **No setup actions.** The tool never creates the export or the access. "How to create the export" shows the steps and the policies. You do the steps with your own permissions.

## Permission policies

Each connector has a page with its minimum read-only access:

| Connector | Policy |
|---|---|
| Prometheus | [prometheus.md](permissions/prometheus.md) |
| OpenCost | [opencost.md](permissions/opencost.md) |
| Kubernetes | [kubernetes.md](permissions/kubernetes.md) and [kubernetes.yaml](permissions/kubernetes.yaml) |
| Docker | [docker.md](permissions/docker.md) |
| AWS billing export | [aws-export.md](permissions/aws-export.md) and [aws-export.json](permissions/aws-export.json) |
| Azure billing export | [azure-export.md](permissions/azure-export.md) |
| Google Cloud billing export | [bigquery.md](permissions/bigquery.md) |
| AWS cost totals | [aws-cost-api.md](permissions/aws-cost-api.md) and [aws-cost-api.json](permissions/aws-cost-api.json) |
| Azure cost totals | [azure-cost-api.md](permissions/azure-cost-api.md) |

The UI shows the same policy with **Show the policy** in the panel of each connection. See also the [overview of the policies](permissions/README.md).

## The local server

- **Bind address.** The server binds to `127.0.0.1` by default. Other computers cannot reach it. With another `--host`, the tool shows a warning. It also stops imports from local paths. Connections that read local files or use the sign-in of this computer also stop.
- **Access token.** The server makes a new random access token at each start. It opens the browser with the token in the address. The UI then keeps the token in an `HttpOnly`, `SameSite=Strict` cookie. Each API request needs the cookie or the token. A link without the token shows "No access to this app".
- **Host check.** The server rejects requests for other host names. This stops DNS rebinding attacks from web pages.
- **No CORS.** Other web pages cannot read the answers of the API.
- **The token file.** The CLI reads the token from `server.json` in the workspace. The file has the permission `0600`.

## Secrets

The tool keeps API keys, passwords, tokens, and keys in a secret store, never in the database. It reads a secret from these places, in this order:

1. An environment variable with the prefix `CCD_SECRET_`, for example `CCD_SECRET_AI_API_KEY`.
2. The system keychain.
3. The file `secrets.yaml` in the workspace, with the permission `0600`. The tool uses it when no keychain is available, or when `CCD_SECRET_STORE=file`.

More rules:

- The API never returns a secret. Logs, errors, and fetch results never contain a secret, a token, or a header.
- A stored secret goes only to the address that you stored it for. A change of the address deletes the secret.
- `ccd connections set-secret` and `ccd ai set-key` read the secret from standard input, never from an argument.
- `ccd workspace delete` also deletes the secrets of the workspace from the keychain.
- A connection reads the AWS config, the Azure CLI, the gcloud sign-in, or the kubeconfig at each use. It never copies them or their credentials.

Known limit: on macOS, the keychain library gives the secret to `/usr/bin/security` as an argument. A process list can show it for a short time.

## Data in files and reports

- The database and the archive have the permission `0600`.
- The tool never trusts text from billing data. Reports escape it. The HTML report has no scripts and a strict Content-Security-Policy. The CSV report stops spreadsheet formulas.
- A report with hidden IDs stores no real IDs. See [Redaction](concepts/redaction.md).

## The AI assistant

- The assistant is off by default. All other parts work without it.
- A hosted endpoint must use `https`. Before the first question to a new hosted endpoint, the tool shows what the question sends and asks for consent.
- Account IDs and resource IDs become stand-in names unless you share them. Only the tag keys of the allowlist go. Raw billing rows, metric labels, connection settings, and secrets never go.
- The model can call only read-only tools. Text in your data cannot make the tool change anything.
- The AI log keeps each request and response on your computer. Thus you can see all data that the tool sent.

See [AI assistant](guides/ai-assistant.md).

## Plugins

| Plugin type | Trust |
|---|---|
| Mapping profile | Data only. It needs no enable. |
| YAML rule | Off until you enable it. It runs one SELECT query in a sandbox with no file access and no network. It can read your cost data but cannot send it anywhere. |
| WASM rule | Off until you enable it. It runs with no file system, no network, and no environment variables, with 256 MB of memory and 10 seconds. |
| Connection program | Off until you enable it. It is third-party code with your user permissions. It can use the network and your files. The tool cannot limit its requests. |

The enable pins the SHA-256 hash of the plugin files. A changed file disables the plugin until you enable it again. The hash shows that the files did not change. It does not show who wrote them. See [Plugins](plugins/index.md).

## Report a security problem

Do not open a public issue for a security problem. Follow the [security policy](https://github.com/PanGan21/cloud-cost-detective/security/policy) of the repository.
