# Workspaces

A workspace is one local folder with all the data of one analysis: the database, the import archive, and the settings. Use one workspace for each set of data that you want to keep apart, for example the sample data and your company.

The default workspace is `~/.cloud-cost-detective/default`. The first command makes it.

## What a workspace holds

| File or folder | Content |
|---|---|
| `ccd.duckdb` | The database: cost records, metrics, inventory, findings, settings, connections, reports, and the AI log. It has the permission `0600`. |
| `archive/` | A copy of each imported file, and the rejected rows of each import. |
| `server.json` | The port, the process ID, and the access token of the running server. The tool deletes it at stop. |
| `secrets.yaml` | Secrets, only when no system keychain is available. It has the permission `0600`. |

The database never holds an API key, a password, or a token. See [Security and privacy](../security.md).

## Manage workspaces

```bash
ccd workspace list
ccd workspace create demo
ccd workspace use demo
ccd workspace delete demo
```

- `create` makes a new, empty workspace in `~/.cloud-cost-detective/NAME`.
- `use` selects the workspace for the next commands and for the next `ccd start`.
- `delete` deletes the folder with its database and import archive. It also deletes the secrets of the workspace from the system keychain. You cannot undo it.
- You cannot use the name `plugins`. The plugin folder uses it.

To use a workspace in another folder for one command, add `--workspace FOLDER`:

```bash
ccd --workspace ~/projects/acme-costs summary
ccd start --workspace ~/projects/acme-costs
```

Settings, **Workspace** in the browser shows the name and the folder of the current workspace. To use another workspace, start `ccd start` with the `--workspace` option.

## One process at a time

Only one process can write to a workspace. When the server runs, each CLI command sends its work to the server. Without a server, the command opens the database itself. If another command holds the workspace, the command stops with exit code 3:

```text
Error: Another ccd command uses this workspace. Wait for the other command to end, then run this command again.
```

## Workspace settings

```bash
ccd settings get
ccd settings set settle_window_days 3
ccd settings export settings.yaml
ccd settings import settings.yaml
```

| Setting | Default | Meaning |
|---|---|---|
| `settle_window_days` | 2 | The newest days that can still change. Rules do not use them. 0 to 14. |
| `lookback_window_days` | 90 | The days that the rules examine. |
| `reporting_time_zone` | The time zone of the computer | The time zone of times in the UI, the CLI, and reports. |
| `upload_limit_bytes` | 2147483648 (2 GB) | The largest file that the browser can upload. |
| `number_format` | `system` | The number format of the UI. |
| `theme` | `system` | `system`, `light`, or `dark`. |

The AI settings are not part of `ccd settings`. Use `ccd ai`. See [AI assistant](ai-assistant.md).

## Back up a workspace

Stop the server and each running command. Then copy the workspace folder. Before each database migration of a new version, the tool also writes a backup copy of the database.
