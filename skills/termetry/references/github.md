# The github connection

A `github` connection reads a repository's issues, pull requests and GitHub Actions runs. It signs in with the user's `gh auth login` (termetry asks `gh auth token` for the token) and never takes a key, token or password. Every request is a read-only GET, through termetry's guard and audit log.

There is no default github connection: declare one and name it in every query.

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
  - title: PRs waiting for review
    type: table
    query:
      connection: app
      kind: prs
      search: "review:required draft:false"
  - title: PRs merged
    type: stat
    query:
      connection: app
      kind: prs
      count: merged
  - title: CI failures
    type: line
    query:
      connection: app
      kind: runs
      workflow: ci.yml
      count: created
      split: conclusion
```

## Connection settings

| Key | Meaning |
|---|---|
| `repo` | `owner/name`: the queries' default repository. A query's own `repo` wins |
| `host` | GitHub Enterprise Server only: its host (`github.example.com`). Default github.com |

## kind: issues, kind: prs

Read through GitHub's search API.

| Key | Meaning |
|---|---|
| `repo` | `owner/name`, instead of the connection's |
| `state` | `open` (a table's default), `closed`, `all`; `prs` also `merged` |
| `labels` | A list; items must have every label |
| `author`, `assignee` | A GitHub login |
| `search` | Extra GitHub search qualifiers, as written: `review:required`, `draft:false`, `milestone:v2`, `no:assignee`, `-label:wontfix` |
| `count` | Count per time bucket instead of listing: `created`, `closed`; `prs` also `merged` |
| `split` | With `count`: `state`, `label` or `author` |
| `columns` | A table's columns, in order |
| `limit` | Items to read, 1–1000: 100 for a table by default. Over 1000 is a load error (`limit must be a whole number from 1 to 1000`) |

## kind: runs

GitHub Actions workflow runs.

| Key | Meaning |
|---|---|
| `repo` | `owner/name`, instead of the connection's |
| `workflow` | One workflow by file name (`ci.yml`) or ID; default all |
| `branch`, `event` | Only this branch, or this trigger (`push`, `pull_request`, `schedule`) |
| `status` | `queued`, `in_progress`, `completed`, or a conclusion (`success`, `failure`, `cancelled`) |
| `count` | `created`: count runs per time bucket |
| `split` | With `count`: `conclusion` (unfinished runs count under their status), `status`, `workflow`, `branch`, `event`, `author` |
| `columns` | A table's columns, in order |
| `limit` | As above |

## Tables or counts

- **Without `count`** a query is a table, for a `table` pane. Issues and PR tables show what matches *now*, whatever the range; a runs table shows runs created in the range.
- **With `count`** it's a time series for `line`, `bar`, `stat`, `pie` or `heatmap`: items whose created/closed/merged time falls in the range, per bucket of the range's grain. `split` only works with `count`, and `columns` only without it.

Columns (defaults in bold):

| Kind | Columns |
|---|---|
| `issues` | **number**, **title**, state, **author**, **labels**, assignees, comments, createdAt, **updatedAt**, closedAt, url |
| `prs` | **number**, **title**, state (open/closed/merged), draft, **author**, **labels**, assignees, comments, createdAt, **updatedAt**, closedAt, mergedAt, url |
| `runs` | number, **workflow**, **title**, **branch**, event, status, **conclusion**, author, **createdAt**, startedAt, updatedAt, **duration** (seconds), url |

## Pick the right query

- "Open bugs", "PRs waiting on me": an issues/prs **table** (no window applies).
- "How many opened/merged per day", "failure rate of CI": a **count**, on a `line` or `bar` with `split`.
- "How many open right now": the search API counts only within the range, so a `stat` over `count: created` is *opened in the range*, not *open now*. Say so in the title, or use a table (its caption shows the row count).
- A count reads up to 1000 items; `check` reports `capped` past that: narrow the query or shorten the range.

## Find what to put in a query (read-only)

```bash
gh repo view <owner>/<repo> --json nameWithOwner
gh label list -R <owner>/<repo>
gh workflow list -R <owner>/<repo>
gh search issues "repo:<owner>/<repo> is:open review:required" --limit 5
```

Use a workflow's file name from `gh workflow list` (`ci.yml`) for `workflow`. Try a `search` string with `gh search issues` first; it's the same syntax.

## Parameter choices

A `type: query` parameter can list choices from a table query: name the column with `value-column`, since the first text column is `title` (titles have characters values can't, and are left out). GitHub queries take no list of values, so a `multi: true` parameter needs a format there (`${author:csv}`), or `termetry check` refuses it.

```yaml
name: PRs and runs
parameters:
  - name: author
    type: query
    value-column: author
    query:
      connection: app
      kind: prs
      state: all
  - name: branch
    type: query
    value-column: branch
    query:
      connection: app
      kind: runs
      workflow: ci.yml
connections:
  app:
    type: github
    repo: <owner>/<repo>
panes:
  - title: PRs by ${author}
    type: table
    query:
      connection: app
      kind: prs
      author: ${author}
  - title: runs on ${branch}
    type: table
    query:
      connection: app
      kind: runs
      branch: ${branch}
```

- Repeats are listed once, in the query's order. A `repo` value of `owner/name` passes the value rule, so a `choice` parameter can switch repositories (`repo: ${repo}`).

## Messages

| Message | What to do |
|---|---|
| `not signed in to GitHub: run gh auth login` | The user runs `gh auth login` (or `--hostname <host>` for Enterprise). Don't try to sign in for them |
| `not found: <owner/repo> (or no read access)` | Check the repo name, or a `workflow` file name; private repos need access with the signed-in account |
| `no read access to <owner/repo>: …` | The account can't read it (an org's SSO may need `gh auth refresh`) |
| `GitHub rejected the query: …` | A bad `search` qualifier, or a login that doesn't exist |
| `GitHub rate limit reached: retrying in …` | Fewer GitHub panes, or wait; termetry backs off by itself |
| `a github query needs repo …` | Add `repo` to the connection or the query |
