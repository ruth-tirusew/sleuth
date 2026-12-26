---
title: "OpenAPI contract testing and drift detection"
description: "Validate API calls against an OpenAPI 3.x document with Sleuth and detect when the live service drifts from its contract."
sidebar:
  label: Contracts and drift
  order: 1
---

Bind a request node to a provider's OpenAPI 3.x document:

```yaml
- id: get_user
  contract: api                        # or {source: api, on_violation: warn}
  request: {url: "{{ .env.base_url }}/users/42"}
```

Sleuth finds the operation by method and path template, then validates the outgoing JSON body (a violating request is
**not sent**) and the response (documented status, JSON Schema). OpenAPI 3.0 documents are translated where 3.0 means
something different (`nullable`, boolean `exclusiveMinimum`/`exclusiveMaximum`). Swagger 2.0 is not supported.

- A violation fails the step with `error_kind: contract`, unless the node sets `on_violation: warn`.
- On a poll, the contract is judged once: the attempt that satisfied `until`, plus any undocumented status seen earlier.
- Every run that used a contract gets a `drift` block in the evidence and a "Contract drift" section in the report.

## Registry coverage

For each contract source, the report shows how many of the published operations this run actually called, and which it
did not. An operation no flow calls is checked by nobody, so it can drift unnoticed. This is informational and never
fails a run. Combine several runs:

```sh
sleuth coverage -min 80 evidence/*.json
```

## Baselines and spec drift

```sh
sleuth snapshot -env env.yaml -source api          # save the live spec as a baseline
sleuth run -env env.yaml -spec-drift-fail breaking flow.yaml
```

With `-spec-drift-fail breaking` (or `review`), a run fails when the live document differs from its baseline by at least
that severity. `sleuth diff OLD NEW` compares two OpenAPI documents directly and lists what would break a client written
against the old one.

## Behavioural snapshots

`-record-shapes FILE` records the shape of each step's response after a passing run. Later runs compare against it with
`-shapes FILE`, and `-shape-drift-fail breaking|any` makes a difference fail the run.

## Generating nodes

```sh
sleuth scaffold -source api -list              # what the spec publishes
sleuth scaffold -source api "GET /users/{id}"  # a starter node for one operation
```
