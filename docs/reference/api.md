# Local API

`ccd start` serves the UI and a JSON API under `/api/v1`. The UI and the CLI use the same API. Scripts and plugins can use it too. The API is on your computer only: by default, the server binds to `127.0.0.1:8740`.

## Access token

The server makes a new random access token at each start. Each API request needs it.

- The browser gets the token from the address that `ccd start` prints, for example `http://127.0.0.1:8740/?token=...`. The UI then keeps the token in a cookie.
- A script sends the token in the header `Authorization: Bearer <token>`.
- The server writes the token, its port, and its process ID to `server.json` in the workspace folder. The file has the permission `0600`. The CLI reads the token from this file.

This example reads the token and the port of the default workspace, and gets the spend summary of September 2026:

```bash
server=~/.cloud-cost-detective/default/server.json
token=$(sed -n 's/.*"token": "\(.*\)".*/\1/p' "$server")
port=$(sed -n 's/.*"port": \([0-9]*\).*/\1/p' "$server")

curl -s "http://127.0.0.1:$port/api/v1/query/summary" \
  -H "Authorization: Bearer $token" \
  -H "Content-Type: application/json" \
  -d '{"period": {"from": "2026-09-01", "to": "2026-09-30"}}'
```

A request with no token or a wrong token gets `401`:

```json
{"type": "about:blank", "title": "Unauthorized", "status": 401,
 "detail": "No access to this app.", "fix": "Open this app from the address that ccd start printed."}
```

The server also checks the `Host` header. It accepts only `127.0.0.1:<port>`, `localhost:<port>`, and the host names of `ccd start --allow-host`. Thus a web page cannot reach the API through DNS rebinding. The server sends no CORS headers.

## Conventions

1. **Money.** Each amount is an object with a decimal string and a currency code, for example `{"amount": "412.2000000000", "currency": "USD"}`. The API never sends money as a JSON number.
2. **Errors.** Errors use the Problem Details format ([RFC 9457](https://www.rfc-editor.org/rfc/rfc9457)) with the content type `application/problem+json`. Each error has `type`, `title`, and `detail`. The extra field `fix` tells you how to correct the problem. A request with fields that are not valid lists each field in `errors`. An error never repeats a value of the request.
3. **Long tasks.** An endpoint that starts a job returns `202 Accepted` and the job. `GET /api/v1/jobs/{id}` gives the state of the job.
4. **Versions.** The UI, the CLI, and the server are one program, so they always have the same version. A breaking change of the API needs a new prefix, for example `/api/v2`.
5. **Unknown paths.** A path under `/api/` with no endpoint gets `404` with "No API endpoint has this path." A path with an endpoint for another method gets `405` with the header `Allow`.
6. **Request checks.** A request with no body, where the operation needs one, gets `400` with "The request has no body." A period whose `to` is before its `from` gets `422` with "period.to must not be before period.from."

Examples of errors:

```json
{"type": "request-invalid", "title": "Unprocessable Entity", "status": 422,
 "detail": "period.to must not be before period.from.", "fix": "Use a period.to on or after period.from."}
```

```json
{"type": "request-invalid", "title": "Unprocessable Entity", "status": 422,
 "detail": "The request has a field that is not known.", "fix": "Correct the value, then try again.",
 "errors": [{"message": "The request has a field that is not known.", "location": "body"}]}
```

A job, for example after `POST /api/v1/analysis-runs`:

```json
{"job": {"id": "69ace65378b01685", "kind": "analysis_run", "status": "queued", "progress": 0,
         "message": "Waiting to start", "created_at": "2026-11-28T09:27:50.922519Z"}}
```

## OpenAPI schema

The server gives its OpenAPI schema at `/api/v1/openapi.json`. This request also needs the token. The schema below is the schema of this version of the documentation. [Download openapi.json](openapi.json).

The analytics endpoints under `/api/v1/query/` are also the analytics functions of [WASM rules](../plugins/wasm-rules.md#analytics-functions).

<swagger-ui src="openapi.json"/>
