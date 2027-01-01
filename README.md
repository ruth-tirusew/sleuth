# Sleuth

Sleuth runs **flows**: ordered API calls, assertions and database checks described in YAML, with an
evidence report of exactly what was sent, what came back, and why a step passed or failed.

- **Flows are data.** A flow is a small DAG of nodes; values from earlier nodes feed later ones.
- **Contract-aware.** Calls can be validated against a provider's published OpenAPI document, and disagreement
  with the live service is reported as drift.
- **Looks behind the API.** Read-only Postgres and MongoDB checks verify what the API actually did.
- **CI-friendly.** Distinct exit codes separate a wrong response from a flow mistake from an unreachable system.

## Install

    go install github.com/ruth-tirusew/sleuth/cmd/sleuth@latest
    sleuth version

## Quick start

    go build -o sleuth ./cmd/sleuth
    go run ./examples/mock &                      # a tiny local service to try it against
    ./sleuth validate examples/login-and-profile.flow.yaml
    APP_PASSWORD=s3cret ./sleuth run -env examples/local.env.yaml examples/login-and-profile.flow.yaml

Commands:

| Command | Purpose |
|---|---|
| `sleuth validate [--parallel N] <flow>` | Check a flow and print its execution order; with `--parallel`, also which nodes would run together |
| `sleuth run [-env env.yaml] [-out evidence.json] [--parallel N] [-spec-drift-fail breaking\|review] <flow>` | Run a flow; `--parallel` runs up to N independent nodes at once (default 1); `-spec-drift-fail` fails the run if the live spec has drifted from its saved baseline; `-shapes` / `-record-shapes` / `-shape-drift-fail` compare with or record a [behavioural snapshot](#behavioural-snapshots) |
| `sleuth snapshot -env env.yaml -source NAME [-out file] [-force]` | Save a contract source's live OpenAPI document as its baseline, for runs to compare against |
| `sleuth diff [-fail-on breaking\|review\|never] [-json] OLD NEW` | Compare two versions of an OpenAPI document and list what would break a client written against the old one |
| `sleuth coverage [-min N] [-list] [-json\|-markdown] evidence.json...` | Combine registry coverage across several runs' evidence; `-min` exits 1 if a contract is below that percentage |
| `sleuth serve [-dir flows] [-env default.env.yaml] [-addr 127.0.0.1:8787]` | Local web dashboard: pick a flow, run it (optionally in parallel), watch it live; each flow uses its paired `<name>.env.yaml` |
| `sleuth scaffold -source NAME (-env env.yaml \| -spec openapi.json) [-list] ["GET /path"]` | Generate a starter node from an OpenAPI operation |

Flags may come before or after the file (`sleuth run flow.yaml -env e.yaml` works). `sleuth help` lists the commands,
and `sleuth help <command>` (or `sleuth <command> -h`) shows a command's flags.

## Writing a flow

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

The flow format is described by `schema/flow.schema.json`. Add
`# yaml-language-server: $schema=../schema/flow.schema.json` to the top of a flow for editor validation.

### Ordering

Edges come from explicit `needs: [id, ...]` plus any `nodes.<id>` reference found in a node, so the example above
runs `login → login_ok → profile` without declaring dependencies. Cycles and unknown ids are rejected. If a node
fails, everything that depends on it is `skipped`.

### The run context

Templates (`{{ ... }}`) can read:

| Path | Contents |
|---|---|
| `.env.<name>` | `vars:` from the env file |
| `.secrets.<NAME>` | process environment variables listed under `secrets:` (masked in evidence and in printed output) |
| `.nodes.<id>.response.{status,headers,body,raw}` | a request node's response (`body` is absent for non-JSON) |
| `.nodes.<id>.rows`, `.row_count` | a db node's result |
| `.nodes.<id>.out.<name>` | values a node `extract`ed or `transform`ed |
| `.run.id` | eight random digits, the same for the whole run (subflows and `finally:` too) and recorded in the evidence; `-run-id X` pins it to repeat a run. Use it for names, phones and keys that must be unique per run |
| `.run.uid` | 32 random hex characters, for names that must not collide even when many runs share an environment (eight digits can, rarely); a pinned `-run-id` gives the same uid every time |

A string that is exactly one reference (`"{{ .nodes.a.out.count }}"`) keeps its native type; anything else is
rendered as text. An unresolved reference is an error, never an empty string.

### Template functions

A small, closed set, written the Go way (the piped value is the last argument):

| Function | Example | Result |
|---|---|---|
| `lower`, `upper` | `{{ .env.name \| upper }}` | case changed |
| `b64enc` | `{{ .secrets.TOKEN \| b64enc }}` | standard base64 |
| `prefix` | `{{ prefix "id-" .run.id }}` | `id-` + value |
| `join` | `{{ join "," .nodes.a.out.ids }}` | list joined with a separator |
| `first` | `{{ .nodes.a.out.ids \| first }}` | first element (error if empty or not a list) |
| `default` | `{{ default "none" .env.note }}` | the fallback when the value is empty, false or an empty list |
| `urlquery`, `html`, `js`, `printf`, `print`, `println` | `{{ printf "%s-%s" .run.id .env.name }}` | Go's own, with masking added |

Go's `eq`, `ne`, `lt`, `gt`, `and`, `or`, `not`, `index` and `len` also work. Anything else (`map`, `filter`, `sort`,
loops over data) is refused on purpose, and an unknown function is a load error that lists the available ones.
**Secrets stay masked through functions:** if any argument contains a secret (or a value already derived from one),
the result is added to the masked set, so `{{ .secrets.TOKEN | upper }}` or a Basic auth header built with `b64enc`
never reaches the evidence, the printed report, JUnit or the dashboard. A result of a function is always text; only a
bare `{{ .path }}` keeps its native type.

