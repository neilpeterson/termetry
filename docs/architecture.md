# termetry architecture

How the product is split into packages, the interfaces between them, and the rules that let several agents build in parallel without colliding. [spec.md](spec.md) says *what* termetry does; this says *where* each piece lives. Work is tracked as GitHub issues; [workflow.md](workflow.md) says how they're run in parallel along these boundaries.

Change it when a boundary turns out wrong, in the same change that moves the code.

## Principles

- **One module** at the repo root: `github.com/neilpeterson/termetry`, Go 1.27.
- **Dependencies point one way** (see the diagram). Rendering knows nothing about Azure; data knows nothing about drawing; only `app` sees everything.
- **Every request goes through the read-only guard.** No package builds an Azure client outside `internal/azure`, and an HTTP connector builds its client only on its own allowlist (`guard.List.Transport`); `connecttest.Guard` checks it.
- **The UI never blocks.** Fetches and rasterizing run in goroutines and come back to Bubble Tea as messages. `View` only draws from state (see App below).
- **The core knows nothing about Azure** (#44). Frames, connections, widgets, data, rendering, layout, the app, config, history and themes never import `internal/azure`; only the Azure connector (`internal/connect/azure`) and `cmd/termetry` wiring do. A test checks the import graph. This is the path to the long-term product, Grafana in the terminal for any source (spec, Direction); new core code must not add Azure assumptions.
- **Each task owns folders.** Two tasks never edit the same file; shared types live in packages owned by the foundation task and change only through a small, reviewed edit.

## Packages

```
cmd/termetry/                 CLI: open, demo, list, validate, new, check, export, edit, skills, audit, cache, settings; flags; wiring
internal/config/            dashboard schema (Go types), YAML load, lookup paths, validation
internal/config/version.go  the file format's version and the migration chain
internal/config/watch.go    hot reload (file watching)
internal/history/           saved versions of a dashboard: undo, redo, history list
internal/guard/             read-only allowlists (List: rules per connector), the azcore policy and HTTP transport that apply them, audit log
internal/azure/             credential, the azure allowlist and guarded Azure clients (metrics and metrics:getBatch, logs, Resource Graph, the Activity Log, subscriptions, resource groups and resource types)
internal/frame/             Frame, Field, FieldConfig, Meta: the one data shape; the disk cache encoding
internal/connect/           Connector, Connection, Query, Source, the optional interfaces (see Widgets and data connections), the Table and Count helpers for record sources, Choices (a parameter's listing read from frames, #241), Fake for tests
internal/connect/connecttest/ the conformance test every connector runs, and the guard check every HTTP connector runs (docs/connectors.md)
internal/connect/azure/     the azure connector: metrics, logs, resource-graph and activity-log queries, the subscriptions, resource-groups and resource-types list kinds; its demo data (demo*.go: metrics shaped by name, a toy KQL reader for logs and resource-graph, activity-log operations)
internal/connect/github/    the github connector (#96): issues, PRs and Actions runs over the REST API, token from gh auth token, its own allowlist; its demo data (made-up items)
internal/connect/sqlserver/ the sqlserver connector: read-only SQL on Azure SQL, signed in with Entra ID; no demo data yet
internal/connect/prometheus/ the prometheus connector (#217): PromQL range and instant queries; its demo data (a made-up Kubernetes cluster)
internal/connect/adx/       the adx connector (#97): KQL on Azure Data Explorer clusters and Fabric Eventhouses over /v2/rest/query
internal/connect/kql/       what KQL connectors share: the window's lets, row caps, _grain series, result tables as frames
internal/connect/auth/      a connection's auth: block (azure today), shared by HTTP connectors
internal/connect/noise/     the deterministic noise demo data is made from (seeds, smooth curves)
internal/connect/demo/      the demo connection (termetry demo) and the demo connection type (#336): routes each query to the connector that makes up its data (connect.Demoer, #358), the incident's start; imports no connector
internal/data/              windows and grains, fetch scheduling, backoff, memory + disk cache (of frames)
internal/prepare/           frames prepared for a widget (#109): series-long pivoted for widgets that want a series; later, pane-level transforms
internal/render/            canvas, colors, gradients, box, text, meter, number and time formatting
internal/render/chart/      line charts as text (blocks, braille lines); curves, axes, tags, hover overlay
internal/render/pixels/     Kitty graphics: detection, cell size, rasterizer, image compositor (panes' images, and Overlay for cards placed on the screen)
internal/infocard/          information cards drawn as images (#299): layout in logical units, then drawn at any scale; the welcome card and the help
internal/picture/           a drawn frame as a picture (#286): reads the frame's escapes into cells, writes SVG or PNG (Go Mono, shapes for blocks and box lines); the docs site and exports use it
internal/clipboard/         copy a PNG to the system clipboard through the OS's own tool, with fixed arguments (#286)
internal/theme/             named themes (gradients only; status colors and the palette are fixed)
internal/widgets/           Widget, Type, the capability interfaces, DrawContext, shared helpers (states, border, field settings)
internal/widgets/line/      the line chart widget (reads time-series frames, from one or more queries)
internal/widgets/table/     the table widget (reads one frame as rows)
internal/widgets/{stat,gauge,bar,pie,heatmap,text}/ the other widgets, one package each
internal/catalog/           the lists of widgets and connectors; validation and the file's JSON Schema built from them
internal/check/             termetry check (#167): runs each pane's queries through its connections and the widget's prepare and check, and reports what it would show; no cache, no UI
internal/handoff/           starts the user's own coding agent in a terminal split beside the dashboard (#337): installs the skill, writes the prompt; termetry has no agent of its own
internal/app/               Bubble Tea model: panes (sources, connections, data), layout, header, the parameter row and `p` fly-out with query parameters' listings (#241), keys, selection, full screen, scroll, zoom, help, the query editor (#181), export (#286), the demo's welcome card, the disco ball
examples/                   the one example dashboard (cluster.yaml), embedded for termetry new and termetry demo
schema/dashboard.schema.json
skills/                     the Agent Skill (#168): termetry/SKILL.md and references/, embedded by package skills for `termetry skills install`
skills/evals/               the skill's evals (#311): cases and a harness run on demand (go run ./skills/evals), never in go test
testdata/                   shared fixtures (dashboards, recorded Azure responses, golden frames)
site/                       the docs site: draws its pictures, runs Hugo (spec, component 17)
```

```
cmd/termetry ─► app ─► catalog ─► widgets/* ─► render/*, data, frame
              │         │           ▲
              │         │           └► theme
              │         └► connect/azure ─► azure ─► guard
              ├► config, history  (config validates through the catalog: callers pass catalog.Catalog{} to config.Parse, Load, Validate)
              └► data (fetch, cache) ◄─ connect (a source is a connection and a query)
```

## Interfaces

These are the contracts packages build against. Signatures are abbreviated; the Go code is authoritative.

### Config (`internal/config`)

```go
type Dashboard struct {
    Version     int    // the file format's version (see below)
    Name        string
    Range       string // "15m" | "1h" | "4h" | "1d" | "7d" | "30d"
    Theme       string
    Parameters  []Parameter           // in order (#39)
    Connections map[string]Connection // none is built in (#240)
    Panes       []Pane
}

type Connection struct {
    Type     string         // a connector's type
    Cache    *bool          // termetry's own: false keeps its results off disk (#225)
    Settings map[string]any // the rest of its keys, checked by the connector
}

type Pane struct {
    Title   string
    Type    string // a widget type: "line", "table", "stat"… (catalog.Types)
    Width   string // "" | "full"
    Height  int    // 0 = share the screen; else rows (≥ 16)
    Theme   string // overrides the dashboard
    Query   *Query // or Queries: one or the other
    Queries []Query
    Options map[string]any // the widget's own settings, decoded strictly by its widgets.Type
    Fields  *Fields        // field settings: defaults and overrides by exact field name
}

type Query struct {
    Connection string  // required (#240)
    Kind       string  // the connector's kind of query: metrics, logs
    Params     []Param // the connector's keys, in file order (YAML and JSON keep it)
}

type Fields struct {
    Defaults  FieldConfig
    Overrides []FieldOverride // {Match: <field name>, FieldConfig}
}
type FieldConfig struct {
    Unit, Display, Mapping string // display: auto|text|number|time|status|meter; mapping: http-status
    Decimals   *int               // 0–6; nil = automatic (0 is a real value)
    Min, Max   *float64           // a fixed scale; nil = automatic
    Thresholds *Thresholds        // {Good: low|high, Warn, Critical *float64}; an override replaces it whole
}

func Find(name string) (path string, err error)       // ./<name>.yaml, then the config folder
func Parse(data []byte, cat Catalog) (*Dashboard, error)  // upgrade the old format in memory, validate; nil cat panics
func Load(path string, cat Catalog) (*Dashboard, error)    // read the file, then Parse
func Validate(d *Dashboard, cat Catalog) []error            // schema, semantic and catalog checks (widget and connector)
func (d *Dashboard) Placeholder(p Pane) string         // the first <placeholder> in a pane's queries or connections
```

**Versions and migrations (#108).** `config.Version` is the file format's version. `Parse` reads the raw YAML into a node tree, works out the file's version (the `version:` key; with none, by its shape: 0 in the first format, 1 with a `style` key, 2 with a dropped theme, 3 with an implicit azure connection, else the current one), refuses a newer one, runs `migrations[v:]` (each rewrites the tree from version n to n+1) and only then decodes strictly, so the Go types only ever describe the current version. `Marshal` writes `version:` first. `len(migrations) == Version`, each migration has a `testdata/migrations/vN.yaml` fixture and its `.want.yaml`, and the schema's `$id` carries the version; tests keep these in step. `config` can't import the widgets and connectors (they import it), so every entry point that validates (`Parse`, `Load`, `Validate`, `LoadSettings`, `Watch`, and `history.Store`) takes the catalog as an argument (`catalog.Catalog{}`) and panics on nil: validation can't silently skip type, option and query checks (#356). The JSON Schema in `schema/` is generated by `internal/catalog` and a test keeps the file in step.

### Data (`internal/data`)

```go
type Window struct {
    Start, End time.Time
    Grain      time.Duration // charts; tables ignore it
    Key        string        // cache key: preset label or zoom id
    Live       bool          // preset ranges refresh; zooms don't
}

type Source interface {
    ID() string                                  // stable, for the cache
    Fetch(ctx context.Context, w Window) ([]frame.Frame, error)
}

type Delayer interface{ Delay() time.Duration } // a throttled source's error: back off this long

func PresetWindow(label string, now time.Time) Window  // fixed Azure-style grains
func ZoomWindow(start, end time.Time) Window           // finest grain with ≤ 240 points
```

`data` turns a `Source` and a `Window` into a `tea.Cmd`, serves the disk cache first (stale-while-revalidate) and keeps the last good result when a refresh fails. It knows nothing about where data comes from: a source is a connection and a query (`connect.Source`). A source error that implements `Delayer` (the azure connector's 429) makes the loader back off without asking again. The disk cache stores frames in `frame.Encode`'s versioned format; a file in any other format (from an older termetry) reads as a miss. An entry's file name starts with a hash of its connection (`Connected`), so the loader can keep an opted-out connection off disk (`SetMemoryOnly`, set by the app each time it builds a dashboard's panes) and delete its entries; `Prune` bounds the folder by age and size (#225).

### Azure and the guard (`internal/azure`, `internal/guard`)

```go
func NewCredential() (azcore.TokenCredential, error)         // Azure CLI credential
func ClientOptions(t policy.Transporter) policy.ClientOptions // always includes Allowlist.Policy()

type MetricsAPI   interface { List(ctx, resource string, q MetricQuery) (MetricResponse, error) }
type BatchAPI     interface { QueryBatch(ctx, b Batch) (map[string]BatchResult, error) } // metrics:getBatch
type LogsAPI      interface { QueryResource(…); QueryWorkspace(ctx, workspaceID, kql string, start, end time.Time) (LogResponse, error) }
type GraphAPI     interface { Resources(ctx, q GraphQuery) (GraphResponse, error) }        // Resource Graph
type ActivityAPI  interface { Events(ctx, q ActivityQuery) ([]Event, bool, error) }       // the Activity Log; true: more matched than q.Max
type DiscoveryAPI interface { Subscriptions(ctx) ([]Named, error); ResourceGroups(ctx, subscription string) ([]Named, error); ResourceTypes(ctx, subscription string) ([]Named, error) }
```

Only the azure connector (`internal/connect/azure`) and `cmd/termetry` use these; everything else reads through a connection.

`guard.List` is one connector's allowlist (spec component 16): rules of method, host and path, and paths denied even when a rule allows them. `List.Check` decides a request; `List.Policy()` applies it as an azcore per-call policy and `List.Transport(next)` as an `http.RoundTripper`. Both fail closed and write the audit log. The azure list is `azure.Allowlist`; every client in `internal/azure` is built with `ClientOptions()`, and a test walks the package and fails if any client is built without it. The github connector builds its `http.Client` on `github.Allowlist(host).Transport(...)`, with the token added below the guard.

### Rendering (`internal/render`, `chart`, `pixels`)

```go
type UI struct{ Bg, TipBg, Border, Grid, Cross RGB } // the background and the colors drawn near it
func NewUI(bg RGB) UI                           // the palette on a theme's background
type Canvas struct{ ...; UI UI }                // cells with rune, fg, bg, bold; String() → truecolor ANSI
func NewCanvas(w, h int, ui UI) *Canvas
func (c *Canvas) Box(r Rect, title, footer string) Rect
func (c *Canvas) Meter(x, y, w int, frac float64, g Gradient)

type Line struct { Key string; Vals []float64; Gradient Gradient; Fill bool }
func Draw(c *Canvas, gr Rect, lines []Line, sc Scale) (tops [][]int) // chart.Draw, the text path; tops feed the hover markers
```

Colors are values, never mutable package state (#359). The fixed colors (`Title`, `Text`, `Dim`, `Accent`, the status colors) are package values nobody writes. The background-relative ones are a `render.UI`, computed once per frame from the dashboard's theme and carried on the canvas: everything that draws reads `c.UI`, and a background rasterizer takes the value when its closure is built. So two dashboards on different backgrounds can draw at once in one process (a test does, under `-race`).

Charts draw as `pixels` when the terminal supports Kitty graphics, else as text with `chart.Draw` (#154). The pixels path reserves the graph area and returns an image request; the `pixels.Compositor`, owned by `app`, rasterizes in the background, then transmits and places images on the header row after each frame (see spec, Chart styles, for why).

### Widgets (`internal/widgets`)

See Widgets and data connections below for `Widget`, `Type` and the capability interfaces. `DrawContext` carries what the app knows and a widget needs to draw: the window (and the parent window for an instant zoom preview), theme, the pixels compositor, selection, hover and drag, plus `Desc` (what the pane's connection says about each query: a short name for the title, a caption, where data comes from, what to say when it's empty), `Placeholder` (a `<placeholder>` left in the pane's queries) and `Rejected` (why the widget can't show its data). `widgets.Waiting` draws those states the same way in every widget.

New pane types (stat, bar, heatmap…) are new packages under `internal/widgets/` that declare a `widgets.Type`, plus one line in `internal/catalog`; nothing else changes.

### App (`internal/app`)

One Bubble Tea `Model`: `Update` handles messages, `View` draws the frame.

**`View` changes no state the keys act on (decided, #360).** `Update` runs `fit` after every message: it clamps the pane selection, the dashboard's scroll (and `maxScroll`), the `?` panel's scroll, the picker's list and the editor's text scroll to the bounds the next frame will have. A resize, new or fewer panes, an opened panel or a moved cursor can each move those bounds, so it runs after every message rather than on a list of them. `fit` computes the bounds with the same functions `View` draws with (`layout`, `helpShown`, the picker's `rect`, `editorAreas`), so there is one computation, not two. The one exception: `View` records what it drew for the next mouse event and the compositor (hit-test geometry such as `frame`, the header's range tabs and the panels' rects, the last canvas, whether the help went up as an image), memoizes card layouts and queues images. **A pane widget may clamp its own view state when it draws (decided, #375).** The table, text and bar widgets keep their scroll inside the widget and clamp it in `Draw`, from the size and data they're drawn with. That's allowed: the state never leaves the widget, nothing in the app reads it, and the next draw follows every update, so it is never out of range on screen. The app's own state is the line: `View` and the app never clamp it (#360). A widget whose view state the app needs (to act on a key, say) clamps it before drawing instead, in its update.

### History (`internal/history`)

```go
func SaveBytes(path string, raw []byte, who, summary string) (Version, bool, error)
func Undo(path string) (*config.Dashboard, error)
func Redo(path string) (*config.Dashboard, error)
func List(path string) ([]Version, error)
func Restore(path string, v Version) (*config.Dashboard, error) // saved as a new version
```

Versions live in the user state folder, keyed by the dashboard file's absolute path, never next to the file (so repos don't fill with history).

## Widgets and data connections (decided, #44)

The shape for adding data sources and pane types without either knowing about the other (see spec, Scope). The packages are in the list above; this is what they share.

```go
// internal/frame
type Frame struct {
    Name   string
    Fields []Field
    Meta   Meta // fetched time, grain, the row cap hit
}
type Field struct {
    Name   string
    Type   FieldType         // Time, Number, String, Bool
    Values []any             // one per row: time.Time, float64, string or bool by Type; nil = missing
    Labels map[string]string // a split: {"Location": "East US"}
    Config FieldConfig       // what the connection reports: unit, aggregation (metrics)
}
// Meta: Type (the declared kind: Series, SeriesLong or Table, #99), Fetched,
// Grain (time series: the bucket size the source used), Capped (the row cap
// hit, 0 = none), From (where a capped series' data starts, #352). A wide time series (Series) is one frame: a time field,
// then a number field per series labeled with its split value. SeriesLong
// is rows to pivot; a Table is rows. frame.Check holds the rules; the
// connector contract is docs/connectors.md.

// internal/connect
type Connector interface {
    Type() string                      // "azure"
    ConfigSchema() json.RawMessage     // the connection's settings
    QuerySchema() json.RawMessage      // one query's fields
    CheckConfig(cfg json.RawMessage) error   // a connection's settings, when a file loads
    CheckQuery(fields json.RawMessage) error // a query's fields, when a file loads
    Open(name string, cfg json.RawMessage, env Env) (Connection, error) // env: empty today
}
type Connection interface {
    Name() string
    Query(ctx context.Context, q Query, w data.Window) ([]frame.Frame, error)
}
type Query struct {
    Connection string
    Fields     json.RawMessage // decoded by the connector
    Full       bool            // incremental: false (#112); not part of Fields or the cache key
}
// Optional on a Connection, found by type assertion:
type Describer interface {   // a query's title name, caption, source, empty message and Snapshot (#350); connect.Describe falls back to the kind
    Describe(q Query) Description
}
type Keyer interface {       // a connection's type and a hash of its resolved settings (SettingsKey); part of Source.ID, the cache key
    Key() string
}
type Incremental interface { // which queries a live refresh may fetch only the newest buckets of (#112)
    Incremental(q Query) bool
}
type Batcher interface {     // several queries in one call, a result per query in order (#80); the loader groups by connection and window
    QueryMany(ctx context.Context, qs []Query, w data.Window) []data.Result
}
type Reacher interface {     // the hosts it contacts and how it signs in, for termetry check (#365); every connection has it
    Reach() Reach
}
// Optional on a Connector:
type ConnectionQueryChecker interface { // a query check that also reads its connection's settings (azure: a logs query may use the connection's workspace); config.Validate calls it in place of CheckQuery
    CheckQueryOn(cfg, fields json.RawMessage) error
}
type CacheFiler interface {  // files of its own in the cache folder (azure: regions.json), removed by termetry cache clear (#268)
    CacheFiles() []string
}
type Demoer interface {      // made-up data for its own queries, for the demo connection (#358); no connection is opened
    Connector
    Demo(q Query, w data.Window, s DemoState) ([]frame.Frame, error) // DemoState: Now (stamps frames), Incident (zero for none)
    DemoDescribe(q Query) Description
}
// On an error:
type Explained interface{ ErrorDetail() string } // the source's longer explanation; check and the query editor show it

// internal/catalog (connect and widgets can't hold their lists: the listed packages import them)
func Types() []widgets.Type           // every widget type, in the order errors list them
func Connectors() []connect.Connector // the sources (azure first), then demo
func Demoers() []connect.Demoer       // the sources that implement connect.Demoer, in Connectors() order
func Demo() *conndemo.Connection      // the demo connection built from Demoers()
type Catalog struct{}                 // config's checks through these lists: pass catalog.Catalog{} to config.Parse, Load, Validate

// internal/widgets
type Widget interface {
    SetData(w data.Window, frames []frame.Frame, err error) // err with no frames keeps the last good data, marked stale
    Draw(c *render.Canvas, r render.Rect, ctx DrawContext)
    Key(k string) bool
    Mouse(m tea.MouseMsg) bool
    Hints() []Hint
}
type Type struct {                   // "kind" is only a query's kind:, never a widget's
    Name    string                   // the pane's `type:`
    Options func() any               // a pointer to the options struct, decoded from `options:`
    Schema  json.RawMessage          // options schema; a test checks it against Options
    Prepare prepare.Want             // raw (unset) or series: series-long frames pivoted before Accepts (#109)
    Accepts func([]frame.Frame) error   // sees prepared frames
    Lint    func([]frame.Frame, *config.Fields) string // optional: a termetry check warning ("" = none)
    New     func(spec config.Pane) (Widget, error)
    MinHeight, MinWidth int                     // fewest rows and columns, borders included
    Data    bool                                // reads a query (text doesn't)
    Fit     func(spec config.Pane, width int) int // optional: the height its content needs
    Compare bool                                // also fetch the previous window (see Comparer)
}
// Optional capabilities, found by type assertion. The app checks a widget
// for these and never for a concrete widget type.
type Comparer interface {    // the previous window's frames (stat's delta); for a Type with Compare
    SetPrevious(k string, fs []frame.Frame, err error)
}
type Chart interface {       // a time axis: the shared crosshair and drag-to-zoom (line, heatmap)
    Graph() render.Rect
    TimeAt(frac float64) (time.Time, bool)
}
type Backer interface {      // view state of its own that Esc undoes first (line's isolated series)
    Back() bool
}
type HitTester interface {   // its own clickable controls (table headers, line legend): a press there
    Hit(x, y int) bool       // selects the pane and goes to Mouse; never a drag or a double-click
}
type Animator interface {    // draws new data in: the app redraws while it animates (line, bar)
    Arrived(w data.Window) time.Time
}
type Spreader interface {    // fills tiles with the theme's gradient, spread over the dashboard (#205: stat's color: background)
    SpreadTiles(ctx DrawContext, w int) int
}
type Carrier interface {     // takes its view state (a table's sort and widths) from the widget it replaces on a rebuild
    CarryFrom(old Widget)
}
```

Rules:
- **Explicit lists, no self-registration.** `catalog.Types()` and `catalog.Connectors()` are plain lists in one file. Adding a connector or widget is a new package plus one line. No `init()` registration and no Go `plugin` package: the binary stays static and the set is visible in one place.
- **The demo is wired, not written per source (#358).** The demo connection (`internal/connect/demo`) imports no connector. `catalog.Demoers()` lists the connectors that implement `connect.Demoer`, in `Connectors()` order, and `catalog.Demo()` builds the demo connection from them; `termetry demo`, `termetry export -demo` and the site's pictures use it, and the `demo` connection type gets the same list. A query goes to the first Demoer whose `CheckQuery` accepts it, and to the first Demoer (azure) when none does, so loose queries still draw. Each connector's demo code is its own, unexported. A test in the import graph keeps the demo connection free of connectors.
- **The app runs queries, widgets draw.** The app opens the file's connections through their connectors (reopening one whose settings change), resolves each pane's queries through them (with parameters, #39), fetches through `data` (cache, refresh, backoff), keeps each query's last good frames, and once every query of a pane has answered, prepares the frames for the widget (`prepare.Frames` with `Type.Prepare`: series-long pivoted for a widget that wants a series; the previous window too), checks `Type.Accepts` on the prepared frames in query order and hands them to `Widget.SetData`. The cache keeps frames as the connection returned them. Frames a widget can't take, or that fail to pivot, show `this <type> pane can't show this data: <reason>`. A pane with a `<placeholder>` fetches nothing. A widget never fetches and never reads connector keys such as `resource`.
- **One schema source.** `schema/dashboard.schema.json` is built by `internal/catalog` from `Type.Schema`, `ConfigSchema` and `QuerySchema`; `config.Validate` checks through the same lists (`CheckQuery`, `CheckConfig`, options decoded strictly into `Type.Options`). Tests keep the schema file and each options schema in step.
- **Field settings are applied by shared code** in `internal/widgets` (`Settings`: a field's overrides over the defaults, the unit falling back to the connection's; the name inference behind `display: auto`; the `http-status` colors; `Format` by unit and decimals, `LevelOf` and `LevelColor` for thresholds in the theme's `Warn`/`Crit`, `Scale` for min and max; `Categorical` and `Other`, the palette for categories), so every widget formats and colors the same way.
- **The connector contract (#99)** is docs/connectors.md: frames declare their kind (`Meta.Type`), the window reaches query languages as `_start`, `_end` and `_grain`, no data is a typed frame with no rows, a sign-in error has a `SignInCommand() string` method and its message names that command. `connect.Source.Fetch` runs `frame.CheckAll` on every result, so a bad frame is a pane error, never a wrong drawing. Each connector has a conformance test through `internal/connect/connecttest`.
- **Read-only per connector.** A connector that makes HTTP calls does so through a policy it declares and the audit log; the Azure connector keeps using `internal/azure` and the guard. When its clients can't be built (no Azure CLI), the azure connection still opens and every query fails with that error, so the dashboard opens and panes show it.

## Testing

- **Fakes, not Azure.** Widgets and the app are tested against `connect.Fake`, a connection that returns frames (and can describe its queries). The azure connector is tested against `internal/azure`'s fakes and recorded responses in `testdata/azure/`. Nothing in `go test ./...` touches the network.
- **Import graph.** `internal/connect/imports_test.go` parses every Go file (tests included) and fails, naming the file and the import, if a core package imports a module package that isn't on its allowlist, if any core package imports a connector (`internal/azure` or `internal/connect/<name>`), or if a package other than `internal/azure`, `internal/connect/azure`, `internal/connect/auth` and `cmd/termetry` imports `internal/azure`. Only the composition root (`internal/catalog`, `cmd/termetry`, and `site` and `skills` built on it) imports connectors; a new package must be classified in the test. `internal/app` and `internal/check` (and `internal/config`'s tests) import `internal/catalog` for pane types, so they reach the connectors transitively; that is an allowed exception.
- **Schema.** `internal/catalog` generates `schema/dashboard.schema.json`; a test fails when the file is out of date, and `go test ./internal/catalog -update` rewrites it.
- **Docs.** Every dashboard example in the README and the user guides must validate (`internal/config`), every `?` key must be in docs/guide/keys.md (`internal/app`), and every command and flag in docs/guide/commands.md (`cmd/termetry`). Every guide page is on the site and every relative link and anchor in the guides resolves (`site`).
- **Live smoke tests** run only with `TERMETRY_LIVE=1` and resource IDs in `TERMETRY_AFD` / `TERMETRY_APIM`; never in CI.
- **Golden frames.** Panes and the app render to a `Canvas`; tests compare the ANSI-stripped text against `testdata/golden/*.txt`, refreshed with `go test ./... -update`. A PNG snapshot helper is optional for looking at changes.
- **App behavior** is tested by sending Bubble Tea messages (keys, mouse, window size, data) to the model and checking state and frames.
- **Guard tests** prove PUT, PATCH, DELETE, unknown POSTs and secret-returning reads are refused before they leave the process.
- **CI** (GitHub Actions) on Ubuntu, macOS and Windows: `gofmt` check, `go vet`, `go test ./...`, `go build ./cmd/termetry`.

## Working rules for parallel agents

- Read the spec, this file and your issue before starting. One issue per branch (`issue-<n>-<slug>`); the GitHub rules are in [AGENTS.md](../AGENTS.md).
- Stay inside the packages your issue is about. If you need a change elsewhere (usually an interface), make the smallest edit, say so in the PR, and keep it in its own commit.
- Build against interfaces and fakes, not against another issue's unfinished code.
- Done means: the issue's "done when" checks pass and `gofmt`/`go vet`/`go test ./...` are clean on all three platforms in CI. If behavior has to differ from the spec, stop and ask on the issue instead.
