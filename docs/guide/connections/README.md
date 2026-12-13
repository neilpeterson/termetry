# Connections

A connection is where data comes from. termetry signs in with tools you already use, so it never asks for a password or key.

| Type | Reads | Sign in with |
|---|---|---|
| [`azure`](azure.md) | Azure Monitor metrics, Log Analytics and Application Insights logs | `az login` |
| [`github`](github.md) | Issues, pull requests and Actions runs | `gh auth login` |
| [`sqlserver`](sqlserver.md) | SQL queries on Azure SQL and SQL Server | `az login` |
| [`prometheus`](prometheus.md) | PromQL on Prometheus and Azure Monitor managed Prometheus | `az login`, or nothing for your own server |
| [`adx`](adx.md) | KQL on Azure Data Explorer and Fabric Eventhouses | `az login` |

Declare a connection under `connections:`, with any name you like. Then use that name as each query's `connection`:

```yaml
name: named connection
connections:
  my-azure:
    type: azure
panes:
  - title: front door
    type: line
    query:
      connection: my-azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Cdn/profiles/<front-door-profile>
      metric: RequestCount
```

To switch between connections while the dashboard is open, let [a parameter pick](../parameters.md#switch-connections).

Every query names its connection, and every connection is declared, in the dashboard or your settings file. None is built in, not even Azure.

What else goes in the query depends on the connection's type:

| Type | `kind` can be |
|---|---|
| `azure` | `metrics` or `logs` |
| `github` | `issues`, `prs` or `runs` |
| `sqlserver` | `sql` |
| `prometheus` | `range` or `instant` |
| `adx` | `kql` |

## Share connections between dashboards

Put connections you use often in your settings file, and every dashboard can use them by name:

```yaml
# ~/.config/termetry/settings.yaml (Windows: %APPDATA%\termetry\settings.yaml)
connections:
  ops-logs:
    type: azure
    workspace: <workspace-id>
```

If a dashboard has a connection with the same name, the dashboard's is used.

## Cached data

termetry saves results on your disk, so a dashboard shows data the moment you open it. To keep a sensitive source off your disk, add `cache: false` to its connection:

```yaml
name: orders off disk
connections:
  orders-db:
    type: sqlserver
    server: <server>.database.windows.net
    database: <database>
    cache: false
panes:
  - title: recent orders
    type: table
    query:
      connection: orders-db
      kind: sql
      sql: SELECT TOP 50 OrderId, Total, CreatedAt FROM Orders WHERE CreatedAt >= @_start ORDER BY CreatedAt DESC
```

`termetry cache clear` deletes everything saved. [Refresh and caching](../how-it-works/refresh.md#cached-data) covers where it's kept and for how long.
