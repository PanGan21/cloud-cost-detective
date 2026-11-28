# AI assistant

The AI assistant answers questions about your costs in plain language. It is optional and off by default. All other parts of the tool work fully without it.

![The Ask panel](../assets/screens/ask-light.png#only-light)
![The Ask panel](../assets/screens/ask-dark.png#only-dark)

The assistant never calculates a number itself. The tool calculates all numbers and gives them to the model as evidence. The model only writes the text. Then the tool checks each number of the answer against the evidence.

## Select a model

The assistant works with each API that is compatible with the OpenAI chat-completions format.

| Where the model runs | Examples | Data |
|---|---|---|
| On this computer | [Ollama](https://ollama.com), [llama.cpp](https://github.com/ggml-org/llama.cpp) server | All data stays on this computer. No consent is necessary. |
| Hosted | OpenAI and other compatible providers | Questions and their evidence go to the provider, after your consent. |

An endpoint is local when its host is `localhost` or a loopback address. Each other endpoint is a hosted endpoint. It must use `https`.

## Configure a model on this computer

=== "Ollama"

    1. Install [Ollama](https://ollama.com) and get a model:

        ```bash
        ollama pull llama3.1:8b
        ```

    2. Configure and test the assistant. The default address is Ollama on this computer, `http://127.0.0.1:11434/v1`:

        ```bash
        ccd ai set model llama3.1:8b
        ccd ai test
        ccd ai set enabled true
        ```

=== "llama.cpp"

    1. Start the server of llama.cpp with a model, for example on port 8080:

        ```bash
        llama-server -m model.gguf --port 8080
        ```

    2. Configure and test the assistant:

        ```bash
        ccd ai set endpoint http://127.0.0.1:8080/v1
        ccd ai set model model
        ccd ai test
        ccd ai set enabled true
        ```

In the browser, open **Settings**, then **AI assistant**. Select **On this computer**, type the model name, and select **Save and test model**. After a passed test, enable the AI assistant.

## Configure a hosted model

1. Set the endpoint and the model:

    ```bash
    ccd ai set endpoint https://api.openai.com/v1
    ccd ai set model MODEL
    ```

2. Store the API key. The command reads the key from standard input and does not show it in a terminal:

    ```bash
    ccd ai set-key
    ```

3. Test the model and enable the assistant:

    ```bash
    ccd ai test
    ccd ai set enabled true
    ```

In the browser, select **Hosted** in **Settings**, **AI assistant**. Type the address, the model, and the API key. Then select **Save and test model**.

The tool keeps the API key in the system keychain, or in a file with the permission `0600` when no keychain is available. The key never goes in the database. The tool sends a stored key only to the endpoint that you stored it for. You can also set the key with the environment variable `CCD_SECRET_AI_API_KEY`.

## The model test

`ccd ai test` and **Save and test model** send two fixed test prompts. The result sets the mode:

| Result | Mode | What happens |
|---|---|---|
| Tool calls and JSON work | Tool mode | The model selects the data that it needs. |
| Only JSON works | Guided mode | The tool selects the data for each type of question. The model only writes the answer. |
| JSON does not work | Not available | The Ask panel cannot use this model. |

`ccd ai test` stops with exit code 4 when the result is Not available.

Many small local models work only in guided mode. Guided mode still gives good answers, because the tool selects the evidence.

## Ask a question

Select **Ask** in the top bar, or press `a`. Type a question, for example "Why did spending change last month?". On a finding page, **Ask about this** asks about that finding.

The answer has four sections:

- **From your data**: facts, each with evidence links such as `[E1]`.
- **Possible causes**: each with a "Test it" line.
- **Not known**: data that the answer needs but does not have.
- **Next steps**.

A number that does not match the evidence gets the note "Not in evidence". A conversation holds up to 10 questions. **What was sent** shows the exact requests.

From the command line:

```bash
ccd ask "Why did spending change last month?"
```

The command prints the four sections and then the evidence list. It stops with exit code 4 when the assistant gives no answer, and with exit code 2 when the workspace has no cost data. Add `--conversation ID` to ask a follow-up question.

## Privacy and consent

Before data goes to the AI provider, the tool applies these rules:

- **Account IDs** become stand-in names, such as `account-1`, unless you select **Share account IDs**.
- **Resource IDs and names** become stand-in names, such as `resource-17`, unless you select **Share resource IDs and names**.
- **Tags** go only for the tag keys of the allowlist. The default keys are `env`, `environment`, `team`, `project`, `app`, and `application`.
- **Billing rows** never go. Only aggregated results go.
- **Metric and inventory labels**, connection settings, and secrets never go.
- The tool replaces known IDs in your question too.

Before the first question to a new hosted endpoint, the panel shows **Before you send**. It lists what the question sends and what it does not send. In guided mode, **Show full data** shows the exact evidence. Select **Send** to give consent for that endpoint. A local endpoint needs no consent.

With `ccd ask` and `ccd report --ai`, a terminal asks "Send? [y/N]". `--yes` gives the consent in a script.

| Setting | Default | `ccd ai set` key |
|---|---|---|
| Share account IDs | Off | `share_account_ids` |
| Share resource IDs and names | Off | `share_resource_ids` |
| Tag keys to share | `env`, `environment`, `team`, `project`, `app`, `application` | `tag_keys` |
| Ask before each new AI provider | On | `ask_before_new_provider` |
| Context size of the model | 8192 tokens | `context_tokens` |
| Maximum size of an answer | 1024 tokens | `answer_tokens` |
| Time limit of one request | 120 seconds | `request_timeout_seconds` |

See [Redaction](../concepts/redaction.md) and [Security and privacy](../security.md).

## The AI log

The tool keeps a local record of each question and each AI report paragraph, with the exact requests and responses. It never stores headers, so it never stores the API key.

- In the browser: **Settings**, **AI assistant**, **View AI log**.
- From the command line: `ccd ai log`.
- **Delete AI log** deletes the log and all conversations. `ccd ai delete-log` deletes them permanently at once. The map of stand-in names stays, so the names stay the same.

## Common problems

| Message | Fix |
|---|---|
| The AI assistant is off. | Run `ccd ai set model NAME`, then `ccd ai test`, then `ccd ai set enabled true`. |
| Nothing answers at 127.0.0.1:11434. | Start the AI provider, or check the address. |
| You can enable the assistant only after the model test passes. | Run `ccd ai test` first. |
| The address is not on this computer, so it must use https. | Use an https endpoint, or use an SSH tunnel to localhost. |
| The stored API key is for https://... | Type the API key for this AI provider with `ccd ai set-key`. |
| The model did not return a valid answer. | Try again or change the words of the question. A larger model can help. |
