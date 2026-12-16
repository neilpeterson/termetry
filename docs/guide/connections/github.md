# GitHub

Sign in with `gh auth login`. Then declare a connection with your repository:

```yaml
name: repo health
connections:
  app:
    type: github
    repo: <owner>/<repo>
panes:
  - title: open bugs
    type: table
    query:
      connection: app
      kind: issues
      labels:
        - bug
      columns:
        - number
        - title
        - assignees
        - updatedAt
  - title: PRs merged
    type: bar
    query:
      connection: app
      kind: prs
      count: merged
      split: author
  - title: CI runs
    type: line
    query:
      connection: app
      kind: runs
      workflow: ci.yml
      count: created
      split: conclusion
```

| Setting | Meaning |
|---|---|
| `repo` | The repository, `owner/name`. |
| `host` | For GitHub Enterprise Server: its host, such as `github.example.com`. Sign in to it with `gh auth login --hostname <host>`: a `GH_ENTERPRISE_TOKEN` goes only to your own `$GH_HOST`. |

Every query has a `kind`: `issues`, `prs` or `runs`. It lists items in a table, or counts them over time if you add `count`.

## Issues and pull requests

| Key | Meaning |
|---|---|
| `state` | `open` (a table's default), `closed` or `all`. Pull requests also take `merged`. |
| `labels` | A list. Items must have every label. |
| `author`, `assignee` | A GitHub login. |
| `search` | Any other GitHub search terms, such as `review:required draft:false`. |
| `count` | Count items over time: `created` or `closed`, and `merged` for pull requests. |
| `split` | With `count`, one line per `state`, `label` or `author`. An item with two labels counts under each. |

## Actions runs

| Key | Meaning |
|---|---|
| `workflow` | One workflow, by file name (`ci.yml`) or ID. |
| `branch`, `event` | Only runs on this branch, or started by this event, such as `push`. |
| `status` | `queued`, `in_progress`, `completed`, or a result such as `success` or `failure`. |
| `count` | `created` counts runs over time. |
| `split` | With `count`, one line per `conclusion`, `status`, `workflow`, `branch`, `event` or `author`. |

## Every query

| Key | Meaning |
|---|---|
| `repo` | A different repository from the connection's. |
| `columns` | A table's columns, in order (below). |
| `limit` | How many items a query reads, from 1 to 1000: a table shows 100 by default, and a count reads up to 1000 unless you set a lower limit. A value over 1000 is an error when the dashboard loads. |

A table of issues or pull requests shows what matches now, whatever the time range. A table of runs, and any count, covers the time range. Counts stop at 1000 items, and cover every state unless you set one.

## Table columns

| Kind | Columns (the default ones first) |
|---|---|
| `issues` | **`number`, `title`, `author`, `labels`, `updatedAt`**, `state`, `assignees`, `comments`, `createdAt`, `closedAt`, `url` |
| `prs` | **`number`, `title`, `author`, `labels`, `updatedAt`**, `state`, `draft`, `assignees`, `comments`, `createdAt`, `closedAt`, `mergedAt`, `url` |
| `runs` | **`workflow`, `title`, `branch`, `conclusion`, `createdAt`, `duration`**, `number`, `event`, `status`, `author`, `startedAt`, `updatedAt`, `url` |

A run's `duration` is in seconds.

## Rate limits

GitHub allows 30 searches a minute and 5000 other requests an hour. Each query makes one request per 100 items. If you reach the limit, panes keep their data and show `refresh delayed` until it resets.
