# Dashboard files

A dashboard is one YAML file. `connections` says where data comes from, and each pane in `panes` draws some of it.

```yaml
name: edge
range: 4h
theme: ember
connections:
  my-azure:
    type: azure
panes:
  - title: front door
    type: line
    query:
      connection: my-azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Cdn/profiles/<front-door-profile>
      metric: RequestCount

  - title: apim
    type: line
    query:
      connection: my-azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      metric: Requests
      split: GatewayResponseCodeCategory

  - title: apim requests
    type: table
    width: full
    query:
      connection: my-azure
      kind: logs
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      kql: |
        AzureDiagnostics
        | project TimeGenerated, url_s, responseCode_d, DurationMs
        | sort by TimeGenerated desc
```

Replace each `<placeholder>` with your own value. Every example in these guides is a whole dashboard you can paste.

## The parts of a pane

- **`type`** is how the data is drawn: [line](panes/line.md), [table](panes/table.md), [stat](panes/stat.md), [bar](panes/bar.md), [pie](panes/pie.md), [heatmap](panes/heatmap.md) or [text](panes/text.md).
- **`query`** is the data to fetch. Its `connection` names the source, such as Azure, GitHub, SQL Server or Prometheus, and the rest depends on that source. See [Connections](connections/README.md) and [Queries](queries.md).
- **`fields`** is how values look: units, decimals, colors and names. See [Field settings](fields.md).

Any pane type can draw any query whose data fits. If it doesn't fit, the pane says why.

## Where files live

`termetry <name>` looks for `<name>.yaml` in these places, and opens the first it finds:

1. The current folder.
2. [Your own folders](#your-own-folders), in order.
3. `~/.config/termetry/dashboards/` (on Windows, `%APPDATA%\termetry\dashboards\`). If `$XDG_CONFIG_HOME` is set, termetry looks there instead of in `~/.config`.

It doesn't look in subfolders. You can also open a file or a folder by its path. If a dashboard and a folder share a name, the dashboard opens; add a slash (`termetry team/`) for the folder.

### Your own folders

To open dashboards by name from anywhere, list their folders in your settings file. Use full paths, or ones that start with `~/`:

```yaml
# ~/.config/termetry/settings.yaml (Windows: %APPDATA%\termetry\settings.yaml)
dashboards:
  - ~/code/team-dashboards
  - ~/work/dashboards
```

`termetry settings edit` creates the file if you don't have one, opens it in your editor and checks it when you close the editor. `termetry settings` shows what it sets. The file is optional, and a key termetry doesn't know is ignored with a note rather than an error.

## Edit and check

Edit the file in any editor while the dashboard is open: it reloads when you save. If the file has a mistake, the last good version stays on screen and the header shows the error.

`termetry check <name>` runs every query and reports what each pane would show. See [Commands](commands.md#check-a-dashboard). Editors that support the [JSON Schema](../../schema/dashboard.schema.json) can complete keys as you type.

## Dashboard keys

| Key | Meaning |
|---|---|
| `name` | Shown in the header. Required. |
| `panes` | The panes, in order. Required. |
| `range` | The time range it opens on: `15m`, `1h`, `4h` (the default), `1d`, `7d` or `30d`. |
| `theme` | `ember` (the default), `tide`, `lagoon`, `dusk` or `cinder`. |
| `parameters` | Values you pick while it's open. See [Parameters](parameters.md). |
| `connections` | Named data sources. See [Connections](connections/README.md). |
| `version` | The file format's version, `3` today. Optional. See [File versions](how-it-works/versions.md). |

A key termetry doesn't know is an error.

## Pane keys

| Key | Meaning |
|---|---|
| `title` | Shown in the top border. Required, and different for each pane. |
| `type` | How the data is drawn. Required. |
| `query` | The data to fetch. Use `queries` instead for [several](queries.md#several-queries). A text pane has neither. |
| `fields` | How values look. See [Field settings](fields.md). |
| `options` | Settings for the pane's type. See its page. |
| `width` | `1/4`, `1/3`, `1/2` (the default), `2/3`, `3/4` or `full`. See [Layout](layout.md). |
| `height` | A fixed height in rows. See [Layout](layout.md#heights). |
| `theme` | A theme for this pane alone. |
| `subtitle` | Replaces the source's name after the title. `""` hides it. |
| `caption` | Replaces the text in the bottom border. `""` hides it. |

For example, to set or hide the subtitle and caption:

```yaml
name: gateway
connections:
  azure:
    type: azure
panes:
  - title: requests
    subtitle: prod gateway        # instead of the resource name
    caption: all regions, 5-minute sums
    type: line
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      metric: Requests
      aggregation: sum
  - title: capacity
    subtitle: ""                  # hide the source name
    caption: ""                   # and the caption
    type: line
    query:
      connection: azure
      kind: metrics
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.ApiManagement/service/<apim-service>
      metric: Capacity
      aggregation: avg
```

## Placeholders

A pane with a `<placeholder>` left in its query or connection fetches nothing, and tells you what to fill in. The rest of the dashboard still works, and `termetry validate` lists what's missing without failing.

KQL comparisons such as `a < b and c > d` aren't mistaken for placeholders.
