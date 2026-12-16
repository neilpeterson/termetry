# Commands

## Open a dashboard

| Command | What it does |
|---|---|
| `termetry` | Pick a dashboard to open |
| `termetry <name or path>` | Open a dashboard ([where termetry looks](dashboards.md#where-files-live)) |
| `termetry <folder>` | Pick from the dashboards in a folder |
| `termetry list [folder]` | List the dashboards termetry can find, or a folder's |
| `termetry demo` | Open the [example](#the-example) on simulated data |

Opening a dashboard or the demo takes these flags, before or after the name (`termetry web-app -range 1d`):

| Flag | Default | Meaning |
|---|---|---|
| `-range` | the file's, else `4h` | `15m`, `1h`, `4h`, `1d`, `7d` or `30d` |
| `-param` | the file's defaults | Set a [parameter](parameters.md), as `name=value`. Repeat it for several parameters; give several values as `name=a,b`, and All as `name=All` |
| `-pixels` | `auto` | [Chart images](how-it-works/drawing.md#images-or-text): `auto`, `on` or `off` |

## Write a dashboard

| Command | What it does |
|---|---|
| `termetry new <name>` | [Start a dashboard](#start-a-dashboard): write one on sample data in this folder, open it, and start your coding agent beside it. `-no-agent` doesn't start the agent |
| `termetry import <export.json>` | [Import a Grafana dashboard](import.md): write a dashboard in this folder for a Grafana JSON export, open it, and start your coding agent beside it to convert the export. `-o <name>` names the dashboard (default: the export's title) |
| `termetry edit <name>` | Open a dashboard in `$VISUAL`, else `$EDITOR` (else `vi`, or `notepad` on Windows) |
| `termetry skills install` | Install the [AI agent](agent.md) skill. `-dir` picks the folder. `termetry skills` alone shows the skill |

## Start a dashboard

```bash
termetry new mydash
```

`termetry new` writes `mydash.yaml`: a line chart and a table on [sample data](connections/README.md#sample-data), so something draws at once, with a `sample data` badge in the header. It opens the dashboard and starts your [coding agent](agent.md) beside it, which asks you to describe what you'd like to build, finds your data and replaces the sample panes with real ones. That happens in Rex, a terminal built on libghostty that termetry can split into panes; in other terminals, press `a` to start the agent. Without an agent, point the panes at a [connection](connections/README.md) yourself.

## The example

termetry has one example dashboard: a Kubernetes cluster on Prometheus, with gauges, stats, lines, a heatmap, a pie, bars and tables. `termetry demo` opens it on simulated data: a made-up cluster that streams a new point every 5 seconds on `15m`, with a bad deploy a few seconds after the welcome card closes.

## Check a dashboard

| Command | What it does |
|---|---|
| `termetry validate <name>` | Check the file, without running anything |
| `termetry check <name>` | Run every pane's queries and report what each would show: rows, series, errors, no data, a row cap, slow queries |

Both exit with an error code when something is wrong, so they work in CI. `check` also takes `-range`, `-param` and:

| Flag | Meaning |
|---|---|
| `-json` | Print the report as JSON, for scripts and AI agents |
| `-strict` | Treat warnings as errors |

Before the panes, `check` lists the connections they use: the hosts each contacts and how it signs in. Read it before opening a file someone else wrote. Then it lists the choices of each [parameter listed by a query](parameters.md#list-choices-with-a-query), and warns when a list is empty, doesn't have the parameter's value, or waits on a parameter to choose first. A `query` parameter without a `default` takes its first listed value, in `check` and `export` as in the dashboard.

```
web-app.yaml · 4h (Dec 15 13:20 to Dec 15 17:20, 5m grain) · 3 panes
connections: az (azure: management.azure.com, api.loganalytics.io, *.metrics.monitor.azure.com · az login)
             prom (prometheus: prom.example.com · no sign-in)
ok       ${ns}                        param    12 choices · 0.4s
ok     1 requests                     line     1 query · 2 series · 96 rows · 0.8s
```

## Export a picture

| Command | What it does |
|---|---|
| `termetry export <name>` | Draw the dashboard, or one pane, as a PNG or SVG, and print the file's path |

It fetches every pane the way the open dashboard would, then draws it as the [`x` key](keys.md#export) does. It takes `-range`, `-param` and:

| Flag | Default | Meaning |
|---|---|---|
| `-o` | `<name>.png`, or `<name>-<pane>.png`, in this folder | The file to write. `.png` or `.svg` picks the format. A file there is replaced; a link isn't followed |
| `-pane` | the whole dashboard | The title of the one pane to draw, full screen |
| `-width` | `120` | The screen's width in columns, at most 4096 |
| `-height` | `40` | The screen's height in rows, at most 4096. Panes are laid out for it, and every pane is drawn |
| `-demo` | off | Use the demo's simulated data. The name can be `cluster`, the [example](#the-example) |

```bash
termetry export web-app -pane requests -range 1d -o requests.png
```

```bash
termetry export -demo cluster -o cluster.svg
```

## Everything else

| Command | What it does |
|---|---|
| `termetry settings` | Show where your [settings file](dashboards.md#your-own-folders) is and what it sets. `termetry settings edit` opens it in your editor (creating it with commented examples if there isn't one) and checks it when you close the editor. `termetry settings delete` deletes it after asking (`-y` doesn't ask); the file is optional, and without it termetry uses its defaults |
| `termetry cache` | Show the size and location of [cached results](how-it-works/refresh.md#cached-data). `termetry cache clear` deletes them |
| `termetry audit` | Show where the [audit log](how-it-works/security.md#the-audit-log) is |
| `termetry version` | Show the version (`-version` works too) |
| `termetry help` | Show the commands and flags |

`termetry -h` shows the same help, and `termetry <command> -h` shows a command's own help: what it does, its usage, its flags and examples. Every command has one.

## Colors

In a terminal, termetry's output uses a little color, in your terminal's own palette: titles and names bold, details gray, and a green `✓`, a yellow `!` or a red `✗` at the start of a result or an error. Piped, redirected, with `NO_COLOR` set or with `TERM=dumb`, it writes the same words without color or marks, so scripts and CI logs read it as before.
