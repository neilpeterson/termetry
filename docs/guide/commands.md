# Commands

## Open a dashboard

| Command | What it does |
|---|---|
| `termetry` | Pick a dashboard to open |
| `termetry <name or path>` | Open a dashboard ([where termetry looks](dashboards.md#where-files-live)) |
| `termetry <folder>` | Pick from the dashboards in a folder |
| `termetry list [folder]` | List the dashboards termetry can find, or a folder's |
| `termetry demo [sample]` | Open the demo, or a [sample](#samples), on built-in data |

Opening a dashboard or the demo takes these flags, before or after the name (`termetry web-app -range 1d`):

| Flag | Default | Meaning |
|---|---|---|
| `-range` | the file's, else `4h` | `15m`, `1h`, `4h`, `1d`, `7d` or `30d` |
| `-param` | the file's defaults | Set a [parameter](parameters.md), as `name=value`. Repeat it for several |
| `-pixels` | `auto` | [Chart images](how-it-works/drawing.md#images-or-text): `auto`, `on` or `off` |

## Write a dashboard

| Command | What it does |
|---|---|
| `termetry new <name>` | Write a starter dashboard in this folder. `-from` picks the [sample](#samples) |
| `termetry edit <name>` | Open a dashboard in `$VISUAL`, else `$EDITOR` (else `vi`, or `notepad` on Windows) |
| `termetry skills install` | Install the [AI agent](agent.md) skill. `-dir` picks the folder. `termetry skills` alone shows the skill |

## Samples

Start from a sample instead of an empty file. Preview one on built-in data, then make your own copy:

```bash
termetry demo aks
```

```bash
termetry new -from aks mydash
```

Replace each `<placeholder>` in `mydash.yaml` with your own resource IDs.

| Sample | What it shows |
|---|---|
| `edge` (default) | Front Door and API Management requests, and a request log |
| `webapp-sql` | App Service requests, response time and CPU; Azure SQL DTU and deadlocks; failed requests |
| `aks` | AKS node CPU and memory, pod count, log volume and container logs |
| `functions-servicebus` | Function runs and errors, Service Bus messages, and exceptions |
| `kubernetes` | A cluster from Prometheus: nodes, pods, restarts, CPU and memory by namespace, and the busiest pods |
| `demo` | The demo: edge, gateway, availability tests, capacity and a request log |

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

## Export a picture

| Command | What it does |
|---|---|
| `termetry export <name>` | Draw the dashboard, or one pane, as a PNG or SVG, and print the file's path |

It fetches every pane the way the open dashboard would, then draws it as the [`x` key](keys.md#export) does. It takes `-range`, `-param` and:

| Flag | Default | Meaning |
|---|---|---|
| `-o` | `<name>.png`, or `<name>-<pane>.png`, in this folder | The file to write. `.png` or `.svg` picks the format. A file there is replaced; a link isn't followed |
| `-pane` | the whole dashboard | The title of the one pane to draw, full screen |
| `-width` | `120` | The screen's width in columns |
| `-height` | `40` | The screen's height in rows. Panes are laid out for it, and every pane is drawn |
| `-demo` | off | Use the demo's built-in data. The name can be a [sample](#samples) |

```bash
termetry export web-app -pane requests -range 1d -o requests.png
```

```bash
termetry export -demo aks -o aks.svg
```

## Everything else

| Command | What it does |
|---|---|
| `termetry cache` | Show the size and location of [cached results](how-it-works/refresh.md#cached-data). `termetry cache clear` deletes them |
| `termetry audit` | Show where the [audit log](how-it-works/security.md#the-audit-log) is |
| `termetry version` | Show the version (`-version` works too) |
| `termetry help` | Show the commands and flags |
