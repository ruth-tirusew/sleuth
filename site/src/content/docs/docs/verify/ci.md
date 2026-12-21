---
title: "Run Sleuth API checks in CI"
description: "Run Sleuth in CI: distinct exit codes, JUnit output, run timeouts and a GitHub Actions example."
sidebar:
  label: Using Sleuth in CI
  order: 2
---

## Exit codes

| Code | Meaning |
|---|---|
| 0 | everything passed |
| 1 | an assertion, contract or poll-timeout failure |
| 2 | usage, config, secret or flow error (results can't be trusted) |
| 3 | infrastructure failure only (safe for CI to retry) |
| 130 | interrupted (Ctrl-C or SIGTERM); cleanup still ran |

When a run has several kinds of failure, 2 wins over 1, and 1 over 3. **Retry on 3 only**: a wrong response is a real
finding, and retrying it hides the problem.

## JUnit and timeouts

`-junit results.xml` also writes the results as JUnit XML. Each step is a test case: a failed check, contract or poll is
a `<failure>`, an unreachable system or a broken flow is an `<error>`, a skipped step is `<skipped>`. Verdicts no single
step carries (spec drift, behaviour drift, the run's timeout) are extra test cases, so a run that exits non-zero never
shows as all green.

`-timeout 10m` bounds the whole run: work in flight is stopped, unstarted nodes are skipped, and the run exits 3.
`finally:` nodes still run, within `-cleanup-timeout`.

## Quieter output

When `CI=true` (set by GitHub Actions, GitLab CI and most systems), the printed report shows registry coverage as counts
only. The evidence file always has the full list.

## GitHub Actions

```yaml
jobs:
  api-flow:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: '1.23'
      # @latest is the newest release; pin a tag (@vX.Y.Z, see the repo's tags) so every run uses the same Sleuth
      - run: go install github.com/ruth-tirusew/sleuth/cmd/sleuth@latest
      - run: sleuth validate flows/checkout.flow.yaml
      - name: Run flow
        env:
          APP_PASSWORD: ${{ secrets.APP_PASSWORD }}   # every name under `secrets:` must be set
        run: >
          sleuth run -env flows/staging.env.yaml -out evidence/run.json
          -junit evidence/results.xml -timeout 10m flows/checkout.flow.yaml
      - uses: actions/upload-artifact@v4
        if: always()
        with:
          name: sleuth-evidence
          path: evidence/
```

Run flows after unit tests, on pull requests or nightly rather than on every commit, and upload the evidence so a failure
can be read without re-running it.
