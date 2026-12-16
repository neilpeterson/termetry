# Prometheus

Query any server that speaks the Prometheus HTTP API with PromQL: Prometheus itself, Azure Monitor managed Prometheus, Thanos, Mimir and others. Declare a connection with the server's address:

```yaml
name: cluster
connections:
  cluster:
    type: prometheus
    url: https://<workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
panes:
  - title: running pods
    type: stat
    query:
      connection: cluster
      kind: instant
      promql: sum(kube_pod_status_phase{phase="Running"})
  - title: CPU by namespace (cores)
    type: line
    query:
      connection: cluster
      kind: range
      promql: sum by (namespace) (rate(container_cpu_usage_seconds_total{container!=""}[$__rate_interval]))
      legend: "{{namespace}}"
  - title: memory by pod
    type: table
    fields:
      defaults:
        unit: bytes
    query:
      connection: cluster
      kind: instant
      promql: topk(10, sum by (namespace, pod) (container_memory_working_set_bytes{container!=""}))
```

| Setting | Meaning |
|---|---|
| `url` | The server's root, where `/api/v1/query` is found. Use `https://`. Plain `http://` works only for this machine, such as a `kubectl port-forward` to `http://localhost:9090`. |
| `auth` | How to sign in. Leave it out when the server needs no sign-in. |
| `scrapeInterval` | How often the server scrapes its targets: `15s` unless you set it, at least `1s`. Set it to the server's own interval. It sets the smallest step and `$__rate_interval` (see Queries). |

## Signing in

`auth:` holds a `type`, the sign-in method:

| `type` | For | You need |
|---|---|---|
| `none` (the default) | A server on your own network, or a port-forward | Nothing |
| `azure` | Azure Monitor managed Prometheus, at `*.prometheus.monitor.azure.com` only | `az login`, and the Monitoring Data Reader role on the Azure Monitor workspace |

Find a workspace's address in the Azure portal, on the Azure Monitor workspace's Overview page (Query endpoint), or with:

```bash
az resource show --resource-group <resource-group> --name <workspace> --resource-type Microsoft.Monitor/accounts --query properties.metrics.prometheusQueryEndpoint --output tsv
```

Other clouds and on-premises sign-ins are on the way: Kubernetes, AWS, Google, passwords and tokens, certificates and OAuth.

## Queries

| Key | Meaning |
|---|---|
| `kind` | `range`: a time series over the dashboard's range, for line, heatmap and stat panes. `instant`: one row per series at the end of the range, for table, bar, pie and stat panes. |
| `promql` | The PromQL expression. |
| `legend` | Names each series from its labels: each `{{label}}` becomes that label's value, as in `"{{namespace}}/{{pod}}"`. Quote it, since YAML reads `{` as the start of a list. |

**Range queries** are evaluated once per point of the chart: every minute over 1h, every 5 minutes over 4h, and so on, and never more often than the scrape interval. With no `legend`, a series is named by its labels.

**Grafana's variables** work as they do in Grafana, so a query copied from a Grafana panel runs unchanged:

| Variable | Value |
|---|---|
| `$__rate_interval` | The window for `rate()` and `increase()`: the step plus one scrape, and at least four scrapes. Use it in place of a fixed `[5m]`. |
| `$__interval`, `$__interval_ms` | The step between points (`1m`), or in milliseconds. |
| `$__range`, `$__range_s`, `$__range_ms` | The dashboard's range (`3600s`), in seconds, or in milliseconds. |

```yaml
promql: sum by (namespace) (rate(container_cpu_usage_seconds_total[$__rate_interval]))
```

They are computed from the connection's scrape interval, `15s` unless you set `scrapeInterval` to the server's own:

```yaml
connections:
  cluster:
    type: prometheus
    url: https://prometheus.example.com
    scrapeInterval: 30s
```

**Instant queries** become a table: a column for each label, then `value`. With a `legend`, the labels are replaced by one `series` column.

A query that matches no series shows no data, never zero. A value that isn't a number, such as `NaN`, is left out.

A query shows at most 1,000 series (rows, for an instant query). When it returns more, the first 1,000 sorted by metric name and labels are kept and the caption ends `(truncated)`. Aggregate with `sum by (...)` or `topk()` to stay under it.
