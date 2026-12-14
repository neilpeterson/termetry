# termetry

[![ci](https://github.com/neilpeterson/termetry/actions/workflows/ci.yml/badge.svg)](https://github.com/neilpeterson/termetry/actions/workflows/ci.yml) [![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/neilpeterson/termetry/badge)](https://scorecard.dev/viewer/?uri=github.com/neilpeterson/termetry)

Beautiful, fast terminal dashboards for your telemetry: smooth charts, tables and stats in any truecolor terminal. Today termetry reads Azure Monitor metrics and Log Analytics KQL (a resource's logs, a whole workspace or Application Insights), GitHub issues, pull requests and Actions runs, SQL queries on Azure SQL Database and SQL Managed Instance, PromQL on Prometheus, and KQL on Azure Data Explorer and Fabric Eventhouses.

![termetry demo: a streaming Kubernetes cluster dashboard](docs/media/demo.gif)

## Quickstart

Install it (Homebrew; for Windows or Go see [Install](#install)):

```bash
brew install neilpeterson/tap/termetry
```

Open the demo, a Kubernetes cluster dashboard on simulated data that streams live, with a bad deploy to watch for. It needs no sign-in and no dashboard file:

```bash
termetry demo
```

Then hover a chart for exact values, drag across one to zoom every pane, select a pane with `]` and press `enter` for full screen, and press `?` for every key. For your own data, see [Your first dashboard](#your-first-dashboard).

## Overview

Run `termetry <dashboard>` and the dashboard renders in your terminal. termetry handles no credentials of its own: for Azure it uses your existing `az login`, for GitHub your `gh auth login`. It sends no telemetry: it talks only to the services your dashboards read. Dashboards are YAML files you can keep in a repo. Cached data shows at once, then refreshes in the background.

The aim is Grafana in the terminal: one dashboard format over many sources. Azure Monitor and Log Analytics came first, then GitHub, SQL Server, Prometheus and Azure Data Explorer.

termetry was called azdash before its first release.

It's a single Go binary built on [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss).

## What it does

### Look

Smooth line charts with a gradient fill that fades into the background, a hairline grid, last-value tags and dotted threshold lines, in rounded panes with their titles in the border. Where your terminal supports the Kitty graphics protocol (Ghostty, Kitty, WezTerm), charts are real anti-aliased images; everywhere else they draw in eighth-block text (see [How charts draw](docs/guide/how-it-works/drawing.md#images-or-text)). Each theme (ember, tide, lagoon, dusk, cinder) has its own dark background: a dashboard picks one with `theme:`, a pane can take its own gradient, and `t` cycles them live. Status colors mean the same in every theme.

### Explore

- **Zoom:** drag across any chart and every pane zooms to that window, refetched at a finer grain; `esc` steps back out.
- **Crosshair:** hover a chart for a crosshair across every chart and a tooltip with exact values; `i` turns it off.
- **Full screen:** select a pane (click it, or `]` `[`) and `enter` opens it full screen.
- **Series:** click a line chart's legend to show one series alone, on its own scale.
- **Tables:** sort with `o` `O` or a header click, drag a column's edge to resize it, double-click a header to widen it to its longest value, and scroll the rows.
- **Time:** `1`–`6` pick 15m to 30d; preset ranges refresh on their own.

### Edit

- **Export:** `x` copies the selected pane, or the whole dashboard, to the clipboard as a PNG, or saves a PNG or SVG. `termetry export` makes the same pictures from a script.
- **Query editor:** `e` opens the selected pane's YAML beside a live preview. `ctrl+r` runs it without touching the file; `ctrl+s` saves just that pane, comments and all. With no pane selected, `e` opens the whole file the same way.
- **Hot reload:** edit the file in any editor (`termetry edit <name>`), and the open dashboard reloads on save. A save that leaves the file invalid keeps the last good dashboard on screen and shows the error.
- **History:** every change is a version. `u` `U` undo and redo, `h` goes back to any earlier one, up to 200 per dashboard.
- **Dashboard picker:** `l` switches dashboards (type to filter); plain `termetry` starts there.
- **Parameters:** `p` picks a dashboard's environment, subscription or resource group while it's open; `-param` sets one from the command line.
- **AI agent:** ask any agent that edits files (Claude Code, GitHub Copilot, Codex) to add or change panes. The termetry skill teaches it the file format and to run `termetry check` after each edit, and the open dashboard reloads as it saves (see [With an AI agent](docs/guide/agent.md)).

### Check and automate

- **`termetry check`** runs every pane's queries the way the dashboard would and reports what each would show: rows and series, errors, no data, a row cap, slow queries. `-json` for scripts and agents; it exits 1 on errors (and warnings, with `-strict`). `termetry validate` checks a file without running anything, for CI.
- **An agent skill:** `termetry skills install` teaches your AI agent the file format, KQL that charts well and to run `termetry check` after each edit (see [With an AI agent](docs/guide/agent.md)).

### Sources

- **Azure Monitor metrics:** any resource's platform metrics, with an aggregation and a split by dimension.
- **Log Analytics KQL:** a resource's logs, a whole workspace, or an Application Insights component's telemetry.
- **GitHub:** a repository's issues, pull requests and Actions runs, as tables or as counts over time.
- **SQL Server:** `SELECT` queries on Azure SQL Database and SQL Managed Instance, as tables or time series, signed in with `az login`.
- **Prometheus:** PromQL on any Prometheus server, including Azure Monitor managed Prometheus, as time series or current values.
- **Azure Data Explorer:** KQL on a Data Explorer cluster or a Fabric Eventhouse, as tables or time series, signed in with `az login`.

A pane can chart several queries from different resources on one time axis. Sign-in belongs to the source's own tool (`az login`, `gh auth login`): termetry never takes a password.

### Read-only

termetry only reads, whatever your role allows. Every request passes a read-only guard, an allowlist per source, and anything else is refused before it's sent: writes, and reads that return secrets (such as listing keys). Every request, allowed or refused, goes to a local audit log (`termetry audit` says where; about 20 MB at most). SQL doesn't travel over HTTP, so termetry instead refuses any SQL query that isn't a single `SELECT` before sending it, and audits every one; there the real guarantee is the database's permissions, so sign in with an identity that has `db_datareader` only. A dashboard file is declarative, with no commands, so editing one can't turn it into an action; it does name the hosts it reads from (a Prometheus `url`, a GitHub Enterprise `host`, a SQL `server`), so open files from people you trust. The only things termetry writes are its own files: dashboards, their history and its cache (query results, which [a connection can keep off disk](docs/guide/how-it-works/refresh.md#cached-data)). A Reader-only identity is still a good backstop.

## Getting started

### Install

| On | Command |
|---|---|
| macOS or Linux (Homebrew) | `brew install neilpeterson/tap/termetry` |
| Windows (Scoop) | `scoop bucket add neilpeterson https://github.com/neilpeterson/scoop-bucket` then `scoop install termetry` |
| Anywhere with Go | `go install github.com/neilpeterson/termetry/cmd/termetry@latest` |

Or download an archive for your platform from [Releases](https://github.com/neilpeterson/termetry/releases); [SECURITY.md](SECURITY.md#verifying-a-release) says how to check its signature. `termetry version` prints what you have.

### Your first dashboard

Write the example dashboard as a starter file, set its `<placeholders>` to your Prometheus, and open it:

```bash
termetry new mydash
```

```bash
termetry mydash
```

The [tutorial](docs/guide/tutorial.md) builds a dashboard on your own data, Azure, SQL Server or GitHub, step by step.

## Dashboards: widgets and connections

Each pane on a dashboard combines a **widget**, which draws the data, with **queries** on a **connection**, which fetches it. The `azure` connection reads Azure Monitor metrics and Log Analytics logs: a resource's, a whole workspace's (`workspace:`) or an Application Insights component's. Neither side knows about the other, so a line can chart several metrics from different resources, a table can show any KQL, and new widgets and data sources slot in as they're added. **Field settings** (`fields:`) say how values read: units, display and HTTP status coloring.

**Widget types** (a pane's `type:`): [`line`](docs/guide/panes/line.md), [`table`](docs/guide/panes/table.md), [`stat`](docs/guide/panes/stat.md), [`gauge`](docs/guide/panes/gauge.md), [`bar`](docs/guide/panes/bar.md), [`pie`](docs/guide/panes/pie.md), [`heatmap`](docs/guide/panes/heatmap.md) and [`text`](docs/guide/panes/text.md). Each page says what it shows, the data it takes and its options, with a whole dashboard to paste.

```yaml
name: edge
range: 4h
connections:
  azure:
    type: azure
panes:
  - title: apim
    type: line
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      metric: Requests
      split: GatewayResponseCodeCategory

  - title: apim requests
    type: table
    width: full
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      kql: |
        AzureDiagnostics
        | project TimeGenerated, url_s, responseCode_d, DurationMs
        | sort by TimeGenerated desc
```

Other sources are [connections](docs/guide/connections/README.md) too: GitHub, SQL Server, Prometheus and Azure Data Explorer, each on its own page. [Dashboard files](docs/guide/dashboards.md) has the full format.

## Keys

The most-used keys. Press `?` in termetry, or see [the key guide](docs/guide/keys.md), for all of them.

| Key | What it does |
|---|---|
| `1`–`6`, `←` `→` | Time range: 15m, 1h, 4h, 1d, 7d, 30d |
| drag, `esc` | Zoom every pane to a window; step back out |
| hover, `i` | Crosshair and exact values; `i` turns them off |
| click, `]` `[`, `enter` | Select a pane; open it full screen (`esc` backs out) |
| `e` | Edit the selected pane beside a live preview, or with none selected the whole file (`ctrl+r` runs, `ctrl+s` saves) |
| `x` | Export the selected pane, or the whole dashboard: copy a PNG, or save a PNG or SVG |
| `u` `U`, `h` | Undo / redo a change; history |
| `l` | Switch dashboards |
| `q` | Quit (`esc` never quits) |

## Documentation

The [user guide](docs/guide/README.md):

- [Tutorial](docs/guide/tutorial.md), [commands](docs/guide/commands.md) and [keys](docs/guide/keys.md).
- Writing dashboards: [the file](docs/guide/dashboards.md), [panes](docs/guide/panes/README.md), [queries](docs/guide/queries.md), [field settings](docs/guide/fields.md), [layout](docs/guide/layout.md) and [parameters](docs/guide/parameters.md).
- [Connections](docs/guide/connections/README.md): [Azure](docs/guide/connections/azure.md), [GitHub](docs/guide/connections/github.md), [SQL Server](docs/guide/connections/sqlserver.md), [Prometheus](docs/guide/connections/prometheus.md) and [Azure Data Explorer](docs/guide/connections/adx.md).
- [With an AI agent](docs/guide/agent.md).
- How it works: [refresh and caching](docs/guide/how-it-works/refresh.md), [time series](docs/guide/how-it-works/time-series.md), [how charts draw](docs/guide/how-it-works/drawing.md), [security and privacy](docs/guide/how-it-works/security.md) and [file versions](docs/guide/how-it-works/versions.md).

For contributors:

- [docs/spec.md](docs/spec.md): the full specification, the source of truth for how termetry behaves.
- [docs/architecture.md](docs/architecture.md): packages and interfaces.
- [CONTRIBUTING.md](CONTRIBUTING.md): how to build, test and propose a change.
- [SECURITY.md](SECURITY.md): how to report a vulnerability privately.
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) and [GOVERNANCE.md](GOVERNANCE.md): how we work together and how decisions are made.

## License

termetry is licensed under the [Apache License 2.0](LICENSE).
