# Pane types

Every pane type, the data it reads, its `options:` and the messages it shows when the data doesn't fit. Minimum heights (borders included): `line` and `table` 16, `stat` 7 (11 for big digits), `gauge` 7 (13 by default; 14 for big digits), `bar`, `pie` and `heatmap` 10, `text` 3. Unknown options are errors.

## line

Time series on one chart: one line per series, a legend, the peak, a last-value tag.

- Reads a metrics query (with an optional `split`) or a logs query binned by `_grain`. Several queries share one time axis and one y-axis.
- A split shows its five largest values; the rest sum into `other`. A status-class split (`2xx`…`5xx`) keeps its status colors when it's the chart's only split.
- `fields` `thresholds` draw dotted warn and critical rules; a series at a level takes that color.
- `fields` `decimals` sets the digits of the legend, tags and hover; the first series' sets the y-axis. Without it, axis labels are written as short as they read: each in the largest unit it reaches, with the decimals the step needs (`0 500 1k 1.5k 2k`, `0.05 0.1 0.15`).
- `fields … displayName` renames a series in the legend and hover: `"${value} runs"` for a split's values, or `""` to keep just the swatch and value.
- On a line chart, `mapping: http-status` (or `display: status`) colors a split of codes like `200`, `404` by class.
- No options.
- Messages: `it isn't a time series: bin the time column by _grain`; for `make-series` output, `use summarize … by bin(TimeGenerated, _grain)`.

## table

Rows from one query.

- Guesses each column from its type and name: times in local time; `responseCode`/`statusCode`/`resultCode` colored by status class; `…duration…` or `…ms` as a value plus a meter; other numbers right-aligned. `fields` override the guess (`display: text|number|time|status|meter`, `unit`, `decimals`, `min`, `max`, `thresholds`, `mapping: http-status`; `match` is the column name as the query returns it).
- Choosing and ordering columns is KQL's job (`project`). A column's header is its name, or `fields … displayName` (`""` blanks it; `${value}` is empty in a table).
- Shows the first 200 rows (logs queries without `_grain` are capped at 200).
- No options.
- Messages: `2 queries; a table shows one`.

## stat

One big value with a sparkline and the change from the previous window (`▲ 12.4%  vs prev 4h`). Several values (a split, several queries or number fields) draw a row of tiles, largest first.

| Option | Values |
|---|---|
| `reduce` | `auto` (total for sum and count, else the last bucket), `last`, `total`, `avg`, `min`, `max` |
| `sparkline` | `true` (default) or `false` |
| `delta` | `previous` (default) or `none` |
| `field` | Show only this number field or split value |
| `color` | `value` (default: color the digits) or `background` (fill each tile: a scorecard) |

