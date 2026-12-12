# Pictures and scheduled snapshots

`termetry export` draws a dashboard, or one pane, to a PNG or SVG, as the user's `x` key does in the app. It fetches every pane the way the open dashboard would, writes the file and prints its path.

```bash
termetry export <name or path> [-pane <title>] [-o <file.png|file.svg>] [-range 15m|1h|4h|1d|7d|30d] [-param name=value] [-width 120] [-height 40] [-demo]
```

- `-o` picks the format by its extension; without it the file is `<name>.png` (or `<name>-<pane>.png`) in the current folder. It replaces a file of that name and never follows a link.
- `-pane` takes a pane's exact `title`; an unknown title lists the titles.
- `-demo` draws with built-in, made-up data (no sign-in). The name can be a sample (`edge`, `aks`, …).
- A pane whose query fails is drawn with its error, and the command still exits 0. `termetry check` is what fails on errors.

## Look at your work

If you can read images, export the pane you changed and look at it before saying it's done: `termetry check` says what the data is, the picture shows how it reads.

```bash
termetry export web-app -pane "p95 latency" -o /tmp/p95.png
```

Write it somewhere temporary, not into the user's project.

## Snapshots on a schedule

When the user wants a snapshot every day (or hour), set up something that runs on a schedule: don't keep a session running or loop with `sleep`. Pick what the user has:

- **cron** on a machine where they've signed in. `%` must be `\%` in a crontab, and cron's `PATH` is short, so use termetry's full path (`command -v termetry`):

  ```bash
  0 8 * * 1-5 /usr/local/bin/termetry export web-app -range 1d -o "$HOME/snapshots/web-app-$(date +\%F).png"
  ```

- **GitHub Actions** (or another CI): a scheduled workflow that signs in, installs termetry, exports and keeps the file as an artifact. Sign in to Azure with `azure/login` using OpenID Connect, with the IDs in the repository's secrets; give GitHub panes a `GH_TOKEN`. The guide's workflow is a template: <https://github.com/neilpeterson/termetry/blob/main/docs/guide/export.md#github-actions>.
- **Your own scheduler**, if you have one (a scheduled task or routine), running the same command.

Every schedule needs a sign-in that works with no one there:

| Source | Unattended sign-in |
|---|---|
| Azure, SQL Server, Azure Monitor Prometheus | The Azure CLI: an existing `az login` session (it expires; snapshots then show `not signed in to Azure`), or `azure/login` in CI |
| GitHub | `gh auth login` on the machine, or `GH_TOKEN` in CI |
| Prometheus with no `auth` | Nothing, if the schedule can reach the server |

Rules:
- Name files by date (`$(date +%F)`), or each run replaces the last.
- Never write a token, password or subscription ID into a crontab, workflow or script; use the CI's secrets or the machine's existing sign-in.
- A snapshot shows resource names and values. Don't commit snapshots to a public repository; keep them as CI artifacts or in a folder the user chose.
- To fail the run on query errors, run `termetry check <name>` before the export.
- Tell the user what you set up, where the pictures go, and how to stop it (`crontab -e`, or disabling the workflow).
