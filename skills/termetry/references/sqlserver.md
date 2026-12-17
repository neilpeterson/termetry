# The sqlserver connection

A `sqlserver` connection runs `SELECT` queries on an Azure SQL Database, a SQL Managed Instance, Synapse or Fabric SQL endpoint. `server` must end in `.database.windows.net`, `.sql.azuresynapse.net` or `.datawarehouse.fabric.microsoft.com`: the user's token goes nowhere else. It signs in with the user's `az login` (an Entra token for Azure SQL) and never takes a user, password or connection string. For a database's CPU, DTU or connection metrics, use an azure `metrics` query instead.

There is no default sqlserver connection: declare one and name it in every query.

```yaml
name: orders
connections:
  orders-db:
    type: sqlserver
    server: <server>.database.windows.net
    database: <database>
panes:
  - title: failed jobs
    type: line
    query:
      connection: orders-db
      kind: sql
      sql: |
        SELECT DATE_BUCKET(second, @_grain, FinishedAt) AS time, Status, COUNT(*) AS jobs
        FROM Jobs
        WHERE FinishedAt >= @_start AND FinishedAt < @_end AND Status <> 'ok'
        GROUP BY DATE_BUCKET(second, @_grain, FinishedAt), Status
  - title: recent orders
    type: table
    query:
      connection: orders-db
      kind: sql
      sql: |
        SELECT TOP 50 OrderId, Customer, Total, CreatedAt
        FROM Orders
        WHERE CreatedAt >= @_start AND CreatedAt < @_end
        ORDER BY CreatedAt DESC
```

## Connection settings

| Key | Meaning |
|---|---|
| `server` | The host name, `<server>.database.windows.net`; add `,port` for another port (a Managed Instance's public endpoint is `,3342`) |
| `database` | The database's name |

Both are required. Ask the user for them; never invent them.

## Queries

- `kind: sql`; `sql:` is **one** `SELECT` or `WITH … SELECT`. Nothing else runs: a second statement, `INSERT`/`UPDATE`/`DELETE`/`MERGE`, DDL, `EXEC`, `SELECT … INTO`, `DECLARE`, `SET`, `RECEIVE`, `SEND`, `OPENROWSET` and the like are refused before they're sent (`only a single SELECT runs: …`). Write a column named like one of those words as `[Update]` or `[Send]`.
- The range is passed as parameters: `@_start`, `@_end` (UTC `datetime2`, end excluded) and `@_grain` (whole seconds). Don't declare them. Filter on `@_start`/`@_end` so the query reads only the range.
- **A time series** (for `line`, `bar`, `stat`, `pie`, `heatmap`) uses `@_grain`: bin with `DATE_BUCKET(second, @_grain, <time column>) AS time`, return numbers for the values and text columns to split by, and `GROUP BY` the bucket and the splits. At most 10000 rows.
- **A table** is any query without `@_grain`. At most 200 rows: use `TOP`, `WHERE` and `ORDER BY`.
- Times are read as UTC; a `datetime` column stored in local time shows shifted.
- Comments are `--` or `/* */`.
- To see a table's columns: `SELECT TOP 0 * FROM <table>` in a `table` pane, or `SELECT TABLE_NAME, COLUMN_NAME, DATA_TYPE FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_NAME = '<table>'`.

## Parameter choices

A `type: query` parameter lists its choices with a `kind: sql` query: the first text column is the values, a second text column their labels. A number column isn't text, so convert an ID: `SELECT CONVERT(varchar(20), TeamId) AS id, Name FROM Teams ORDER BY Name`.

```yaml
name: teams
parameters:
  - name: team
    type: query
    query:
      connection: orders-db
      kind: sql
      sql: SELECT DISTINCT Team FROM Services ORDER BY Team
connections:
  orders-db:
    type: sqlserver
    server: <server>.database.windows.net
    database: <database>
panes:
  - title: services of ${team}
    type: table
    query:
      connection: orders-db
      kind: sql
      sql: SELECT TOP 50 Name, Owner FROM Services WHERE Team = '${team}' ORDER BY Name
```

- **Quote it:** `'${team}'`. Names such as `SC Platform` have spaces, and outside quotes their words become SQL; `check` warns `${team} can have spaces: put it in quotes`. Values can't hold a quote, so a quoted value can't end the string.
- **Several:** with `multi: true`, write `WHERE Team IN (${team})`: termetry writes `'SC Platform','Other'`, quotes included, so spaces are fine there.
- Values that break the value rule (more than single spaces between words, `,`, `'`, a `:` or `/` not between names) aren't offered.

## When `check` reports a problem

| `check` says | What to do |
|---|---|
| `only a single SELECT runs: …` | Rewrite it as one `SELECT`; never try to get around the check |
| `line N: Invalid column name …` (SQL Server's message) | Fix the query; look up the columns as above |
| `no database user for <you> in <database>: CREATE USER …` | The user (or the database's Entra admin) must create the user and grant `db_datareader`; termetry never does it |
| `can't open database …` | Check the database's name, then the user as above |
| `can't reach <server>: check the firewall or network` | The server's firewall or network must let this machine in; the user fixes it outside termetry |
| `not signed in to Azure: run az login` | The user signs in |

Read-only for SQL rests on the database's permissions: recommend an identity with `db_datareader` only. `termetry demo` doesn't run SQL queries.
