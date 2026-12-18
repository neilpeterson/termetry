# With an AI agent

Any AI agent that edits files can build dashboards with you: Claude Code, GitHub Copilot, Codex and others. Keep the dashboard open while it works, and you'll see each change as it's saved.

See it in action (video, on YouTube):

[![Video: Claude Code building a Kubernetes dashboard beside termetry](../media/agent.jpg)](https://youtu.be/PqfGu0sZOPY)

## Open it from a dashboard

Press `a` in a dashboard to open your coding agent beside it: Claude Code, or GitHub Copilot when Claude Code isn't installed. In Rex, a terminal built on libghostty that termetry can split into panes, it opens in a split with a prompt about the dashboard, and the dashboard reloads as the agent saves. Press `a` again to go back to it. Outside Rex, the command that starts it goes on your clipboard, to run in another terminal.

`termetry new <name>` starts the agent the same way as it opens the new dashboard, and the agent begins by asking you to describe what you'd like to build. `termetry import <export.json>` does the same for a Grafana dashboard: the agent sets up its connections with you, then converts it (see [Import from Grafana](import.md)). When you quit the dashboard (`q`), termetry closes the agent it opened beside it in Rex: the agent's session belongs to the dashboard's.

The first time, if the agent doesn't have the termetry skill, termetry asks before installing it in the agent's skills folder: `y` installs it, `n` opens the agent without it, `esc` cancels. Once it's installed, termetry updates it when you upgrade.

To pick the agent or where it opens, set `coding_agent` in your settings file:

```yaml
# ~/.config/termetry/settings.yaml (Windows: %APPDATA%\termetry\settings.yaml)
coding_agent:
  name: copilot   # claude (the default) or copilot
  split: below    # right (the default), left, below or above
```

To start the agent another way, such as through a wrapper script, add `command`, a list: termetry adds the prompt to it. `termetry settings edit` writes an example.

These are settings, not dashboard keys, because the command runs on your machine. The agent runs with its own permissions; termetry never skips its approval prompts.

## Set it up by hand

To use an agent you start yourself, install the termetry skill where it looks for skills. For Claude Code:

```bash
termetry skills install -dir .claude/skills
```

| Agent | Folder |
|---|---|
| Claude Code, this project | `.claude/skills` |
| Claude Code, every project | `~/.claude/skills` |
| GitHub Copilot | `.github/skills` |
| Codex, Cursor, OpenCode and others | `.agents/skills` (the default, without `-dir`) |

Run it again after you upgrade termetry.

## Use it

Ask for what you want:

> Add a pane for checkout p95 latency by region.

The skill teaches the agent the file format, how to write queries that chart well, and to run `termetry check` after each edit, so it sees real results instead of guessing.

The skill also knows [`termetry export`](export.md): an agent can look at a picture of a pane it changed, or set up a schedule (cron, a CI workflow) that saves a snapshot of a dashboard every morning.

termetry itself only reads. What else your agent can run is up to its own permissions.
