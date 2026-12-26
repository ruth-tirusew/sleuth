---
title: "Roadmap"
description: "What exists today and where Sleuth is going."
sidebar:
  order: 2
---

This page separates what works today from what is only a direction. Releases are listed as
[tags on GitHub](https://github.com/ruth-tirusew/sleuth/tags).

## Works today

- YAML flows as a DAG, with `request`, `assert`, `transform`, `poll`, `db`, `flow` (subflows) and `finally` nodes.
- Parallel execution, run ids, template functions with derived-secret masking.
- OpenAPI 3.x contracts, drift against baselines, registry coverage, behavioural snapshots.
- Read-only Postgres and MongoDB checks.
- Evidence JSON, JUnit XML, exit codes 0/1/2/3/130, run timeouts.
- A self-contained end-to-end suite that runs the real binary against an in-process service.

## Direction

Not built, and subject to change:

- **More protocols.** The aim is GraphQL, gRPC and AsyncAPI-style event checks beyond OpenAPI.
- **Team and CI use.** Better CI summaries, run history, secrets backends, shared env files and reusable subflows.
- **Control flow.** `if:` and `foreach` on flow nodes, only where real flows need them.

## Not planned

- **Browser or UI testing.** Sleuth stays focused on APIs and the data behind them.
- **Load testing.** Flows are correctness checks, not traffic generators.
- **Writing to databases.** Data checks stay read-only on purpose.

The reasoning behind each design choice is recorded in the repository's
[`docs/decisions`](https://github.com/ruth-tirusew/sleuth/tree/master/docs/decisions).
