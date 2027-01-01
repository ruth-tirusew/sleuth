---
title: "Flow node kinds: request, assert, transform, poll, db"
description: "The node kinds in a Sleuth flow: request, assertion, transform, poll, read-only db check, sub-flow and finally."
sidebar:
  label: Node kinds
  order: 2
---

A node's kind is the key in its body: `request`, `assert`, `transform`, `poll`, `db` or `flow`.

## `request`

`method` (default GET), `url`, `headers`, `query`, `body` (JSON), `timeout` (default 30s), and `extract`, a map of output
name to a path in the response (`token: body.token`). Add `contract:` to validate it against an OpenAPI document; see
[Contracts and drift](/docs/verify/contracts/).

## `assert`

A list of checks, each with a `path` into the context and one or more operators: `equals`, `exists`, `contains`,
`matches` (regex), `gt`, `lt`, plus an optional `message`. All checks are evaluated and reported.

Numbers from an API, Postgres or MongoDB are kept exact, so an id such as `9007199254740993` is never rounded.

## `transform`

`set` maps output names to values (templates allowed), available as `nodes.<id>.out.<name>`.

## `poll`

Repeat a request or a database query until a condition holds, for asynchronous work:

```yaml
- id: wait_done
  poll:
    interval: 2s                       # default 1s
    backoff: {factor: 2, max: 10s, jitter: 0.2}
    timeout: 60s                       # default 30s, for the whole poll
    request:
      url: "{{ .env.base_url }}/jobs/{{ .nodes.start.out.id }}"
      extract: {result: body.result}
    until:
      - {path: nodes.wait_done.response.body.status, equals: DONE}
```

`until` takes the same checks as an assertion. Dropped connections are retried until the window closes, and the evidence
lists every attempt. A poll that never converges is a `timeout` failure (exit 1), not an infrastructure failure.

## `db`

Read-only queries against **Postgres** or **MongoDB**, named in the env file's `databases:`.

```yaml
- id: orphans
  db:
    connection: ledger
    query: SELECT count(*) AS n FROM attempts a LEFT JOIN actions r ON r.id = a.action_id WHERE r.id IS NULL
    extract: {n: rows.0.n}
  assert:
    - {path: nodes.orphans.rows.0.n, equals: 0}
```

Postgres takes static SQL with values bound as `$1, $2…`, never interpolated. MongoDB takes a `find` or an aggregation
`pipeline` written as extended JSON. Results are `nodes.<id>.rows`, `row_count` and `out.*`.

**Read-only by construction.** Postgres queries run in a READ ONLY transaction that is always rolled back, wrapped as a
subquery so only `SELECT`/`WITH` can execute. For Mongo only `find`/`aggregate` are issued, and pipelines containing
`$out` or `$merge` are refused.

## `event`

Waits for a **Kafka** event, on a broker named in the env file's `brokers:`:

```yaml
- id: payment_completed
  event:
    connection: kafka
    topic: payment.completed
    match: {value.reference: "{{ .nodes.pay.out.reference }}"}
    timeout: 15s
    extract: {event_id: value.id}
  assert:
    - {path: nodes.payment_completed.event.value.amount, equals: 100}
```

`match` maps paths in the event to the values they must have; the first event that satisfies all of them is the result.
`extract` paths also start at the event. It is available as `nodes.<id>.event.{key,value,headers,partition,offset}`;
`value` is absent if it is not JSON. `timeout` defaults to 30s, and no match in that time is a `timeout` failure (exit 1).

Only events published since the run began count, even if they arrive before this node starts. Nothing is committed and no
consumer group is joined, so real consumers are not affected. Connections are plaintext: TLS and SASL are not supported yet.

## `flow` (subflows)

A `flow:` node runs another flow file as one step, so login and shared checks are written once.

```yaml
# _auth.flow.yaml
version: 1
name: auth
params:
  - username
  - {name: scope, default: read}
nodes:
  - id: login
    request:
      method: POST
      url: "{{ .env.base_url }}/login"
      body: {user: "{{ .params.username }}", scope: "{{ .params.scope }}"}
outputs:
  token: "{{ .nodes.login.response.body.token }}"
```

```yaml
# checkout.flow.yaml
nodes:
  - id: auth
    flow: _auth.flow.yaml
    params: {username: "{{ .env.username }}"}
  - id: order
    request:
      url: "{{ .env.base_url }}/orders"
      headers: {Authorization: "Bearer {{ .nodes.auth.out.token }}"}
```

The caller sees only the subflow's `outputs`. Paths must stay inside the directory of the flow you run, and nesting is
limited to 8 levels.

## `finally` (cleanup)

Nodes under a flow's `finally:` run after every main node has finished, **whether the main nodes passed or not**:

```yaml
nodes:
  - {id: create, request: {method: POST, url: "{{ .env.base_url }}/orders", body: {sku: a1}}}
  - {id: paid, assert: [{path: nodes.create.response.status, equals: 201}]}
finally:
  - id: delete_order
    request: {method: DELETE, url: "{{ .env.base_url }}/orders/{{ .nodes.create.response.body.id }}"}
```

A cleanup node whose dependencies did not pass is skipped ("nothing to clean up"). They have their own time limit
(`-cleanup-timeout`, default 30s), and Ctrl-C stops the run and then runs cleanup (exit 130). Cleanup is API-only:
`request`, `transform`, or a `poll` on a request.
