# The adx connection

An `adx` connection runs KQL on an Azure Data Explorer cluster, a Microsoft Fabric Eventhouse or a Synapse Data Explorer pool. `cluster` is the cluster's URI and must end in `.kusto.windows.net`, `.kusto.fabric.microsoft.com` or `.kusto.azuresynapse.net`: the user's token goes nowhere else. It signs in with the user's `az login`; there is no `auth` setting. For Log Analytics workspaces and Application Insights, use an azure `logs` query instead.

There is no default adx connection: declare one and name it in every query.

```yaml
name: services
connections:
  telemetry:
    type: adx
    cluster: https://<cluster>.<region>.kusto.windows.net
    database: <database>
panes:
  - title: errors by service
    type: line
    query:
      connection: telemetry
      kind: kql
      kql: |
        Errors
        | where Timestamp between (_start .. _end)
        | summarize count() by bin(Timestamp, _grain), Service
  - title: slowest requests
    type: table
    query:
      connection: telemetry
      kind: kql
      database: <other-database>
      kql: |
        Requests
        | where Timestamp between (_start .. _end)
        | top 20 by DurationMs desc
        | project Timestamp, Service, Operation, DurationMs
```

- **Settings:** `cluster` (required; only the URI, no path) and `database` (the default). A query's own `database` wins; with neither, the query fails with `an adx query needs database`.
- **Query keys:** `kind: kql` (the one kind), `kql`, `database`. Nothing else.
- **The window:** termetry puts `let _start`, `let _end` and `let _grain` in front of the query, exactly as for azure `logs`, so KQL moves between the two unchanged. **Unlike Log Analytics, the cluster doesn't limit the query to the range: always filter on the table's time column, `where <time> between (_start .. _end)`.** A query without it reads the whole table and is never refreshed in part.
- **Shapes:** a query that uses `_grain` (`summarize … by bin(<time>, _grain), <split>`) is a time series for line, heatmap, stat, bar and pie; anything else is a table. Row caps are 200 (table) and 10000 (`_grain`), as for logs. The KQL guidance in [azure.md](azure.md) (charting, aggregation names such as `count_` and `avg_*`, performance) applies here too.
- **Cross-cluster:** `cluster('<host>').database('<db>').<Table>` works; it runs on the connection's cluster with the user's identity.
- **Only queries:** a query that starts with a control command (`.show tables`, `.set-or-append`) is refused (`.show is a control command: only queries run`), and the cluster is asked to refuse writes. Kusto Explorer lines (`:setDefaultCluster`, `:setDefaultDb`, `#connect`) aren't KQL: remove them and put the cluster and database on the connection. There is no table lookup through termetry: ask the user for table and column names, or read them from a query they already run.

**Parameter choices:** a `type: query` parameter lists its choices with a `kind: kql` query that ends in `| distinct <column>` (a text column; `| distinct Service, ServiceName` adds labels). Filter on `_start`/`_end` as for any query. The same works on an azure `logs` query. With `multi: true`, filter with `| where Service in (${svc})`: termetry writes `'a','b'`.

```yaml
name: services by name
parameters:
  - name: service
    type: query
    query:
      connection: telemetry
      kind: kql
      kql: |
        Errors
        | where Timestamp between (_start .. _end)
        | distinct Service
        | sort by Service asc
connections:
  telemetry:
    type: adx
    cluster: https://<cluster>.<region>.kusto.windows.net
    database: <database>
panes:
  - title: errors in ${service}
    type: line
    query:
      connection: telemetry
      kind: kql
      kql: |
        Errors
        | where Timestamp between (_start .. _end) and Service == "${service}"
        | summarize count() by bin(Timestamp, _grain), Operation
```

| `check` says | What to do |
|---|---|
| `KQL error: …` | The cluster's own message: fix the query (a `SEM0100` names a column or table it can't find) |
| `not found: Entity ID '…' of kind 'Database' was not found` | Wrong `database` |
| `no read access to database <db> on <host>` | The user needs the Viewer role on the database |
| `the query timed out` / `the query hit the cluster's limits` | Filter on `_start`/`_end`, summarize earlier, `project` fewer columns, or use a shorter `-range` |
| `cluster "x": termetry signs in to Data Explorer with your Azure token, so only to …` | Use the cluster's own URI (`https://<cluster>.<region>.kusto.windows.net`) |
