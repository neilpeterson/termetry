# Field settings

`fields:` controls how values look. termetry guesses well from a column's name and type, so use it when a guess is wrong or you want units, colors or better names.

```yaml
name: overrides
connections:
  azure:
    type: azure
panes:
  - title: latency
    type: line
    fields:
      defaults:
        unit: ms
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      metric: Duration
      aggregation: avg

  - title: backend calls
    type: table
    fields:
      overrides:
        - match: code
          mapping: http-status
        - match: elapsed
          display: meter
        - match: DurationMs
          display: number
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      kql: |
        AzureDiagnostics
        | project TimeGenerated, code = backendResponseCode_d, elapsed = BackendTime_d, DurationMs
```

- **`defaults`** apply to every field in the pane: each column of a table, or each series of a chart.
- **`overrides`** apply to the one field whose name is `match`, exactly.

## Settings

| Key | What it does |
|---|---|
| `unit` | `count`, `ms`, `seconds`, `percent`, `ratio` (0.995 shows as 99.5%), `bytes`, `bytes/s` or `count/s` |
| `decimals` | How many decimals to show, `0` to `6` |
| `displayName` | A name to show instead. `""` hides it. `${value}` stands for a split's value, as in `"${value} runs"` |
| `thresholds` | Levels that turn a value amber or red (below) |
| `display` | How a table column is drawn: `auto`, `text`, `number`, `time`, `status` or `meter` (a value with a bar) |
| `min`, `max` | A fixed scale for a meter, bar, gauge or chart, instead of one that fits the data |
| `mapping` | `http-status` colors values as HTTP status codes |
| `color` | A fixed color, for a stat pane's [filled tiles](panes/stat.md#filled-tiles) or a [gauge](panes/gauge.md#colors)'s arc |

Not every pane uses every setting:

| Pane | Uses |
|---|---|
| line | `unit`, `decimals`, `displayName`, `thresholds`, `mapping` |
| table | everything but `color` |
| stat | everything but `display` and `mapping` |
| gauge | everything but `display` and `mapping` |
| bar | `unit`, `decimals`, `displayName`, `thresholds`, `min`, `max` |
| pie | `displayName` |
| heatmap | `unit` on the buckets, `min` and `max` on the count |

## Thresholds

Under `thresholds`, `warn: 500` turns a value amber at 500, and `critical: 1000` turns it red at 1000. Set either one or both. A value exactly at a level counts.

When a lower value is worse, as with availability, add `good: high`:

```yaml
name: slo
connections:
  azure:
    type: azure
panes:
  - title: latency
    type: line
    fields:
      defaults:
        unit: ms
        decimals: 1
        thresholds:
          warn: 500
          critical: 1000
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      metric: Duration
      aggregation: avg

  - title: availability by api
    type: table
    fields:
      defaults:
        decimals: 0
      overrides:
        - match: availability
          unit: ratio
          decimals: 2
          display: meter
          min: 0.9
          max: 1
          thresholds:
            good: high
            warn: 0.999
            critical: 0.99
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      kql: |
        ApiManagementGatewayLogs
        | summarize requests = count(), availability = countif(ResponseCode < 500) * 1.0 / count() by ApiId
        | sort by availability asc
```

An override's `thresholds` replace the default ones completely. If it sets only `warn`, there's no `critical`.

## In a table

```yaml
name: app-hosts
connections:
  azure:
    type: azure
panes:
  - title: app hosts
    type: table
    fields:
      overrides:
        - match: bytesOut
          unit: bytes
        - match: p95_ms
          unit: ms
          display: meter
          max: 2000
          thresholds:
            warn: 500
            critical: 1000
        - match: successRate
          unit: ratio
          decimals: 2
          thresholds:
            good: high
            warn: 0.99
            critical: 0.95
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<web-app>
      kql: |
        AppServiceHTTPLogs
        | summarize requests = count(), bytesOut = sum(ScBytes), p95_ms = percentile(TimeTaken, 95), successRate = countif(ScStatus < 500) * 1.0 / count() by CsHost
        | sort by p95_ms desc
```

- Only the value and its meter change color, never the row.
- A meter's scale runs from 0 to the column's largest value, unless you set `min` and `max`.
- The query decides which columns show, and their order.
