# Plugins

Plugins add new file formats, new rules, and new data sources to Cloud Cost Detective. You do not need to change the tool or build it again.

## Plugin types

| Type | What it adds | How it runs | What it can read |
|---|---|---|---|
| [Mapping profile](mapping-profiles.md) | A mapping for the columns of a billing, metrics, or inventory file | Data. It runs no code. | Nothing |
| [YAML rule](yaml-rules.md) | A rule that is one SQL query and a finding template | A separate DuckDB database in a separate process, with no file and no network access | A copy of the daily cost and the daily metric values |
| [WASM rule](wasm-rules.md) | A rule with its own logic, in WebAssembly | A WebAssembly sandbox with no file system, no network, and no environment variables | Only the analytics functions that the tool gives it |
| [Connection program](connector-programs.md) | A new type of connection that fetches data | A separate program that the tool calls over gRPC | The network and your files, with your user permissions |

Each plugin gets the ID `custom.<name>`. A rule plugin has the rule ID `custom.<name>`. A program has the connection type `custom.<name>`. A built-in ID never starts with `custom.`, so a plugin ID never collides with a built-in ID.

The repository has one example of each type in [examples/plugins](https://github.com/PanGan21/cloud-cost-detective/tree/master/examples/plugins). The tutorials use them.

## Trust

A plugin can see your cost data. Thus the tool does not run a rule or a program until you enable it.

- **Mapping profiles** are data. They are always on.
- **YAML rules and WASM rules** run in a sandbox. They can read your cost data, but they cannot send it anywhere. You enable each one in each workspace.
- **Connection programs** are third-party code. A program runs with your user permissions. It can read your files and send data over the network. The tool cannot limit its requests. You enable each one in each workspace.

The enable pins the fingerprint of the plugin files: a SHA-256 hash of all files in the plugin folder. If a file changes after the enable, the tool disables the plugin. You must enable it again to trust the new files.

!!! warning "Plugins have no signatures"
    The fingerprint shows only that the files did not change after you enabled the plugin. It does not show who wrote them. Install plugins only from sources that you trust. Read the files before you enable a plugin.

### Plugin states

| State in the CLI | Meaning |
|---|---|
| On | You enabled the plugin, and the files did not change after the enable. |
| Off | You did not enable the plugin, or you disabled it. |
| Off: the files changed | The files changed after the enable. The tool turned the plugin off. |
| Not valid | The plugin has a problem. The tool does not load it. `ccd plugins show NAME` gives each problem with its fix. |

## The plugin folder

All plugins are in the folder `~/.cloud-cost-detective/plugins`. Each plugin has its own folder with the manifest `plugin.yaml`. The folder name must be the plugin name.

```text
~/.cloud-cost-detective/plugins/
├── acme_billing/
│   └── plugin.yaml
├── nat_gateway_cost/
│   └── plugin.yaml
├── weekend_cost/
│   ├── plugin.yaml
│   └── rule.wasm
└── static_inventory/
    ├── plugin.yaml
    └── static_inventory
```

All workspaces use the same plugins. Each workspace keeps its own trust: a plugin that is on in one workspace is off in a new workspace.

The plugin folder is next to the workspace folders. Thus `plugins` is a reserved name, and you cannot make a workspace with this name.

The tool reads the folder at each start, at each analysis run, and each time that the plugin list opens. A plugin that you copy into the folder by hand appears with no restart.

## The manifest

Each `plugin.yaml` starts with the same keys. The tool rejects a key that it does not know.

| Key | Types | Rules |
|---|---|---|
| `format` | All | Must be `ccd-plugin/1`. |
| `name` | All | 1 to 48 characters: a lowercase letter, then lowercase letters, digits, or `_`. It must be the same as the folder name. |
| `type` | All | `mapping`, `yaml_rule`, `wasm_rule`, or `connector_program`. |
| `version` | All | 1 to 32 characters: letters, digits, `.`, `+`, and `-`, for example `1.0.0`. |
| `description` | All | 1 to 200 characters. One sentence that says what the plugin does. |
| `profile` | `mapping` | The mapping profile. See [Mapping profiles](mapping-profiles.md). |
| `rule` | `yaml_rule`, `wasm_rule` | The rule definition. See [YAML rules](yaml-rules.md) and [WASM rules](wasm-rules.md). |
| `module` | `wasm_rule` | The path of the `.wasm` file in the folder, for example `rule.wasm`. |
| `executable` | `connector_program` | The path of the program in the folder. On Windows, the name ends with `.exe`. |
| `permissions` | `connector_program` | 1 to 10 lines in plain words. Each line says what the program reads. The enable dialog shows them. |
| `produces` | `connector_program` | 1 to 3 of `billing`, `metrics`, and `inventory`. The kinds of files that the program can write. |

Each text of the manifest is one line. Only `rule.query` can have line breaks and tabs. A control character, for example ESC or a zero-width space, makes the plugin not valid.

### Limits of a plugin folder

- A folder has at most 200 files and 512 MB. A WASM module has at most 64 MB.
- A folder can contain only regular files. A symbolic link makes the plugin not valid.
- `module` and `executable` must be paths inside the folder.
- On Linux and macOS, the file of `executable` must have the permission to execute.

## Install a plugin

The UI does not install plugins. Use the CLI, or copy the plugin folder into the plugin folder by hand.

```bash
ccd plugins install examples/plugins/nat_gateway_cost
```

```text
Installed nat_gateway_cost 1.0.0 (YAML rule). Enable it with: ccd plugins enable nat_gateway_cost
```

- `PATH` is a plugin folder. For a mapping profile or a YAML rule, `PATH` can also be one `plugin.yaml` file. The command then makes the folder.
- The command checks the plugin first. A plugin with a problem is not installed. The command prints each problem with its fix and exits with code 1.
- The command needs no server, and it runs no plugin code.
- A plugin with the same name gives exit code 2. Add `--replace` to replace it. If the files change, a plugin that was on gets the state "Off: the files changed".

## Enable a plugin

=== "UI"

    1. Open **Settings**, then **Plugins**.
    2. Select **Enable** in the row of the plugin.
    3. Read the dialog. It shows the type, the version, the description, and the fingerprint. For a program, it also shows what the program says it reads.
    4. Select **Enable plugin**.

=== "CLI"

    ```bash
    ccd plugins enable nat_gateway_cost
    ```

    The command prints the same details as the dialog and asks `Enable? [y/N]`. In a script with no terminal, add `--yes`.

    ```text
    Enable nat_gateway_cost?
    Type: YAML rule
    Version: 1.0.0
    Fingerprint: bed7bc935ba6
    This rule runs in a sandbox. It can read your cost data but cannot send it anywhere.
    Enabled nat_gateway_cost. An analysis run starts now.
    ```

The enable of a rule starts an analysis run. The findings of the rule then appear in the findings list. The enable of a program adds its type to the connection types. Add a connection with `ccd connections add custom.<name>` or in **Settings** > **Connections**.

## Disable and remove a plugin

=== "UI"

    In **Settings** > **Plugins**, select **Disable** or **Remove** in the row of the plugin.

=== "CLI"

    ```bash
    ccd plugins disable nat_gateway_cost
    ccd plugins remove nat_gateway_cost
    ```

| Type | After a disable or a removal |
|---|---|
| Mapping profile | You cannot disable it. A removal deletes the profile. Imports keep their mapping. |
| YAML rule, WASM rule | The rule does not run. Its findings stay in the list. Its limits stay, so a new install of the same name gets them again. |
| Connection program | A disable stops its connections until you enable it again. A removal deletes its connections in this workspace. Their imports stay. |

A removal deletes the plugin folder. It has no undo.

## Check a plugin

`ccd plugins list` shows each plugin with its type, version, and state. `ccd plugins show NAME` shows one plugin with its fingerprint, its limits, and each problem with its fix. For a YAML rule, it also shows the query.

```bash
ccd plugins show nat_gateway_cost
```

`ccd analyze` names each plugin rule that did not run, with the reason. A rule that fails does not stop the analysis run. The other rules continue.

```text
Did not run: Message queue cost (plugin queue_cost). The plugin files changed. Run ccd plugins enable queue_cost.
```

The full list of commands and exit codes is in the [CLI reference](../reference/cli.md#ccd-plugins).
