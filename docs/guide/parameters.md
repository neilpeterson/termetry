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

Every connection can list choices. Return the values first, then a label if you want one:

| Connection | A list |
|---|---|
| Azure | `kind: subscriptions`, `resource-groups` or `resource-types` (see [Azure](connections/azure.md#lists)), or a `logs` query that ends in `\| distinct Computer` |
| Prometheus | `kind: instant` with `group by (namespace) (...)`; with two labels, name them with `value-column` and `label-column` |
| SQL Server | `SELECT Name FROM Teams ORDER BY Name`, or `SELECT CONVERT(varchar(20), TeamId) AS id, Name` for IDs labeled with names (a number column isn't text). Quote the value where you use it: `WHERE team = '${team}'` |
| Data Explorer | A query that ends in `\| distinct Service` |
| GitHub | `kind: prs` with `value-column: author`, or `kind: runs` with `value-column: branch` |

Without a `default`, a `query` parameter opens with its first listed value. `termetry check` lists each one before the panes (`ok  ${ns}  param  12 choices`), and `check` and `export` use that first value too.

## Pick several, or All

Add `multi: true` to pick several values, and `all: true` for an `All` choice. Either works without the other, on a `choice` or a `query` parameter.

```yaml
name: namespaces
range: 1h
parameters:
  - name: ns
    type: query
    multi: true
    all: true
    query:
      connection: prom
      kind: instant
      promql: group by (namespace) (kube_namespace_status_phase)
connections:
  prom:
    type: prometheus
    url: https://<workspace>.<region>.prometheus.monitor.azure.com
    auth:
      type: azure
panes:
  - title: CPU by namespace (cores)
    type: line
    query:
      connection: prom
      kind: range
      promql: sum by (namespace) (rate(container_cpu_usage_seconds_total{namespace=~"${ns}",container!=""}[5m]))
      legend: "{{namespace}}"
```

`${ns}` writes the values the way the query's language takes several, and you write the operator around it:

| Connection | `${ns}` with two values | Use it as |
|---|---|---|
| Prometheus | `web\|api` (`.`, `(` and `)` escaped) | `namespace=~"${ns}"` |
| Azure `logs` and `resource-graph`, Data Explorer | `'web','api'` | `where Namespace in (${ns})` |
| SQL Server | `'web','api'` | `WHERE team IN (${ns})` |

Other connections need a format. Add one to any reference, `${ns:<format>}`, to override the connection's:

| Format | Two values |
|---|---|
| `csv` | `web,api` |
| `pipe` | `web\|api` |
| `regex` | `web\|api`, with `.`, `(` and `)` escaped for a quoted string |
| `quoted` | `'web','api'` |
| `doublequoted` | `"web","api"` |
| `raw` | the connection's own |

A list element that is exactly `"${sub}"` becomes one element per value, so `subscriptions: ["${sub}"]` covers every subscription you pick.

`All` is every listed value (every choice, for a `choice`). For a long list, `all-value` is shorter: `all-value: .*` makes `namespace=~"${ns}"` match every namespace. It's written as is.

The `default` can be a list (`default: [web, api]`) or `All`. Without one, a `multi` parameter opens with its first listed value, and an `all` one with `All`. Pane titles show `web, api` or `All`.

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

Each parameter and its value show in a row under the header (`env: prod   region: eastus2`), with a listed value's label when it has one (a subscription's name, not its ID). Several values show the first and a count (`ns: web, +2`). A list that failed puts a red `!` after its value. When the row doesn't fit, long values are shortened with `…`, then the last parameters are counted (`+2`).

Press `p` (the header shows `p parameters`) to open the parameters, or click one in the row to open its choices; click `+2` for the ones left off. `enter` opens a parameter's choices, type to filter, `enter` picks one and `esc` backs out. The panes that use it reload. For a `multi` parameter, `space` ticks or unticks the choice under the cursor and `enter` applies them all; `All`, at the top, clears the others. With nothing ticked, `enter` picks `All`, or says `pick at least one` when there's no `All`.

To open with a value, use `-param`, once for each:

```bash
termetry web-app -param env=staging
```

For several values, separate them with commas (`-param ns=web,api`); `-param ns=All` picks All.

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
| `default` | The value it opens with. Required for a `text`. A `choice` without one opens with its first choice, and a `query` with its first listed value. A `multi` parameter can give a list, and an `all` one `All`, which is also its default without one. |
| `multi` | `true` lets a `choice` or `query` parameter hold several values. |
| `all` | `true` adds an `All` choice: every listed value. |
| `all-value` | What `All` writes instead of every value, as is (`.*`). Needs `all: true`. |
| `label` | The name to show. |

## Rules

- `${name}` works in queries, connection settings and pane titles. In a pane query's `connection`, it must be a `choice`; a `query` parameter's list can take its `connection` from any parameter above it.
- A parameter can use the ones above it, as `rg` uses `${sub}`, but not the ones below.
- Values can have letters, digits, `.`, `_`, `(`, `)` and `-`, single spaces between words (`SC Platform`), and `:` or `/` between names (`node1:9100`, `cli/cli`, `Microsoft.Web/sites`), up to 90 characters. Put a value that can have a space in quotes in the query (`WHERE team = '${team}'`); `termetry check` warns when it isn't. This keeps a value from ever [becoming part of a query](how-it-works/security.md#parameter-values). A listed value that breaks the rule isn't offered.
- Each of several values follows the same rules, and termetry adds the separators and quotes, so a value can never add its own. A value with a space is fine in a format that quotes it (`in (${ns})` in KQL and SQL).
- A `multi` parameter can't pick a connection, and a connection without a format for several values (GitHub, Azure `metrics`) needs one: `termetry check` says so.
- Write `$${` for a literal `${`.
- If a list can't be read, the parameter shows `!`. It keeps its default, and you can type a value.
- Lists are cached: the last list shows at once while a fresh one loads.
- Until a parameter has a value, the panes that use it say why: `listing ns…`, `ns couldn't be listed (press p)`, `no choices for ns`, or `choose ns first (press p)` (it's still at a `<placeholder>` default). `termetry check` says which `-param` to pass.
- A list that uses a parameter still at a `<placeholder>` waits, and says `choose <parameter> first`.
- When you change a parameter, the lists that use it are fetched again. A value you picked that the new list doesn't have moves to its first choice. Of several, the ones the new list lacks are dropped, and with none left it moves to `All` or the first choice. A value from the file or `-param` stays.
- In a list, `pgup` and `pgdn` move a page, and `home` and `end` go to the first and last choice.