### Environment file

Per-environment values live outside the flow:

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

## Node kinds

### `request`

`method` (default GET), `url`, `headers`, `query`, `body` (JSON), `timeout` (default 30s), and `extract`, a map of
output name → path in the response (`token: body.token`). Optional `contract:` (see below).

### `assertion`

A list of checks, each with a `path` into the context and one or more operators: `equals`, `exists`, `contains`,
`matches` (regex), `gt`, `lt`, plus an optional `message`. All checks are evaluated and reported.

Numbers from an API, Postgres or MongoDB are kept exact, so an id such as `9007199254740993` is neither rounded nor
reformatted, and `equals` compares numbers by value (`1.50` equals `1.5`). The numbers you write in a check's `equals`
and `contains` are read as exact text too, so `equals: 12345678901234567890.123456789` means exactly that. Numbers
written elsewhere in a flow (a request `body`, db `args`, a `transform`) are read by the YAML parser as ordinary
numbers, so keep a value with more than about 15 significant digits in a string there. `gt` / `lt` are magnitude
comparisons and use floats.

### `transform`

`set` maps output names to values (templates allowed), available as `nodes.<id>.out.<name>`.

### `poll`

Repeat a request or a database query until a condition holds, for asynchronous work:

    - id: wait_done
      poll:
        interval: 2s                       # default 1s
        backoff: {factor: 2, max: 10s, jitter: 0.2}   # optional: delay = interval * factor^(n-1), capped, +/- jitter
        timeout: 60s                       # default 30s, for the whole poll
        request:                           # or `db:` to poll a query
          url: "{{ .env.base_url }}/jobs/{{ .nodes.start.out.id }}"
          extract: {result: body.result}   # runs once, on the final response
        until:
          - {path: nodes.wait_done.response.body.status, equals: DONE}

`until` takes the same checks as an assertion and reads the latest result. Dropped connections are retried until
the window closes, and one slow attempt can't outlive it. The evidence lists every attempt.

### `db`

Read-only queries against **Postgres** or **MongoDB**, named in the env file's `databases:`.

