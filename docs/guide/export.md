# Export pictures

Make a picture of a dashboard or one pane, to paste into a chat, an incident note, a pull request or a report. You can do it from the app with one key, or from a script, so a schedule can take snapshots for you.

The picture is what you see: your theme, zoom, sort and the series you picked. Charts are drawn as real images even when your terminal draws them as text, so a picture looks the same from any terminal.

## From the app

Press `x`. With a pane selected (`]` or click), it exports that pane; with none selected (`esc` clears the selection), the whole dashboard.

| Key | What it does |
|---|---|
| `c` | Copy a PNG to the clipboard |
| `p` | Save a PNG in your Downloads folder |
| `s` | Save an SVG in your Downloads folder |
| `esc` | Close the menu |

The header shows the full path of a saved file (`saved /Users/you/Downloads/web-app-requests-20261212-140730.png`).

- **What's in it.** The whole dashboard's picture has the header (its name and range), the parameter row and every pane, even the ones scrolled out of view. A pane's picture is the pane full screen, without the header.
- **Where files go.** Your Downloads folder, as a browser's downloads do (`$XDG_DOWNLOAD_DIR` on Linux if you set it). Without one, the folder you started termetry in.
- **Names.** The dashboard, the pane and the time, as plain words: `web-app-requests-20261212-140730.png`. A save never replaces a file; a second one in the same second gets `-2`.
- **PNG or SVG.** A PNG pastes anywhere. An SVG stays sharp at any size, and its text can be searched and copied.

### Copying

Terminals can put only text on the clipboard, so termetry copies an image with your system's own tool:

| System | Tool |
|---|---|
| macOS | `osascript`, built in |
| Linux | `wl-copy` (Wayland) or `xclip` (X11). Install one, from `wl-clipboard` or `xclip` |
| Windows | PowerShell, built in |

If there's none, the header says what to install, and `p` saves the picture instead. Over SSH, copying sets the clipboard of the machine termetry runs on, not yours, so save the file there.

## From a script

`termetry export` makes the same pictures without opening the app. It fetches every pane, writes the file and prints its path:

```bash
termetry export web-app -o web-app.png
```

One pane, over the last day:

```bash
termetry export web-app -pane requests -range 1d -o requests.png
```

`.png` or `.svg` in `-o` picks the format. `-width` and `-height` set the screen it draws for (120 by 40 unless you say). `-param` sets [parameters](parameters.md), as when you open a dashboard. `-demo` draws with built-in data, to try it without signing in to anything. Every flag is in [Commands](commands.md#export-a-picture).

`-o` replaces a file of that name, so a script can run again. It never follows a link.

A pane whose query fails is drawn as the app shows it, with its error. To fail a script on errors, run [`termetry check`](commands.md#check-a-dashboard) first.

## Snapshots on a schedule

Run `termetry export` from anything that runs on a schedule: cron, a CI pipeline, or an AI agent's scheduled task. termetry needs the same sign-in it needs to open the dashboard, with no one there to type it.

### cron

On a machine where you've signed in (`az login`, `gh auth login`), this takes a snapshot every weekday at 8 AM, one file per day:

```bash
0 8 * * 1-5 termetry export web-app -range 1d -o "$HOME/snapshots/web-app-$(date +\%F).png"
```

`%` has to be written `\%` in a crontab. cron runs with a short `PATH`, so use termetry's full path (`which termetry`) if it isn't found.

An Azure CLI sign-in doesn't last forever. If snapshots start showing `not signed in to Azure`, run `az login` again.

### GitHub Actions

A workflow can sign in to Azure with [`azure/login`](https://github.com/Azure/login) (no secret stored, with OpenID Connect) and keep each snapshot as a build artifact:

```yaml
name: dashboard snapshot
on:
  schedule:
    - cron: "0 8 * * 1-5" # 8 AM UTC, weekdays
  workflow_dispatch:
permissions:
  id-token: write
  contents: read
jobs:
  snapshot:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: stable
      - uses: azure/login@v2
        with:
          client-id: ${{ secrets.AZURE_CLIENT_ID }}
          tenant-id: ${{ secrets.AZURE_TENANT_ID }}
          subscription-id: ${{ secrets.AZURE_SUBSCRIPTION_ID }}
      - run: go install github.com/neilpeterson/termetry/cmd/termetry@latest
      - run: termetry export dashboards/web-app.yaml -range 1d -o web-app.png
      - uses: actions/upload-artifact@v4
        with:
          name: web-app-snapshot
          path: web-app.png
```

The identity needs only read access: Monitoring Reader on what the dashboard shows. For GitHub panes, set `GH_TOKEN` to a token that can read the repositories. SQL Server and Prometheus sign in the same way they do on your machine (see [Connections](connections/README.md)).

### With an AI agent

An agent with the [termetry skill](agent.md) knows `termetry export`. Ask it to set up a schedule, and it writes the cron line or workflow for you:

> Every weekday morning, save a snapshot of the web-app dashboard's last day to ~/snapshots.

An agent that can read images can also export a pane after changing it, and look at the picture to check it.

## Privacy

A picture shows what the pane shows, resource names and values included. It stays on your disk or clipboard until you share it. Think before you post one, or commit snapshots to a public repo. See [Security and privacy](how-it-works/security.md#exported-pictures).
