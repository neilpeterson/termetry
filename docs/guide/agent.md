# With an AI agent

Any AI agent that edits files can build dashboards with you: Claude Code, GitHub Copilot, Codex and others. Keep the dashboard open while it works, and you'll see each change as it's saved.

## Set it up

Install the termetry skill where your agent looks for skills. For Claude Code:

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
