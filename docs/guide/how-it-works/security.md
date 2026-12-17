# Security and privacy

## Read-only

termetry only reads, whatever your role allows. Every web request must match a list of allowed reads for its source. Anything else is refused before it's sent, including:

- Anything that writes.
- Reads that return secrets, such as listing keys.

For GitHub, that leaves only `GET` requests for searches and Actions runs. For Prometheus, only `GET` queries (`/api/v1/query` and `/api/v1/query_range`) on the connection's own server. For Azure Data Explorer, only queries (`POST /v2/rest/query`) on the connection's cluster: control commands are refused, and termetry asks the cluster to refuse anything that writes.

A dashboard file can't change this: it has no commands in it. It does name the hosts some sources read from (a Prometheus `url`, a GitHub Enterprise `host`, a SQL `server`, a Data Explorer `cluster`), so open files from people you trust. To see where a file will send requests before you open it, run `termetry check <file>`: its first lines list each connection the panes use, the hosts it contacts and how it signs in. termetry writes only its own files, which are dashboards, their history, cached results, the audit log and the pictures you export.

As a backstop, sign in with an identity that can only read.

## Signing in

termetry never asks for a password or key. It gets a token from the tool you've signed in with, keeps it in memory, and never writes it down.

| Source | Asks |
|---|---|
| Azure, SQL Server, Azure Data Explorer | The Azure CLI (`az login`) |
| Prometheus | Nothing, or with `auth: {type: azure}` the Azure CLI (`az login`) |
| GitHub | The GitHub CLI (`gh auth login`). For Enterprise Server, sign in to its host: `gh auth login --hostname <host>` |

A token goes only to the hosts it's for, whatever a dashboard file says, so a file someone shares can't collect yours:

- Azure tokens go only to Azure: `*.prometheus.monitor.azure.com` for Prometheus, and `*.database.windows.net`, `*.sql.azuresynapse.net` or `*.datawarehouse.fabric.microsoft.com` for SQL, and `*.kusto.windows.net`, `*.kusto.fabric.microsoft.com` or `*.kusto.azuresynapse.net` for Data Explorer. A private endpoint keeps these names.
- A token from `GH_TOKEN`, `GH_ENTERPRISE_TOKEN` (and their `GITHUB_` forms) goes only to github.com and your own `$GH_HOST`. Any other host gets only the token `gh auth login --hostname <host>` stored for it.

A Log Analytics Workspace ID in a file is an address, not a secret. Azure still checks your access.

## SQL queries

SQL doesn't go over the web, so termetry checks each query's text instead. It runs only a single `SELECT` (or `WITH … SELECT`), and refuses:

- A second statement.
- Anything that changes data or permissions: `INSERT`, `UPDATE`, `DELETE`, `MERGE`, `TRUNCATE`, `CREATE`, `ALTER`, `DROP`, `EXEC`, `GRANT`, `SELECT … INTO`, and `NEXT VALUE FOR`, which advances a sequence.
- Anything that reaches another server: `OPENQUERY`, `OPENROWSET`, `OPENDATASOURCE`.
- Words that start another statement, such as `DECLARE`, `SET`, `USE`, `WAITFOR`, `DISABLE TRIGGER`, and `RECEIVE` and `SEND`, which take and send Service Broker messages.

These words are fine inside strings, comments and `[brackets]`, so write a column named Update as `[Update]`.

This check is a safety net, not a guarantee. **The guarantee is the database's permissions:** give the account `db_datareader` and nothing more.

## The audit log

Every request and SQL query goes in a local log, whether it was allowed or refused. `termetry audit` shows where:

| On | Folder |
|---|---|
| macOS, Linux | `~/.local/state/termetry/`, or `$XDG_STATE_HOME/termetry/` |
| Windows | `%LOCALAPPDATA%\termetry\state\` |

At 10 MB it becomes `audit.log.1` and a new one starts, so it uses about 20 MB at most. Dashboard history is in the same folder.

## Parameter values

A [parameter](../parameters.md)'s value can have only letters, digits, `.` `_` `(` `)` `-`, single spaces between words, and `:` or `/` between names (`node1:9100`, `cli/cli`), wherever it came from. So it can't change a query's syntax, such as closing a string or adding a statement. A value with spaces is safe in quotes (`'${team}'`); outside them its words would become part of the query, so termetry refuses such a value there, and `termetry check` warns ahead of time about a parameter that can have spaces used without quotes. When a parameter holds several values, each follows the same rule, and termetry writes the separators and quotes between them, so none can come from a value. It still changes what a pane reads, as it's meant to: a value in a resource ID or a host picks that resource or host.

## Text from data

Whatever termetry draws, from a log row, an issue title or a dashboard file, is drawn as text. Control characters, which a terminal could take as commands (to write your clipboard or change the window's title), are shown as `�` instead.

## Links

termetry never opens links itself. Your terminal does, when you click one in a text pane. Only `https:` links work, and each shows where it goes: a link whose text isn't its address is followed by its host, dimmed (`runbook (wiki.example.com)`).

## Exported pictures

A picture you export (`x`, or `termetry export`) shows what the pane shows, resource names and values included. It's saved on your disk or copied to your clipboard, and goes nowhere else until you share it. A saved file never replaces another, and `termetry export -o` never writes through a link.

To copy a picture, termetry runs your system's clipboard tool (`osascript`, `wl-copy`, `xclip` or PowerShell) with fixed arguments. The picture goes to it as a file termetry just wrote, or on its input, so nothing from a dashboard reaches its command line.

## Cached data

Results are saved on your disk, unencrypted. See [Cached data](refresh.md#cached-data), including how to turn it off.
