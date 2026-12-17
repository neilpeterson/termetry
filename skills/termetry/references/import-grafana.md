# Importing a Grafana dashboard

Convert a Grafana dashboard's JSON export into a termetry dashboard file. The goal is a file the user is glad to keep: the panels that matter, readable in a terminal, every pane checked. It isn't a one-to-one copy of every panel. Then stay in the session: the user will want to iterate.

`termetry import <export.json>` starts this: it writes a placeholder dashboard (a `text` pane saying the import is under way), opens it, and starts you beside it with the export's path. Convert into that file; replace the placeholder pane with the first save.

## The procedure

Connections come first. A Grafana export never holds a data source's address (only a name or an ID, `${DS_PROMETHEUS}`), so nothing converted shows data until the user has a connection that works. Set that up with the user before converting a panel.

1. **Read the export, don't change it.** Note the title, the data sources (`__inputs`, a `datasource` variable, each panel's and target's `datasource`), the variables (`templating.list`), the rows and how many panels each has.
2. **Tell the user what it needs.** In a few lines: each data source, its type, how many panels use it, and whether termetry can read it (see the table below). Then set up each one termetry can read, one at a time.
3. **Find candidates and offer them.** Look, then ask the user which to use; never pick for them.
   - Connections they already have: `termetry settings` shows their settings file's shared connections, by name and type. A dashboard can use one without declaring it.
   - Prometheus: offer to list their Azure Monitor workspaces (`az resource list --resource-type Microsoft.Monitor/accounts -o table`) and to check `http://localhost:9090` (a `kubectl port-forward`). Ask before running either: they read the user's Azure or network.
   - Azure, SQL Server, Data Explorer, GitHub: they sign in with `az login` or `gh auth login`; ask for the resource, workspace, server or cluster the dashboard should read.
   - Otherwise ask for the address. Never ask for, or write, a token or password, and never sign in for the user: when `check` says `not signed in`, tell them the command to run and wait.
4. **Prove it works before converting.** The first save replaces the placeholder: `name`, the connection, and one probe pane: a `stat` over a metric the dashboard's queries use most (for Node Exporter, `count(node_cpu_seconds_total{mode="idle"})`). Run `termetry check <file> -json`. It settles three things: the source answers, the user is signed in, and it has this dashboard's metrics. termetry shows the probe as soon as it's saved, so the user sees real data. If the metrics aren't there (`no data`), say so and ask before converting: the dashboard was built for data this source doesn't have.
5. **Ask where the connection lives:** in this dashboard file (the default), or in the user's settings so every dashboard can use it. Only edit the settings file when the user says so, and show them the lines first.
6. **If there's no source at hand,** say so plainly and offer to convert onto sample data: a connection of `type: demo` (no settings) answers `prometheus` and `azure` queries with made-up data, and the header shows `sample data`, so the user sees the design at once. When they have a source, add its connection, point the panes at it and delete the demo one. Data sources a demo connection can't answer (SQL Server, Data Explorer, GitHub) get a placeholder instead (`server: <server>`); termetry fetches nothing for a placeholder.
7. **Plan the conversion.** Tell the user which rows you'll convert and what won't convert. A big dashboard (more than about 25 panels) is several termetry dashboards' worth: convert the rows that are open in Grafana (a row with `collapsed: false`, or panels outside any row), and list the collapsed rows so the user can ask for them. Don't wait for an answer to start; the user can redirect you.
8. **Write the file in passes,** saving after each: replace the probe with the parameters and the first row of panes, then one row at a time. termetry reloads on every save, so the user watches it build. A save must always be valid YAML that termetry accepts: finish a pane before saving.
9. **Check after every pass:** `termetry check <file> -json`. Fix every `error` and every `warn` you didn't intend. Now that the connection works, a pane with `no data` is a query to fix, not the source.
10. **Report:** what converted, what changed on the way (a panel type, a query rewrite), and what didn't convert and why. Then ask what to change next.

## Classic and v2 exports

