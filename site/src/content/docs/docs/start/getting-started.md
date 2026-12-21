---
title: "Install and use the Sleuth CLI"
description: "How to install Sleuth, the YAML API flow runner, and run your first flow with an evidence report. Needs Go 1.23+."
sidebar:
  label: Getting started
  order: 1
---

Sleuth runs **flows**: ordered API calls, assertions and database checks described in YAML, with an evidence report
of what was sent, what came back, and why a step passed or failed.

## Install

You need Go 1.23 or newer.

```sh
go install github.com/ruth-tirusew/sleuth/cmd/sleuth@latest
sleuth version
```

Or build from a checkout:

```sh
git clone https://github.com/ruth-tirusew/sleuth
cd sleuth
go build -o sleuth ./cmd/sleuth
```

## Run the example

The repository ships a tiny local service to try flows against:

```sh
go run ./examples/mock &
./sleuth validate examples/login-and-profile.flow.yaml
APP_PASSWORD=s3cret ./sleuth run -env examples/local.env.yaml examples/login-and-profile.flow.yaml
```

`validate` checks the flow and prints the order its nodes will run in. `run` executes it and prints each step:

```text
Flow: login-and-profile  [PASSED]

 ✔ login                request        1ms  POST http://localhost:18099/login -> 200
 ✔ login_ok             assertion      0ms
 ✔ auth_header          transform      0ms
 ✔ profile              request        0ms  GET http://localhost:18099/users/42 -> 200
 ✔ profile_ok           assertion      0ms

5 steps in 2ms
```

The full record, including every request and response with secrets masked, is written to `evidence/` as JSON.

## Next

- [Writing flows](/docs/flows/writing-flows/) for the format.
- [Using Sleuth in CI](/docs/verify/ci/) for exit codes and JUnit output.
