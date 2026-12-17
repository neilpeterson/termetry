# The azure connection

An `azure` connection signs in with the user's `az login` and never takes a key, token or password. Like every connection it is declared under `connections:` (a name, say `azure`, with `type: azure` under it) or in settings.yaml, and every query names it with `connection:`. It has three kinds of query.

## kind: metrics

An Azure Monitor platform metric.

| Key | Meaning |
|---|---|
| `resource` | The resource ID |
| `metric` | The metric's name as Azure Monitor knows it (`Requests`, `RequestCount`, `Http5xx`, `CpuPercentage`) |
| `aggregation` | `sum` (default), `avg`, `min`, `max` or `count` |
| `split` | Optional: a dimension, one series per value (`GatewayResponseCodeCategory`, `Location`) |

Values are bucketed at the range's fixed grain, the same as the Azure portal.

**Find metric names, their aggregations and dimensions** (read-only):

```bash
az monitor metrics list-definitions --resource <resource-id> --query "[].{metric:name.value, unit:unit, aggregations:supportedAggregationTypes, dimensions:dimensions[].value}" -o table
```

Use a name exactly as listed; a metric's dimensions are the values `split` accepts. Pick an aggregation from its `aggregations`, then confirm with `termetry check`. Set the field's `unit` from the metric's `unit` (`Seconds` is `seconds`, `MilliSeconds` is `ms`, `Bytes` is `bytes`, `Percent` is `percent`, `Count` is `count`, `BytesPerSecond` is `bytes/s`, `CountPerSecond` is `count/s`), and write thresholds in it, whatever unit the user asked in. Without `az`, take the unit from the metric's documentation, never from how the user phrased it.

## kind: logs

KQL in Log Analytics.

| Key | Meaning |
|---|---|
| `resource` | A resource ID: reads that resource's logs (wherever its diagnostic settings send them). An Application Insights component's ID reads its telemetry |
| `workspace` | Instead of `resource`: a Log Analytics workspace, by resource ID or Workspace ID (GUID); reads every table in it |
| `kql` | The query, with no time filter (see the time series rules in SKILL.md) |

Give `resource` or `workspace`, not both (or neither, when the connection has a `workspace`).

Inside `kql: |` every line is query text: comment a line out with KQL's `//`, never `#` (Azure rejects it as `BadArgumentError`).

**Find where a resource's logs go, and in which tables** (read-only):

```bash
az monitor diagnostic-settings list --resource <resource-id> -o json
```

No diagnostic setting means no logs for that resource: a logs pane over it returns no rows (`check` says `no data`). Tell the user rather than guessing another table. Common tables: `AppRequests`, `AppDependencies`, `AppExceptions`, `AppTraces` (workspace-based Application Insights), `AppServiceHTTPLogs`, `ApiManagementGatewayLogs`, `ContainerLogV2`, `AzureDiagnostics` (resources in the legacy mode; filter it by `ResourceProvider` or `Category`).

## kind: resource-graph

An Azure Resource Graph query: inventory (resources by type, region or SKU, VMs by power state, untagged resources).

| Key | Meaning |
|---|---|
| `kql` | The query, in Resource Graph's KQL (tables `Resources`, `ResourceContainers` and the like) |
| `subscriptions` | Optional: a list of subscription IDs (`[<subscription-id>]`, or `[${subscription}]` with a parameter) |
| `management-group` | Instead of `subscriptions`: one management group ID |

Neither reads every subscription the user can see. Not `resource` or `workspace`: those are for logs.

There is no time window: `_start`, `_end` and `_grain` aren't defined, the range doesn't change the result and a `stat` shows no `vs prev`. Always a table of rows: `summarize count() by type` makes a `bar` or `pie`, `summarize count()` a `stat`, `project …` a `table`. Up to 10,000 rows are read; past that the caption ends `(truncated)`. Nested properties are `properties.…`: wrap them in `tostring()` before grouping by them.

Use it for what exists (inventory, configuration, counts of resources). Use `metrics` or `logs` for what happened over time.

## Activity Log

`kind: activity-log`: a subscription's control-plane operations (who changed what, and whether it worked), straight from Azure (90 days, no workspace).

