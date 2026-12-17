# `bar` panes

A `bar` pane draws one bar per category.

```yaml
name: bar-example
connections:
  azure:
    type: azure
panes:
  - title: slow apis
    type: bar
    options:
      sort: value
      limit: 8
    fields:
      defaults:
        unit: ms
        thresholds:
          warn: 500
          critical: 1000
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      kql: |
        ApiManagementGatewayLogs
        | summarize p95 = percentile(TotalTime, 95) by ApiId
```

**Data:** either of these.

- **A table:** the first text column names the bars, and the first number column sizes them.
- **Values over time, split:** one bar per split value. Sums and counts show the total; others show the last value.

Several queries share one set of bars.

| Option | Default | Meaning |
|---|---|---|
| `sort` | `value` | `value` (largest first), `name` or `query` (the query's own order). |
| `limit` | `10` | How many bars to show, up to 50. The rest become one `other` bar. |

| `stack` | `none` | `normal` splits each bar into one segment per series. `percent` does too, and every bar fills its track, so segments show shares. |

Hover a bar for its exact value and share. If they don't all fit, select the pane and scroll.

## Stacked bars

With `stack: normal` or `stack: percent`, each bar is split into one segment per series. The series come from the data:

- **A table with two text columns:** the first names the bars, and the second's values are the series. For example, `summarize count() by Tenant, Environment` draws one bar per tenant, split into `Production` and `Non-prod`.
- **A table with one text column and several number columns:** each number column is a series, named by its column. Name them in the query: `summarize Prod = countif(Env == "prod"), NonProd = countif(Env != "prod") by Tenant`.
- **Values over time, split:** one bar per split value, with one segment per metric.

```yaml
name: stacked-bar-example
connections:
  azure:
    type: azure
panes:
  - title: requests by url
    type: bar
    options:
      stack: normal
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Insights/components/<app-insights>
      kql: |
        AppRequests
        | summarize count() by Url, ResultCodeCategory
```

Each series has its own color, with a legend under the bars. Status classes (`2xx`, `4xx`) take their status colors, in class order. After the fifth series, the rest are summed into a gray `other`. The bar's total is on the right, and each segment's value is written inside it when it fits. Hover a bar for every segment's exact value and share.

`sort: value` and `limit` go by each bar's total, and the `other` bar sums each series. A stacked bar can't show negative values.

## Names

Set `displayName` in [field settings](../fields.md) to rename bars. `${value}` is the bar's own name, so `"${value} api"` reads `orders api`. Use `""` to hide the names.

Without `${value}`, every bar from a table gets the same name.
