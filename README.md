# Cloud Cost Detective

Cloud Cost Detective is a local tool that reads your cloud bill and explains it. It shows where your money goes, what changed from one period to the next, and which records make each number.

- **Local.** It runs on your computer. Your billing data stays on your computer.
- **Read-only.** It reads billing files. It never changes your cloud infrastructure.
- **No account needed.** It needs no cloud credentials, no hosted service, and no AI key.

## What it does

- Imports billing files: CSV, compressed CSV (`.csv.gz`), and Parquet. The column names follow the FinOps Open Cost and Usage Specification (FOCUS). A mapping step matches other column names.
- Finds duplicate rows, so a second import of the same data never counts a cost two times.
- Shows the cost of a month, the change from the month before, and the services that explain the change.
- Answers free cost questions in Explore, by service, account, resource, region, tag, and period.
- Opens the billing records behind every amount, with the source file and row.
- Keeps each currency separate. It never adds amounts in different currencies.
- Finds cost anomalies, for example a spike, a new service, or a higher price for each unit. Each finding has its evidence, impact, confidence, risk, and next steps. You can acknowledge, dismiss, or resolve a finding.
- Exports a report of a period as HTML, Markdown, CSV, or JSON. The HTML report prints to PDF. A report can show stand-in names in place of account IDs, resource IDs, and resource names.
- Answers questions about your costs with an optional AI assistant. Each answer shows the evidence that it uses.

This release covers milestones 1 to 4: billing analysis, findings, reports, and the AI assistant. [docs/architecture.md](docs/architecture.md) describes the full design.

## AI assistant

The AI assistant is optional. It is off by default. All other parts of the tool work when it is off.

- **Local or hosted.** The assistant uses a model on this computer, for example with Ollama or llama.cpp. It can also use a hosted AI provider with an API that is compatible with the OpenAI chat-completions format.
- **Private by default.** The tool sends only the evidence of a question, never your billing files. Stand-in names replace account IDs, resource IDs, and resource names. Before the first question to a new hosted endpoint, the tool shows what it sends and asks you.
- **Checked answers.** The tool compares the numbers of each answer with the evidence. It marks a number that is not in the evidence. The AI log shows each question and the data that went to the AI provider.

To configure it, open **Settings**, then **AI assistant**. Enter the model name, then select **Save and test model**. When the test passes, set the **AI assistant** switch to on. In the terminal, `ccd ai set model NAME`, `ccd ai test`, and `ccd ai set enabled true` do the same steps.

## Requirements

- Go 1.25 or later
- Node.js 24 or later, with npm
- A C compiler, because the DuckDB driver uses cgo. On macOS, install the Xcode command line tools. On Linux, install `gcc`.

## Build and run

1. Build the program. This command builds the web UI and puts it inside the program:

   ```sh
   make build
   ```

2. Start the program:

   ```sh
   ./bin/ccd start
   ```

   The program starts a server on `127.0.0.1:8740` and opens your browser. The address has an access token. Only this computer can open it.

3. In the browser, select **Try with sample data**. The sample is 120 days of made-up costs for a small team.

4. To use your own bill, drop a file on the page. Or, under **Import a billing file**, select **Choose a file**.

To stop the program, press `Ctrl+C` in the terminal.

## Command line

The program also works from the terminal. When the server runs, the commands use it. Otherwise they open the workspace directly.

| Command | Action |
|---|---|
| `ccd start` | Start the local server and open the browser. |
| `ccd sample` | Import the synthetic sample data. |
| `ccd import PATH` | Import a billing file or a folder of billing files. |
| `ccd imports` | List, show, or delete imports. |
| `ccd summary` | Print a spend summary. |
| `ccd compare --from P1 --to P2` | Print a period comparison with the price and volume split. |
| `ccd analyze` | Run all enabled rules and update the findings. |
| `ccd findings` | List the findings, highest priority first. `--fail-on` gives exit code 10 for a match, for CI pipelines. |
| `ccd review KEY ack\|dismiss REASON\|resolve\|undo` | Acknowledge, dismiss, or resolve a finding, or undo its last review action. |
| `ccd rules` | Show the rules, or change a rule parameter. |
| `ccd report` | Export a report. The default is an HTML report of the last full month, in the file `report-<period>.html`. With `--redact`, `-ids-hidden` comes before the extension, for example `report-2026-09-ids-hidden.html`. With `--ai`, the report has one AI paragraph for each currency. |
| `ccd ask "QUESTION"` | Ask the AI assistant a question about your costs. The command prints the answer and its evidence. |
| `ccd ai` | Show or change the AI settings, test the model, and manage the API key and the AI log. |
| `ccd mappings` | List, export, or import mapping profiles. |
| `ccd settings` | Show or change the workspace settings. |
| `ccd jobs` | Show or cancel jobs. |
| `ccd workspace` | List, create, select, or delete workspaces. |

Add `--json` to a command for JSON output. Add `--help` to a command for its options.

## Workspaces

A workspace is a folder with one database file and the copies of your imported files. The workspaces are in `~/.cloud-cost-detective`. To use a different folder, add `--workspace PATH` to a command.

## Development

| Task | Command |
|---|---|
| Run the Go and web tests | `make test` |
| Format and lint | `make lint` |
| Write the API schema again after an API change | `make openapi` |
| Run the end-to-end tests (after `make build`) | `go test -tags e2e ./e2e/` |

To change the web UI with live reload, use two terminals:

1. Start the server and allow the development server to use it:

   ```sh
   ./bin/ccd start --no-browser --allow-host localhost:5173
   ```

2. Start the development server:

   ```sh
   cd web && npm run dev
   ```

3. Open `http://localhost:5173/?token=TOKEN`. Use the token from the address that the first terminal shows.

To run the browser smoke test:

```sh
cd e2e/browser
npm ci
npx playwright install chromium
npx playwright test
```

The billing test needs a build that talks to fake cloud services. Build it before the test, else the test skips:

```sh
make web
go build -tags fakecloud -o bin/ccd-fakecloud ./cmd/ccd
```

The billing tests of `go test -tags e2e ./e2e/` use the same build. They read it from `bin/ccd-fakecloud` or from the path in `CCD_FAKECLOUD_BIN`. Without it, they skip. The tests of the billing connectors with the service and the fake S3 server need the same tag:

```sh
go test -tags fakecloud ./internal/connectors/...
```

The fakecloud build sends the requests of the billing connectors to the fake cloud. It does not change the AWS sign-in. A role profile or an AWS IAM Identity Center (SSO) profile thus sends requests to the real AWS sign-in services: STS, SSO, and SSO OIDC. For this reason, the tests use only access keys or profiles with static keys.

## Documentation

- [docs/architecture.md](docs/architecture.md): components, data model, API, and user interface.
- [AGENTS.md](AGENTS.md): the rules for code, comments, and commits in this repository.

## License

The code is under the [MIT License](LICENSE). The bundled Atkinson Hyperlegible fonts are under the SIL Open Font License. Their license texts are in [web/public/licenses](web/public/licenses).
