# `stat` panes

A `stat` pane shows one big number, with a small chart under it and the change from the previous period.

```yaml
name: kpis
connections:
  azure:
    type: azure
panes:
  - title: requests
    type: stat
    height: 11
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Cdn/profiles/<front-door-profile>
      metric: RequestCount
      aggregation: sum

  - title: requests by region
    type: stat
    width: full
    height: 11
    options:
      reduce: total
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.DocumentDB/databaseAccounts/<cosmos-account>
      metric: TotalRequests
      aggregation: count
      split: Region
```

**Data:** values over time, or a logs query that returns one row. Several values, such as a split, draw a row of tiles.

| Option | Values |
|---|---|
| `reduce` | How values over time become one number: `auto` (the default), `last`, `total`, `avg`, `min` or `max`. `auto` is the total for a sum or count, otherwise the last value. |
| `sparkline` | `false` hides the small chart. |
| `delta` | `none` hides the change from the previous period. |
| `field` | Show only this field or split value. |
| `color` | `background` fills each tile with color (below). |

Set `height: 11` for big digits (with [images](../how-it-works/drawing.md), the number fits any height). With [thresholds](../fields.md#thresholds), the number turns amber or red.

## Labels

Each tile is labeled with its field name or split value. A pane with only one tile shows just the number, since the title already names it, as in Grafana. Set `displayName` to label it anyway, to change a label, or `""` to hide labels:

```yaml
name: labels
connections:
  azure:
    type: azure
panes:
  - title: CI
    type: stat
    height: 11
    fields:
      defaults:
        displayName: "${value} runs"   # success runs, failure runs, …
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Insights/components/<app-insights>
      kql: AppRequests | summarize count() by bin(TimeGenerated, _grain), ResultCode
  - title: errors
    type: stat
    height: 11
    fields:
      defaults:
        displayName: "5xx (total)"   # a label on the only tile
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      metric: Http5xx
```

## Filled tiles

`color: background` turns each tile into a block of color, for a scorecard:

```yaml
name: scorecard
connections:
  azure:
    type: azure
panes:
  - title: gateway scorecard
    type: stat
    width: 3/4
    height: 11
    options:
      color: background
      sparkline: false
      delta: none
    fields:
      overrides:
        - match: failed
          thresholds:
            critical: 1
        - match: slow
          thresholds:
            warn: 1
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      kql: |
        ApiManagementGatewayLogs
        | summarize requests = count(), failed = countif(ResponseCode >= 500), slow = countif(TotalTime > 2000)

  - title: callers
    type: stat
    width: 1/4
    height: 11
    options:
      color: background
      sparkline: false
      delta: none
    fields:
      defaults:
        color: sky
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      kql: ApiManagementGatewayLogs | summarize callers = dcount(CallerIpAddress)
```

A tile at a warning or critical threshold turns amber or red. Otherwise it uses the field's `color`, or the next color in the theme. The colors to choose from are `blue`, `teal`, `violet`, `pink`, `lime`, `sky`, `purple`, `sand`, `ok`, `info`, `warn` and `error`.
