# CLI and automation

Each feature of the UI also works from the command line. The CLI and the UI call the same core functions, so they give the same numbers. When the server runs, each command sends its work to the server. Without a server, the command opens the workspace itself.

Run `ccd --help` or `ccd COMMAND --help` for all commands and options. See the [CLI reference](../reference/cli.md).

## Common commands

```bash
ccd summary --period last-month --by service
ccd compare --from 2026-08 --to 2026-09 --by service
ccd findings
ccd findings show KEY
ccd review KEY ack
ccd report --period last-month
```

A period is `last-N-days` (for example `last-30-days`), `this-month`, `last-month`, a month such as `2026-09`, a day such as `2026-09-15`, or a range such as `2026-09-01..2026-09-30`. Relative periods end at the reference date of the workspace, which is the last settled day of the data. Thus a script gives the same result on any day for the same data.

## Fetch on a schedule

While `ccd start` runs, the server fetches each ready connection at its interval. Without a server, run `ccd fetch` from a scheduler. With no name, the command fetches from each ready connection. After the last fetch, it starts one analysis run if a fetch imported data, and waits for it.

=== "cron (Linux and macOS)"

    Run `crontab -e` and add a line. This example fetches each hour:

    ```text
    0 * * * * /usr/local/bin/ccd fetch >> ~/ccd-fetch.log 2>&1
    ```

    A cron job has a short `PATH`. Use the full path of `ccd`. The Azure CLI sign-in also needs the folder of `az` in `PATH`:

    ```text
    PATH=/usr/local/bin:/usr/bin:/bin
    0 * * * * ccd fetch >> ~/ccd-fetch.log 2>&1
    ```

=== "launchd (macOS)"

    Save this file as `~/Library/LaunchAgents/io.github.pangan21.ccd-fetch.plist`. Change the path of `ccd` to the output of `which ccd`:

    ```xml title="io.github.pangan21.ccd-fetch.plist"
    <?xml version="1.0" encoding="UTF-8"?>
    <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
    <plist version="1.0">
    <dict>
      <key>Label</key>
      <string>io.github.pangan21.ccd-fetch</string>
      <key>ProgramArguments</key>
      <array>
        <string>/Users/YOU/.local/bin/ccd</string>
        <string>fetch</string>
      </array>
      <key>StartInterval</key>
      <integer>3600</integer>
      <key>StandardOutPath</key>
      <string>/tmp/ccd-fetch.log</string>
      <key>StandardErrorPath</key>
      <string>/tmp/ccd-fetch.log</string>
    </dict>
    </plist>
    ```

    Then load it:

    ```bash
    launchctl load ~/Library/LaunchAgents/io.github.pangan21.ccd-fetch.plist
    ```

`ccd fetch` prints one summary for each connection, for example:

```text
Prometheus: 86,400 samples from Nov 6, 10:00 to Nov 7, 09:50.
AWS billing: 1,204,332 cost records for September and October 2026.
```

A connection that is not ready gives a line with the command that fixes it, for example "AWS billing: skipped. The last test failed. Run ccd connections test 'AWS billing'." The command then exits with code 5.

## Fail a CI job on findings

`ccd findings --fail-on CONDITION` exits with code 10 when a listed finding matches the condition. Use it in a CI pipeline or a cron job that alerts you.

```bash
ccd findings --fail-on "confidence>=high and impact>=100"
```

```text
Error: 4 findings match --fail-on "confidence>=high and impact>=100".
```

- The fields are `confidence`, `risk`, `impact`, `priority`, and `savings`.
- The operators are `>=`, `<=`, `>`, `<`, `=`, `==`, and `!=`.
- `and` joins conditions.
- `savings>=N CUR` compares the expected savings of the optimization findings in the currency CUR, for example `savings>=100 USD`. The currency is necessary, because the tool never compares amounts in different currencies.
- The condition applies to the listed findings only. By default, these are the open findings. `--status` and `--min-confidence` change the list.

An example step of a CI job:

```bash
ccd import ./exports/2026-09/
ccd findings --min-confidence medium --fail-on "savings>=100 USD"
```

`ccd import` imports nothing when more than half of the rows have errors. It then stops with exit code 2, so a mapping that does not fit the file cannot add part of a month to the workspace.

## JSON output

Each command can write JSON with `--json`:

```bash
ccd findings --json | jq -r '.findings[] | [.confidence, .impact.amount, .impact.currency, .title] | @tsv'
ccd findings --json | jq -r '.savings_totals[] | "\(.currency) \(.low.amount) \(.high.amount)"'
```

- An amount is an object with a decimal string and a currency code, for example `{"amount": "321.4464000000", "currency": "USD"}`. It is never a JSON number, so it has no rounding errors.
- `ccd findings --json` has the lists `findings` and `savings_totals`.
- `ccd fetch --json` has the list `fetches`. `ccd connections list --json` has the list `connections`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. |
| 1 | Usage error, for example an unknown option or a value that is not valid. |
| 2 | Data error, for example a file with too many rows with errors, or a name that does not exist. |
| 3 | Another process holds the workspace. |
| 4 | The AI assistant gave no answer, or `ccd ai test` found that the assistant cannot use the model. |
| 5 | A connection test has a failed check, a fetch failed, `ccd fetch` skipped a connection, or Ctrl+C stopped a fetch. |
| 10 | A finding matched the `--fail-on` condition. |

## Secrets in scripts

A script can give a secret with an environment variable in place of the secret store. `ccd connections show NAME` prints the name of the variable, for example `CCD_SECRET_CONNECTION_FBCD98E55A6CFD9E_SECRET`. The AI API key uses `CCD_SECRET_AI_API_KEY`. Set `CCD_SECRET_STORE=file` to use only the file store, for example on a server with no keychain.
