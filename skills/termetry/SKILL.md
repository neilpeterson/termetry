---
name: termetry
description: Write and edit termetry dashboards, the YAML files termetry renders as telemetry dashboards in the terminal (line, table, stat, gauge, bar, pie, heatmap and text panes over Azure Monitor metrics, Log Analytics KQL, Azure Resource Graph inventory, the Azure Activity Log, GitHub issues, pull requests and Actions runs, SQL Server queries, PromQL on Prometheus, and KQL on Azure Data Explorer). Use when creating, changing, fixing or reviewing a termetry dashboard file, choosing a pane or query for it, when `termetry check` reports a problem, when converting a Grafana dashboard's JSON export into one (`termetry import`), or when making pictures or scheduled snapshots of a dashboard (`termetry export`).
---

# termetry dashboards

termetry renders a dashboard file in the terminal: `termetry <name>` opens it, and an open dashboard reloads every time the file is saved. You edit the file; termetry only reads data (every request is read-only and audited). It never needs a key or token: the azure and sqlserver connections sign in with the user's `az login`, a github connection with their `gh auth login`, a prometheus connection with `az login` (`auth: type: azure`) or nothing, an adx connection with `az login`.

Each source has a reference: [references/azure.md](references/azure.md) (metrics, KQL, Resource Graph and the Activity Log) [references/github.md](references/github.md) (issues, PRs and Actions runs) [references/sqlserver.md](references/sqlserver.md) (SQL queries on Azure SQL) [references/prometheus.md](references/prometheus.md) (PromQL) and [references/adx.md](references/adx.md) (KQL on Azure Data Explorer). To convert a Grafana dashboard's JSON export (`termetry import`), follow [references/import-grafana.md](references/import-grafana.md).

## The loop: edit, then check

1. Find the file: `termetry list` shows the dashboards termetry can find, and where each lives. `termetry new <name>` writes a starter file: no connections and one `text` pane, `getting started`, that says how to build it. Add the connection and the panes, then delete that pane. A `demo` connection draws made-up data: never add one to a dashboard that has real data.
2. Edit the YAML.
3. **Run `termetry check <name> -json` after every edit**, and read the result before saying the pane works. It runs every pane's queries the way the open dashboard would and reports what each pane would show. Fix every `error`, and every `warn` you didn't intend, then check again. **Never finish while `check` reports an error**, however small the edit: a file that doesn't load shows nothing.
4. `termetry validate <name>` checks only the file (offline, no sign-in): use it when the user can't reach Azure.
5. To see a pane as the user will, `termetry export <name> -pane <title> -o /tmp/pane.png` draws it to a PNG you can look at. For pictures and snapshots on a schedule (cron, CI), see [references/export.md](references/export.md).

`check` takes `-range 15m|1h|4h|1d|7d|30d` (default: the file's `range`) and `-param name=value` (several values as `name=a,b`, All as `name=All`). It exits 1 on errors, and on warnings too with `-strict`. Per pane, the JSON report gives `status` (`ok`, `warn`, `error`), `rows`, `series`, `took_ms`, `problems` (the pane's own messages) and `queries` (each with `connection`, `caption`, `rows`, `series`, `first`/`last` time, `capped`, `took_ms`, `error`). The report's `connections` lists each connection the panes use, with the `hosts` it contacts and its `sign_in` (`name`, `type`, `hosts`, `sign_in`): if a host isn't one the user named or expects, say so. Its `parameters` lists each `query` parameter's listing (`name`, `status`, `choices`, `value`, `problem`, `took_ms`; `value` is a list for a multi parameter, or `"All"`), checked before the panes; a query parameter without a `default` takes its first listed value.

