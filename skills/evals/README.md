# Skill evals

Measures how well the agent skill ([skills/termetry](../termetry)) works (#311): whether an agent writes good dashboards with it, compared with the same agent without it.

Each case in [cases/](cases) is a prompt. The harness runs it through Claude Code headless (`claude -p`), with and without the skill installed, several times per model, and grades the dashboard file the agent leaves:

1. **The gate:** `termetry check -json` with no network. The file must load, and no pane may fail for a reason other than its queries. Data is never graded: nothing reaches a real resource.
2. **The file's checks:** no invented IDs (no GUIDs), `<placeholders>` where the case asks for them, then the case's own `expect`: pane types, a query's connection type, kind and fields, regexes on a pane or the file.
3. **Triggering:** with the skill installed, a run passes only if the skill loaded: it can't help until its description fires. Some prompts don't name termetry, to test that. A case with `trigger: false` is an unrelated or near-miss prompt (a Grafana or Workbook dashboard, a bare KQL query): it passes when the skill stays out.

The report gives pass rates with and without the skill per case and model, the lift, cost and turns per run, which checks failed, and which `references/` files were read.

Model runs cost money and vary from run to run, so the harness is never part of `go test ./...`. That only checks the cases: each loads, each case's known-good `example` passes its checks (so a case nobody can pass doesn't read as a weak skill), and a fix case's starting file fails them. Run it on demand, from the repository root:

```sh
go run ./skills/evals                                  # every case, haiku and sonnet, 5 runs each
go run ./skills/evals -models haiku -runs 2            # cheaper
go run ./skills/evals -case 'azure-*' -arms with       # some cases, only with the skill
```

| Flag | Default | |
|---|---|---|
| `-models` | `haiku,sonnet` | models, comma-separated (any `claude --model` value) |
| `-runs` | 5 | runs per case, model and arm |
| `-case` | `*` | a glob on case names |
| `-arms` | `with,without` | with the skill installed, without, or both |
| `-j` | 4 | runs at once |
| `-max-cost` | 10 | stop starting runs once this many US dollars are spent |
| `-timeout` | 6m | one run's time limit |
| `-out` | the system temp folder | where results go; must be outside the repository |

## When to run them

There's no CI: the maintainer runs them, for agent PRs too.

| When | What to run | Rough cost |
|---|---|---|
| After editing the skill (SKILL.md or a reference) | `go run ./skills/evals -models haiku -arms with -case '<affected>*'` | under $1 |
| Before merging a skill PR, or after a larger rewrite | `go run ./skills/evals -models haiku,sonnet -arms with` | about $10 |
| A new model, or every few releases | `go run ./skills/evals -max-cost 40`, the full baseline | about $30 |

Compare a run with [baseline.md](baseline.md), the last full baseline, and replace that file with the new report after each full run. The arm without the skill moves only when the model or termetry changes, never with the skill, so after a skill change `-arms with` is enough: compare it with the baseline's without column. The costs are Claude Code's estimate at API prices; a run signed in to a Claude plan uses the plan's quota instead of a bill.

## When the cases change

- **An agent gets something wrong in real use:** add a case that reproduces it, then fix the skill.
- **A new connector or pane type:** at least one case, with its example.
- **The file format changes:** nothing to remember: `go test` fails when a case's example no longer loads.
- **A case that passes every run with and without the skill, on every model,** measures nothing: make it harder or drop it.

## Results

Each eval writes `<out>/<time>/`: `report.md`, `results.json`, and a folder per run with the agent's workspace (`ws/`) and its transcript, to see why a run failed.

## How a run is isolated

- The workspace is outside the repository, so the agent can't find docs/spec.md or the guides.
- `termetry` on the agent's PATH is built from this checkout, behind a wrapper that sends its network to nowhere. Without the skill, the wrapper also refuses `termetry skills`: an agent finds it in the help and installs the skill itself, and the arm would no longer be a baseline.
- termetry's config, state and cache folders, and the Azure and GitHub CLI sign-ins, point at empty folders. Claude Code keeps its own sign-in.
- The agent may use Read, Write, Edit, Glob, Grep, Skill and `termetry` commands, nothing else, and is told it has no network to data sources and can't ask questions.

Needs `claude` (Claude Code) on PATH and signed in, and Go. macOS and Linux (the wrapper is a shell script).

## Writing a case

A case is `cases/<name>.yaml`. A new connector adds cases, not harness code.

```yaml
about: A latency distribution over time is a heatmap from KQL.   # what it measures
prompt: |
  In latency.yaml, build a termetry dashboard showing how my API's request
  latency is distributed over time...
file: latency.yaml        # the file to grade
seed: |                   # optional: the file as it starts (a "fix this" case)
  ...
expect:
  placeholders: true      # <placeholders> left rather than invented IDs
  panes:                  # each matches at least one pane
    - type: heatmap       # the pane's type
      source: azure       # a query's connection type
      kind: logs          # a query's kind
      query:              # a query's fields; '*' = present
        aggregation: max
      has: _grain         # a regex on the pane's YAML
  avoid:                  # no pane matches any of these
    - kind: logs
  text:                   # regexes the file contains
    - '(?m)^parameters:'
  not_text:               # regexes it doesn't
    - 'ago\('
example: |                # required: a known-good answer; the tests check it passes
  name: latency
  ...
trigger: false            # instead of file, expect and example: the skill shouldn't load
```

Grade what matters, not one answer: a check that only one way of writing the file passes measures the case, not the skill.