- Needs a time series or a single row. Messages: `<n> rows; summarize to one row`.
- `height: 11` or more for big digits.
- `fields` `unit`, `decimals` and `thresholds` apply to the value.
- A tile's label is the field name or split value; a pane's only tile has none (the title names it). `fields … displayName` sets one: `"requests (30d)"`, `"${value} runs"` for a split's values, or `""` to hide it.
- With `color: background` a tile fills warn or error at a threshold level, else with the field's `color` (`blue`, `teal`, `violet`, `pink`, `lime`, `sky`, `purple`, `sand`, `ok`, `info`, `warn`, `error`; no hex), else with the next color along the theme's gradient (spread across the dashboard's filled tiles on the same theme, in file order). For a scorecard, use one one-row query with a column per number and `sparkline: false, delta: none`.

```yaml
name: availability
connections:
  azure:
    type: azure
panes:
  - title: availability
    type: stat
    height: 11
    options:
      sparkline: false
    fields:
      defaults:
        unit: ratio
        decimals: 2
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
        | summarize availability = countif(ResponseCode < 500) * 1.0 / count()
```

## gauge

A value against its range: a 270° arc from min to max, filled to the value, the value in the middle. Several values draw a gauge each, in a grid, in the data's order, each named above its arc.

| Option | Values |
|---|---|
| `reduce` | As `stat`'s |
| `field` | Show only this number field or split value |
| `thresholdMarkers` | `true` (default): a thin band around the arc in the thresholds' colors (only with `thresholds`) |
| `thresholdLabels` | `false` (default); `true` writes min, the thresholds and max around the arc |

- Data as `stat`: a time series or a single row. Messages: `<n> rows; summarize to one row`.
- The range: `fields` `min` and `max`; else 0–100 for `unit: percent` and 0–1 for `unit: ratio`; else the lowest and highest value loaded, so a value at the bottom of its range is an empty arc. For counts, set `min: 0` and a `max`.
- With `thresholds`, the arc and value turn amber or red at warn or critical; else the theme's gradient, or the field's `color`.
- 13 rows tall by default; `height: 14` or more for big digits. Too small for an arc (under about 11 rows, or very narrow), each value is a meter row: a flat bar. A pane that shows bars where a dial was meant needs more height.

```yaml
name: vm
connections:
  azure:
    type: azure
panes:
  - title: vm cpu
    type: gauge
    height: 14
    fields:
      defaults:
        unit: percent
        thresholds:
          warn: 80
          critical: 95
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Compute/virtualMachines/<vm>
      metric: Percentage CPU
      aggregation: avg
```

## bar

One horizontal bar per category.

- A table: the first text column labels the bars, the first number column sizes them (`summarize count() by ApiId`). Or a split time series: one bar per split value, totaled for sums and counts, else the last value.
- Status classes (`2xx`, `4xx`) take their status colors; `thresholds` color a bar at warn or critical.
- `fields … displayName` renames the bars: `"${value} api"` for each category (a template on a table query; without `${value}` every bar reads the same and `termetry check` warns), an override per metrics field, or `""` to hide the labels. Colors and status classes keep the data's name.

| Option | Default | Meaning |
|---|---|---|
| `sort` | `value` | `value`, `name` or `query` |
| `limit` | `10` | 1 to 50 bars; the rest go into `other` |
| `stack` | `none` | `normal` splits each bar into one segment per series; `percent` also fills every bar (segments show shares) |

- Stacked (`stack: normal` or `percent`): a table with two text columns gives one bar per value of the first, split by the second (`summarize count() by Url, ResultCodeCategory`); a table with one text column and several number columns splits by the number columns (named by column, so name them in the query: `summarize Prod = countif(…), NonProd = countif(…) by Tenant`); a split time series stacks per split value by metric (field) name. Segments take the categorical palette by series, largest first (status classes take their colors, in class order); series past the fifth sum into a slate `other`. The total is on the right, each segment's value inside it when it fits, and a legend of the series is under the bars. `sort: value` and `limit` go by total; the `other` bar sums each series. `displayName` still renames the bars, not the series.
- Messages: `it has no number field`; `it needs a text column and a number column`; `a stacked bar can't show negative values`.

## pie

Shares of a whole, as a donut (total in the center) or a pie. Reads the same data as `bar`, and names slices with `displayName` the same way (`""` drops the legend's labels).

| Option | Default | Meaning |
|---|---|---|
| `shape` | `donut` | `donut` or `pie` |
| `limit` | `5` | 2 to 8 slices; the rest go into `other` |

- Messages: `a pie can't show negative values`; a total of 0 is `no data for this range`. Use it for a handful of parts of one whole, not for trends.

## heatmap

A distribution over time (latency): time across, buckets up the side, color by count.

- KQL: `summarize count() by bin(TimeGenerated, _grain), bucket = bin(DurationMs, 100)`: time, then the bucket, then the count. Or a metrics split: one bucket per split value.
- `fields` `unit` on the bucket field formats the labels (an override with `match: bucket` and `unit: ms`).

| Option | Default | Meaning |
|---|---|---|
| `color` | `log` | `log` or `linear` |
| `buckets` | `24` | The most bucket rows |

- Messages: `it needs a time, a bucket and a count`; `bin the time column by _grain`.

## text

Markdown notes: headings, paragraphs, lists, `**bold**`, `` `code` ``, `>` quotes, `---`, and `https:` links (a link whose text isn't its address shows its host after it, so write `[runbook](https://…)` and let termetry add the host). No query.

```yaml
name: runbook
panes:
  - title: on call
    type: text
    width: full
    options:
      content: |
        ## Checkout
        1. Check **5xx** on the gateway pane.
        2. Page the owning team: [runbook](https://wiki.example/checkout)
```