| `check` says | What to do |
|---|---|
| `error` with Azure's message (`metric "X" isn't defined`, a KQL syntax error) | Fix the query; see [references/azure.md](references/azure.md) for finding metric names, dimensions and tables |
| `error` from GitHub (`not found: owner/repo`, `GitHub rejected the query`) | Fix the query; see [references/github.md](references/github.md) |
| `error` from SQL Server (`only a single SELECT runs`, `no database user`, `can't reach`) | See [references/sqlserver.md](references/sqlserver.md) |
| `connection is required: use …` / `no connection named "x"` | Name one of the listed connections in the query, or declare the one it needs under `connections:` (with its `type`). Never assume `azure` exists |
| `PromQL error: …`, or a prometheus result-type message | See [references/prometheus.md](references/prometheus.md) |
| `error` from Data Explorer (`KQL error`, `control command`, `needs database`) | See [references/adx.md](references/adx.md) |
| `not signed in to …: run az login` / `run gh auth login` | The user signs in; never try to sign in for them |
| `this line pane can't show this data: …` | The data doesn't fit the widget: change the query's shape (the message says how) or the pane's `type` |
| `no data: the queries returned no rows` | Wrong resource, a metric with no traffic, or (logs) no diagnostic setting sending that table; try a longer `-range` before changing the query |
| `hit the 200-row cap` (tables) or `10000-row cap` (`_grain` queries) | Summarize, filter or `project` fewer rows; a table shows the first 200 |
| `stopped at <n> events` or `<n> items (the query's limit)` | An `activity-log` or GitHub query read its `limit`: narrow what it matches or the range, or raise `limit` |
| `slow (Ns)` | Make the query cheaper (see Performance); fine for a 30d pane if it must be |
| `every category shows "…": add ${value} to its displayName` (bar, pie) | Put `${value}` in the field's `displayName` (`"${value} api"`), or remove `displayName` |
| `not run: fill in <placeholder>` | Ask the user for the real value (a resource ID, a workspace); never invent one |
| `not run: choose x first (-param x=…)`, `not listed: choose x first` | A parameter is still at its `<placeholder>` default: pass `-param x=<value>` to check, or ask the user for one |
| `${x} can have spaces: put it in quotes` | Quote it in the query: `'${x}'` |
| `${x} can hold several values, which this query can't take; add a format` | Write `${x:csv}` (or another format) there, or use it where the connection takes a list |
| `${x}` param: `lists no choices`, `the query returned no text column …`, `column "v" isn't text`, `rg-x isn't in the list` | Fix the parameter's `query`, or its `value-column`/`label-column`; a missing value may be fine if the user expects it |

## The file

```yaml
name: checkout                 # shown in the header; required
range: 4h                      # 15m, 1h, 4h (default), 1d, 7d, 30d
theme: ember                   # ember (default), tide, lagoon, dusk, cinder: the look only
connections:
  azure:
    type: azure
panes:
  - title: requests            # required, unique in the file
    type: line                 # line, table, stat, gauge, bar, pie, heatmap, text
    width: 1/2                 # 1/4, 1/3, 1/2 (default), 2/3, 3/4, full
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      metric: Requests
      aggregation: sum
  - title: failures
    type: table
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Insights/components/<app-insights>
      kql: |
        AppRequests
        | where Success == false
        | project TimeGenerated, Name, ResultCode, DurationMs
        | sort by TimeGenerated desc
```

