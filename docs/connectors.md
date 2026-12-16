# Writing a connector

A connector is a kind of data source compiled into termetry: `azure`, `github`, `sqlserver`, `prometheus` and `adx` (Azure Data Explorer) today. `internal/connect/azure` is the reference for an SDK-based connector, `internal/connect/prometheus` for one that makes plain HTTP calls and signs in through the shared `auth:` layer. A connection is a named, configured instance of a connector, declared in a dashboard's `connections:` or in settings.yaml. This guide is the contract a connector meets. It is derived from docs/spec.md (Widgets and data connections: the connector contract), which stays the source of truth.

The idea: connectors and widgets never know about each other. A connector turns a query into **frames**, and any widget that accepts those frames can draw them.

## Frames

A frame is a set of named, typed fields (columns) of equal length. Field types are `time` (`time.Time`), `number` (`float64`), `string` and `bool`; a missing value is `nil`. A field can carry labels (a split: `{"region": "eastus"}`) and a `Config` (the source's unit, and how values were aggregated).

Every frame **declares its kind** in `Meta.Type`. termetry never guesses a shape from the columns.

| Kind | Shape | `Meta.Grain` |
|---|---|---|
| `frame.Series` | Wide: one time field of ascending, unique bucket starts (UTC), then one number field per series, the split in that field's labels | required |
| `frame.SeriesLong` | Rows: a time field, number fields (the values) and string fields (the split); termetry pivots it into a series before charting | required |
| `frame.Table` | Rows with any fields | none |

Which widgets read which:

| Widget | `series` | `series-long` | `table` |
|---|---|---|---|
| `line`, `heatmap` | yes | yes | no: the pane says why it isn't a time series |
| `stat`, `bar`, `pie`, `table` | yes | yes | yes |

You return frames as the query made them; termetry prepares them per widget. `line`, `stat`, `bar` and `pie` get a `series-long` frame pivoted into a series; `heatmap` and `table` read its rows.

Pick the kind from what the query asked for, not from what came back: a query that bins by the grain is a series even when it returns no rows.

Other `Meta` fields: `Fetched` (when the data was read; required), `Grain` (a series' bucket size, the one the source actually used: at least the window's), `Capped` (the cap the query hit, 0 for none), `CappedOf` (what `Capped` counts, plural, when it isn't the frame's rows: a source that reads records and makes rows from them, such as events or items, names them, so `termetry check` warns in the right terms) and `From`.

`Meta.From` is for a source that returns newest records first and stops at a cap (#352). When a capped read didn't reach back to the window's start, the buckets before its oldest record weren't read, not empty. Set `From` to the start of the first whole bucket you read (the oldest record's bucket, plus one grain), drop records before it, and termetry's pivot starts the chart's grid there instead of drawing the unread time as 0. Leave it zero when the read wasn't capped or reached the window's start. The azure `activity-log` count does this (`internal/connect/azure/activity.go`).

A field's `Config.Aggregation` (`sum`, `avg`, `min`, `max`, `count`) is how each value was made, separate from the kind: widgets total sums and counts over a range and show the last value of the others, a field with no aggregation included. Every widget applies this one rule (`widgets.Totals`, #265). The connector sets it: the core reads nothing from a field's name, and a field without one is `last` (#268). A connector whose query language names columns as KQL does can call `connect.AggregationsFromNames` (azure logs and sqlserver do: `count_`, `sum_*`, `avg_*`, `min_*`, `max_*`, `percentile*`). `Config.Unit` is the unit as the source reports it, from termetry's list (`count`, `ms`, `seconds`, `percent`, `bytes`, `bytes/s`, `count/s`, `ratio`).

A connector that keeps files of its own in the cache folder (azure: `regions.json`) implements `connect.CacheFiler`, and `termetry cache clear` removes them (#268). A parameter lists its choices with an ordinary query on a connection (#241): the connector needs no lookup of its own. The listing is an ordinary `Query` call, for the window on screen, cached like a pane's. `connect.Choices` reads the frames' first `frame.String` field as the values and a second as their labels, skipping empty values and repeats; a parameter's `value-column` and `label-column` pick fields by `Name` instead, so keep field names stable (a label or column name, never a generated one). So a connector fills a parameter by returning, for some query, a frame with a string field: give IDs and names as strings, not numbers, and return rows in the order to list them. Values that fail the value rule are dropped by the core.

## The time window

`Query(ctx, q, w)` gets a `data.Window`: `Start` and `End` (UTC, end exclusive, truncated to the minute) and `Grain` (always set, for tables too).

- **Query languages** get the window as variables named `_start`, `_end` and `_grain`, defined through the language's own mechanism and never spliced into the query text as strings:
  - KQL: `let _start = datetime(…); let _end = datetime(…); let _grain = 5m;` in front of the query (`kql.Windowed` in `internal/connect/kql`, which the azure and adx connectors share).
  - SQL: parameters `@_start`, `@_end` (UTC `datetime2`) and `@_grain` (whole seconds).
- **APIs without a query language** (Azure metrics, GitHub) take the window as request arguments (GitHub: `created:<start>..<end>`).
- If the source can limit a query to the window itself, do it, so users don't need a time filter. If it can't, your user guide says to filter on `_start` and `_end`.
- Dashboard parameters (`${name}`) are resolved before your connector sees the query. They are not the window.

Series frames: times are bucket starts in UTC. A missing bucket may be absent or `nil`; termetry fills it (0 for sums and counts, the last value carried forward otherwise).

A source that answers with records (issues, runs, Activity Log operations) rather than numbers builds its frames from them with the helpers in `internal/connect/items.go`, as the github and azure `activity-log` kinds do:

- `connect.Table(cols, names, items)` is a table of the columns a query chose, in its order: each `connect.Col(name, type, get)` reads one value from a record, and `connect.ColumnNames(cols)` lists their names in order.
- `connect.Count[T]{At, Split, Values, FoldCase}.Frame(items, w)` counts records per bucket of the window's grain as a `series-long` frame (time, the split if any, `count`, with unit and aggregation `count`). A record counts under each of its split values; `FoldCase` merges values that differ only in case.

The demo builds its made-up records into frames with the same calls, so real and demo frames can't drift.

## No data and errors

- **No data** is a frame of the right kind with no rows. The pane says `no data for this range`.
- A query succeeds or fails as a whole.
- **Sign-in:** termetry never signs in. An error that means the user must sign in has a `SignInCommand() string` method (for example `az login` or `gh auth login`), and its message names that command; `connecttest.SignInCommand` reads it.
- **Error detail:** keep the message short (panes show it). When the source explains a failure at more length (where a query failed to parse), the error implements `connect.Explained` (`ErrorDetail() string`); `termetry check` and the query editor add it after the message.
- **Throttling:** an error that implements `data.Delayer` (`Delay() time.Duration`) makes the loader back off for that long.
- Any other error's message is shown in the pane as is: write it for the user.
- Honor `ctx`: return when it's cancelled or past its deadline.

## The interfaces

```go
type Connector interface {
    Type() string                          // the connection's type: "azure"
    ConfigSchema() json.RawMessage         // the connection's settings
    QuerySchema() json.RawMessage          // one query's fields
    CheckConfig(cfg json.RawMessage) error // when a file loads
    CheckQuery(fields json.RawMessage) error
    Open(name string, cfg json.RawMessage, env Env) (Connection, error)
}
type Connection interface {
    Name() string
    Query(ctx context.Context, q Query, w data.Window) ([]frame.Frame, error)
}
```

Optional, found by type assertion on the connection: `Describer` (see below), `Keyer` (a hash of the resolved settings, part of the cache key: cover every setting that changes results, never a secret), `Incremental` (which queries a live refresh may fetch only the newest buckets of, spliced onto the cache: answer true only when each bucket's value depends on that bucket's rows alone) and `Batcher` (`QueryMany`: answer several queries in one call, a result per query in order; the loader calls it once per group of a round's due queries on the connection with the same window) and `Reacher` (`Reach`: the hosts the connection contacts and how it signs in, from its settings; `termetry check` lists them so a shared file says where it sends requests, #365. Every connector implements it: a test in internal/catalog checks).

Optional on the `Connector`: `ConnectionQueryChecker` (`CheckQueryOn`: a query check that also reads the settings of the connection it runs on; validation calls it in place of `CheckQuery`), `CacheFiler` (see Frames), `Demoer` (see The demo) and `ValueFormatter` (`ValueFormat(kind)`: how `${name}` of a multi parameter is written into a query of that kind, one of `csv`, `pipe`, `regex`, `quoted` and `doublequoted`, or `""` when it can't take several; #249). Give a default only where the query language has a natural list: a regex alternation for a label matcher, a quoted list for `in (...)`. Without one, authors write `${name:<format>}`.

`Describe(q)` returns a `connect.Description`, so panes never read your query keys:

- `Name`: a short name for the pane's title (azure: the resource's name).
- `Caption`: what the query reads, for the bottom border (azure: `Requests (sum) by Code`).
- `From`: the service, for `loading 4h from …` (azure: `Azure Monitor`, `Log Analytics`).
- `Empty`: what to say when the query returns no rows ("" for a plain one).
- `Snapshot`: the result doesn't depend on the window, because the query reads what exists now (an inventory: azure `resource-graph`). termetry then fetches no previous window for it, so a pane that compares with one (`stat`'s delta) shows no delta (#350). Set it only for such queries; a pane is a snapshot when all its queries are.

A connection without `Describer` gets the query's kind as its caption and the connection's name as `From`.

## The demo

`termetry demo`, `termetry export -demo`, a file's `demo` connection and the docs' pictures read made-up data instead of a source. A connector supports them by implementing `connect.Demoer` on its `Connector` (no connection is opened, and there are no settings):

```go
type Demoer interface {
    Connector
    Demo(q Query, w data.Window, s DemoState) ([]frame.Frame, error)
    DemoDescribe(q Query) Description
}
type DemoState struct {
    Now      time.Time // stamps frames (Meta.Fetched); values never depend on it
    Incident time.Time // when the demo's made-up incident starts; zero for none
}
```

- `Demo` answers a query with frames of the kinds and columns the real connection returns for it. Build them with the connection's own frame code (made-up items through github's, made-up events through azure's `activity-log`), so demo frames can't drift from real ones.
- Every value is a function of the query and the window's buckets (`internal/connect/noise`), never of the clock or a random seed, so refreshes, zooms, the previous window and tests see the same numbers. `s.Now` only stamps `Meta.Fetched`.
- `DemoDescribe` is the description the connection would give, with no settings to name it from and no `<placeholder>` brackets. Leave `From` empty: the demo connection sets it.
- A connector with no demo data yet returns an error from `Demo` that says so (sqlserver: `the demo doesn't run SQL queries`).
- Keep the demo code in your package and unexported (`demo.go`, `demo_*.go`): nothing outside your package calls it.

The demo connection (`internal/connect/demo`) imports no connector. `internal/catalog` hands it the Demoers in `Connectors()` order; it sends each query to the first whose `CheckQuery` accepts it, and to the first (azure) when none does. Kinds are unique across connectors, so the order only decides that fallback.

`type` and `cache` (#225: `cache: false` keeps a connection's results off disk) are termetry's own keys: neither is in the `cfg` your connector gets, and the dashboard schema adds both, so don't declare or check them.

## What every connector promises

- **Read-only.** A dashboard never changes what it reads. An HTTP connector declares its allowlist, a `guard.List` of the methods, hosts and paths its queries need (GET where it can; a POST only for an endpoint that can't write), and builds its client on it: `List.Transport(next)` for a plain `http.Client`, `List.Policy()` for an Azure SDK pipeline. The guard refuses everything else before it's sent and writes the audit log. Add the token below the guard, so a refused request never asks for one. A connector that doesn't speak HTTP checks each query before sending it (`sqlserver`: `Check`, a single `SELECT`), writes every query, allowed or refused, with `guard.AuditQuery`, and its guide says the database's permissions are the guarantee and recommends a read-only role. See `internal/connect/sqlserver`.
- **Sign in through the shared layer.** An HTTP connector whose source can sit behind different sign-ins (any cloud, or on-premises) takes an `auth:` setting and uses `internal/connect/auth`: `auth.Parse` in `CheckConfig`, `Config.Open(auth.Options{…})` in `Open`, and `auth.Transport(list, signer, network)` as its client's transport, which puts the guard in front of the credentials. Put `auth.Schema()` under `auth` in your `ConfigSchema`, and on a 401 call the signer's `Refused()` and return its error when it has one. A new sign-in method is added there once, for every connector. A plain-HTTP source on this machine (a port-forward) sets `Loopback` on its `guard.List`.
- **No credentials.** Sign-in belongs to another tool (the Azure CLI, `gh`, the OS credential store). Never ask for, store, cache or log a secret.
- **Safe to call concurrently.** `Query` runs from several goroutines at once.
- **Stable frames.** Field names are unique within a frame (labels tell series of the same name apart), and their order is stable from one fetch to the next.

## Checks

- `frame.Check` holds the frame rules. termetry runs it on every frame a connection returns; a bad frame shows as `the <connection> connection returned data termetry can't read: <reason>` instead of being drawn wrong.
- `internal/connect/connecttest` runs your queries and checks their frames against the contract: kinds, the window, the grain, and concurrent calls. Every connector has a conformance test that calls `connecttest.Run` over its query kinds, including an empty result, and `connecttest.Error` on a sign-in failure. See `internal/connect/azure/conformance_test.go`.
- An HTTP connector also runs `connecttest.Guard` on its own client: its read URLs pass as GET, the same URLs with PUT, PATCH, DELETE and POST and its blocked URLs are refused before they reach the network, and every request is audited. See `TestGuard` in `internal/connect/github`. A connector whose reads are POSTs to an endpoint that can't write uses `connecttest.GuardMethod` with `POST` (see `internal/connect/adx`).

## Adding a connector

1. A spec decision for its query kinds, settings and messages (docs/spec.md), and an issue.
2. A package under `internal/connect/<name>` with the `Connector` and `Connection`.
3. One line in `catalog.Connectors()`.
4. `connect.Demoer` on the connector (see The demo), so `termetry demo`, pictures and tests work without the source. Nothing in the demo connection changes.
5. A conformance test with `connecttest`.
6. The user guide for its settings and queries (a page in docs/guide/connections/, listed in that folder's README.md and in site/data/nav.yaml).
