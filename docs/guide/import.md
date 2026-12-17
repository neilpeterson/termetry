# Import from Grafana

Bring a Grafana dashboard to the terminal. `termetry import` hands its JSON export to your coding agent, which converts it with you: it sets up the connections first, then turns panels into panes, and stays for you to keep designing. You watch the dashboard build as the agent saves it.

There's no converter built into termetry. A Grafana dashboard's queries, variables and layout need judgment a mapping table can't make, such as which rows matter or how to rewrite a query termetry can't run, and an agent can ask you.

## Export the dashboard from Grafana

In Grafana, open the dashboard and choose **Export**, then export it as JSON to a file (in older versions: **Share**, **Export**, **Save to file**). Or copy the JSON from the dashboard's **Settings**, **JSON Model**. termetry reads both of Grafana's formats, classic JSON and the newer v2 resource, and the same wrapped in `{"dashboard": …}` as Grafana's HTTP API returns it.

## Run the import

```bash
termetry import my-dashboard.json
```

1. termetry checks the file is a Grafana dashboard export, then writes a new dashboard in this folder, named after the export's title (`My Dashboard` becomes `my-dashboard.yaml`; `-o <name>` picks another). It never overwrites a file, and never changes the export.
2. It opens the new dashboard, which says the import is under way, and starts your [coding agent](agent.md) beside it: Claude Code, or GitHub Copilot. In Rex the agent opens in a split at once; in another terminal, press `a` to start it.
3. The agent sets up the connections with you, then converts the panels. The dashboard reloads every time the agent saves.

The first time, termetry asks before installing the termetry skill for the agent: it holds the conversion rules the agent follows.

## Step 1: connections

A Grafana export never holds a data source's address. A panel names its source by an ID, or by a placeholder such as `${DS_PROMETHEUS}` that Grafana fills in when the dashboard is imported there, so nothing converted can show data until you have a [connection](connections/README.md) that works. The agent sets those up before it converts anything:

1. It tells you which data sources the export uses, how many panels each feeds, and which ones termetry can read.
2. It offers what it finds, and asks you to pick: connections you already share in your [settings file](dashboards.md#your-own-folders), Azure Monitor workspaces for Prometheus (asking first before it lists them), or `localhost:9090` for a `kubectl port-forward`. Otherwise it asks for the address.
3. It proves each one works: its first save is a test pane over one of the dashboard's own metrics or tables, and `termetry check` runs it. That shows you real data, and tells you early if the source doesn't have what the dashboard was built for.
4. It asks where the connection goes: in this dashboard, or in your settings so every dashboard can use it.

It signs in the way termetry always does, with your `az login` or `gh auth login`. It never asks for a password or token, and never signs in for you: if `check` says you're not signed in, it tells you what to run.

No source at hand? The agent can convert onto [sample data](connections/README.md#sample-data), so you see the design with made-up numbers. Point the panes at a real connection later, and delete the sample one.

## Step 2: the conversion

The agent converts a row at a time and saves after each. A big dashboard is more than one screen's worth in a terminal: it converts the rows that are open in Grafana first and lists the collapsed ones, so you can ask for the ones you want. A dashboard with tabs becomes one termetry dashboard per tab, and it asks which tabs you want.

When `termetry check` is clean, it reports:

- **Converted:** what became which pane.
- **Changed:** a panel that became another pane type, was split in two, or had its query rewritten.
- **Left out:** each panel that didn't convert, and why.

Then it asks what you'd like to change. Keep going: reorder the panes, combine stats into one pane of tiles, ask for a collapsed row, or change a threshold.

## What carries over

| Grafana | termetry |
|---|---|
| Data sources: Prometheus, Azure Monitor and Log Analytics, Microsoft SQL Server, Azure Data Explorer, GitHub | [Connections](connections/README.md) of the same kind |
| Panels: time series, stat, gauge, bar gauge, bar chart, pie chart, heatmap, table, text | [Panes](panes/README.md): `line`, `stat`, `gauge`, `bar`, `pie`, `heatmap`, `table`, `text` |
| Rows and the grid | Pane order and [widths](layout.md) |
| Units, decimals, min and max, thresholds, display names, overrides by name | [Field settings](fields.md) |
| Variables: custom, text box, constant, and query variables (including several values and All) | [Parameters](parameters.md), with choices listed by a query |
| PromQL, with `$__rate_interval`, `$__interval` and `{{label}}` legends | Unchanged |
| `$__timeFilter`, `$__timeFrom()`, `$__timeTo()` and `$__timeGroup` in KQL and SQL | termetry's own forms (`_start`, `@_start`, `_grain`, `@_grain`) |

A SQL variable with an All value like Grafana's `'__all'` keeps working as written:

```yaml
name: team spend
parameters:
  - name: team
    type: query
    multi: true
    all: true
    all-value: "'__all'"
    query:
      connection: costs
      kind: sql
      sql: SELECT DISTINCT team FROM dbo.teams ORDER BY 1
connections:
  costs:
    type: sqlserver
    server: <server>.database.windows.net
    database: <database>
panes:
  - title: spend this week (USD)
    type: stat
    query:
      connection: costs
      kind: sql
      sql: |
        SELECT SUM(cost) AS spend FROM dbo.costs
        WHERE day >= @_start AND day < @_end
          AND (N'__all' IN (${team:quoted}) OR team IN (${team:quoted}))
```

## What doesn't

The agent reports each of these when it meets one:

- **Data sources termetry can't read yet:** Loki, Elasticsearch, InfluxDB, CloudWatch and others. Their panels are left out.
- **Panels with no pane:** logs, traces, node graphs, geomaps, canvas and plugin panels.
- **Transformations:** joins, renames and reordering are done in the query instead, where they can be.
- **SQL that isn't one `SELECT`:** temp tables, `DECLARE` and `IF` become one `SELECT` or `WITH`, or the panel is left out. termetry runs a single read-only statement and never works around that.
- **Long ranges:** termetry's ranges stop at 30 days, so a trend over months becomes a bar or a table by month, and a panel's own time range is dropped.
- **Currency units:** termetry has none, so the currency goes in the title.
- **Links, colors and styling:** data links, fixed series colors, stacking, fill and line widths. termetry draws its own style, and status colors mean the same everywhere.
- **IPv6 parameter values**, such as a Prometheus `instance` like `[::1]:9100`: the agent picks another label to match on. (`host:9100` is fine.)

## Without an agent

Run it outside a terminal (from a script, or by an agent itself) and termetry writes the dashboard and prints the agent's brief: give it to whichever agent you use. Or convert by hand with the skill's conversion rules beside you: `termetry skills` shows where the skill is, and its `references/import-grafana.md` has the mappings.
