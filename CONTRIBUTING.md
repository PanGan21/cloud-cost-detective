# Contributing to Cloud Cost Detective

Thank you for your help. This file tells you how to build the project, run the tests, and send a change.

## Ways to help

- **Report a bug.** Use the [bug report form](https://github.com/PanGan21/cloud-cost-detective/issues/new?template=bug_report.yml).
- **Ask for a feature.** Use the [feature request form](https://github.com/PanGan21/cloud-cost-detective/issues/new?template=feature_request.yml).
- **Ask for a billing source.** A billing source is a cloud provider or a billing file format. Use the [new billing source form](https://github.com/PanGan21/cloud-cost-detective/issues/new?template=new_billing_source.yml).
- **Write a plugin.** A plugin adds a mapping profile, a rule, or a connection program. You do not need a change to this repository. Refer to [Write a plugin](#write-a-plugin).
- **Ask a question.** Use [GitHub Discussions](https://github.com/PanGan21/cloud-cost-detective/discussions).
- **Report a security problem.** Do not open a public issue. Follow [SECURITY.md](SECURITY.md).

Before you start a large change, open an issue or a discussion. Then we can agree on the design before you write the code.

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

   The program starts a server on `127.0.0.1:8740` and opens your browser.

3. In the browser, select **Try with sample data**.

To stop the program, press `Ctrl+C` in the terminal.

## Tests and checks

Run the tests and the lint checks before you send a change. The CI runs the same checks on each pull request.

| Task | Command |
|---|---|
| Run the Go and web tests | `make test` |
| Format and lint | `make lint` |
| Write the API schema again after an API change | `make openapi` |
| Make the gRPC code again after a change to `proto/` | `make proto` |
| Run the end-to-end tests (after `make build`) | `go test -tags e2e ./e2e/` |

### Web UI with live reload

To change the web UI with live reload, use two terminals:

1. Start the server and let the development server use it:

   ```sh
   ./bin/ccd start --no-browser --allow-host localhost:5173
   ```

2. Start the development server:

   ```sh
   cd web && npm run dev
   ```

3. Open `http://localhost:5173/?token=TOKEN`. Use the token from the address that the first terminal shows.

### Browser tests

The browser tests use Playwright:

```sh
cd e2e/browser
npm ci
npx playwright install chromium
npx playwright test
```

### Tests with a fake cloud

The billing tests need a build that sends its requests to fake cloud services. Make this build before the tests. If it is not there, the billing tests skip:

```sh
make web
go build -tags fakecloud -o bin/ccd-fakecloud ./cmd/ccd
```

The billing tests of `go test -tags e2e ./e2e/` use the same build. They read it from `bin/ccd-fakecloud` or from the path in `CCD_FAKECLOUD_BIN`. The tests of the billing connectors with the fake S3 server need the same tag:

```sh
go test -tags fakecloud ./internal/connectors/...
```

The fakecloud build does not change the AWS sign-in. A role profile or an AWS IAM Identity Center (SSO) profile thus sends requests to the real AWS sign-in services. For this reason, the tests use only access keys or profiles with static keys. Never use real cloud credentials in a test.

## Project rules

### Design

- **Correctness first, then simplicity.** Do not exchange correctness or simplicity for speed or a clever solution.
- **The specification is the source of truth.** [docs/architecture.md](docs/architecture.md) describes the components, the data model, the API, and the UI. Read the parts that your change touches. If your change makes the behavior different, update the specification in the same pull request.
- **Read-only.** The tool never writes to a cloud account or to another external system. A CI test searches the connector code for write calls and fails on a match. Do not add a write call.
- **Local and private.** The tool sends no telemetry. It sends data only to the connections and the AI provider that the user configures.
- **Simple interface.** Each screen has one primary action. Use plain words and good defaults, so that the user changes nothing to get a useful result.

### Code

- Read the code near your change first. Use its style, names, and patterns.
- Make small changes. Change only what your task needs. If you find a different problem, open an issue for it.
- Write small functions with one job and clear names. Use plain data and plain functions, not class hierarchies.
- Handle each error. An error message says what went wrong and how to correct it.
- Do not add dead code or code in comments. Add a dependency only when it removes real complexity.
- Write a comment only when the reason is not clear from the code. Keep it short.
- Tests examine behavior and edge cases, not the details of the implementation.

### Words

The documentation, the UI texts, the CLI texts, the error messages, and the comments use the structure rules of [ASD-STE100 Simplified Technical English](https://www.asd-ste100.org/):

- Use short sentences: 25 words or fewer, and 20 words or fewer in a list.
- Use the active voice.
- Do not use semicolons or phrasal verbs, for example "set up" or "find out".
- Use one word for one meaning. The glossary in section 1 of [docs/architecture.md](docs/architecture.md) gives the terms.
- Use sentence case for headings and labels.

### Commits

- Each commit has one purpose. It builds and passes the tests.
- Use [Conventional Commits](https://www.conventionalcommits.org/):

  ```text
  <type>(<optional scope>): <summary>

  <optional body: why you made the change>
  ```

  - Types: `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`, `ci`, `chore`, `style`, `revert`.
  - Summary: imperative mood, lowercase, no period, 72 characters or fewer.
  - Breaking change: add `!` after the type or scope, and a `BREAKING CHANGE:` footer.

## Add a billing source

There are three ways to read a new billing source. Use the first way that works:

1. **Mapping profile.** The tool can read most cost files in CSV, compressed CSV, or Parquet. A mapping profile tells it which column is which field. You can save a profile in the import flow, or share it as a plugin. The built-in profiles are in [mappings/](mappings/).
2. **Connection program.** A connection program gets billing data from an API or a storage service. It is a plugin, so it needs no change to this repository.
3. **Built-in connector.** A built-in connector is part of the program. It must follow all the read-only rules of section 10.1 of [docs/architecture.md](docs/architecture.md). Open a [new billing source](https://github.com/PanGan21/cloud-cost-detective/issues/new?template=new_billing_source.yml) issue first, because a built-in connector also needs a change to the specification.

In an issue or a test file, use only made-up values. Do not attach a real bill. Use account IDs such as `111122223333` and names such as `example-bucket`.

## Add a rule

A rule finds anomalies or waste in the cost data.

- **As a plugin.** Write a YAML rule or a WASM rule. It runs in a sandbox and needs no change to this repository.
- **As a built-in rule.** Open a feature request first. A built-in rule needs:
  - a description in section 5.4 or 5.5 of [docs/architecture.md](docs/architecture.md),
  - the code in `internal/detection/rules/`, with its next steps,
  - the four rule tests of section 10.4 of [docs/architecture.md](docs/architecture.md),
  - an update of the expected findings of the sample data, if the rule finds something in the sample.

## Write a plugin

The [plugin documentation](docs/plugins/) tells you how to write each plugin type. The [examples/plugins/](examples/plugins/) folder has one working example of each type. The Go SDK for WASM rules is in [sdk/rule/](sdk/rule/). The Go SDK for connection programs is in [sdk/connector/](sdk/connector/).

To share a plugin, publish it in your own repository. Users install it with `ccd plugins install PATH`.

## Pull requests

1. Fork the repository and make a branch from `master`.
2. Make your change. Add or update the tests. Update [docs/architecture.md](docs/architecture.md) and the user documentation if the behavior changes.
3. Run `make test` and `make lint`.
4. Open a pull request and complete the template.

The maintainer reviews each pull request. The review examines these items:

- The change is correct, and the tests show it.
- The change agrees with [docs/architecture.md](docs/architecture.md).
- The change keeps the tool local and read-only.
- The change is small and has one purpose.
- The texts follow the word rules.

The maintainer can ask for changes. When the CI passes and the review is complete, the maintainer merges the pull request.

## License

Cloud Cost Detective is under the [MIT License](LICENSE). When you send a contribution, you agree that it is under the same license.

## Code of conduct

This project follows the [Contributor Covenant](CODE_OF_CONDUCT.md). Be kind and respectful.