Postgres (`type: postgres`, the default) takes static SQL with values bound as `$1, $2…`, never interpolated:

    - id: orphans
      db:
        connection: ledger
        query: SELECT count(*) AS n FROM attempts a LEFT JOIN actions r ON r.id = a.action_id WHERE r.id IS NULL
        extract: {n: rows.0.n}
      assert:
        - {path: nodes.orphans.rows.0.n, equals: 0}

MongoDB (`type: mongo`) takes a `find` (`filter`, ordered `sort`, `projection`) or an aggregation (`pipeline`).
Filters and pipelines are extended JSON (`{_id: {$oid: "..."}}`) and strings may be templates:

    - id: duplicate_keys
      db:
        type: mongo
        connection: events
        database: app
        collection: payments
        pipeline:
          - {$group: {_id: "$idempotency_key", n: {$sum: 1}}}
          - {$match: {n: {$gt: 1}}}
      assert:
        - {path: nodes.duplicate_keys.row_count, equals: 0}

Results are `nodes.<id>.rows` (a list of objects), `row_count` and `out.*`. Postgres types (uuid, timestamptz,
numeric, jsonb) become JSON; Mongo ObjectIds and dates become plain strings. `max_rows` (default 1000) guards against
huge results and `timeout` defaults to 10s.

**Read-only by construction.** Postgres queries run in a READ ONLY transaction that is always rolled back, wrapped
as a subquery so only `SELECT`/`WITH` can execute; a write smuggled behind a `SELECT` is rejected. For Mongo only
`find`/`aggregate` are issued, and pipelines containing `$out` or `$merge` anywhere are refused. One connection per
database is kept for the whole run and reused by every db node and poll attempt.

**Read from the primary.** A db check usually verifies a write the API made a moment ago. A replica can lag the
primary, so a check against one may not see that write yet, and fails only some of the time. Point `databases:` at the
primary, or wrap the check in `poll:` so it waits for the write to arrive. When a connection string asks for replica
reads (Mongo `readPreference` other than `primary`, Postgres `target_session_attrs=standby`, `prefer-standby` or
`read-only`), the step's evidence and report carry a note saying so.

### `event`

Waits for a **Kafka** event, on a broker named in the env file's `brokers:`:

    - id: payment_completed
      event:
        connection: kafka
        topic: payment.completed
        match: {value.reference: "{{ .nodes.pay.out.reference }}"}
        timeout: 15s
        extract: {event_id: value.id}
      assert:
        - {path: nodes.payment_completed.event.value.amount, equals: 100}

`match` maps paths in the event to the values they must have; the first event that satisfies all of them is the result.
`extract` paths also start at the event. It is available as `nodes.<id>.event.{key,value,headers,partition,offset}`;
`value` is absent if it is not JSON. `timeout` defaults to 30s, and no match in that time is a `timeout` failure (exit 1).

Only events published since the run began count, even if they arrive before this node starts. Nothing is committed and no
consumer group is joined, so real consumers are not affected. Connections are plaintext: TLS and SASL are not supported yet.

### `flow` (subflows)

A `flow:` node runs another flow file as one step, so login, setup and shared checks are written once.

```yaml
# _auth.flow.yaml
version: 1
name: auth
params:
  - username                       # required
  - {name: scope, default: read}   # optional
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

- The caller sees only `outputs`; the subflow's own nodes are not visible to it, and the subflow does not see the caller's
  nodes. It shares the env, the secrets and the run timeout.
- Params keep their type (a number stays a number). Missing required params, unknown params, an output that reads a
  node the subflow does not have, and a flow that includes itself (directly or through others) are all rejected when
  the flow is loaded, by `sleuth validate` too. Nesting is limited to 8 levels.
- Paths are relative to the file that names them and must stay inside the directory of the flow you run (no `../`,
  no absolute paths, symlinks are followed before the check). The path is plain text, never a template.
- A subflow runs its nodes one at a time inside its caller's slot, so `--parallel` applies to the top-level flow's
  nodes only. If a subflow fails, the calling node fails with the most severe kind among its failed steps and its
  dependents are skipped.
- Evidence nests: the calling step has `children`, and the report indents them. Drift, coverage, JUnit and snapshots
  name inner steps by path (`auth/login`). A flow with required params cannot be run on its own.
- The dashboard does not list files starting with `_`; name subflows `_name.flow.yaml`, or keep them in a subfolder.

### `finally` (cleanup)

Nodes under a flow's `finally:` run after every main node has finished, **whether the main nodes passed or not**:

```yaml
nodes:
  - {id: create, request: {method: POST, url: "{{ .env.base_url }}/orders", body: {sku: a1}}}
  - {id: paid, assert: [{path: nodes.create.response.status, equals: 201}]}
