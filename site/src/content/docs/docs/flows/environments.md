---
title: "Environments and secrets in Sleuth flows"
description: "Keep per-environment values and secrets out of Sleuth flows with env files and environment variables."
sidebar:
  label: Environments and secrets
  order: 3
---

Per-environment values live in an env file, passed with `-env`:

```yaml
vars:
  base_url: ${BASE_URL}            # ${VAR} is expanded from the process environment; unset is an error
secrets: [APP_PASSWORD]            # names of env vars; values are never written to evidence
contracts:
  api: ${API_OPENAPI_URL}          # OpenAPI documents (URL, or a file path relative to this file)
databases:
  ledger: ${LEDGER_DATABASE_URL}   # connection strings, used only by nodes that name them
  events: ${EVENTS_MONGO_URL}
brokers:
  kafka: ${KAFKA_BROKERS}          # host:port, comma-separated
```

## Secrets

`secrets:` lists names of process environment variables. A flow reads them as `{{ .secrets.NAME }}`. Their values are
masked in the evidence file, the printed report, error messages, JUnit XML and the dashboard, including in
percent-encoded form and through template functions such as `b64enc`.

Credentials the run obtains on its own are masked too: the token in an `Authorization` header (`Bearer ***`), cookie
values in `Cookie` and `Set-Cookie`, and API-key headers (`X-Api-Key`, `Api-Key`, `X-Auth-Token`, `X-Access-Token`).
So a session from a login step never reaches the evidence in clear. Values under 8 characters are left alone.

A missing secret is a setup error (exit 2) before anything runs.

## One flow, several environments

Because values come from the env file, the same flow runs against local, staging and production-like environments:

```sh
sleuth run -env staging.env.yaml checkout.flow.yaml
```

Keep env files with real hosts and credentials out of version control (`*.local`, `.env`).