- Write block style: a key per line, and a `- ` line per list item, never `{…}` or `[…]`. The app's editor can't open a pane written inline.
- Unknown keys are errors, everywhere in the file. A `version:` key is optional (termetry writes it when it saves); keep the one that's there.
- Every query names its `connection`, and every connection is declared under `connections:` (or in the user's settings.yaml). None is built in, not even `azure`. A `query` parameter's `query` names its connection too.
- A pane has `query:` or `queries:` (a list), not both; a `text` pane has neither.
- Other pane keys: `subtitle` and `caption` (replace the border text; `""` hides it), `height` (rows, borders included), `theme`, `fields`, `options`. Leave `height` out unless a pane needs more room: a smaller one than the type's minimum is an error (`line` and `table` 16, `bar`, `pie` and `heatmap` 10, `stat` and `gauge` 7, `text` 3). A `gauge` is 13 rows by default; under about 11 it draws flat bars instead of a dial, so never set it lower unless bars are wanted, and give gauges stacked in rows more.
- Panes fill rows left to right in file order; `full` takes a row of its own; a row that isn't full stretches its panes.
- Status colors (2xx green, 4xx amber, 5xx red) and threshold colors are fixed, and series take the next palette color; `theme` changes only the look. The one color a file sets is a field's `color` (`blue`, `teal`, `violet`, `pink`, `lime`, `sky`, `purple`, `sand`, `ok`, `info`, `warn`, `error`), for a stat pane's filled tiles or a gauge's arc.
- `cache: false` on a connection (any type) keeps its results off disk; suggest it when the user says a source is sensitive. `true` is the default, and only `true` or `false` is allowed.
- `parameters:` make one file serve several environments: `${env}` in queries, connection settings and titles, or as a query's `connection` to switch between whole connections. A `type: query` parameter lists its choices with a query on any connection. `multi: true` lets a choice or query parameter hold several values and `all: true` adds `All` (every listed value, or `all-value:` such as `.*`); `${x}` then writes them as the query's language takes a list (Prometheus `a|b` for `=~"${x}"`; KQL and SQL `'a','b'` for `in (${x})`), `${x:csv}`, `:pipe`, `:regex`, `:quoted`, `:doublequoted` or `:raw` overrides it, and GitHub and Azure `metrics` need one. A list element that is exactly `"${x}"` becomes one element per value. A multi parameter can't pick a connection. See [references/azure.md](references/azure.md#parameters), and each source's reference for how to list choices with it.

## Choosing a pane

| Question the pane answers | `type` | Data it needs |
|---|---|---|
| How does it move over time? | `line` | Time series: a metric (with an optional `split`), or KQL binned by `_grain` |
| What happened, row by row? | `table` | One query's rows |
| What's the number right now / over the range? | `stat` | A time series or a single row (`summarize` to one row) |
| How close is it to its limit (CPU of 100%, disk of its size)? | `gauge` | Same as `stat`; set `unit: percent` or `min`/`max` |
| Which categories are biggest? | `bar` | A table (text column + number column) or a split time series |
| What share is each part? | `pie` | Same as `bar`; no negative values |
| How is it distributed over time (latency)? | `heatmap` | KQL: time by `_grain`, a bucket, a count |
| Notes, links, a runbook | `text` | Markdown in `options.content` |

Options, limits and messages for each type: [references/panes.md](references/panes.md).

## Time series from KQL

termetry puts `let _start`, `let _end` (the range, UTC) and `let _grain` (the range's bucket: 1m for 15m and 1h, 5m for 4h, 15m for 1d, 1h for 7d, 6h for 30d) in front of every logs query, and appends `| take 200`, or `| take 10000` when the query uses `_grain`.

- The range is applied for you: don't add a `TimeGenerated > ago(…)` filter.
- **Bin by `_grain`, never a literal**: `summarize count() by bin(TimeGenerated, _grain), ResultCode`. A literal (`5m`) or `make-series` isn't a time series to termetry.
- The first datetime column is time; every number column is a series; every text column splits it.
- **Name aggregates the KQL way** (`count_`, `sum_*`, `avg_*`, `max_*`, `percentile*`): counts and sums then total in the legend and fill gaps with 0, and averages carry forward instead of diving to 0. `requests = count()` shows only its last value.

## Craft

- **Pick the aggregation for the question.** Counts and requests: `sum`. Latency: `avg`, or a percentile in KQL. Capacity, CPU, memory, queue depth, anything with a ceiling: `max` (an average hides the saturation you're looking for), or both `avg` and `max` as two queries.
- **Units and thresholds** go in the pane's `fields:`, under `defaults` (every field) or an override (one field), never straight under `fields:`. Units: `count`, `ms`, `seconds`, `percent`, `ratio` (0–1 shown as %), `bytes`, `bytes/s`, `count/s`. Add `good: high` to `thresholds` for things where lower is worse (availability). **`unit` is the unit the data arrives in, not the one the user reads it in**, and thresholds are in that unit too: App Service's `HttpResponseTime` metric is in seconds, so `unit: seconds` with `warn: 0.5`, never `unit: ms` with `warn: 500` (values would read 1000× too small and the threshold would never fire). termetry scales the display itself: 0.2 with `unit: seconds` reads `200 ms`. Find the data's unit in a metric's definition (see [references/azure.md](references/azure.md#kind-metrics)), a column's name (`DurationMs`) or a metric's suffix (`_seconds`, `_bytes`). Each override's `match:` names one field exactly (a column or series name):

  ```yaml
  fields:
    defaults:
      unit: ms
      thresholds:
        warn: 500
        critical: 1000
    overrides:
      - match: code
        mapping: http-status
      - match: elapsed
        display: meter
  ```
- **One y-axis per chart**: chart like with like. Requests and latency belong in two panes.
- **Split for the dimension people ask about** (status class, region, instance). A split shows its five largest values and sums the rest into `other`; a status-class split (`2xx`, `4xx`, `5xx`) is colored by status.
- **Several resources or metrics on one chart**: `queries:` with a `label:` on each.
- **Titles say what the pane answers** (`checkout p95 latency`, not `chart 3`); `subtitle`/`caption` only when the generated ones mislead.
- **Placeholders**: a value in `<angle-brackets>` is a placeholder and the pane fetches nothing until it's filled. Use them in files meant to be shared; ask the user for real IDs, never guess them. A placeholder fills a part of a value, never the whole of one that has a shape: a resource ID keeps its path, `/subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>`, not `<app-resource-id>` (an error: `not an Azure resource ID`); a URL keeps its host, `https://<workspace>.<region>.prometheus.monitor.azure.com`.

## Performance

- Prefer a metric over a logs query when one exists: metrics are pre-aggregated and fast.
- In KQL, filter and `project` early; avoid per-row parsing (`parse_url`, `parse_json`, `extract`) over busy tables, the usual cause of `slow`. Use a column the table already has.
- A refresh fetches only the newest buckets of metrics and of `_grain` logs queries, unless the KQL uses `top`, `take`, `limit`, `make-series`, `serialize`, `prev(`, `next(`, `row_cumsum`, `join` or `union`; those are refetched whole every time. Add `incremental: false` to a query only when its buckets depend on each other in a way that rule misses (a running total).
