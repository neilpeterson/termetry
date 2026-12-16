# Azure

Sign in with `az login`, then declare a connection. An Azure query is `metrics`, `logs` or [`resource-graph`](#resource-graph):

```yaml
name: app service
connections:
  my-azure:
    type: azure
panes:
  - title: latency
    type: line
    query:
      connection: my-azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      metric: HttpResponseTime
      aggregation: avg

  - title: slowest requests
    type: table
    query:
      connection: my-azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      kql: |
        AppServiceHTTPLogs
        | project TimeGenerated, CsMethod, CsUriStem, ScStatus, TimeTaken
        | sort by TimeTaken desc
```

## Metrics

`kind: metrics` reads an Azure Monitor metric.

| Key | Meaning |
|---|---|
| `resource` | The resource ID. |
| `metric` | The metric's name in Azure Monitor, such as `Requests`. |
| `aggregation` | `sum` (the default), `avg`, `min`, `max` or `count`. |
| `split` | Draw one line per value of a dimension, such as `Location`. |

## Logs

`kind: logs` runs a KQL query in Log Analytics.

| Key | Meaning |
|---|---|
| `resource` | A resource ID, to read that resource's logs. |
| `workspace` | Or a workspace, by resource ID or Workspace ID, to read everything in it. |
| `kql` | The query. |

The dashboard's time range is applied for you, so you don't need a time filter. A table shows up to 200 rows.

If a resource shows no rows, check that it sends its logs to Log Analytics (its diagnostic settings).

## Line charts from KQL

To chart a logs query, bin time by `_grain`:

```yaml
name: kql line
connections:
  azure:
    type: azure
panes:
  - title: requests by result
    type: line
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Insights/components/<app-insights>
      kql: |
        AppRequests
        | summarize count(), avg(DurationMs) by bin(TimeGenerated, _grain), ResultCode
```

termetry sets `_grain` to suit the time range, such as 5 minutes for `4h`. Each number column becomes a line, and a text column (here, `ResultCode`) splits it into several.

Name your counts and sums the KQL way (`count_`, `sum_x`) to see totals in the legend. [Time series](../how-it-works/time-series.md) has the full rules.

## Application Insights

Use the Application Insights resource ID. The tables are `AppRequests`, `AppDependencies`, `AppExceptions` and `AppTraces`:

```yaml
name: app insights
connections:
  azure:
    type: azure
panes:
  - title: failed requests
    type: table
    width: full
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

Classic Application Insights isn't supported; it must be workspace-based.

## Lists

Three more kinds list what's in Azure, as a table. They're mostly for [parameters](../parameters.md#list-choices-with-a-query) to pick from:

| Kind | Lists | Columns |
|---|---|---|
| `subscriptions` | The subscriptions you can read | `id`, `name` |
| `resource-groups` | A subscription's resource groups (needs `subscription`) | `name` |
| `resource-types` | The types of a subscription's resources (needs `subscription`) | `type` |

```yaml
name: resource types
parameters:
  - name: sub
    type: query
    default: <subscription-id>
    query:
      connection: azure
      kind: subscriptions
  - name: rtype
    type: query
    default: Microsoft.Web/sites
    query:
      connection: azure
      kind: resource-types
      subscription: ${sub}
connections:
  azure:
    type: azure
    workspace: <workspace-id>
panes:
  - title: ${rtype} diagnostics by resource
    type: bar
    query:
      connection: azure
      kind: logs
      kql: |
        AzureDiagnostics
        | where SubscriptionId =~ "${sub}" and ResourceType =~ "${rtype}"
        | summarize events = count() by Resource
```

## A whole workspace

Use `workspace` to query across resources. KQL that names other workspaces, such as `workspace("…").AzureDiagnostics`, works too:

```yaml
name: workspace
connections:
  azure:
    type: azure
panes:
  - title: errors by resource
    type: table
    width: full
    query:
      connection: azure
      kind: logs
      workspace: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.OperationalInsights/workspaces/<workspace>
      kql: |
        AzureDiagnostics
        | where Level == "Error"
        | summarize errors = count() by Resource
        | sort by errors desc
```

To skip repeating it, set the workspace on a connection. Queries on that connection use it when they name neither `resource` nor `workspace`:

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

## Resource Graph

`kind: resource-graph` runs a Resource Graph query: an inventory of your resources, such as resources by type, VMs by power state or resources missing a tag.

| Key | Meaning |
|---|---|
| `kql` | The query, in Resource Graph's KQL. |
| `subscriptions` | Optional: a list of subscription IDs to read. |
| `management-group` | Or a management group ID, instead of `subscriptions`. |

With neither, the query reads every subscription you can see.

```yaml
name: inventory
connections:
  azure:
    type: azure
panes:
  - title: resources by type
    type: bar
    query:
      connection: azure
      kind: resource-graph
      kql: |
        Resources
        | summarize count() by type
        | top 8 by count_

  - title: vms by power state
    type: pie
    query:
      connection: azure
      kind: resource-graph
      subscriptions:
        - <subscription-id>
      kql: |
        Resources
        | where type == "microsoft.compute/virtualmachines"
        | extend powerState = tostring(properties.extended.instanceView.powerState.code)
        | summarize count() by powerState
```

Inventory is what exists now, so the time range doesn't change it and a `stat` shows no change from the previous range. A query reads up to 10,000 rows; past that, the caption ends `(truncated)`.

## Activity Log

`kind: activity-log` reads a subscription's Activity Log: who created, changed, deleted or restarted what, and whether it worked. It needs no workspace: Azure keeps the last 90 days.

| Key | Meaning |
|---|---|
| `subscription` | The subscription ID to read. |
| `resource` | Or one resource's ID, instead of `subscription`. |
| `resource-group` | Only this resource group. |
| `resource-type` | Only this type (`Microsoft.Compute/virtualMachines`) or provider (`Microsoft.Compute`). |
| `status` | Only operations that ended this way: `Succeeded`, `Failed`, `Accepted`… |
| `level` | `Critical`, `Error`, `Warning`, `Informational` or `Verbose`. |
| `category` | `Administrative`, `ServiceHealth`, `ResourceHealth`, `Alert`, `Autoscale`, `Recommendation`, `Security` or `Policy`. |
| `operation` | An operation, by name or display name; `*` matches anything (`Microsoft.Web/sites/*`). |
| `caller` | Who started it: a user, an app or a service principal. |
| `count` | `true` to count operations over time instead of listing them. |
| `split` | With `count`: `status`, `operation`, `caller`, `level`, `category`, `resource`, `resourceGroup` or `resourceType`. |
| `columns` | Without `count`: the table's columns (below). |
| `limit` | How many events to read, from 1 to 5000: 200 for a table, 2000 for a count by default. A value over 5000 is an error when the dashboard loads. |

Azure logs several events for one operation (Started, then Succeeded or Failed); termetry shows one row per operation, with its latest status, as the portal does. A table's columns are `time`, `operation`, `operationName`, `status`, `subStatus`, `caller`, `level`, `category`, `resource`, `resourceGroup`, `resourceType`, `resourceId` and `correlationId`; it shows `time`, `operation`, `status`, `resource` and `caller` unless you pick.

```yaml
name: changes
connections:
  azure:
    type: azure
panes:
  - title: recent changes
    type: table
    width: full
    query:
      connection: azure
      kind: activity-log
      subscription: <subscription-id>
      category: Administrative

  - title: failed operations
    type: line
    query:
      connection: azure
      kind: activity-log
      subscription: <subscription-id>
      status: Failed
      count: true
      split: operation

  - title: changes by group
    type: bar
    query:
      connection: azure
      kind: activity-log
      subscription: <subscription-id>
      count: true
      split: resourceGroup
```

When more events match than `limit`, the newest are read and the caption ends `(truncated)`; a count's chart then starts where the events it read do. A busy subscription logs thousands of events a day, so for counts over days or weeks, send the Activity Log to a workspace (a diagnostic setting on the subscription) and query the `AzureActivity` table with `kind: logs`.
