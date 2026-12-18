# Layout

Panes fill rows from left to right, in the order they appear in the file. `width` sets each pane's share of its row:

```yaml
name: layout
connections:
  azure:
    type: azure
panes:
  - title: requests          # three in a row: three 1/3 panes
    type: line
    width: 1/3
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      metric: Requests
  - title: failures
    type: line
    width: 1/3
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      metric: Http5xx
  - title: response time
    type: line
    width: 1/3
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      metric: HttpResponseTime
      aggregation: avg
  - title: cpu               # a wide chart beside a narrow one
    type: line
    width: 2/3
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/serverfarms/<plan>
      metric: CpuPercentage
      aggregation: avg
  - title: memory
    type: line
    width: 1/3
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/serverfarms/<plan>
      metric: MemoryPercentage
      aggregation: avg
  - title: recent requests
    type: table
    width: full
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
      kql: AppServiceHTTPLogs | project TimeGenerated, CsUriStem, ScStatus, TimeTaken | sort by TimeGenerated desc
```

- A pane that doesn't fit starts a new row.
- A row with space left over stretches to fill it.
- On a narrow screen, panes widen until they're readable, so a row may become two.

## Heights

Rows share the height of the screen, and the dashboard scrolls if they can't all fit. Stats, gauges, bars, pies, heatmaps and text take only the height they need.

Set `height` to fix a pane's height in rows, borders included. The smallest you can use:

| Pane | Rows |
|---|---|
| line, table | 16 |
| bar, pie, heatmap | 10 |
| stat | 7, or 11 for big digits |
| gauge | 7, but a dial needs about 11 (13 without `height`) |
| text | 3 |

A row with several heights uses the largest. [How charts draw](how-it-works/drawing.md#layout) has the exact rules.