- **Classic** (`schemaVersion`, `panels`): each panel has `type`, `gridPos`, `targets` and `fieldConfig`; a `row` panel's `panels` are its collapsed children.
- **v2** (`apiVersion: dashboard.grafana.app/…`, `spec`): panels are in `spec.elements` by name, each with `data.spec.queries` (the target is `query.spec`, its source `query.datasource` and `query.group`, the plugin type such as `mssql`) and `vizConfig` (`group` is the panel type, `spec.fieldConfig` and `spec.options` as in Classic). Where they go is `spec.layout`: a `GridLayout`'s items reference elements by name with `x`, `y`, `width` and `height`; a `RowsLayout` has rows (`collapse: true` is a collapsed row); a `TabsLayout` has tabs, each a whole page. Variables are `spec.variables` (`QueryVariable`, `CustomVariable`, …), and the range is `spec.timeSettings`.
- **Tabs** are separate pages: plan one termetry dashboard per tab (the import file for the first, and ask before writing others: `<name>-<tab>.yaml` beside it), or ask the user which tabs they want.

## Data sources to connections

| Grafana data source (`type`) | termetry connection |
|---|---|
| `prometheus` | `type: prometheus` with `url` (see [prometheus.md](prometheus.md)) |
| `grafana-azure-monitor-datasource` | `type: azure`; each target's `queryType`: `Azure Monitor` → `kind: metrics`, `Azure Log Analytics` → `kind: logs` (see [azure.md](azure.md)) |
| `mssql` | `type: sqlserver` (see [sqlserver.md](sqlserver.md)) |
| `grafana-azure-data-explorer-datasource` | `type: adx` (see [adx.md](adx.md)) |
| `grafana-github-datasource` | `type: github` (see [github.md](github.md)) |
| anything else (Loki, Elasticsearch, InfluxDB, CloudWatch, …) | Not supported yet: leave the panel out and list it in the report |

- Name the connection after what it reads (`cluster`, `prod-sql`), not after the data source's UID.
- `__inputs` (`${DS_PROMETHEUS}`), a `datasource` variable (`${ds_prometheus}`) and a panel's `datasource: {uid: …}` all mean one data source picked when the dashboard was imported into Grafana: one termetry connection, set up with the user (the procedure above). Never invent an address.
- Several data sources of one type (prod and staging Prometheus): set each up; a `choice` parameter can pick between them (see Variables).
- `-- Dashboard --` (a v2 `group: datasource` with `panelId`, or Classic `datasource: {uid: "-- Dashboard --"}`) reuses another panel's results. Give the pane the same query as that panel (find it by its `id`) and pick the field it shows (a stat's `options.field`). `-- Grafana --` and `-- Mixed --` aren't sources: annotations are left out; a mixed panel's targets each name their own.

## Variables to parameters

