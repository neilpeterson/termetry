# termetry

[![ci](https://github.com/neilpeterson/termetry/actions/workflows/ci.yml/badge.svg)](https://github.com/neilpeterson/termetry/actions/workflows/ci.yml) [![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/neilpeterson/termetry/badge)](https://scorecard.dev/viewer/?uri=github.com/neilpeterson/termetry)

Beautiful, fast terminal dashboards for your telemetry: smooth charts, tables, stats and gauges over multiple data sources, from dashboards you keep as YAML files. termetry is a single Go binary built on [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss). It needs a truecolor terminal, and is best in one with the Kitty graphics protocol, such as Ghostty, Kitty, WezTerm or Rex (a terminal built on libghostty, Ghostty's core), where charts are real anti-aliased images rather than text. It takes no credentials of its own (it signs in with the tools you already use, such as `az login` and `gh auth login`) and sends no telemetry. The [full documentation](https://neilpeterson.github.io/termetry/) covers every pane, source and key.

![termetry demo: a streaming Kubernetes cluster dashboard](docs/media/demo.gif)

**[See the agent in action](https://youtu.be/PqfGu0sZOPY)**: a video of an AI agent building a dashboard, live in the terminal.

## Quickstart

For the best experience, run termetry in [Rex](https://www.superlogical.com/rex): charts draw as smooth images, and your coding agent opens in a split beside the dashboard.

Install it (Homebrew; for Windows or Go see [Install](#install)):

```bash
brew install neilpeterson/tap/termetry
```

Open the demo, a Kubernetes cluster dashboard on simulated data that streams live, with a bad deploy to watch for. It needs no sign-in and no dashboard file:

```bash
termetry demo
```

Then hover a chart for exact values, drag across one to zoom every pane, select a pane with `]` and press `enter` for full screen, and press `?` for every key. For your own data, see [Your first dashboard](#your-first-dashboard).

### A dashboard file

A dashboard is a YAML file: connections to read from, and panes that draw what they return. This one charts a GitHub repository's CI runs and lists its open pull requests. Save it as `repo.yaml`, sign in with `gh auth login`, and run `termetry repo.yaml`:

```yaml
name: repo
range: 1d
connections:
  gh:
    type: github
    repo: neilpeterson/termetry
panes:
  - title: CI runs
    type: line
    query:
      connection: gh
      kind: runs
      count: created
      split: conclusion
  - title: open pull requests
    type: table
    query:
      connection: gh
      kind: prs
```

## What it does

### Look

Smooth line charts with a gradient fill that fades into the background, a hairline grid, last-value tags and dotted threshold lines, in rounded panes with their titles in the border. Where your terminal supports the Kitty graphics protocol (Ghostty, Kitty, WezTerm, Rex), charts are real anti-aliased images; everywhere else they draw in eighth-block text (see [How charts draw](docs/guide/how-it-works/drawing.md#images-or-text)). Each theme (ember, tide, lagoon, dusk, cinder) has its own dark background: a dashboard picks one with `theme:`, a pane can take its own gradient, and `t` cycles them live. Status colors mean the same in every theme.

### Explore

- **Zoom:** drag across any chart and every pane zooms to that window, refetched at a finer grain; `esc` steps back out.
- **Crosshair:** hover a chart for a crosshair across every chart and a tooltip with exact values; `i` turns it off.
- **Full screen:** select a pane (click it, or `]` `[`) and `enter` opens it full screen.
- **Series:** click a line chart's legend to show one series alone, on its own scale.
- **Tables:** sort with `o` `O` or a header click, drag a column's edge to resize it, double-click a header to widen it to its longest value, and scroll the rows.
- **Time:** `1`–`6` pick 15m to 30d; preset ranges refresh on their own, and `r` refreshes now.
- **Cache:** cached data shows at once on launch, then refreshes in the background.

### Edit

- **Export:** `x` copies the selected pane, or the whole dashboard, to the clipboard as a PNG, or saves a PNG or SVG. `termetry export` makes the same pictures from a script.
- **Query editor:** `e` opens the selected pane's YAML beside a live preview. `ctrl+r` runs it without touching the file; `ctrl+s` saves just that pane, comments and all. With no pane selected, `e` opens the whole file the same way.
- **Hot reload:** edit the file in any editor (`termetry edit <name>`), and the open dashboard reloads on save. A save that leaves the file invalid keeps the last good dashboard on screen and shows the error.
- **History:** every change is a version. `u` `U` undo and redo, `h` goes back to any earlier one, up to 200 per dashboard.
- **Dashboard picker:** `l` switches dashboards (type to filter); plain `termetry` starts there.
- **Parameters:** `p` picks a dashboard's environment, subscription or namespace while it's open, from a list you write or one a query fetches from any connection; `-param` sets one from the command line.
- **AI agent:** ask any agent that edits files (Claude Code, GitHub Copilot, Codex) to add or change panes. `termetry skills install` gives it the termetry skill, which teaches it the file format, KQL that charts well and to run `termetry check` after each edit. The open dashboard reloads as it saves (see [With an AI agent](docs/guide/agent.md)).

### Check and automate

- **`termetry check`** runs every pane's queries the way the dashboard would and reports what each would show: rows and series, errors, no data, a row cap, slow queries. `-json` for scripts and agents; it exits 1 on errors (and warnings, with `-strict`). `termetry validate` checks a file without running anything, for CI.

### Sources

- **Azure Monitor metrics:** any resource's platform metrics, with an aggregation and a split by dimension.
- **Log Analytics KQL:** a resource's logs, a whole workspace, or an Application Insights component's telemetry.
- **Azure Resource Graph:** inventory across subscriptions, such as resources by type or VMs by power state.
- **Azure Activity Log:** who changed what and whether it worked, as tables or counts over time, with no workspace needed.
- **GitHub:** a repository's issues, pull requests and Actions runs, as tables or as counts over time.
- **SQL Server:** `SELECT` queries on Azure SQL Database and SQL Managed Instance, as tables or time series, signed in with `az login`.
- **Prometheus:** PromQL on any Prometheus server, including Azure Monitor managed Prometheus, as time series or current values.
- **Azure Data Explorer:** KQL on a Data Explorer cluster or a Fabric Eventhouse, as tables or time series, signed in with `az login`.

A pane can chart several queries from different resources on one time axis. Sign-in belongs to the source's own tool (`az login`, `gh auth login`): termetry never takes a password.

### Read-only

termetry only reads, whatever your role allows. Each source has an allowlist of read requests, and anything else (a write, or a read that returns secrets such as keys) is refused before it's sent. SQL must be a single `SELECT`, so sign in with a `db_datareader` identity. Every request goes to a local audit log (`termetry audit` says where). The only files termetry writes are its own: dashboards, their history and its cache. A dashboard file runs no commands, but it names the hosts it reads from, so open files from people you trust. More in [security and privacy](docs/guide/how-it-works/security.md).

## Getting started

### Install

| On | Command |
|---|---|
| macOS or Linux (Homebrew) | `brew install neilpeterson/tap/termetry` |
| Windows (Scoop) | `scoop bucket add neilpeterson https://github.com/neilpeterson/scoop-bucket` then `scoop install termetry` |
| Anywhere with Go | `go install github.com/neilpeterson/termetry/cmd/termetry@latest` |

Or download an archive for your platform from [Releases](https://github.com/neilpeterson/termetry/releases).

### Your first dashboard

Start one on sample data. termetry opens it and starts your coding agent beside it (Claude Code or GitHub Copilot), which asks what you'd like to build and points the panes at your data:

```bash
termetry new mydash
```

Coming from Grafana? Export a dashboard's JSON and your agent converts it, setting up its connections with you first:

```bash
termetry import my-dashboard.json
```

See [Import from Grafana](docs/guide/import.md) for what carries over.

The [tutorial](docs/guide/tutorial.md) builds a dashboard on your own data, Azure, SQL Server or GitHub, step by step.

## Dashboards: widgets and connections

Each pane on a dashboard combines a **widget**, which draws the data, with **queries** on a **connection**, which fetches it. Any widget works with any connection, so a line can chart several metrics from different resources and a table can show any KQL. The `azure` connection reads Azure Monitor metrics, Log Analytics logs (from a resource, a whole workspace with `workspace:`, or an Application Insights component), Resource Graph inventory and the Activity Log. **Field settings** (`fields:`) say how values read: units, display and HTTP status coloring.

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
| `t` | Next theme (the file doesn't change) |
| `l` | Switch dashboards |
| `?` | Show every key |
| `q` | Quit (`esc` never quits) |

## Contributing

- [docs/spec.md](docs/spec.md): the full specification, the source of truth for how termetry behaves.
- [docs/architecture.md](docs/architecture.md): packages and interfaces.
- [CONTRIBUTING.md](CONTRIBUTING.md): how to build, test and propose a change.
- [SECURITY.md](SECURITY.md): how to report a vulnerability privately.
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) and [GOVERNANCE.md](GOVERNANCE.md): how we work together and how decisions are made.

## License

termetry is licensed under the [Apache License 2.0](LICENSE).
