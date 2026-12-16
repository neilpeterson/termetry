# Tutorial

In about 15 minutes you'll install termetry, tour the demo, and build a dashboard on your own data. termetry only reads, so nothing you do here can [change your systems](how-it-works/security.md).

## Install termetry

You need a truecolor terminal, at least 60×18. Charts look sharpest in Ghostty, Kitty or WezTerm ([why](how-it-works/drawing.md#images-or-text)).

<!-- tabs -->

#### Homebrew

On macOS or Linux:

```bash
brew install neilpeterson/tap/termetry
```

#### Scoop

On Windows:

```bash
scoop bucket add neilpeterson https://github.com/neilpeterson/scoop-bucket
scoop install termetry
```

#### Go

On any system with Go:

```bash
go install github.com/neilpeterson/termetry/cmd/termetry@latest
```

#### Download

Get it from [Releases](https://github.com/neilpeterson/termetry/releases). You can also [verify the download](../../SECURITY.md#verifying-a-release).

<!-- /tabs -->

To check that it works:

```bash
termetry version
```

## Demo termetry

The demo is a Kubernetes cluster on simulated data, streaming a new point every 5 seconds. There's nothing to sign in to, and nothing is saved. A welcome card opens first: press any key to close it. A few seconds later a bad deploy goes out, so watch the gauges.

```bash
termetry demo
```

Try these in order:

1. **Read a value.** Move the mouse over a chart.
2. **Zoom in.** Drag across a spike. Every pane zooms to that window. Press `esc` to zoom back out.
3. **Change the time range.** Press `1` to `6`, for 15 minutes up to 30 days.
4. **Focus on one line.** In the `requests per second` chart, click `500` in the legend. Click it again to show the rest.
5. **Open a pane full screen.** Press `]` to select a pane, then `enter`. Press `esc` to go back.
6. **Change the look.** Press `t` for the next theme.

Press `?` to see every [key](keys.md), and `q` to quit.

## Create a dashboard

A dashboard is one YAML file. Pick where your data is; the rest of this page follows your choice. With no data of your own, pick GitHub: it reads a public project, and any GitHub account will do.

<!-- tabs -->

#### Azure logs

You need a Log Analytics workspace that Application Insights sends its data to. Sign in:

```bash
az login
```

List your workspaces, and copy the ID of one:

```bash
az monitor log-analytics workspace list --query "[].{name:name, id:customerId}" -o table
```

Save this as `first.yaml`, with your own workspace ID:

```yaml
name: first azure dashboard
connections:
  my-azure:
    type: azure
    workspace: <workspace-id>
panes:
  - title: requests and failures
    type: line
    width: full
    query:
      connection: my-azure
      kind: logs
      kql: |
        AppRequests
        | summarize requests = count(), failed = countif(Success == false)
          by bin(TimeGenerated, _grain)

  - title: slowest operations
    type: table
    width: full
    query:
      connection: my-azure
      kind: logs
      kql: |
        AppRequests
        | summarize requests = count(), p95_ms = percentile(DurationMs, 95)
          by OperationName
        | sort by p95_ms desc
```

The KQL has no time filter, because termetry applies the dashboard's range. `_grain` is the time step that suits that range. See [Azure](connections/azure.md).

#### SQL Server

You need an Azure SQL database you can read. The first time, its owner may need to [give you access](connections/sqlserver.md#one-time-setup). Sign in:

```bash
az login
```

Save this as `first.yaml`, with your own server and database:

```yaml
name: first sql dashboard
connections:
  my-db:
    type: sqlserver
    server: <server>.database.windows.net
    database: <database>
panes:
  - title: largest tables
    type: bar
    query:
      connection: my-db
      kind: sql
      sql: |
        SELECT TOP 10 t.name AS [table], SUM(p.rows) AS [rows]
        FROM sys.tables t
        JOIN sys.partitions p ON p.object_id = t.object_id
        WHERE p.index_id IN (0, 1)
        GROUP BY t.name
        ORDER BY [rows] DESC

  - title: recently changed
    type: table
    query:
      connection: my-db
      kind: sql
      sql: |
        SELECT TOP 50 name, type_desc, modify_date
        FROM sys.objects
        WHERE is_ms_shipped = 0
        ORDER BY modify_date DESC
```

These queries work on any database, because they read its list of tables. [SQL Server](connections/sqlserver.md) shows how to query your own tables and chart them over time.

#### GitHub

Sign in:

```bash
gh auth login
```

Save this as `first.yaml`. It works as it is, or put your own repository in place of `cli/cli`:

```yaml
name: first github dashboard
range: 30d
connections:
  my-repo:
    type: github
    repo: cli/cli
panes:
  - title: new pull requests
    type: line
    query:
      connection: my-repo
      kind: prs
      count: created
      split: state

  - title: open issues
    type: table
    query:
      connection: my-repo
      kind: issues
      columns:
        - number
        - title
        - comments
```

`count` turns a list into a chart over time, and `split` draws a line for each state. See [GitHub](connections/github.md).

#### Prometheus

You need a Prometheus server. On AKS, that's usually an Azure Monitor workspace with managed Prometheus. Sign in:

```bash
az login
```

Find the workspace's query endpoint:

```bash
az resource show --resource-group <resource-group> --name <workspace> --resource-type Microsoft.Monitor/accounts --query properties.metrics.prometheusQueryEndpoint --output tsv
```

Save this as `first.yaml`, with your own endpoint:

```yaml
name: first prometheus dashboard
range: 1h
connections:
  my-prom:
    type: prometheus
    url: https://<workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
panes:
  - title: CPU by namespace (cores)
    type: line
    width: full
    query:
      connection: my-prom
      kind: range
      promql: sum by (namespace) (rate(container_cpu_usage_seconds_total{container!=""}[$__rate_interval]))
      legend: "{{namespace}}"

  - title: memory by pod
    type: table
    width: full
    query:
      connection: my-prom
      kind: instant
      promql: topk(10, sum by (namespace, pod) (container_memory_working_set_bytes{container!=""}))
```

`range` draws a query over time, and `instant` lists the latest value of each series. For your own Prometheus, set `url` to its address, such as `http://localhost:9090` with a `kubectl port-forward`, and remove `auth`. See [Prometheus](connections/prometheus.md).

<!-- /tabs -->

Now open it:

```bash
termetry first
```

Each dashboard has three parts: `connections` says where data comes from, `panes` lists what to draw, and each pane's `query` says what to fetch.

## Add a pane

Leave the dashboard open, and open `first.yaml` in your editor beside it. Add this to the end of the file, for one big number:

<!-- tabs -->

#### Azure logs

```yaml
  - title: total requests
    type: stat
    height: 11
    query:
      connection: my-azure
      kind: logs
      kql: AppRequests | summarize requests = count()
```

#### SQL Server

```yaml
  - title: total tables
    type: stat
    height: 11
    query:
      connection: my-db
      kind: sql
      sql: SELECT COUNT(*) AS [tables] FROM sys.tables
```

#### GitHub

```yaml
  - title: new issues
    type: stat
    height: 11
    query:
      connection: my-repo
      kind: issues
      count: created
```

#### Prometheus

```yaml
  - title: running pods
    type: stat
    height: 11
    query:
      connection: my-prom
      kind: instant
      promql: sum(kube_pod_status_phase{phase="Running"})
```

<!-- /tabs -->

Save, and the pane appears. If you make a mistake, the last good version stays on screen and the header shows what's wrong.

There are eight [pane types](panes/README.md). To arrange them, see [Layout](layout.md).

## Edit dashboard (in app)

You can also change a pane without leaving termetry. Make the important values stand out:

1. Press `]` until the pane named below is selected, then `e`. Its YAML opens under a live preview.
2. Move to the end of the pane's `type:` line. Press `enter`, then `shift+tab` twice to get to the start of the new line.
3. Paste the lines below, and press `ctrl+r` to try them in the preview.
4. Press `ctrl+s` to save, then `esc` to close.

<!-- tabs -->

#### Azure logs

In `slowest operations`, show `p95_ms` as a meter that turns amber at half a second and red at one:

```yaml
    fields:
      overrides:
        - match: p95_ms
          unit: ms
          display: meter
          thresholds:
            warn: 500
            critical: 1000
```

#### SQL Server

In `largest tables`, turn a bar amber at 100,000 rows and red at a million:

```yaml
    fields:
      defaults:
        thresholds:
          warn: 100000
          critical: 1000000
```

#### GitHub

In `open issues`, show `comments` as a meter that turns amber at 5 and red at 10:

```yaml
    fields:
      overrides:
        - match: comments
          display: meter
          thresholds:
            warn: 5
            critical: 10
```

#### Prometheus

In `memory by pod`, show `value` in bytes as a meter that turns amber at 500 MB and red at 1 GB:

```yaml
    fields:
      overrides:
        - match: value
          unit: bytes
          display: meter
          thresholds:
            warn: 500000000
            critical: 1000000000
```

<!-- /tabs -->

Changed your mind? Press `u` to undo, or `h` to go back to any earlier version. [Field settings](fields.md) lists everything you can set.

## Edit dashboard (agent)

A coding agent such as Claude Code can build dashboards for you. Install the skill that teaches it how:

```bash
termetry skills install -dir .claude/skills
```

Then keep your dashboard open and ask for a change:

> In first.yaml, add a pane that shows the trend over the last day, and check it.

See [With an AI agent](agent.md) for other agents.

## Multiple environments (parameters)

One dashboard can serve every environment, even when each has its own workspace or server. Declare a connection for each, and a parameter to pick one. Replace the `connections:` part of `first.yaml` with this:

<!-- tabs -->

#### Azure logs

```yaml
parameters:
  - name: env
    type: choice
    choices:
      - prod
      - preprod
connections:
  prod:
    type: azure
    workspace: <prod-workspace-id>
  preprod:
    type: azure
    workspace: <preprod-workspace-id>
```

#### SQL Server

```yaml
parameters:
  - name: env
    type: choice
    choices:
      - prod
      - preprod
connections:
  prod:
    type: sqlserver
    server: <prod-server>.database.windows.net
    database: <database>
  preprod:
    type: sqlserver
    server: <preprod-server>.database.windows.net
    database: <database>
```

#### GitHub

A second repository stands in for a second environment:

```yaml
parameters:
  - name: env
    type: choice
    choices:
      - cli
      - go-gh
connections:
  cli:
    type: github
    repo: cli/cli
  go-gh:
    type: github
    repo: cli/go-gh
```

#### Prometheus

```yaml
parameters:
  - name: env
    type: choice
    choices:
      - prod
      - preprod
connections:
  prod:
    type: prometheus
    url: https://<prod-workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
  preprod:
    type: prometheus
    url: https://<preprod-workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
```

<!-- /tabs -->

Then change the `connection` in every query to the parameter:

```yaml
      connection: ${env}
```

Save, then press `p` in the dashboard to switch. [Parameters](parameters.md) can also fill in queries and titles, or list their choices with a query, such as your Azure subscriptions or a cluster's namespaces.

## Multiple dashboards

1. **Make another.** Copy `first.yaml` to `second.yaml` in the same folder, and change its `name:` and a pane or two.
2. **Pick one.** Run `termetry` with no name to choose from a list.
3. **Switch.** With a dashboard open, press `l`. Type to filter the list, then `enter` to open one.

The time range carries over when you switch. So does `env`, if both dashboards have it.

To keep dashboards in folders of your own, see [Where files live](dashboards.md#where-files-live).

## Export a picture

Share what you're looking at as a picture:

1. **Save a pane.** Press `]` to select a pane, then `x`, then `p`. A PNG of the pane is saved in your Downloads folder, and the header shows its path.
2. **Copy the dashboard.** Press `esc` to clear the selection, then `x`, then `c`. A PNG of the whole dashboard, every pane included, is on your clipboard. Paste it into a chat or a doc.

`s` in the same menu saves an SVG instead.

The same pictures come from a script, without opening the app:

```bash
termetry export first -range 1d -o first.png
```

Run that from cron or a CI pipeline, or ask your agent to set it up, and you get a snapshot every morning. See [Export pictures](export.md#snapshots-on-a-schedule).

## Validate dashboard

Check the file for mistakes, without running anything:

```bash
termetry validate first
```

Or run every query too, and see what each pane would show:

```bash
termetry check first
```

Both exit with an error if something is wrong, so you can [run them in CI](commands.md#check-a-dashboard). A dashboard file can hold resource IDs and server names, so think before you put one in a public repo.