finally:
  - id: delete_order
    request: {method: DELETE, url: "{{ .env.base_url }}/orders/{{ .nodes.create.response.body.id }}"}
```

- They run one at a time, in dependency order, and may read main nodes (`nodes.<id>`) and earlier cleanup nodes.
  A main node cannot read a cleanup node.
- A cleanup node whose dependencies did not pass is **skipped** ("nothing to clean up"): if `create` failed there is
  nothing to delete.
- They get their own time limit (`-cleanup-timeout`, default 30s), so a run stopped by `-timeout` still cleans up.
- They appear last in the evidence, marked `cleanup`. A failed one fails the run with error kind `cleanup` (state may
  have leaked) but never replaces the failure the test was about: the exit code stays that of the main flow, and a
  run that only failed in cleanup exits 1.
- Cleanup is API-only: `request`, `transform`, or a `poll` on a request. `db` nodes are read-only and subflows are
  refused. A subflow's own `finally:` runs when that subflow ends; a failed cleanup there does not skip the caller's
  later nodes.
- **Ctrl-C (or SIGTERM) stops the run like a timeout does, then runs cleanup**; the exit code is 130 and the evidence
  says `interrupted`. A second Ctrl-C quits at once. If a target has no delete endpoint, use an isolated environment.

## Contracts and drift

Bind a request node to a provider's OpenAPI 3.x document:

    - id: get_user
      contract: api                        # or {source: api, on_violation: warn}
      request: {url: "{{ .env.base_url }}/users/42"}

Sleuth finds the operation by method and path template, then validates the outgoing JSON body (a violating
request is **not sent**) and the response (documented status, JSON Schema). Schemas are checked by a full JSON
Schema 2020-12 implementation, the dialect of OpenAPI 3.1. OpenAPI 3.0 documents are translated where 3.0 means something
different: `nullable` (including next to a `$ref`, an `allOf` or an `enum`) and boolean `exclusiveMinimum` /
`exclusiveMaximum`. Swagger 2.0 is not supported.

- A violation fails the step with `error_kind: contract`, unless the node sets `on_violation: warn`, which records
  the finding and lets the step pass (for accepted drift and deliberate negative tests).
- On a poll node the contract is judged once: the attempt that satisfied `until`, plus any undocumented status seen on
  earlier attempts. Intermediate bodies (`PENDING`) are not held to the final schema. See
  [`docs/decisions/0003-poll-contracts.md`](docs/decisions/0003-poll-contracts.md).
- Things the contract is too thin to check, such as a documented response with an empty schema, are recorded as
  `notes` / coverage gaps, not violations.
- Every run that used a contract gets a top-level `drift` block in the evidence and a "Contract drift" section in the
  CLI report: all findings (failing vs accepted), with step, operation, where, path and message, plus coverage gaps.
  Drift never crashes a run; the remaining steps still execute.
- The same block has a registry-wide view, `drift.sources`: for each contract source, how many of the operations the
  spec publishes this run actually called, and which ones it did not ("Registry coverage" in the CLI report). An
  operation no flow calls is one nobody checks against the live service, so it can drift unnoticed. This is
  informational: it never fails a run. `sleuth scaffold -list` shows what a spec publishes; scaffold a node for each gap.

  `-coverage count` prints only the counts (the default when `CI=true`, which GitHub Actions, GitLab and most CI
  systems set), `-coverage off` nothing, and `-coverage list` the operations no step called too. The evidence always
  has the full list. Coverage from several flows is combined with `sleuth coverage`, which reads their evidence files:

      sleuth coverage evidence/*.json                    # "api: 13 of 96 operation(s) exercised (13%) by ..."
      sleuth coverage -min 25 evidence/*.json            # exit 1 if any contract is below 25%
      sleuth coverage -markdown -list evidence/*.json >> "$GITHUB_STEP_SUMMARY"

  An operation counts as exercised if any of the runs called it. Runs that used no contract are noted and skipped, and
  if the runs saw different versions of a contract that is noted too. `-json` prints the result as data.

`sleuth scaffold` prints a starter request node and a status assertion for one operation, with path parameters as
`{{ .env.<param> }}`, required query/header parameters, and a body skeleton built from the required properties.
Optional auth headers are listed as comments rather than emitted.

Design notes: [`docs/decisions/0001-contract-source.md`](docs/decisions/0001-contract-source.md) (why provider
published OpenAPI) and [`docs/decisions/0002-drift-reporting.md`](docs/decisions/0002-drift-reporting.md) (how drift
is reported) and [`docs/decisions/0005-registry-coverage.md`](docs/decisions/0005-registry-coverage.md) (Phase 4 scope).

## Behavioural snapshots

A spec baseline only sees what the spec says. A response the spec leaves undocumented can change shape and nothing
notices. A **behavioural snapshot** records how the system actually behaved: the *structure* of each step's response
(types, fields, which fields are optional), taken from a known-good run. Later runs are compared against it.

    sleuth run -env env.yaml -record-shapes snapshots/checkout.json checkout.flow.yaml     # from a passing run
    sleuth run -env env.yaml -shapes snapshots/checkout.json checkout.flow.yaml            # compare (report only)
    sleuth run -env env.yaml -shapes snapshots/checkout.json -shape-drift-fail breaking checkout.flow.yaml

A snapshot stores **no values**, only structure, so it holds no customer data and is safe to commit. Each response is
attributed to the step that received it, so a snapshot belongs to one flow (it records the flow's name and a hash, and
says so if the flow file has changed since). Database steps record the shape of their rows. It needs no contract.

Comparison is from the client's side. Breaking: a field the snapshot always had is missing or now sometimes missing, a
field's type changed or gained a type (including `null`, or a decimal where there were only integers), or the HTTP
status is different. Compatible: a field was added. A type that was recorded but did not appear this time is not
reported: that is variety in the data. The result is a **Behaviour drift** section in the report and in
`drift.behaviour` in the evidence. `-shape-drift-fail breaking` fails the run (exit 1) on any breaking change, and
`-shape-drift-fail any` on any change at all.

Recording is deliberate:
- It only happens after a **passing** run (`-force` overrides): a snapshot of a failing run would bless the failure.
- An existing snapshot is **never replaced silently.** If the run differs from it, the differences are printed and
  nothing is written (exit 2) unless `-force` is given, which keeps the old file as `FILE.prev` and prints what was accepted.
  Accepting drift is a decision; the tool shows what you are deciding.
- `-merge` widens an existing snapshot instead of replacing it. One run cannot tell an optional field from a required
  one, so record several known-good runs (or several environments) with `-merge`: types are unioned and a field missing
  from any run becomes optional.

Each file records when it was recorded, by which build, for which environment, how many runs are in it, and the status
and (if any) contract operation of each step. Keep snapshots in git: that is their history. Limits: it only sees what the
flow exercises, and shapes do not capture a change of *value* (units, an enum gaining a member); assertions and
contracts cover those. Design: [`docs/decisions/0007-behavioural-snapshots.md`](docs/decisions/0007-behavioural-snapshots.md).

## Evidence and results

Each run writes a JSON file (`evidence/<flow>-<timestamp>-<run id>.json`, or `-out`). Its `format` field
(`sleuth-evidence/1`) says which version of the layout it uses, so a later Sleuth can tell whether it can read it; files
are written atomically (a crash never leaves half a file). It holds, per step: request, response,
timing, check results, contract/poll/db details, output, and error. Secret values are replaced with `***` in the evidence file and in everything printed (the report and error
messages), including the forms a secret takes once it is put into a request: percent-encoded in a URL query or path,
and base64 for secrets of 8 characters or more. A value *derived* from a secret is not masked: a hash, or a Basic auth
header built from `user:secret` (put the whole credential in one secret instead), and
database evidence records the connection *name*, never the connection string. A readable summary is printed too.

Credentials obtained during the run are masked the same way, wherever they appear (a login response body included):
the token after the scheme of an `Authorization` or `Proxy-Authorization` header (`Bearer ***`), every cookie value
in `Cookie` and `Set-Cookie`, and the whole value of `X-Api-Key`, `Api-Key`, `X-Auth-Token` and `X-Access-Token`.
Values shorter than 8 characters are left alone, since masking them would mangle unrelated text. In the live
dashboard, a token is masked from the first step that sends or receives it in one of those headers onward.

Failed steps carry an `error_kind`:

| Kind | Meaning |
|---|---|
| `assertion` | the system answered, but not as the flow expected |
| `contract` | the call disagrees with the published OpenAPI contract |
| `timeout` | a poll's condition never became true within its window |
| `infrastructure` | no usable answer: timeout, connection refused, DNS, unreachable database |
| `spec` | the flow itself is broken: bad template, regex, URL, SQL, unknown connection |

### For CI: JUnit and a run timeout

`-junit results.xml` also writes the results as JUnit XML, which most CI systems read. Each step is a test case: a
failed check, contract or poll is a `<failure>`, an unreachable system or a broken flow is an `<error>`, a skipped step
is `<skipped>`, and the body of a failure holds the request, the response status and the checks that failed. Verdicts no
single step carries (spec drift against a baseline, behaviour drift against a snapshot, the run's timeout) are extra
test cases, so a run that exits non-zero never shows as all green. Secrets are masked in it as everywhere else.

`-timeout 10m` bounds the whole run. When it passes, requests, database queries and poll waits in flight are stopped,
nodes not yet started are skipped, the evidence records `timed_out`, and the run exits 3 (the system did not finish in
time). Without it, only each node's own timeout applies.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | everything passed |
| 1 | an assertion, contract or poll-timeout failure |
| 2 | usage, config, secret or flow error (results can't be trusted) |
| 3 | infrastructure failure only (safe for CI to retry) |
| 130 | interrupted (Ctrl-C or SIGTERM); cleanup still ran |

When a run has several kinds of failure, 2 wins over 1, and 1 over 3. A run whose only failure is a `finally:` node (error kind `cleanup`) exits 1.

## Development

    make test        # go vet, then go test -race ./... (unit and end-to-end)
    make e2e         # only the end-to-end suite
    make e2e-race    # the same, with the program under test built with the race detector
    make check       # test + e2e-race: what to run before committing

### End-to-end tests

`go test ./e2e` builds the real `sleuth` binary and runs it against a service started inside the test (`internal/mockservice`,
the same service as `go run ./examples/mock`), so nothing outside this repository is needed. It checks what a user
sees: exit codes, the printed report and the evidence file. About 21 flows each run at `--parallel 1` and `--parallel 4`,
covering every exit code (0, 1, 2, 3) and every node kind except database nodes (see below):
secret masking, assertion / spec / infrastructure / timeout / contract failures and what wins when they mix, polling
(converging, never converging, backoff, riding through dropped connections), exact numbers beyond 2^53, contract
checks (a violating request is never sent, accepted drift in warn mode, an operation missing from the contract),
coverage, spec drift against a saved baseline (report-only and `-spec-drift-fail`, including when no contract call
ran), parallel overlap, and the `validate`, `scaffold`, `diff` and `snapshot` commands. It takes about 6 seconds.

The mock service publishes its contract at `/openapi.json` and a later, breaking version at `/openapi.v2.json`, and has
endpoints that match their contract, endpoints that deliberately do not, and ones that hang or drop connections.
The test source files are inputs to Go's test cache, so a change to the program always re-runs the suite instead of
reusing a stale pass.

`make e2e-race` builds the program with the race detector (about 40 seconds): a data race makes the program exit 66,
which fails the scenario. This is the check that found a race between parallel contract nodes sharing one schema compiler.

The database nodes need a real Postgres: set `SLEUTH_TEST_PG_DSN` to a **scratch** database and `go test ./e2e` also
runs the database scenarios (a passing query, SQL the database rejects, a write smuggled behind a `SELECT` that must
never run, an unreachable database). The unit tests below cover Mongo.

Some tests run against real servers and are skipped unless pointed at one. Use a scratch database; the tests create
and drop their own data:

    SLEUTH_TEST_PG_DSN=postgres://user:pw@localhost:5432/scratch?sslmode=disable go test ./internal/runner -run LivePG
    SLEUTH_TEST_MONGO_DSN=mongodb://127.0.0.1:27017/ go test ./internal/runner -run LiveMongo
    SLEUTH_TEST_KAFKA_BROKERS=127.0.0.1:9092 go test ./internal/runner -run LiveKafka
    SLEUTH_TEST_OPENAPI=/path/or/url/openapi.json go test ./internal/registry -run Skeletons

Layout:

    cmd/sleuth/         CLI (run, validate, scaffold, serve, diff, snapshot) and exit codes
    internal/flow/      flow spec types, validation, DAG ordering
    internal/runner/    execution: request, assertion, transform, poll, db nodes; context and env
    internal/registry/  OpenAPI loading, operation matching, schema validation, scaffolding
    internal/report/    evidence model, drift summary, CLI report
    internal/serve/     the local dashboard (server and embedded page)
    schema/             JSON Schema for flow files
    internal/mockservice/  the test service (also run by examples/mock)
    e2e/                end-to-end tests: the real binary against the mock service
    examples/           a sample flow, env file and mock service launcher
    docs/decisions/     design decisions
    .github/workflows/  a manually triggered workflow that runs a flow headless

## Comparing two versions of a spec

    sleuth diff old-openapi.json https://service.example/openapi.json

(each side a file or an http(s) URL) lists what changed from the point of view of a client written against the old document,
without running anything. The same edit is judged by direction. In a **request**, tightening breaks clients: a new required
field, a narrower type, a removed enum value, a smaller `maxLength`. In a **response**, loosening does: a removed or
now-optional field, a changed type, a new enum value. Also breaking: a removed operation, a removed documented 2xx
response, a new required parameter, a request body that became required. Compatible changes (added operations, fields,
responses) are listed as `info`. Things that cannot be classified mechanically, such as a rewritten `oneOf`, a changed
`format` or `pattern`, or different security requirements, are listed as `review`.

Exit code 1 if anything breaking is found (`-fail-on review` also fails on review items, `-fail-on never` never fails),
2 if a document cannot be loaded; `-json` prints the changes as data. A copy of the spec your flows were written against,
diffed with the live `/openapi.json`, shows what moved before any flow runs.

Runs can do that comparison for you. Save the spec the flows were written against, and name it in the env file:

    sleuth snapshot -env env.yaml -source api       # writes baselines/api.openapi.json next to the env file

    # env.yaml
    contracts: {api: https://service.example/openapi.json}
    baselines: {api: baselines/api.openapi.json}

Every run that uses the `api` contract then diffs the baseline against the live document and records it in the evidence
(`drift.spec_drift`, and a "Spec drift" section in the report and dashboard). Changes in operations the run actually
called are marked `*`, since those are the ones this flow would trip over, and counted separately. By default this only
reports. `-spec-drift-fail breaking` (or `review`) fails the run, and exits 1, when the document has such a change
anywhere, not only in the operations that were called. A baseline that cannot be read is a setup error, so a drift
check never silently does not run. `snapshot` refuses to overwrite an existing baseline without `-force`, because the
baseline is what drift is measured against: review `sleuth diff old new` first, then replace it.

## Dashboard (experiment)

    APP_PASSWORD=s3cret sleuth serve -dir examples -env examples/local.env.yaml

prints a link such as `http://127.0.0.1:8787/#token=...`. Each flow runs with its own environment: `foo.flow.yaml`
(or `foo.yaml`) in `-dir` pairs with `foo.env.yaml` next to it, and a flow with no pair uses the `-env` default. The page
shows which one a flow will use, and if that environment cannot work (an `${VAR}` or a secret that is not set in the
environment `sleuth serve` was started with) it says so and disables Run instead of failing mid-run. The page lists the flows in `-dir`, runs one with the
parallelism you choose, and shows it live: a timeline with one bar per step (so overlap is visible), the status of
each step as it finishes, and for any step its request, response, checks, contract findings, poll attempts or query.
After a run it shows contract drift and registry coverage. Each run's evidence JSON is still written to `-evidence`
(default `evidence/`), same as `sleuth run`.

