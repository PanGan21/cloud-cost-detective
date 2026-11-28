# Connection programs

A connection program adds a new type of connection. It fetches data from a source that the built-in connections do not know, for example your CMDB or an internal cost API. It writes the data as files in the generic formats. The tool then imports the files like a file that you import yourself.

A program is a separate executable file. The tool starts it with [hashicorp/go-plugin](https://github.com/hashicorp/go-plugin) and calls it over gRPC.

!!! danger "A program is third-party code"
    A program runs with your user permissions. It can read your files and send data over the network. The tool cannot limit its requests, and the read-only guard of the built-in connections does not apply to it. Enable only programs whose source you trust.

## How the tool uses a program

The tool starts one process for each call, and it stops the process after the call:

| Call | When | Time limit |
|---|---|---|
| `Info` | At the enable, and when the tool needs the description of the connection. It gives the name, the description, and the fields of the connection. | 10 seconds |
| `Test` | At each test of a connection. It gives one line for each check. | 60 seconds |
| `Fetch` | At each fetch. It writes the files into a folder that the tool gives. | 15 minutes |

- The program starts in its plugin folder.
- Its environment has only `PATH`, `HOME`, and `TMPDIR` (`PATH`, `USERPROFILE`, `SystemRoot`, and `TEMP` on Windows). It gets no `CCD_SECRET_*` variable and no cloud variable.
- It gets the settings and the secret of its own connection only.
- Standard output is for the handshake of `go-plugin`. The tool writes each line of standard error to its log with the level `debug`. It replaces the secret of the connection with `[secret]` first.
- On Linux and macOS, the tool stops the process group of the program after each call.
- A program can read local files, so its connections need a server on `127.0.0.1`.

## Tutorial: build a program in Go

In this tutorial, you build the example program `static_inventory` of the repository. It reads a JSON file with a list of resources and writes an inventory file. You install it, add a connection, and fetch the data.

### Before you start

- Install Go 1.25 or later.
- Install `ccd`, and make a test workspace with the sample data:

    ```bash
    ccd workspace create plugin-test
    ccd workspace use plugin-test
    ccd sample
    ```

### Step 1: make the module

```bash
mkdir static_inventory
cd static_inventory
go mod init example.com/static_inventory
```

### Step 2: write the program

Make the file `main.go`:

```go title="static_inventory/main.go"
--8<-- "examples/plugins/static_inventory/main.go"
```

The parts of the code:

- `connector.Serve` in `main` serves the program. It does the handshake with the tool.
- `Info` describes the connection. Each field becomes a field of the connection form in the UI and a field of `ccd connections set`. `TargetField` is the field that names the place of a connection. The connection list shows its value.
- `Test` gives one line for each check: `passed`, `warning`, or `failed`, with a fix for each failure. `Field` names the field that the fix is about.
- `Fetch` writes a gzip CSV file in the [generic inventory format](../reference/file-formats.md#inventory-format) into `req.Dir`. It returns the file with its kind and the number of rows.
- The texts are full sentences. The tool shows them as they are.

Then get the SDK and its dependencies:

```bash
go get github.com/PanGan21/cloud-cost-detective/sdk/connector
go mod tidy
```

### Step 3: write the manifest

Make the file `plugin.yaml` in the same folder:

```yaml title="static_inventory/plugin.yaml"
--8<-- "examples/plugins/static_inventory/plugin.yaml"
```

- `executable` is the name of the program in the folder. On Windows, it ends with `.exe`.
- `permissions` says in plain words what the program reads. The enable dialog shows these lines.
- `produces` gives the kinds of files that a fetch can write: `billing`, `metrics`, or `inventory`.

### Step 4: build the program

```bash
go build -o static_inventory .
```

### Step 5: install and enable the program

```bash
cd ..
ccd plugins install static_inventory
ccd plugins enable static_inventory
```

The enable shows the full fingerprint, the permissions, and a warning:

```text
Enable static_inventory?
Type: Connection program
Version: 1.0.0
Fingerprint: 229d7d444a9b3c2dafaa0901a3afd23fe3db8fcab8c29444b0fe4dd1f2d30150
The program says it reads:
  - The JSON file that the path field names
This program is third-party code. It runs with your user permissions and can send data over the network. The tool cannot limit its requests.
Enable? [y/N] y
Enabled static_inventory. Add a connection with: ccd connections add custom.static_inventory
```

The tool calls `Info` at the enable. If `Info` fails, the plugin stays off.

### Step 6: add a connection

Make the file `resources.json` in your home folder, with a list of resources:

```json title="resources.json"
--8<-- "examples/plugins/static_inventory/testdata/resources.json"
```

Add a connection of the type `custom.static_inventory`:

```bash
ccd connections add custom.static_inventory --name "Test inventory"
```

```text
Added the connection Test inventory.
Failed: The settings have no file. Check the path and the content of the file. Run ccd connections set 'Test inventory' path PATH.
```

The new connection has no file yet, so the test fails. Set the path of the file and test again:

```bash
ccd connections set "Test inventory" path ~/resources.json
ccd connections test "Test inventory"
```

```text
Passed: The file has 3 resources.
```

In the UI, the program is in **Settings** > **Connections** > **Add connection**, in the group **Programs**.

### Step 7: fetch the data

```bash
ccd fetch "Test inventory"
```

```text
Test inventory: 3 records.
```

The fetch imports the file. `ccd imports list` shows the import, and `ccd resources unlinked --source inventory` shows the resources that have no link to the bill yet. While the server runs, the connection fetches again each 24 hours.

After each change of the code, build the program again. Then run `ccd plugins install --replace static_inventory` and enable the program again.

## Fetch rules

The tool gives the program the absolute path of a temporary folder in `FetchRequest.Dir`. It checks each file that the program returns. A file that fails a check makes the fetch fail:

- The path is relative to `Dir`, and the file is inside `Dir`.
- The file is a regular file, not a link or a folder.
- The kind is in `produces` of `plugin.yaml`. Each kind occurs at most one time.
- The file is not larger than the upload size limit of the workspace.

Each file is a gzip CSV file in the generic format of its kind: [billing](../reference/file-formats.md#billing-format), [metrics](../reference/file-formats.md#metrics-format), or [inventory](../reference/file-formats.md#inventory-format). The import uses UTC and skips the rows that are already in the workspace.

`FetchRequest.From` is the end of the previous fetch, or zero before the first fetch. `FetchRequest.To` is the start time of this fetch. Return `FetchedTo` to tell the tool how far the data goes. A program with no days returns zero.

`State` is JSON that the tool gives back at the next fetch, for example a cursor. It is at most 1 MB.

## Limits

| Limit | Value |
|---|---|
| Start and handshake | 10 seconds |
| `Info` | 10 seconds |
| `Test` | 60 seconds, at most 30 lines |
| `Fetch` | 15 minutes, at most 20 notes |
| Each text | 500 characters. A longer text ends with "…". |
| `State` | 1 MB of JSON |
| Fields | The types are `text`, `url`, `path`, `select`, `number`, `list`, and `secret`. A name is a lowercase letter, then lowercase letters, digits, or `_`. At most one field has the type `secret`. |

The tool shows each text of the program on one line. A line break or a tab becomes a space. The tool removes other control characters.

The errors of a program:

| Problem | Text |
|---|---|
| The program does not answer the handshake | "The program cmdb did not start in 10 seconds." |
| The program uses another protocol version | "The program cmdb uses another plugin protocol." |
| A call passes its time limit | "The program cmdb did not answer in 60 seconds." |
| The process stops during a call | "The program cmdb stopped with an error." |
| A file is outside the fetch folder | "The program cmdb gave a file outside its fetch folder." |
| A file has a kind that is not in `produces` | "The program cmdb gave a file of a kind that is not in produces of its plugin.yaml." |

## A connection whose program is off

A disable stops the connections of the program. Their imports stay. A test or a fetch then gives the reason with the command that fixes it:

```text
Test inventory: Needs the plugin static_inventory. Run ccd plugins enable static_inventory.
```

A removal of the program deletes its connections in the current workspace. Their imports stay.

## The gRPC service

The SDK `sdk/connector` implements this service for Go. In another language, implement the service of [proto/connector/v1/connector.proto](https://github.com/PanGan21/cloud-cost-detective/blob/master/proto/connector/v1/connector.proto) and the handshake of `go-plugin`:

| Setting | Value |
|---|---|
| Protocol version | 1 |
| Magic cookie key | `CCD_PLUGIN` |
| Magic cookie value | `ccd-connector-program-v1` |
| Plugin name | `connector` |
| Protocol | gRPC only, with automatic mTLS |

```proto title="proto/connector/v1/connector.proto"
--8<-- "proto/connector/v1/connector.proto"
```

The Go types of the SDK have the same fields as the messages. In the SDK, `Field.Default` is a Go value. In the message, `default_json` is the same value as JSON.
