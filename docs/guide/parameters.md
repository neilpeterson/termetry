# Parameters

Parameters let one dashboard serve several environments. You pick a value while it's open, and termetry puts it wherever the file says `${name}`.

```yaml
name: web app
parameters:
  - name: env
    type: choice
    label: environment
    choices:
      - prod
      - staging
  - name: sub
    type: query
    default: <subscription-id>
    query:
      connection: azure
      kind: subscriptions
  - name: rg
    type: query
    default: rg-web-${env}
    query:
      connection: azure
      kind: resource-groups
      subscription: ${sub}
connections:
  azure:
    type: azure
panes:
  - title: ${env} requests
    type: line
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/${sub}/resourceGroups/${rg}/providers/Microsoft.Web/sites/web-${env}
      metric: Requests
  - title: ${env} failures
    type: table
    query:
      connection: azure
      kind: logs
      resource: /subscriptions/${sub}/resourceGroups/${rg}/providers/Microsoft.Insights/components/app-${env}
      kql: |
        AppRequests
        | where Success == false and AppRoleName == "web-${env}"
        | project TimeGenerated, Name, ResultCode, DurationMs
```

## List choices with a query

A `query` parameter gets its choices by running a query, on any connection, the way a pane does. The first text column of the answer is the list. A second text column, if there is one, is shown next to each value, as a subscription's name is. To use other columns, name them with `value-column` and `label-column`. Prometheus sorts a query's labels by name, so `group by (node, internal_ip)` would list the IPs; `value-column: node` and `label-column: internal_ip` list the nodes, each with its IP.

A parameter can use the ones above it, and its list is fetched again when you change them. This Kubernetes dashboard picks a cluster, then one of that cluster's namespaces:

```yaml
name: cluster and namespace
range: 1h
parameters:
  - name: cluster
    type: query
    default: <cluster>
    query:
      connection: prom
      kind: instant
      promql: group by (cluster) (kube_node_info)
  - name: ns
    type: query
    default: kube-system
    query:
      connection: prom
      kind: instant
      promql: group by (namespace) (kube_namespace_status_phase{cluster="${cluster}"})
connections:
  prom:
    type: prometheus
    url: https://<workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
panes:
  - title: CPU by pod in ${ns} (cores)
    type: line
    query:
      connection: prom
      kind: range
      promql: sum by (pod) (rate(container_cpu_usage_seconds_total{cluster="${cluster}",namespace="${ns}",container!=""}[5m]))
      legend: "{{pod}}"
```

Azure lists subscriptions, resource groups and resource types with the `subscriptions`, `resource-groups` and `resource-types` query kinds (see [Azure](connections/azure.md#lists)). A SQL query such as `SELECT name FROM sys.databases` or a log query that ends in `distinct` works too.

## Switch connections

When each environment has its own workspace or server, give each a connection and let a parameter pick:

```yaml
name: environments
parameters:
  - name: env
    type: choice
    choices:
      - prod
      - preprod
connections:
  prod:
    type: azure
    workspace: <prod-workspace-id>
  preprod:
    type: azure
    workspace: <preprod-workspace-id>
panes:
  - title: slowest operations in ${env}
    type: table
    width: full
    query:
      connection: ${env}
      kind: logs
      kql: |
        AppRequests
        | summarize requests = count(), p95_ms = percentile(DurationMs, 95) by OperationName
        | sort by p95_ms desc
```

The parameter must be a `choice`. termetry checks when it opens the file that every choice names a connection, and that the query works with it.

## Use them

Each parameter and its value show in a row under the header (`env: prod   region: eastus2`); a list that failed puts a red `!` after its value. Press `p`, or click a parameter in that row, to pick values. The panes that use them reload.

To open with a value, use `-param`, once for each:

```bash
termetry web-app -param env=staging
```

Your picks last until you quit. The file never changes.

## Parameter keys

| Key | Meaning |
|---|---|
| `name` | Used as `${name}`. Letters, digits and `_`. Required. |
| `type` | `choice` (a list you write), `text` (anything you type), or `query` (listed by a query). Required. |
| `choices` | A `choice`'s values. The first is the default. |
| `query` | A `query`'s query: `connection`, `kind` and the connection's own keys, as in a pane. Required for a `query`. |
| `value-column` | A `query`'s column of values, by name, when it isn't the first text column. |
| `label-column` | A `query`'s column of labels, by name, when it isn't the second text column. |
| `default` | The value it opens with. Required for a `text`. A `choice` without one opens with its first choice, and a `query` with its first listed value. |
| `label` | The name to show. |

## Rules

- `${name}` works in queries, connection settings and pane titles. In a query's `connection`, it must be a `choice`.
- A parameter can use the ones above it, as `rg` uses `${sub}`, but not the ones below.
- Values can have letters, digits, `.`, `_`, `(`, `)` and `-`, single spaces between words (`SC Platform`), and `/` between names (`cli/cli`, `Microsoft.Web/sites`), up to 90 characters. Put a value that can have a space in quotes in the query (`WHERE team = '${team}'`); `termetry check` warns when it isn't. This keeps a value from ever [becoming part of a query](how-it-works/security.md#parameter-values). A listed value that breaks the rule isn't offered.
- Write `$${` for a literal `${`.
- If a list can't be read, the parameter shows `!`. It keeps its default, and you can type a value.
- Lists are cached: the last list shows at once while a fresh one loads.
- Until a parameter has a value, the panes that use it say why: `listing ns…`, `ns couldn't be listed`, `no choices for ns`, or `choose ns first`.
- Until a value it uses is filled in (a `<placeholder>` default), a list says which parameter to choose first.
- A pane that uses a parameter still at its `<placeholder>` default says `choose <parameter> first (press p)`, and `termetry check` says which `-param` to pass.
- When you change a parameter, the lists that use it are fetched again. A value you picked that the new list doesn't have moves to its first choice. A value from the file or `-param` stays.
- In a list, `pgup` and `pgdn` move a page, and `home` and `end` go to the first and last choice.