It runs flows with this process's secrets, so it is locked down: it only listens on loopback (any other `-addr`
is refused), every API call needs the token, requests with a non-loopback `Host` are rejected, the browser can only
pick a flow from the directory listing (never a path), secret values are masked in everything sent to the browser, and
only one run goes at a time. A client never chooses an env file either: the pairing is decided from the file listing. It is a single embedded page with no external resources. See
[`docs/decisions/0006-dashboard.md`](docs/decisions/0006-dashboard.md).

## Parallel execution

`--parallel N` runs up to N independent nodes at once. A node starts when everything it depends on (`needs:` plus any
`nodes.<id>` it references) has finished, and runs only if all of that passed; a failure skips just its dependents,
and unrelated branches carry on. Evidence lists steps in flow order whatever the timing, and each step's `started_at`
and `duration_ms` show the overlap.

**File order is no longer an ordering guarantee.** With `--parallel 1` (the default) nodes run in flow order, so a flow
that relies on that without declaring `needs:` still works. With `--parallel 4` it may not: if one node must finish
before another (reset data, then call the API), say so with `needs:`. `sleuth validate --parallel 4 flow.yaml`
lists the waves of nodes that would run together, so a missing `needs:` shows up before a run. Postgres nodes share a
connection pool sized to N. See [`docs/decisions/0004-parallel-execution.md`](docs/decisions/0004-parallel-execution.md).

