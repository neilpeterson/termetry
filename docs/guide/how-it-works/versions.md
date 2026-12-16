# File versions

A dashboard's `version:` says which file format it's written in. The current version is 5, and a file without the key reads as the current format.

- **Older files still open.** termetry updates them in memory and leaves the file alone. The next change it saves (an undo, a redo, or restoring an earlier version) writes the current format, with `version:` first.
- **Newer files don't.** termetry says so:

  ```
  this file is version 6; this termetry reads up to version 5: upgrade termetry
  ```

The version changes only when a key is renamed or removed, or its meaning changes. A new key doesn't change it.

## What changed

| Version | Change |
|---|---|
| 5 | `subscription` and `resource-group` parameters are `query` parameters, which any connection can list. Older ones become `type: query` with a `query` of kind `subscriptions` or `resource-groups` on the same connection |
| 4 | Every query names its `connection`, and every connection is declared: there's no built-in `azure` connection. Older files get `connection: azure` on each query and on `subscription` and `resource-group` parameters, and `azure` is declared under `connections:` unless settings.yaml declares it |
| 3 | Four themes instead of nine. Dropped names open as the nearest one: `neon` as `lagoon`, `steel` and `azure` as `tide`, `copper` and `orchid` as `dusk` |
| 2 | No `style:` key. The terminal decides how charts draw |
| 1 | `query:` instead of `metric:`. `metric:` becomes `query:` with `kind: metrics`, its `name` becomes `metric`, its `unit` moves to `fields.defaults.unit`, and a query with `kql` gets `kind: logs` |
| 0 | The first format, before `version:` existed |

A version 0 file looks like this:

```yaml
name: old format
panes:
  - title: front door
    type: line
    metric:
      resource: /subscriptions/<subscription-id>/resourceGroups/<resource-group>/providers/Microsoft.Cdn/profiles/<front-door-profile>
      name: RequestCount
      aggregation: sum
      unit: count
```
