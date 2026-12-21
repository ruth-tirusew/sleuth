---
title: "Write API test flows in YAML"
description: "How to write a Sleuth flow in YAML: node ordering, the run context, extracting values between calls and template functions."
sidebar:
  label: Writing flows
  order: 1
---

A flow is a list of nodes. Values from earlier nodes feed later ones.

```yaml
# yaml-language-server: $schema=../schema/flow.schema.json
version: 1
name: login-and-profile
nodes:
  - id: login
    request:
      method: POST
      url: "{{ .env.base_url }}/login"
      body: {username: "{{ .env.username }}", password: "{{ .secrets.APP_PASSWORD }}"}
      extract: {token: body.token}

  - id: login_ok
    assert:
      - {path: nodes.login.response.status, equals: 200}

  - id: profile
    request:
      url: "{{ .env.base_url }}/me"
      headers: {Authorization: "Bearer {{ .nodes.login.out.token }}"}
```

The schema in `schema/flow.schema.json` gives editors validation and completion.

## Ordering

Edges come from explicit `needs: [id, ...]` plus any `nodes.<id>` reference found in a node. The flow above runs
`login → login_ok → profile` without declaring dependencies. Cycles and unknown ids are rejected. If a node fails,
everything that depends on it is `skipped`.

Run independent nodes at the same time with `--parallel N` (default 1). `sleuth validate --parallel N` shows which nodes
would run together.

## The run context

Templates (`{{ ... }}`) can read:

| Path | Contents |
|---|---|
| `.env.<name>` | `vars:` from the env file |
| `.secrets.<NAME>` | process environment variables listed under `secrets:`; masked everywhere |
| `.nodes.<id>.response.{status,headers,body,raw}` | a request node's response |
| `.nodes.<id>.rows`, `.row_count` | a db node's result |
| `.nodes.<id>.out.<name>` | values a node `extract`ed or `transform`ed |
| `.run.id` | eight random digits, the same for the whole run; `-run-id X` pins it |
| `.run.uid` | 32 random hex characters, for names that must never collide |

A string that is exactly one reference (`"{{ .nodes.a.out.count }}"`) keeps its native type; anything else is rendered
as text. An unresolved reference is an error, never an empty string.

## Template functions

A small, closed set, written the Go way (the piped value is the last argument):

| Function | Example | Result |
|---|---|---|
| `lower`, `upper` | `{{ .env.name \| upper }}` | case changed |
| `b64enc` | `{{ .secrets.TOKEN \| b64enc }}` | standard base64 |
| `prefix` | `{{ prefix "id-" .run.id }}` | `id-` + value |
| `join` | `{{ join "," .nodes.a.out.ids }}` | list joined with a separator |
| `first` | `{{ .nodes.a.out.ids \| first }}` | first element |
| `default` | `{{ default "none" .env.note }}` | fallback when empty |

Go's `eq`, `ne`, `lt`, `gt`, `and`, `or`, `not`, `index`, `len`, `printf` and friends also work. Anything else is refused
on purpose.

**Secrets stay masked through functions.** If any argument contains a secret, the result is masked too, so a Basic auth
header built with `b64enc` never reaches the evidence, the printed report, JUnit or the dashboard.
