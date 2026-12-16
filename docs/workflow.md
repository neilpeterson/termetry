# Workflow

How work moves through termetry: from a rough note to an issue, a PR and a merge. The dispatcher's repeated steps are project skills in `.claude/skills/` (`/triage`, `/decide`). This file is for the maintainer and the dispatcher session (the one Claude session that files issues, starts work and checks status). Agents that implement an issue need only [AGENTS.md](../AGENTS.md).

The maintainer reviews on GitHub. A local session merges its own PR once CI passes (see AGENTS.md); spec-only PRs and GitHub agents' PRs are the maintainer's to merge. Everything else runs through the dispatcher using `gh`.

## The contract

The same rules for every change, with no exceptions:

1. **Every PR belongs to an issue,** docs and process changes included: file a one-line issue first. The PR that finishes the issue says `Closes #n`; a spec PR that records a decision ahead of the build says `Refs #n`. A PR takes its issue's `bug` or `enhancement` label: the release notes are grouped by it.
2. **A PR opens only from an `agent-ready` issue,** whoever builds it: a GitHub agent, a local session, or the maintainer with a session.
3. **The label says whether it's decided** (`needs-info` → `needs-design` → `agent-ready`). **The assignee says who's working on it.**
4. **Building starts only on an `agent-ready` issue that is unassigned and not blocked,** and whoever starts assigns it first: an agent assigns itself, the maintainer assigns a GitHub agent, a local session assigns the maintainer. The one thing done on a `needs-design` issue is hands-on design with the maintainer, which is iterating, not a PR.

## Labels

| Label | Meaning | Who sets it |
|---|---|---|
| `agent-ready` | Decided: the issue has a spec section and "done when" checks, so it can be built. Whether someone is already on it is the assignee's job, not the label's. | Maintainer (or a session on the maintainer's say-so) |
| `needs-design` | A problem without a decided answer. No agent works on it, however small it looks. | Maintainer or dispatcher at triage |
| `needs-info` | Can't act yet: can't reproduce, or a question is open. The issue says what's missing. | Anyone, including an implementing agent that's blocked |
| `bug` / `enhancement` | Kind of work. | At triage |

Each open issue has exactly one of `agent-ready`, `needs-design`, `needs-info`.

## Capture and triage

Don't stop to fix things while testing the app.

1. **Capture.** Dump notes into the dispatcher session as you go, one rough line each ("filter resets when I switch subscription", "table shows `&amp;`"). Add steps or a screenshot when it helps.
2. **Triage.** Ask the dispatcher to triage the batch (`/triage`). It merges duplicates, checks each note against [spec.md](spec.md) and the open issues, and sorts it:
   - clear expected vs actual behavior → `agent-ready`
   - "what should this do?" → `needs-design`
   - can't reproduce or missing detail → `needs-info`
3. **Review the draft.** The dispatcher shows titles, labels, the spec section and "done when" checks for each item before creating anything. Fix or drop items in one pass.
4. **Create.** The dispatcher files them with `gh`, using the shape of the issue templates, unassigned.

`gh` can't attach images: for an issue that needs a screenshot, drag it into the issue on GitHub.

## needs-design, end to end

A `needs-design` issue is settled one of two ways. **Hands-on** (the usual one, for anything you want to see before deciding: layout, look, keys): you and a local session iterate on the real build until you like it, and it ships in one PR. **Handed off** (for decisions you can make on paper, or work you'd rather not drive yourself): the decision goes into the spec first and an agent builds it.

### Hands-on

1. **Start.** Say "let's work on #n" in a local session. It assigns the issue to the maintainer and creates branch `issue-<n>-<slug>` in its own worktree, so `main` and other work stay untouched. The issue keeps `needs-design` while you iterate.
2. **Iterate.** The session proposes options and changes the real code; you run `go run ./cmd/termetry <dashboard>` from the worktree, look, and react. Repeat. Nothing is committed until you say it's right; a dead end is just a branch that's never merged.
3. **Ship.** When you say it's right, the session writes the decided behavior into docs/spec.md (exact enough to rebuild: sizes, keys, edge cases), updates tests, rewrites the issue's "done when" checks to match, relabels `needs-design` → `agent-ready`, then opens one PR with code and spec together, `Closes #n`. Review is checking that the spec text says what you chose; you've already seen it run.

The spec-first rule below exists because a handed-off agent never talked to you. When you designed it yourself, the working build is the decision, and code and spec land together.

### Handed off

1. **The issue states the problem, not the answer:** what's wrong, what triggered it, known constraints (for example "must work in a narrow terminal"). No "done when" yet.
2. **Explore interactively.** Open a chat session on the issue. Claude proposes two or three options; try them on a throwaway branch of the real build, where attempts cost nothing. For a genuinely unclear call, have two agents each build one option and compare. Don't hold the design conversation in issue comments: it's too slow. The issue is the bookmark.
3. **Decide, then write it down** (`/decide`):
   - Rewrite the issue body: link the spec section, add the "done when" checks, and comment one paragraph on what was decided and why.
   - Relabel `needs-design` → `agent-ready`, and leave it unassigned.
   - Update the spec section with the decided behavior and open a small spec-only PR that says `Refs #n`. Merging it is the design sign-off. The issue's notes say "Blocked by" that PR, so nobody builds it before the spec lands.
4. **Hand it off.** Once the spec PR merges, it's a normal issue: an agent (or the maintainer assigning one) picks it up. Review the PR against the spec section: "does it match what we decided?", not deciding again.
5. **If the built version feels wrong,** don't patch it through review comments. Close or park the PR, flip the issue back to `needs-design`, unassign it, add a note on what felt off, and go back to step 2. The spec is corrected along with the decision.

Two rules: nothing in `needs-design` goes to an agent; a decision made in chat isn't real until it's in the spec.

## Running work in parallel

- Pick issues that touch different packages (see [architecture.md](architecture.md)). Three issues in three packages run cleanly in parallel; three that all edit the table pane conflict.
- **Cloud agents:** assign the GitHub agent to each issue; the assignment is what marks the issue taken. Each opens its own PR. Nothing runs locally.
- **Local sessions:** one Claude session per issue, each in its own git worktree and branch, with the issue assigned to the maintainer. Never one session juggling several issues.
- The dispatcher starts the work and reports status (open PRs, CI state); it doesn't implement.
- Merge one PR at a time, smallest first. After each merge, the others rebase and CI reruns. If two PRs conflict, the agent on the later one rebases and fixes it; don't hand-resolve it.
- Watch shared files: `docs/spec.md`, `go.mod`, `go.sum`. Sequence issues that both change them, or land the spec change first in its own PR.

Review is the bottleneck, not coding: keep issues small.

## Guarantees

Rules in AGENTS.md are requests; repository settings are guarantees.

- `main` is protected: changes arrive by PR, the three CI jobs must pass, and a PR needs an approving review. No force pushes or deletion. The maintainer, as admin, can merge their own PRs without a second reviewer (GitHub doesn't allow approving your own PR), and so can a local session, which signs in as the maintainer: it merges its own PR with `--admin` once the CI jobs pass. A GitHub agent's PR waits for the maintainer's approval.
- CI enforces `gofmt`, `go vet`, `go test ./...` and the build on Linux, macOS and Windows, so those rules don't need repeating in prose.
- A GitHub agent app gets only contents, pull requests and issues permissions, never admin.

## Improving the process

When an agent does something wrong, add one line to AGENTS.md about that specific mistake. Don't write rules for cases that haven't happened.
