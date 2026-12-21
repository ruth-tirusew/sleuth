---
title: "Sleuth CLI reference"
description: "Every Sleuth command and its flags: validate, run, snapshot, diff, coverage, serve, scaffold and version."
sidebar:
  label: CLI reference
  order: 1
---

| Command | Purpose |
|---|---|
| `sleuth validate [--parallel N] <flow>` | Check a flow and print its execution order; with `--parallel`, which nodes would run together |
| `sleuth run [flags] <flow>` | Run a flow |
| `sleuth snapshot -env env.yaml -source NAME [-out file] [-force]` | Save a contract source's live OpenAPI document as its baseline |
| `sleuth diff [-fail-on breaking\|review\|never] [-json] OLD NEW` | Compare two versions of an OpenAPI document |
| `sleuth coverage [-min N] [-list] [-json\|-markdown] evidence.json...` | Combine registry coverage across runs; `-min` exits 1 below that percentage |
| `sleuth serve [-dir flows] [-env default.env.yaml] [-addr 127.0.0.1:8787]` | Local web dashboard to run a flow and watch it live |
| `sleuth scaffold -source NAME (-env env.yaml \| -spec openapi.json) [-list] ["GET /path"]` | Generate a starter node from an OpenAPI operation |
| `sleuth version` | Print the version |

Flags may come before or after the file (`sleuth run flow.yaml -env e.yaml` works). `sleuth help` lists the commands,
and `sleuth help <command>` (or `sleuth <command> -h`) shows a command's flags.

## `sleuth run` flags

| Flag | Meaning |
|---|---|
| `-env FILE` | environment file (vars and secret names) |
| `-out FILE` | evidence JSON path (default `evidence/<flow>-<timestamp>-<run id>.json`) |
| `-parallel N` | run up to N independent nodes at once |
| `-timeout D` | stop the whole run after D (e.g. `10m`); exits 3 |
| `-cleanup-timeout D` | time allowed for `finally:` nodes (default 30s) |
| `-run-id X` | value of `{{ .run.id }}`; pin it to repeat a run with the same data |
| `-junit FILE` | also write JUnit XML |
| `-coverage list\|count\|off` | registry coverage shown in the printed report |
| `-spec-drift-fail breaking\|review` | fail when a contract source differs from its saved baseline |
| `-shapes FILE`, `-record-shapes FILE`, `-shape-drift-fail breaking\|any` | behavioural snapshots |

## The dashboard

`sleuth serve` listens on loopback only and requires a random per-start token, printed in the URL. It runs flows with the
process's secrets, so it is meant for your own machine. It is an experiment and may change.
