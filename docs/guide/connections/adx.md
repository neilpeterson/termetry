# Azure Data Explorer

Run KQL on an Azure Data Explorer cluster, a Microsoft Fabric Eventhouse or a Synapse Data Explorer pool. Declare a connection with the cluster's URI and a database:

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
  - title: latest deployments
    type: table
    query:
      connection: telemetry
      kind: kql
      kql: |
        Deployments
        | where Timestamp between (_start .. _end)
        | project Timestamp, Service, Version, Status
        | order by Timestamp desc
```

| Setting | Meaning |
|---|---|
| `cluster` | The cluster's URI: `https://<cluster>.<region>.kusto.windows.net`, or a Fabric Eventhouse's query URI (`*.kusto.fabric.microsoft.com`). Only the URI, with no path or database. |
| `database` | The database queries read, unless a query names its own. |

## Signing in

termetry uses your Azure CLI sign-in. Run `az login` first. To read a database, your account needs at least the Viewer role on it.

Your Azure token goes only to Data Explorer hosts: `*.kusto.windows.net`, `*.kusto.fabric.microsoft.com` and `*.kusto.azuresynapse.net`. A `cluster` anywhere else is an error when the file loads.

## Queries

| Key | Meaning |
|---|---|
| `kind` | `kql`. |
| `kql` | The KQL query. |
| `database` | The database to read, instead of the connection's. |

The query language and the variables are the same as for [Log Analytics](azure.md), so a query moves between the two unchanged. termetry puts three values in front of every query:

| Name | Value |
|---|---|
| `_start` | The start of the dashboard's range. |
| `_end` | Its end. |
| `_grain` | The bucket size for the range, such as 5 minutes for `4h`. |

**Filter on the time range yourself.** Log Analytics limits a query to the range for you; Data Explorer doesn't. Without `where <time column> between (_start .. _end)`, a query reads the whole table, which is slower and shows data from outside the range.

**To chart a query, bin time by `_grain`.** A query that uses `_grain` is a time series, for line, heatmap, stat, bar and pie panes. Each number column becomes a line, and a text column splits it into several. Any other query is a table, with at most 200 rows (a time series has at most 10000).

```yaml
kql: |
  Resources
  | where timestamp between (_start .. _end)
  | where type =~ "Microsoft.ApiManagement/service"
  | extend sku = tostring(sku.name)
  | summarize count() by bin(timestamp, _grain), sku
```

A query can read other clusters and databases with `cluster('…').database('…')`. It runs on the connection's cluster, which reads the others as you.

**Only queries run.** A query that starts with a control command, such as `.show tables`, is refused, and termetry asks the cluster to refuse anything that writes. Kusto Explorer lines such as `:setDefaultDb` aren't KQL: leave them out, and set `cluster` and `database` on the connection instead.

## When something's wrong

The pane says what to do, and `termetry check` adds the cluster's own message with its request IDs:

| The pane says | What to do |
|---|---|
| `not signed in to Azure: run az login` | Sign in with the Azure CLI. |
| `no read access to database <db> on <host>` | Ask for the Viewer role on the database. |
| `KQL error: …` | Fix the query; the message is the cluster's. |
| `the query timed out` | Make the query cheaper, or pick a shorter range. |
| `an adx query needs database` | Set `database` on the connection or the query. |
