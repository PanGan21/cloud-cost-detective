# Redaction

Redaction replaces real identifiers with stand-in names, such as `account-1` or `resource-17`. The tool uses it for reports with hidden IDs and for the AI assistant. The same redactor serves both.

## What gets a stand-in name

| Identifier | Stand-in name |
|---|---|
| Account IDs and sub-account IDs | `account-1`, `account-2`, ... |
| Resource IDs and resource names | `resource-1`, `resource-2`, ... |
| Names of metrics and inventory resources | A resource stand-in name |
| Connection names and targets (AI questions only) | `connection-1`, ... |

A Kubernetes cluster is an account, a namespace is a sub-account, and a workload is a resource. Thus they get stand-in names too.

One real value always has the same stand-in name, in all reports, all conversations, and the AI log. The map of the names stays in the workspace database. It never leaves the computer. A deletion of the AI log keeps it. A deletion of the workspace deletes it.

## Tags

Only the tag keys of the allowlist keep their values. The default keys are `env`, `environment`, `team`, `project`, `app`, and `application`. Change them in **Settings**, **AI assistant**, **Tag keys to share**, or with `ccd ai set tag_keys env,team`.

- In a report with hidden IDs, a tag with another key keeps its key. Its value becomes "hidden", for example `owner=hidden`.
- The AI provider gets no tag with another key.
- Metric and inventory labels never go in a report or to the AI provider.

## How a match works

Redaction finds each known identifier in each text, for example in titles, evidence, next steps, and formulas.

- A match starts and ends at a word boundary. Thus the ID `db` does not change `mongodb`.
- A match ignores case, and `-` and `_` match each other.
- The tool first removes control characters and format characters, such as a zero-width space. Thus such a character cannot hide an ID.

## Reports

With **Hide account and resource IDs** (`ccd report --redact`), the tool applies the stand-in names before it stores the report. Thus the stored report never holds the real IDs, and a later download shows the same names. A redacted report has no finding keys, because a key comes from the real scope.

## The AI assistant

Before each request to the AI provider:

1. Account IDs and resource IDs become stand-in names, unless you select **Share account IDs** or **Share resource IDs and names**.
2. Known IDs in your question become stand-in names too.
3. Raw billing rows never go. Only aggregated results go.

When the answer comes back, the tool changes the stand-in names back to the real names before it shows the answer. An unknown stand-in name gets the note "Not in evidence".

Cloud providers, services, regions, and SKUs go as they are, after the same identifier scan. See [AI assistant](../guides/ai-assistant.md).
