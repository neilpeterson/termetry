# The prometheus connection

A `prometheus` connection runs PromQL through the Prometheus HTTP API, on any server that speaks it: Prometheus, Azure Monitor managed Prometheus, Thanos, Mimir. Every request is a read-only GET to `/api/v1/query` or `/api/v1/query_range` under the connection's `url`, through termetry's guard and audit log.

```yaml
connections:
  cluster:
    type: prometheus
    url: https://<workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
```

- `url` is the server's root (termetry adds `/api/v1/...`; don't include it). `https://` only, except `http://` to this machine (`http://localhost:9090` for a `kubectl port-forward`).
- `auth.type`: `none` (the default) or `azure` (Azure Monitor managed Prometheus: the user's `az login`, and the Monitoring Data Reader role on the Azure Monitor workspace). `azure` works only with a `url` on `*.prometheus.monitor.azure.com`; any other host is a load error. The block takes no other keys yet. Never put a token or password in the file.
- To find a managed Prometheus endpoint: `az resource show --resource-group <rg> --name <workspace> --resource-type Microsoft.Monitor/accounts --query properties.metrics.prometheusQueryEndpoint --output tsv`.

## Queries

```yaml
query:
  connection: cluster
  kind: range
  promql: sum by (namespace) (rate(container_cpu_usage_seconds_total{container!=""}[$__rate_interval]))
  legend: "{{namespace}}"
```

- `kind: range` is a time series over the dashboard's range, evaluated at the pane's grain (1m for 15m and 1h, 5m for 4h, 15m for 1d, 1h for 7d, 6h for 30d). Use it for `line`, `heatmap`, and `stat` with a sparkline.
- `kind: instant` is the value at the end of the range, as a table: one string column per label (sorted), then `value`. Use it for `table`, `bar`, `pie`, and a plain `stat`. It must return a vector or a scalar: wrap a range selector (`x[5m]`) in a function such as `rate()`.
- `legend` names each series from its labels: each `{{label}}` becomes that label's value (`"{{namespace}}/{{pod}}"`). Always quote it. On an instant query it replaces the label columns with one `series` column, which is what a bar or pie needs for its categories. Without a legend, a range series is named by its label values.
- Use `$__rate_interval` for `rate()` and `increase()` windows (`rate(x[$__rate_interval])`): the step plus one scrape, and at least four scrapes. `$__interval`, `$__interval_ms`, `$__range`, `$__range_s` and `$__range_ms` work too. These are Grafana's variables with the same meanings, so a query pasted from a Grafana panel runs unchanged. They follow the connection's `scrapeInterval`, how often the server scrapes its targets (default `15s`); set it to the server's own (`scrapeInterval: 30s`). The step is never shorter than it.
- Values are point-in-time: a stat shows the latest, never a total over the range. Use `increase(x[1h])` for "how many in the last hour".
- No series is no data, never zero. `NaN` and `±Inf` are left out (a gap).
- A query keeps at most 1,000 series (rows, for an instant query): past that, the first 1,000 by metric name and labels, and the caption ends `(truncated)`. Aggregate (`sum by (...)`, `topk()`) to stay under it.
- `${param}` works in `promql` and `legend`, like any query.

## Parameter choices

A `type: query` parameter lists its choices with an instant query. `group by (label) (...)` returns one row per value, with that label as a text column:

```yaml
name: cluster
parameters:
  - name: cluster
    type: query
    query:
      connection: prom
      kind: instant
      promql: group by (cluster) (kube_node_info)
  - name: node
    type: query
    value-column: node
    label-column: internal_ip
    query:
      connection: prom
      kind: instant
      promql: group by (node, internal_ip) (kube_node_info{cluster="${cluster}"})
connections:
  prom:
    type: prometheus
    url: https://<workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
panes:
  - title: CPU on ${node} (cores)
    type: line
    query:
      connection: prom
      kind: range
      promql: sum by (pod) (rate(container_cpu_usage_seconds_total{cluster="${cluster}",node="${node}",container!=""}[$__rate_interval]))
      legend: "{{pod}}"
```

- With `multi: true`, use the parameter in a regex matcher, `namespace=~"${ns}"`: it writes `web|api`, escaping `.` `(` `)`. `all: true` with `all-value: .*` makes All match every namespace without listing them in the query.
- The values are the first text column and the labels the second, but an instant query's label columns are sorted by name, so with two labels name them: `value-column` and `label-column` (keys of the parameter, not its `query`). Don't add a `legend`: it replaces the label columns with one `series` column.
- An `instance` (`node1:9100`) is a value as it is: `group by (instance) (up{job="node"})` lists them, matched with `instance="${instance}"`.
- Narrow a list by an earlier parameter in the selector (`{cluster="${cluster}"}`); it's fetched again when that one changes. Without a `default`, the first listed value is used.

## Messages

| `check` says | What to do |
|---|---|
| `PromQL error: …` | Fix the expression; the message has Prometheus's position (`1:5`) |
| `no data: the queries returned no rows` | The selector matched nothing: check the metric and label names, or try a longer `-range` |
| `a range query returned a vector` / `an instant query returned a range of samples` | Change `kind`, or wrap the selector in `rate()` |
| `not signed in to Azure: run az login` | The user signs in |
| `no read access to …: it needs the Monitoring Data Reader role` | The user needs the role on the Azure Monitor workspace; don't change the file |
| `not found: … has no Prometheus query API` | The `url` is wrong; remove any `/api/v1` and check the host |
| `… needs a sign-in: set auth on the connection` | The server wants a sign-in: for Azure Monitor managed Prometheus, add `auth:` with `type: azure` under it |
| `refresh delayed: … is busy` | The server is throttling; wait, and don't change the file |

Azure Monitor managed Prometheus collects the usual Kubernetes metrics: `up`, `kube_pod_info`, `kube_pod_status_phase`, `kube_node_status_condition`, `kube_pod_container_status_restarts_total`, `container_cpu_usage_seconds_total`, `container_memory_working_set_bytes`. Its series carry a `cluster` label.