## When not to use this

Sleuth checks one thing well: that a **black-box API journey** still behaves as written, with evidence, contract and
drift checks. It is deliberately small. The flow format will not grow variables, loops, `while` or scripting. When you
need that, write the test in code (pytest, Karate, a Go test) and use Sleuth for the journeys that stay declarative.

Reach for code instead when you need: computed or looping test data, many branches that depend on earlier results,
parallel fan-out with joins, or setup that is not an API call (files, queues, direct database writes). Sleuth can still
sit beside it: generate a flow file from your code and run `sleuth run` from a test.

Sleuth cannot clean up what the target API will not let it delete. For those systems use an isolated environment or
tenant and unique data per run.

## Limitations

- Postgres is the only SQL database supported.
- Subflows have no loops or conditions yet, and run serially inside one slot of `--parallel`.
- Parallel execution (`--parallel N`) is opt-in, and only `needs:` and `nodes.<id>` references order nodes. See below.
- `contract:` works on poll nodes that poll a request, not on db polls.
- Secrets come from environment variables only; there is no vault integration.
- Only `application/json` (and `+json`) bodies are validated against contracts. A body documented only as another type
  (XML, text, form) is recorded as a note on the step, not validated.
- OpenAPI `servers` base paths (`/api/v1`, with variable defaults) are stripped when matching a call to an operation;
  a request made through a path the spec never mentions still matches as-is.
