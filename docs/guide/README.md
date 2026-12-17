# User guide

termetry draws telemetry dashboards in the terminal from YAML files.

**Start here**

- [Tutorial](tutorial.md): install it, tour the demo, and build a dashboard.
- [Commands](commands.md): every command and flag.
- [Keys](keys.md): every key.
- [With an AI agent](agent.md): have an agent write dashboards with you.

**Writing dashboards**

- [Dashboard files](dashboards.md): the file, its keys and where it lives.
- [Panes](panes/README.md): the eight pane types.
- [Queries](queries.md): several queries in a pane, refresh and slow queries.
- [Field settings](fields.md): units, thresholds, names and colors.
- [Layout](layout.md): rows, widths and heights.
- [Parameters](parameters.md): one dashboard for several environments.

**Sources**

- [Connections](connections/README.md): [Azure](connections/azure.md), [GitHub](connections/github.md), [SQL Server](connections/sqlserver.md), [Prometheus](connections/prometheus.md) and [Azure Data Explorer](connections/adx.md).

**Features**

- [Import from Grafana](import.md): convert a Grafana dashboard with your agent, connections first.
- [Export pictures](export.md): copy or save a dashboard or pane as PNG or SVG, from the app or on a schedule.

**How it works**

The technical detail, for when you want it.

- [Refresh and caching](how-it-works/refresh.md): how often data updates, and what's saved.
- [Time series](how-it-works/time-series.md): how a query becomes chart lines.
- [How charts draw](how-it-works/drawing.md): images, layout and table columns.
- [Security and privacy](how-it-works/security.md): read-only, sign-in and the audit log.
- [File versions](how-it-works/versions.md): what changed in the file format.
