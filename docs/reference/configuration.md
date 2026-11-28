# Configuration

Cloud Cost Detective works with no configuration. This page lists the folders, the files, the environment variables, the flags of `ccd start`, and the workspace settings.

## Folders and files

All data is in the folder `~/.cloud-cost-detective`:

```text
~/.cloud-cost-detective/
├── current             the name of the current workspace
├── default/            the default workspace
│   ├── ccd.duckdb      the database: costs, findings, settings, reports, and the AI log
│   ├── archive/        a copy of each imported file
│   ├── secrets.yaml    secrets, only when no keychain is available
│   ├── server.json     the port, the process ID, and the access token of the running server
│   └── .lock           the lock of a CLI command that runs with no server
├── <workspace>/        each other workspace
└── plugins/            the plugins of all workspaces
```

- A workspace is a folder with its own data and settings. `ccd workspace create NAME` makes the folder `~/.cloud-cost-detective/NAME`. `ccd workspace use NAME` makes it the current workspace.
- The global flag `--workspace DIR` uses the workspace in another folder for one command.
- On Linux and macOS, the files of a workspace get the permission `0600`.
- `ccd workspace delete NAME` deletes the folder, the database, the import archive, the AI log, the secrets in the keychain, and `secrets.yaml`.
- `plugins` is a reserved name. It is the [plugin folder](../plugins/index.md#the-plugin-folder).

Only one process can open the database of a workspace for changes. When the server runs, the CLI sends its commands to the server. When no server runs, the CLI opens the database itself. A second command at the same time stops with exit code 3: "Another ccd command uses this workspace. Wait for the other command to end, then run this command again."

## Environment variables

| Variable | Use |
|---|---|
| `CCD_SECRET_AI_API_KEY` | The API key of the AI provider. It has priority over the stored key. |
| `CCD_SECRET_CONNECTION_<ID>_SECRET` | The secret of a connection, for example a token or a password. `ccd connections show NAME` prints the full name of the variable. |
| `CCD_SECRET_STORE` | Set it to `file` to keep the secrets only in `secrets.yaml` and never use the keychain. `file` is the only value. The container image sets it. |
| `TZ` | The default of the reporting time zone. Without it, the tool uses the time zone of the computer. |
| `KUBECONFIG` | The kubeconfig of a Kubernetes connection with an empty `kubeconfig` field. The default is `~/.kube/config`. |
| `AWS_CONFIG_FILE`, `AWS_SHARED_CREDENTIALS_FILE` | The shared AWS files of an AWS connection with the sign-in `profile`, the same as for the AWS CLI. |

The tool ignores these variables:

- `AWS_PROFILE` and the AWS key variables. The field `profile` of the connection names the profile.
- `GOOGLE_APPLICATION_CREDENTIALS`. With the sign-in `adc`, the tool reads only the file of `gcloud auth application-default login`.
- `HTTP_PROXY` and `HTTPS_PROXY`. The connections do not use a proxy.

### Where the secrets are

The tool reads a secret from these sources, in this order:

1. The environment variable with the prefix `CCD_SECRET_`.
2. The keychain of the operating system, with the service `cloud-cost-detective`.
3. The file `secrets.yaml` in the workspace folder. The tool does not read it if its permission is broader than `0600`.

A save from the UI or the CLI writes to the keychain. If no keychain is available, for example on Linux with no Secret Service, the save writes to `secrets.yaml`. The UI and `ccd ai status` show which source holds each secret. The API, the logs, and the reports never show a secret.

## Flags of ccd start

```text
ccd start [--host H] [--port P] [--allow-host NAME] [--no-browser]
```

| Flag | Default | Use |
|---|---|---|
| `--host` | `127.0.0.1` | The address to bind to. |
| `--port` | `8740` | The port to listen on. |
| `--allow-host` | | Also accept requests for this host name, for example a proxy. You can give the flag more than one time. |
| `--no-browser` | | Do not open the browser. |

!!! warning "Bind to 127.0.0.1"
    With another address, the server shows a warning. Other computers can reach the server, so keep the access token secret. The server also disables the features that read local files:

    - Imports from a local path.
    - Kubernetes and Docker connections, and connections with a CA file.
    - Connection programs.
    - Billing connections with the sign-in of this computer.

The container image binds to `0.0.0.0` inside the container. Publish the port on the loopback address of the host only: `-p 127.0.0.1:8740:8740`. The image keeps its data in the volume `/data`.

## Workspace settings

Each workspace has its own settings. Change them in **Settings** in the UI, or with `ccd settings`:

```bash
ccd settings
ccd settings set settle_window_days 3
```

| Key | Default | Range | Use |
|---|---|---|---|
| `settle_window_days` | `2` | 0 to 14 | The last days before the end of the data that can still change. Rules ignore these days, and charts mark them as provisional. |
| `lookback_window_days` | `90` | 7 to 365 | The days that the event rules examine, up to the reference date. |
| `reporting_time_zone` | The time zone of the computer | An IANA name, for example `Europe/Berlin` | The time zone of the times in the UI and the CLI. |
| `upload_limit_bytes` | `2147483648` (2 GB) | 1048576 or more | The largest file that the browser can upload. |
| `number_format` | `system` | `system`, or a BCP 47 locale such as `en-US` or `de-DE` | The number format of the UI. `system` uses the locale of the browser. |
| `theme` | `system` | `system`, `light`, or `dark` | The theme of the UI. |

A change of `settle_window_days` or `lookback_window_days` starts an analysis run.

`ccd settings export FILE` writes the settings to a YAML file. `ccd settings import FILE` reads them, for example into a new workspace. The AI settings are not part of `ccd settings`. Use `ccd ai`.
