---
title: "What is Sleuth?"
description: "What Sleuth is, what it checks, how it differs from a request collection, and what it does not do."
sidebar:
  label: What is Sleuth?
  order: 3
head:
  - tag: script
    attrs:
      type: application/ld+json
    content: '{"@context":"https://schema.org","@type":"FAQPage","mainEntity":[{"@type":"Question","name":"What is Sleuth?","acceptedAnswer":{"@type":"Answer","text":"Sleuth is an open-source command-line tool that runs API flows described in YAML: ordered HTTP calls, assertions and read-only database checks. It writes an evidence report of what was sent, what came back, and why each step passed or failed."}},{"@type":"Question","name":"How do I install Sleuth?","acceptedAnswer":{"@type":"Answer","text":"With Go 1.23 or newer, run: go install github.com/ruth-tirusew/sleuth/cmd/sleuth@latest"}},{"@type":"Question","name":"Can Sleuth run in CI?","acceptedAnswer":{"@type":"Answer","text":"Yes. Sleuth exits 0 when everything passed, 1 for an assertion, contract or poll failure, 2 for a usage or flow error, 3 for infrastructure failure only (safe to retry) and 130 when interrupted. It can also write JUnit XML."}},{"@type":"Question","name":"Does Sleuth test against an OpenAPI contract?","acceptedAnswer":{"@type":"Answer","text":"Yes. Calls can be validated against an OpenAPI 3.x document, and disagreement between the live service and a saved baseline is reported as drift."}},{"@type":"Question","name":"Does Sleuth do load testing or browser testing?","acceptedAnswer":{"@type":"Answer","text":"No. Flows are correctness checks for APIs and the data behind them. Load testing, browser or UI testing and database writes are not planned."}}]}'
---

Sleuth is an open-source command-line tool that runs **flows**: ordered API calls, assertions and read-only database
checks described in YAML. It writes an evidence report of what was sent, what came back, and why each step passed or
failed. It is licensed Apache-2.0 and written in Go.

## How do I install it?

With Go 1.23 or newer:

```sh
go install github.com/ruth-tirusew/sleuth/cmd/sleuth@latest
```

Then follow [Getting started](/docs/start/getting-started/) to run a first flow.

## What does a flow contain?

A flow is a small graph of nodes: `request`, `assert`, `transform`, `poll`, `db`, `flow` (a subflow) and `finally`.
Values extracted from an earlier response feed later nodes. See [Node kinds](/docs/flows/node-kinds/) and
[Writing flows](/docs/flows/writing-flows/).

## Can it run in CI?

Yes. Exit codes separate a wrong response (1) from a flow or configuration mistake (2) from an unreachable system (3),
so a pipeline can retry only the last. Results can also be written as JUnit XML. See
[Using Sleuth in CI](/docs/verify/ci/).

## Does it check an OpenAPI contract?

Yes. Calls can be validated against an OpenAPI 3.x document, and when the live service disagrees with a saved baseline
Sleuth reports drift. See [Contracts and drift](/docs/verify/contracts/).

## Can it check the database behind an API?

Yes, read-only. Sleuth supports Postgres and MongoDB checks, so a flow can confirm what an API call actually did.
Sleuth never writes to a database.

## What does Sleuth not do?

It does not do load testing, browser or UI testing, or database writes, and none of these are planned. See the
[roadmap](/docs/reference/roadmap/) for what works today and what is only a direction.

## Is it related to Sleuth.io?

No. This Sleuth is an independent open-source project at
[github.com/ruth-tirusew/sleuth](https://github.com/ruth-tirusew/sleuth).