| Grafana variable (`type`) | termetry |
|---|---|
| `datasource` | Usually drop it: the connection is the data source. If several real ones are picked between (prod, staging), one connection each and a `choice` parameter as the query's `connection` |
| `custom` | `type: choice` with its options as `choices` |
| `constant`, `textbox` | `type: text` with its value as `default` |
| `interval` | Drop it: termetry's grain is fixed per range. Replace `$interval` with `$__rate_interval` (PromQL) or `_grain` (KQL) |
| `query` | `type: query`: `label_values(metric, label)` → `group by (label) (metric)` as an instant query, `label_values(label)` → `group by (label) ({label!=""})`; see [prometheus.md](prometheus.md#parameter-choices). Keep a selector that narrows it by an earlier variable (`{job="${job}"}`). For KQL and SQL variables, the same query with one text column |
| `adhoc` | Not supported: drop, and report |

- `multi: true` → `multi: true`; `includeAll: true` → `all: true`, and `allValue` → `all-value`, copied exactly: termetry inserts it as written, unformatted, as Grafana does. So a SQL dashboard's `allValue: "'__all'"` with `N'__all' IN (${x:sqlstring}) OR col IN (${x:sqlstring})` keeps working as `all-value: "'__all'"` and the same query with `${x:quoted}`. Keep Grafana's `=~"$var"` matchers: a multi parameter writes `a|b` there.
- Format suffixes: `${x:sqlstring}` and `${x:singlequote}` → `${x:quoted}`; `${x:doublequote}` → `${x:doublequoted}`; `${x:csv}`, `${x:pipe}`, `${x:regex}`, `${x:raw}` keep their names; `${x:percentencode}` and `${x:customqueryparam}` belong to links, which don't convert.
- A SQL `query` variable's `__text`/`__value` columns: `__value` first (or `value-column: __value`), `__text` second (`label-column`). A variable that only feeds links (`hide: hideVariable`, used in no query) is dropped.
- `refresh`, `sort`, `regex` and `current` have no equivalent: termetry lists choices when the dashboard opens and `p` opens, in the query's order (sort in the query), and a `default` is the first value or `All`.
- Parameter values are letters, digits, `.`, `_`, `(`, `)`, `-`, single spaces, and `:` or `/` between names, at most 90 characters. An `instance` such as `host:9100` is a value as it is; IPv6 instances (`[::1]:9100`) aren't: list another label (`nodename`, `job`) and match on that, or report it.
- Rename `$var` and `[[var]]` to `${var}`. Variables named like Grafana's built-ins (`$__…`) are not parameters.

## Panels to panes

| Grafana `type` | termetry `type` | Notes |
|---|---|---|
| `timeseries`, `graph` | `line` | One y-axis: a panel mixing units (bytes and percent) becomes two panes |
| `stat`, `singlestat` | `stat` | `reduceOptions.calcs`: `lastNotNull`/`last` → `reduce: last`, `mean` → `avg`, `sum` → `total`, `max`, `min`. `colorMode: background` → `color: background`. `graphMode: none` → `sparkline: false` |
| `gauge` | `gauge` | `showThresholdMarkers`/`showThresholdLabels` → `thresholdMarkers`/`thresholdLabels` |
| `bargauge` | `bar`, or `gauge` for a few values with a max | A bar gauge of one value per series reads well as `bar` with `fields` `min`/`max` |
| `barchart` | `bar` | `stacking: normal` → `stack: normal`, `stacking: percent` → `stack: percent`. Group by the first text field; the series are a second text field or several number fields |
| `piechart` | `pie` | `pieType: pie` → `shape: pie` |
| `heatmap` | `heatmap` | Prometheus histograms: `sum by (le) (rate(x_bucket[$__rate_interval]))` with `legend: "{{le}}"` |
| `table`, `table-old` | `table` | Prometheus: `kind: instant` (format `table`) |
| `text` | `text` | Markdown into `options.content`; HTML into plain Markdown |
| `row` | No pane | Rows order the panes; a `text` pane with a `## heading` and `height: 3` can mark a section when it helps |
| `logs`, `traces`, `nodeGraph`, `geomap`, `canvas`, `news`, plugin panels | None | Leave out and report |

- **Titles:** keep the panel's title; termetry titles must be unique in the file, so add the section (`cpu busy`, `disk io busy`). A title with `$var` becomes `${var}`.
- **Repeats** (`repeat: var`): one pane, split by that label (`legend: "{{var}}"`), instead of a pane per value.
- **Transformations** have no equivalent: do the same in the query (PromQL `sum by`, `label_replace`, KQL `project`/`extend`; for SQL's `joinByField`, `organize` and `rowsToFields`, a `JOIN` on the key and the `SELECT` list's order and aliases), or leave the panel out and report.
- **Links, descriptions, library panels:** a description can become the pane's `caption` when it's short; links go in a `text` pane; a library panel (`libraryPanel`) has no model in the export: report it.

## Layout

Grafana's grid is 24 columns; termetry's widths are `1/4` (6), `1/3` (8), `1/2` (12), `2/3` (16), `3/4` (18) and `full` (24). Take the nearest width, and order panes by `gridPos.y`, then `gridPos.x`. Panes fill rows left to right in file order and a row stretches to fill, so a row of widths that don't add up to 24 still looks right.

Heights: a Grafana row unit is about 30 px; a termetry `height` is in terminal rows, borders included. Leave `height` out unless the pane needs room: stat and gauge with big digits (`height: 11` and `14`), a line chart that's the row's main pane (`height: 16` or more).

## Field config

`fieldConfig.defaults` and `fieldConfig.overrides` map to `fields:` `defaults` and `overrides`:

| Grafana | termetry |
|---|---|
| `unit`: `percent` (0–100), `percentunit` (0–1) | `unit: percent`, `unit: ratio` |
| `unit`: `bytes`, `decbytes`, `bits` | `unit: bytes` (bits: divide by 8 in the query) |
| `unit`: `Bps`, `binBps`, `bps` | `unit: bytes/s` |
| `unit`: `s`, `ms`, `dtdurations` | `unit: seconds`, `unit: ms` |
| `unit`: `short`, `none`, `ops`, `reqps`, `iops`, `pps` | `unit: count`, or `count/s` for rates |
| `unit`: `currencyUSD` and other currencies, `prefix:…`, `suffix:…` | No unit: leave `unit` out, keep `decimals`, and put the currency in the title or `displayName` (`"spend (USD)"`). Report it |
| `noValue` | Drop: termetry says `no data` itself |
| `reduceOptions.fields` (`/^Last Month$/`) | `options.field` with the field's name, without the regex |
| `decimals`, `min`, `max`, `displayName` | The same keys |
| `thresholds.steps` (base green, then a yellow/orange step, then red) | `thresholds`: `warn` (the first non-base step), `critical` (the red one); `good: high` when red is the low end |
| `color.fixedColor` | `color` with the nearest named color (`blue`, `teal`, `violet`, `pink`, `lime`, `sky`, `purple`, `sand`) |
| `custom.*` (line width, fill opacity, stacking, draw style) | Drop: termetry draws its own style. Stacking is supported only on `barchart` (`stack`, above); stacked lines and bars over time aren't |
| `overrides` matching `byName` | An `overrides` item with `match:` the series or column name; `byRegexp` and `byType` have no equivalent |
| `mappings` (value → text) | Only HTTP status has a mapping (`mapping: http-status`); report the rest |

## Queries

- **PromQL runs unchanged:** `$__rate_interval`, `$__interval`, `$__range` and `{{label}}` legends work as written (`legendFormat` → `legend`, always quoted). `kind: range` for time series, `kind: instant` for tables, bars, pies and plain stats (a target with `instant: true` or `format: table`). Set the connection's `scrapeInterval` if the dashboard's `interval` says the server scrapes slower than 15s.
- **KQL (Azure Log Analytics):** `$__timeFilter(TimeGenerated)` → delete it (termetry applies the range); `$__timeFrom()`/`$__timeTo()` → `_start`/`_end`; `$__interval` and `bin(TimeGenerated, $__interval)` → `_grain`. See [azure.md](azure.md) for how series are read.
- **SQL:** `$__timeFilter(col)` → `col >= @_start AND col < @_end`; `$__timeFrom()`/`$__timeTo()` → `@_start`/`@_end`; `$__timeGroup(col, $__interval)` → `DATE_BUCKET(second, @_grain, col) AS time`. See [sqlserver.md](sqlserver.md).
  - One `SELECT` or `WITH … SELECT` per query: temp tables (`CREATE TABLE #x`, `INSERT`), `DECLARE`, `IF` and trailing statements must become CTEs and subqueries, and query hints that need them go. When a rewrite would change what the panel means, leave it out and report it; never try to get around the check.
  - `format: time_series` with `time`, `metric` and `value` columns is long form: termetry splits by the text column, so return `time`, the text column and the number as they are, binned by `@_grain`.
  - A query that ignores the dashboard range (`GETUTCDATE()` month arithmetic, "last 12 months") still runs as written: a stat or table shows it whatever the range.
- **Ranges:** termetry's ranges stop at 30 days (`15m`…`30d`). The file's `range` is the nearest one to the export's (`time.from` or `spec.timeSettings.from`, `now-90d` → `30d`); say so. A trend over months can't be a `line` pane: show it as a `bar` or `table` with the month as a text column (`FORMAT(month_start, 'yyyy-MM')`), and report it. A panel's own `timeFrom` (`now-1y`) has no equivalent either.
- **Several targets** (`targets: A, B`): `queries:` with a `label:` each, or keep the ones that share a unit and move the rest to their own pane. A hidden target (`hide: true`) is left out.

## What to report

End with a short list the user can act on:

- **Placeholders to fill:** each connection address or value you couldn't know.
- **Left out:** each panel with its title and why (`"Logs": logs panels aren't supported`).
- **Changed:** each panel that became a different type, was split in two, or had its query rewritten.
- **Collapsed rows not converted:** their titles and panel counts, so the user can ask for one.
