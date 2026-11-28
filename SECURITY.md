# Security policy

Cloud Cost Detective reads cloud bills and cost data on your computer. A security problem in it can show this data to other people. Thank you for your help to keep the data safe.

## Supported versions

Only the latest release gets security fixes. Install the latest release before you report a problem, and make sure that the problem is still there.

| Version | Security fixes |
|---|---|
| Latest release | Yes |
| Older releases | No |

## Report a vulnerability

Do not report a vulnerability in a public issue, a discussion, or a pull request.

Report it privately with GitHub private vulnerability reporting:

1. Go to the [Security tab](https://github.com/PanGan21/cloud-cost-detective/security) of the repository.
2. Select **Report a vulnerability**.
3. Complete the form.

Put this information in your report:

- The version. To get it, run `ccd --version`.
- The operating system, and how you installed the tool. For example: the release archive, Homebrew, the container image, or a build from source.
- The steps that show the problem.
- The effect. For example: which data another person can read, or which check an attacker can bypass.

Use only made-up data in your report. Do not send a real bill, a real account ID, or a real credential.

## Scope

These parts are in scope:

- **Local API.** The access token, the session cookie, the host validation, the CORS policy, and the bind address.
- **Secrets.** The keychain store and the `secrets.yaml` file. A stored AI API key must go only to its own endpoint. A secret in a log, an error, an API response, or a report is also in scope.
- **Read-only connectors.** The operation guard of each built-in connector. A built-in connector must never write to a cloud account or another external system. The address rules are also in scope: HTTPS for remote addresses, the certificate check, and no redirects.
- **Plugin sandbox.** The YAML rule sandbox, the WASM rule sandbox, and the plugin hash check. A rule plugin must not read files, use the network, or run after its time limit.
- **Untrusted text.** Text from a source file or a plugin must never run as code. This applies to the UI and to the reports.
- **AI privacy.** Real account IDs or resource names that go to a hosted AI provider when sharing is off.
- **Release files.** The release archives, the install script, and the container image.

These parts are not in scope:

- **Connection programs.** A connection program from a plugin is third-party code. It runs with your user permissions and can use the network. The tool tells you this before you enable a program. A program that does these things is not a vulnerability of this tool.
- **Access to your user account.** An attacker with your user account or the access token can read your data.
- **Known limits.** The limits that [docs/architecture.md](docs/architecture.md) gives in section 10, for example the macOS keychain limit.
- **Dependencies.** A vulnerability in a dependency that has no effect on this tool. Report it to the project of the dependency.

## What happens next

The project has one maintainer. These times are goals, not promises:

- We confirm that we received your report in 7 days.
- We give a first assessment in 14 days.
- We try to release a fix in 90 days. A severe problem gets a faster fix.

We keep you informed about the fix. When the fix is in a release, we publish a security advisory. If you agree, the advisory gives your name or handle as the person who found the problem.
