# `gauge` panes

A `gauge` pane shows a value against its range: an arc from min to max, filled to the value, with the value in the middle. Use it when where a value sits matters more than how it moved: CPU at 72% of 100, disk at 410 of 500 GB, a success rate near its threshold.

```yaml
name: nodes
connections:
  azure:
    type: azure
panes:
  - title: node cpu
    type: gauge
    width: 1/2
    height: 14
    fields:
      defaults:
        unit: percent
        thresholds:
          warn: 70
          critical: 90
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ContainerService/managedClusters/<aks-cluster>
      metric: node_cpu_usage_percentage
      aggregation: avg

  - title: node memory
    type: gauge
    width: 1/2
    height: 14
    options:
      thresholdLabels: true
    fields:
      defaults:
        unit: percent
        thresholds:
          warn: 75
          critical: 90
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ContainerService/managedClusters/<aks-cluster>
      metric: node_memory_rss_percentage
      aggregation: avg
```

**Data:** values over time, or a logs query that returns one row, as a [`stat`](stat.md) pane takes. Several values, such as a split, draw a gauge each: side by side when the pane is wide, stacked when it's tall, in rows and columns when there are many. Each is named above its arc.

| Option | Values |
|---|---|
| `reduce` | How values over time become one number: `auto` (the default), `last`, `total`, `avg`, `min` or `max`. `auto` is the total for a sum or count, otherwise the last value. |
| `field` | Show only this field or split value. |
| `thresholdMarkers` | `false` hides the thin band around the arc that shows where the thresholds are. |
| `thresholdLabels` | `true` writes min, the thresholds and max around the arc. |

## The range

The arc runs from the field's `min` to its `max` ([field settings](../fields.md)). Without them:

- `unit: percent` runs from 0 to 100, and `unit: ratio` from 0 to 1.
- Otherwise the range is the lowest and highest value loaded. So a value at the bottom of its range draws an empty arc. Set `min: 0` (and `max:`) when the range should start at zero.

## Colors

With [thresholds](../fields.md#thresholds), the arc and the value turn amber at `warn` and red at `critical`, and the band around the arc shows the levels in green, amber and red. Below `warn`, and without thresholds, the arc takes the theme's gradient. A field's `color` sets one color instead.

## Small panes

A gauge is 13 rows tall unless you set `height:`. Give it `height: 14` or more for big digits in the middle. When a pane is too small for even one arc (shorter than about 11 rows, or very narrow), it shows each value as a meter row instead: a flat bar.
