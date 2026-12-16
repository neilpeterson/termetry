# termetry

Terminal (TUI) dashboards for telemetry: Grafana in the terminal. Run `termetry <dashboard>` and a dashboard renders in the terminal; today it reads Azure Monitor metrics and Log Analytics KQL queries.

**Where it's going:** Grafana in the terminal, for any telemetry source. Azure is the first source, not the boundary, and the product will likely be renamed or spun off. Build toward that: keep the core, the file format and new features source-neutral, and ask of every design "would this still be right if Azure were one connector of five?" Read the Direction section of [docs/spec.md](docs/spec.md) before designing anything.

Before starting any work, read:
- [docs/spec.md](docs/spec.md): what termetry does. It is the source of truth; the code is rebuilt from it.
- [docs/architecture.md](docs/architecture.md): packages, interfaces, testing and the rules for working in parallel.
- The [GitHub issue](https://github.com/neilpeterson/termetry/issues) you're working on. All work is tracked as issues; see Working with GitHub below.

How issues are triaged, designed and run in parallel: [docs/workflow.md](docs/workflow.md) (for the maintainer and the dispatcher session; not needed to implement an issue).

Writing or changing a connector: [docs/connectors.md](docs/connectors.md), the connector contract.

Original design and rationale: [docs/design.md](docs/design.md).

## Stack (decided)

- **Go**, single static binary, installed with `go install` / `go build`.
- **Bubble Tea** (app loop), **Lip Gloss** (styling/layout). Charts are custom widgets, not a chart library.
- **Official Azure SDK for Go**: `azidentity` (`DefaultAzureCredential`, reuses `az login`), `azlogs` (KQL), `azmetrics` (batch metrics).
- Dashboards are **YAML files**.

Go was chosen over Rust because the Go Azure SDK is mature and covers Monitor query/metrics; the tool is network-bound, so rendering speed is not a differentiator.

## Visual target

The look is the product: slick, modern and smooth. See the Chart styles and Pane types sections of [docs/spec.md](docs/spec.md) for detail.
- Smooth line charts: monotone curves (no overshoot), a gradient area fill that fades into an owned dark background, errors drawn in front, last-value tags, a hairline grid.
- Charts draw one way, chosen by the terminal (#154): `pixels` draws real anti-aliased images through the Kitty graphics protocol where the terminal supports it, and eighth-block text (`blocks`) everywhere else. There is no style setting.
- Rounded boxes (`╭╮╰╯`) with titles inset into the top border; a dim caption in the bottom border.
- Two text tones: dim labels, bright right-aligned values.
- Gradient meters (per-cell color along the bar) in tables.
- Truecolor only.
- Themes are first-class: panes reference a theme (a 3-stop gradient) for their look. Meaning never comes from the theme: status colors (ok, info, warn, error) and the categorical palette are fixed in every theme (#111).

## Performance rules

- Fetch all tiles concurrently; render each tile as its data arrives.
- Use a fixed grain per range that matches the Azure portal (see the line pane in docs/spec.md), so values don't change with window width.
- Disk cache with stale-while-revalidate; show cached data instantly on launch.
- Batch metrics via `metrics:getBatch` (up to 50 resources/call).
- Redraw only on data, resize, or input events.

## Working with GitHub

Use the `gh` CLI for issues and PRs in [neilpeterson/termetry](https://github.com/neilpeterson/termetry). The full contract is in docs/workflow.md; for an implementing agent it comes down to:
- Every PR belongs to an issue. No issue, no PR: ask for one.
- Take only an issue that is labeled `agent-ready`, has no assignee, and doesn't say "Blocked by" an issue or PR that is still open. Assign it to yourself before starting. Never work on `needs-design` or `needs-info`.
- One issue per branch and PR. Branch: `issue-<n>-<slug>`. Never commit to main.
- The PR body starts with `Closes #<n>` and copies the issue's "done when" checks, ticked. The PR takes the issue's `bug` or `enhancement` label (release notes are grouped by it).
- Before pushing: `gofmt`, `go vet` and `go test ./...` must pass.
- Don't change docs/spec.md in an implementation PR. If the spec looks wrong or incomplete, stop and comment on the issue. (A hands-on design session with the maintainer is different: code and spec land together; see docs/workflow.md.)
- If the issue is ambiguous or you're blocked: comment with a specific question, add `needs-info`, unassign yourself, and stop. Don't guess.
- A local session merges its own PR once every CI check passes: `gh pr merge <n> --merge --admin` (the admin bypass stands in for the review GitHub won't let the maintainer give their own PR). Not a spec-only PR from `/decide`: its merge is the maintainer's design sign-off. A GitHub agent never merges.
- Never merge another session's or agent's PR, close issues by hand, force-push, or change the `needs-design` / `agent-ready` labels. Those are the maintainer's.
- New work found along the way becomes an issue (or a note to the maintainer), not part of the current PR.

## Conventions

- Never commit secrets, tokens, or subscription-specific IDs; example dashboards use placeholders.
- In a chat session with the maintainer, commit or push only when asked. An agent assigned an issue commits and pushes its own `issue-<n>-<slug>` branch and opens the PR.
- The user guides (README.md and docs/guide/) describe termetry for users and are derived from docs/spec.md, which stays the source of truth. A PR that changes something a user sees (a key, command, flag or file key) updates the guide in the same PR. The agent skill (skills/termetry) is derived the same way: a PR that changes the file format, a pane, a query rule or a `termetry check` message updates it too. Tests check that every doc example validates and that every key, command and flag is listed.
- A decision isn't real until it's in docs/spec.md, with enough detail to rebuild from. A decision handed to an agent lands as its own small spec PR first; one made hands-on with the maintainer lands in the same PR as the code.
- **File format versions:** A change that breaks existing dashboard files (a key renamed or removed, or a key's meaning changed) raises `config.Version` and adds a migration from the previous version in `internal/config/version.go`, with a fixture pair in `internal/config/testdata/migrations/`. Adding a key doesn't. Tests fail if the version, the migrations and the schema disagree. See Versions in docs/spec.md (#108).
- This file (AGENTS.md) is the single source of agent instructions. CLAUDE.md only imports it; edit here.
