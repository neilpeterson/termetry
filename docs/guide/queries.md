# Queries

A query says what data to fetch, and its `connection` says [where from](connections/README.md). The rest depends on the source: [Azure](connections/azure.md), [GitHub](connections/github.md), [SQL Server](connections/sqlserver.md), [Prometheus](connections/prometheus.md) or [Azure Data Explorer](connections/adx.md).

## Several queries

Use `queries:` to draw more than one query on a chart, such as two metrics, or one metric on two resources:

```yaml
name: compare
connections:
  azure:
    type: azure
panes:
  - title: requests and failures
    type: line
    queries:
      - connection: azure
        kind: metrics
        resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
        metric: Requests
      - connection: azure
        kind: metrics
        resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app>
        metric: Http5xx
```

Each line is named after its metric. Add `label:` to a query to name it yourself.

- There's one y-axis, so chart values in the same unit.
- A table shows one query only.

[Time series](how-it-works/time-series.md#names-and-colors) has the rules for names and colors.

## Threshold lines

Set `thresholds` to draw warning and critical lines across a chart. When a series' latest value reaches one, its legend value changes color too:

```yaml
name: latency-slo
connections:
  azure:
    type: azure
panes:
  - title: latency by region
    type: line
    queries:
      - connection: azure
        kind: metrics
        label: East
        resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app-east>
        metric: HttpResponseTime
        aggregation: avg
      - connection: azure
        kind: metrics
        label: West
        resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Web/sites/<app-west>
        metric: HttpResponseTime
        aggregation: avg
    fields:
      defaults:
        unit: seconds
        thresholds:
          warn: 0.5
          critical: 1
```

[Thresholds](fields.md#thresholds) also work in tables, stats and bars.

## Refresh and slow queries

Dashboards refresh on their own, every 1 to 15 minutes depending on the range. Press `r` to refresh now. A zoomed view doesn't refresh.

A slow query shows a timer while it loads, and later `slow (43s)` in the pane's caption. Parsing text in every row (`parse_url`, `parse_json`, `extract`) is the usual cause. A column the log already has, or a metric, is often much faster.

[Refresh and caching](how-it-works/refresh.md) has the details.