| Key | Meaning |
|---|---|
| `subscription` | Subscription ID (or `${subscription}`); or `resource` (a resource ID) instead, not both |
| `resource-group`, `resource-type` | Narrow the scope (`resource-type`: a type or a provider such as `Microsoft.Compute`) |
| `status`, `level`, `category`, `operation`, `caller` | Filters, matched without case; `operation` takes `*`. `level`: Critical, Error, Warning, Informational, Verbose. `category`: Administrative, ServiceHealth, ResourceHealth, Alert, Autoscale, Recommendation, Security, Policy |
| `count: true` | Operations per time bucket (line, bar, stat, pie) instead of a table |
| `split` | With `count`: status, operation, caller, level, category, resource, resourceGroup, resourceType |
| `columns` | Without `count`: time, operation, operationName, status, subStatus, caller, level, category, resource, resourceGroup, resourceType, resourceId, correlationId |
| `limit` | Events read, 1–5000 (default 200 table, 2000 count). Over 5000 is a load error (`limit must be 1 to 5000 (events read)`) |

One row per operation with its latest status (Azure logs Started and Succeeded/Failed as separate events), so `status: Failed` is operations that failed. No KQL and no `kql` key. A busy subscription runs out of events on long ranges (`(truncated)`, and the chart starts where the read did): for counts over days, use `kind: logs` on the `AzureActivity` table of a workspace the Activity Log is exported to.

## Connections

Name connections when queries share a workspace, or to tell environments apart:

```yaml
name: ops
connections:
  ops-logs:
    type: azure
    workspace: <workspace-id>
panes:
  - title: container errors
    type: table
    width: full
    query:
      connection: ops-logs
      kind: logs
      kql: |
        ContainerLogV2
        | where LogLevel == "error"
        | project TimeGenerated, PodName, LogMessage
```

Connections can also live in the user's settings file (`~/.config/termetry/settings.yaml`, `%APPDATA%\termetry\settings.yaml` on Windows), shared by every dashboard; a dashboard's own connection of the same name wins, whole.

`cache: false` on a connection keeps its results off disk (memory only), for sensitive data.

## Parameters

`${name}` in a query, a connection's settings or a pane title is replaced by a value the user picks while the dashboard is open (`p`), or by `-param name=value` (`termetry check` takes it too).

```yaml
name: web app
parameters:
  - name: env
    type: choice
    choices:
      - prod
      - staging
  - name: sub
    type: query
    default: <subscription-id>
    query:
      connection: azure
      kind: subscriptions
  - name: rg
    type: query
    default: rg-web-${env}
    query:
      connection: azure
      kind: resource-groups
      subscription: ${sub}
connections:
  azure:
    type: azure
panes:
  - title: ${env} requests
    type: line
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/${sub}/resourceGroups/${rg}/providers/Microsoft.Web/sites/web-${env}
      metric: Requests
```

When each environment has its own workspace, declare a connection for each and let a `choice` parameter pick it. Every choice must be a connection's name:

```yaml
name: environments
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
panes:
  - title: slowest operations in ${env}
    type: table
    query:
      connection: ${env}
      kind: logs
      kql: AppRequests | summarize p95_ms = percentile(DurationMs, 95) by OperationName | sort by p95_ms desc
```

- `type`: `choice` (its first choice is the default), `text` (`default` required), or `query` (`query` required; `default` optional).
- A `query` parameter's `query` is any query a pane could run, on any declared connection: its answer's first text column is the choices, a second text column their labels; `value-column` and `label-column` name other columns (needed on Prometheus, which sorts labels by name). Without `default`, a query parameter takes its first listed value. The azure list kinds: `kind: subscriptions` (columns `id`, `name`), `kind: resource-groups` and `kind: resource-types` (each needs `subscription`; columns `name` and `type`). A `logs` query ending in `| distinct Col` works too. Version 4's `type: subscription` and `type: resource-group` are migrated to these.
- A parameter may use earlier parameters, not later ones; a query parameter's list is fetched again when they change. `$${` is a literal `${`.
- `multi: true` (several values) and `all: true` (an All choice) on a choice or query parameter: in a `logs` or `resource-graph` query write `where x in (${p})` (it writes `'a','b'`); `subscriptions: ["${sub}"]` becomes one element per subscription. A `metrics` query, a resource ID or a connection can't take several: use `${p:csv}` or another format where a list makes sense, or keep the parameter single.
- Values are 1 to 90 letters, digits, `.`, `_`, `(`, `)` or `-`, single spaces between words, and `:` or `/` between names (`node1:9100`, `Microsoft.Web/sites`), so a value can never close a string. Quote a `${name}` that can have spaces (`'${team}'`); `termetry check` warns `${team} can have spaces: put it in quotes`. Listed values that break the rule are dropped.
