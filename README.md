# legacy-map

[![CI](https://github.com/drkilla/legacy-map/actions/workflows/ci.yml/badge.svg)](https://github.com/drkilla/legacy-map/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/drkilla/legacy-map)](https://github.com/drkilla/legacy-map/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Automatic execution flow mapping for PHP (Symfony, Laravel, anything with namespaces) via XDebug + AI.

> You click in your app. You ask Claude: "What just happened?" He tells you.

## The problem

On a PHP codebase — especially legacy:
- Nobody knows exactly what the code does
- Documentation doesn't exist or is outdated
- Devs spend hours navigating code to understand a single flow
- There's dead code nobody dares to touch

## How it works

```
You trigger a request in your app
        │
   XDebug captures the full execution trace
        │
   legacy-map filters the noise (99.97% of framework calls eliminated)
        │
   You ask Claude → he explains the flow, generates docs, diagrams
```

Works without AI too — `parse` outputs JSON, an ASCII tree, a Mermaid diagram, or a full Markdown report (`--format`), and `diff` compares two flows. No LLM required.

## Real-world results

| Endpoint | Raw calls | After filtering | Reduction |
|----------|-----------|-----------------|-----------|
| POST /api/admin/clients | 133,000 | 43 | 99.97% |
| POST /api/auth/login | 102,272 | 29 | 99.97% |
| GET /api/admin/cases | 133,000 | 43 | 99.97% |
| POST /api/chat | 7,432 | 16 | 99.78% |

## Quick Start

### 1. Install

```bash
# Prebuilt binary (Linux/macOS — no Go required)
curl -fsSL https://raw.githubusercontent.com/drkilla/legacy-map/main/install.sh | sh

# Or with Go 1.23+
go install github.com/drkilla/legacy-map@latest
```

Windows binaries are available on the [releases page](https://github.com/drkilla/legacy-map/releases).

### 2. Setup in your project

```bash
cd /your/symfony/project
legacy-map setup --service php     # Docker Compose projects
legacy-map doctor                  # explains anything that still blocks tracing
```

`setup` writes an XDebug ini and a compose override **outside the project** (in the legacy-map state directory of this project, under your user cache directory) and recreates the PHP service with them. The ini goes to the last directory of `PHP_INI_SCAN_DIR` reported by `php --ini`; when PHP names none, setup stops before writing anything. The overlay is rendered in a temporary directory and checked with `docker compose config` first: if compose rejects it, nothing is written and the service is not recreated. `XDEBUG_MODE` is set on the service, since an `XDEBUG_MODE=off` in the container environment would override the `xdebug.mode` of the ini; teardown brings the original value back. No project file is modified; `legacy-map teardown` recreates the service without the overlay and checks that `git status` and `git diff` are byte-identical to before. Tracing starts on the `XDEBUG_TRACE` trigger only; if the step debugger was always on, it stays on.

For a local PHP (no Docker), `legacy-map init` writes the same ini in the state directory and tells you how to load it.

### 3. Connect Claude Code

```bash
legacy-map setup-mcp <trace directory printed by setup>
```

### 4. Use

Restart Claude Code, then:

```
> "Trace the flow of POST /api/clients"
```

Claude triggers the request, captures the XDebug trace, and explains the full execution flow. No browser, no curl.

## The killer feature: trigger_trace

No need to leave Claude Code. Just ask:

```
> "What happens when I POST to /api/auth/login?"
> "Trace the GET /api/cases flow with this token: Bearer xxx"
> "Compare the flows of /login and /clients"
```

Claude uses the `trigger_trace` MCP tool to fire the HTTP request with XDebug tracing, capture the trace, filter it, and explain the result — all in one question.

## Commands

```bash
legacy-map setup / teardown        # Enable / remove tracing on a compose service, no project file touched
legacy-map doctor                  # Why tracing does not work here, and what to change
legacy-map init                    # Local PHP: write the XDebug ini in the state directory
legacy-map run -- php <script> …   # Trace a PHP command (PHPUnit test, console command, consumer)
legacy-map ingest <file.xt[.gz]>   # Ingest a trace produced elsewhere (masked artifact, raw deleted)
legacy-map parse <file.xt[.gz]>    # Parse a trace → JSON/tree/mermaid/markdown (read-only)
legacy-map diff <a.xt> <b.xt>      # Compare two traces (flow changes, N+1s)
legacy-map watch <dir>             # Watch and ingest continuously
legacy-map serve <dir>             # Watcher + MCP server (for Claude Code)
legacy-map setup-mcp <dir>         # Configure Claude Code automatically
```

### Tracing a command, a test, a consumer

```bash
legacy-map run -- php vendor/bin/phpunit --filter DeleteOrderItemFromCartTest
legacy-map run --compose-service php -- php bin/console app:cart:recalculate 7
```

`run` passes the XDebug settings as `php -d` flags and `XDEBUG_MODE`/`XDEBUG_TRIGGER` for that process only, warms the Symfony cache first (`bin/console cache:warmup`, untraced, `--warmup=none` to skip), waits for the trace of its run id, ingests it and returns the exit status of the command. PHPUnit internals are filtered out (`phpunit` preset) and the test method is the first node.

### Values, secrets and retention

Parameters and return values are masked by default: numbers, booleans and null are shown, strings, arrays and objects are reduced to their type (`string(19)`, `array(3)`, `object(App\Entity\Order)`), query values of URIs are masked. `--reveal` shows strings inside `--focus` subtrees only, and known secret shapes (sensitive keys, bearer tokens, API keys, JWT, URL credentials, emails, identifiers mixing letters and digits) stay redacted even then.

`watch`, `serve`, `run` and `ingest` delete the raw `.xt` once it is ingested and keep only the masked result in `<trace dir>/.legacy-map/artifacts/` (reloaded on restart); `--keep-raw` keeps the raw file. `parse` never deletes anything.

### Focus on a vendor call

```bash
legacy-map parse --focus='Sylius\Component\Core\OrderProcessing\OrderPaymentProcessor::process' trace.xt
```

The focused call and everything it calls are kept, vendor and excluded namespaces included, with their (masked) values, never collapsed. Every JSON result carries `schema_version`, a `filter_report` (calls dropped per rule) and `warnings` (no return value captured, container recompiled during the trace, partial trace).

### Human-readable output (no LLM required)

```bash
# ASCII call tree in the terminal
legacy-map parse --format=tree trace.xt

# Mermaid sequence diagram, ready to paste in a README or PR
legacy-map parse --format=mermaid trace.xt

# Full Markdown report: stats, services, diagram, external dependencies
legacy-map parse --format=markdown trace.xt > docs/flows/login.md
```

### Compare two flows

```bash
legacy-map diff before.xt after.xt
```

```
− Only in A (1):
    1× App\Service\LegacyHasher->hash (3.2 ms)
+ Only in B (1):
    1× App\Service\ArgonHasher->hash (5.1 ms)
Δ Call count changed (1):
    App\Repository\UserRepository->find: 1× → 4× (2.0 ms → 9.4 ms)
= 26 functions identical
```

Perfect for verifying that a refactor kept the same execution flow, or spotting an N+1 regression. `--format=json` for machine consumption.

### Options

```bash
# Application namespaces are auto-detected from composer.json (PSR-4/PSR-0).
# Override explicitly if needed:
legacy-map parse --app-ns=Acme\\ trace.xt

# Framework presets: add common excludes (laravel → Illuminate\, Carbon\, ...; phpunit → PHPUnit\, SebastianBergmann\, ...)
legacy-map parse --preset=laravel trace.xt
legacy-map parse --preset=symfony,phpunit trace.xt

# Exclude additional namespaces
legacy-map parse --exclude-ns=Sentry\\,Jean85\\ trace.xt

# Pretty-print JSON (default: compact)
legacy-map parse --pretty trace.xt

# Control return values: value (default, masked), type (type only), none (omit)
legacy-map parse --returns=type trace.xt
legacy-map parse --returns=none trace.xt

# Disable trivial call collapsing (getters/setters/hydrations)
legacy-map parse --no-collapse trace.xt

# HTTP timeout for slow endpoints (default: 30s)
legacy-map serve --http-timeout=60 ./xdebug-traces

# Large traces: keep waiting while the trace of a run is written/parsed (default 300s);
# a file without TRACE END is ingested as a partial snapshot after --stall-timeout seconds without growth
legacy-map serve --ingest-wait=600 --stall-timeout=10 ./xdebug-traces

# trace_command runs PHP in this compose service
legacy-map serve --compose-service=php ./xdebug-traces
```

### Output optimization

On large traces (1000+ nodes), the default settings optimize for LLM consumption:
- **Compact JSON** — ~50% smaller than pretty-printed
- **Trivial call collapse** — getters, setters, `toDomain()`, `toArray()` with <1ms and no children are grouped into a single summary node
- **MCP server defaults** — uses `--returns=type` automatically (shows `CustomerModel` instead of the full object dump)

## MCP Tools

| Tool | Description |
|------|-------------|
| `trigger_trace` | Trigger an HTTP request with XDebug and return the call tree of that request (run id correlation, untraced warm-up first, optional `focus`) |
| `trace_command` | Run a PHP script of the project (PHPUnit test, console command) with XDebug and return its call tree |
| `list_traces` | List traces with metadata, including the ones still being ingested |
| `get_last_trace` | Return the N most recent traces, or the trace of a `run_id` |
| `get_trace_by_uri` | Find traces by URI pattern |

`trigger_trace` sends a unique run id as the `XDEBUG_TRACE` trigger value; XDebug copies it into the file name through `%R`, so the returned trace is always the one of this request, even with concurrent traffic. When nothing comes back, the message names the watched directory, the run id and the likely causes; `legacy-map doctor` gives the full diagnosis.

FrankenPHP worker mode: XDebug decides to trace once per worker, not per request, so request triggers are ignored there. Trace in a classic (non-worker) service for now.

## What the filtering eliminates

legacy-map applies 3 layers of filtering:

1. **PHP internal functions** — `strlen`, `array_map`, `sprintf`... eliminated
2. **Framework namespaces** — `Symfony\`, `Doctrine\`, `Twig\`, `Monolog\`... excluded
3. **Vendor collapse** — when your code calls `EntityManager::persist()`, you see the call but not Doctrine's 200 internal lines

Result: on a typical Symfony request, 99.97% of calls are framework noise. legacy-map keeps only your application code.

## Documentation generation

With captured traces, ask Claude to generate docs:

```
> "Generate technical documentation for all captured flows
>  with Mermaid sequenceDiagram diagrams"
```

Claude produces for each endpoint:
- A business summary (readable by non-devs)
- A Mermaid sequence diagram
- The list of services involved with their roles
- External dependencies (Doctrine, Mailer, etc.)
- Observations: perf bottlenecks, N+1, dead code

## Troubleshooting

### No traces appearing

Run `legacy-map doctor` first: it checks XDebug, the effective mode (`XDEBUG_MODE` overrides the ini), the trace format, XDebug 2 settings silently ignored, the trigger mode, FrankenPHP worker mode, whether the directory XDebug writes to is the one legacy-map reads, and whether the Symfony cache is cold.

**XDebug not installed:**
```bash
php -m | grep xdebug
# Docker: docker compose exec php php -m | grep xdebug
```
If absent, `legacy-map init` guides you through installation.

**XDebug installed but not tracing:**
```bash
# Check config
php -i | grep xdebug.mode
# Should show: trace

php -i | grep xdebug.start_with_request
# If "trigger": add ?XDEBUG_TRACE=1 to the URL
# If "yes": every request is traced automatically
```

**Compressed traces (.xt.gz):** supported natively — XDebug 3 compresses by default and legacy-map reads both `.xt` and `.xt.gz`.

**Trace directory not accessible:**
```bash
# Check the directory exists and is writable
ls -la /tmp/xdebug-traces/

# Docker: check the volume is mounted
docker compose exec php ls -la /tmp/xdebug-traces/
```

### trigger_trace timeout

Some endpoints are slow (external API calls, LLM, heavy processing).

```bash
# Increase the MCP server default timeout
legacy-map serve --http-timeout=60 ./xdebug-traces
```

Or in Claude Code, specify the timeout:
```
> "Trace POST /api/chat with a 120 second timeout"
```

### Empty call tree (only Kernel bootstrap)

The request failed before reaching application code (401, 404, 500 at framework level).

- **401**: endpoint requires authentication. Pass the JWT token in headers.
- **404**: wrong URL. Check with `bin/console debug:router`.
- **500**: PHP error. Check `var/log/dev.log`.

### Too much noise in the call tree

```bash
# Exclude specific namespaces
legacy-map serve --exclude-ns=Sentry\\,Jean85\\,ContainerXXX\\ ./xdebug-traces
```

### MCP not connecting in Claude Code

```bash
# Check the binary is accessible
which legacy-map

# Check MCP config
claude mcp list

# Restart Claude Code after MCP config changes
```

## Claude Code integration

For Claude to automatically use legacy-map instead of reading source code, add to your project's `CLAUDE.md`:

```markdown
## Tracing & Flow Analysis

This project has the legacy-map MCP server connected.
For any question about "what happens when...", "trace the flow of...",
or any execution flow analysis: use the legacy-map MCP tools
(trigger_trace, list_traces, get_last_trace, get_trace_by_uri)
INSTEAD OF reading source code statically.
```

## Prerequisites

- **PHP with XDebug 3.x** (on the target project)
- **Symfony, Laravel, or any PHP project** — app namespaces are auto-detected from `composer.json`, framework noise is filtered via presets
- Go 1.23+ only if installing with `go install` (prebuilt binaries don't need it)

## Architecture

```
legacy-map (Go binary)
├── Parser      — streaming TSV (bufio.Scanner, handles 50-500 MB files, .xt and .xt.gz)
├── Filter      — 3 layers (PHP internals, namespaces, vendor collapse) + presets
├── CallTree    — tree reconstruction + merge + dedup + diff
├── Format      — tree / mermaid / markdown renderers
├── Watcher     — fsnotify, thread-safe ring buffer
└── MCP Server  — stdio, 4 tools for Claude Code / Cursor / Copilot
```

## License

MIT
