// Command evals measures how well the termetry agent skill (skills/termetry)
// works (#311): it runs each case's prompt through an AI agent with and
// without the skill installed, grades the dashboard file the agent leaves
// (never its data), and reports pass rates. Model runs cost money and vary
// from run to run, so it is never part of `go test ./...`: run it on demand
// from the repository root.
//
//	go run ./skills/evals [-models haiku,sonnet] [-runs 3] [-case '*'] [-j 4] [-max-cost 10]
//
// See skills/evals/README.md.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Run is one agent run of one case, model and arm.
type Run struct {
	Case   string  `json:"case"`
	Model  string  `json:"model"`
	Skill  bool    `json:"skill"` // the arm: skill installed or not
	N      int     `json:"n"`
	Dir    string  `json:"dir"`
	Trace  Trace   `json:"trace"`
	Checks []Check `json:"checks"`
	Pass   bool    `json:"pass"`
}

func main() {
	models := flag.String("models", "haiku,sonnet", "comma-separated models to run")
	runs := flag.Int("runs", 5, "runs per case, model and arm")
	glob := flag.String("case", "*", "run only cases whose name matches this glob")
	jobs := flag.Int("j", 4, "agent runs at once")
	maxCost := flag.Float64("max-cost", 10, "stop starting runs once this many US dollars are spent")
	arms := flag.String("arms", "with,without", "which arms to run: with (the skill installed), without, or with,without")
	timeout := flag.Duration("timeout", 6*time.Minute, "one run's time limit")
	outDir := flag.String("out", filepath.Join(os.TempDir(), "termetry-evals"), "where results go: a folder per run of evals; keep it outside the repository")
	flag.Parse()
	if err := run(*models, *runs, *glob, *jobs, *maxCost, *arms, *timeout, *outDir); err != nil {
		fmt.Fprintln(os.Stderr, "evals:", err)
		os.Exit(1)
	}
}

func run(models string, runs int, glob string, jobs int, maxCost float64, armList string, timeout time.Duration, outDir string) error {
	if _, err := os.Stat("skills/evals/cases"); err != nil {
		return fmt.Errorf("run from the repository root: %w", err)
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return fmt.Errorf("claude (Claude Code) isn't on PATH")
	}
	cases, err := loadCases("skills/evals/cases", glob)
	if err != nil {
		return err
	}
	// Workspaces live outside the repository: an agent in one would find
	// docs/spec.md and the guides by looking up, and the arm without the
	// skill would be reading termetry's knowledge anyway.
	out, err := filepath.Abs(filepath.Join(outDir, time.Now().Format("20060102-150405")))
	if err != nil {
		return err
	}
	if repo, err := filepath.Abs("."); err == nil && strings.HasPrefix(out, repo+string(filepath.Separator)) {
		return fmt.Errorf("-out %s is inside the repository: the agent would read its docs", outDir)
	}
	termetry, err := buildTermetry(out)
	if err != nil {
		return err
	}
	var withArm, withoutArm bool
	for _, a := range strings.Split(armList, ",") {
		switch strings.TrimSpace(a) {
		case "with":
			withArm = true
		case "without":
			withoutArm = true
		default:
			return fmt.Errorf("-arms: %q is not with or without", a)
		}
	}

	var todo []Run
	for _, c := range cases {
		for _, m := range strings.Split(models, ",") {
			m = strings.TrimSpace(m)
			for _, skill := range []bool{true, false} {
				// Without the skill, whether it triggers means nothing.
				if (skill && !withArm) || (!skill && (!withoutArm || !c.ShouldTrigger())) {
					continue
				}
				for n := 1; n <= runs; n++ {
					todo = append(todo, Run{Case: c.Name, Model: m, Skill: skill, N: n,
						Dir: filepath.Join(out, c.Name, m, arm(skill)+fmt.Sprint("-", n))})
				}
			}
		}
	}
	byName := map[string]Case{}
	for _, c := range cases {
		byName[c.Name] = c
	}
	fmt.Fprintf(os.Stderr, "%d runs of %d cases; results in %s\n", len(todo), len(cases), out)

	var (
		mu      sync.Mutex
		spent   float64
		done    []Run
		skipped int
		wg      sync.WaitGroup
		queue   = make(chan Run)
		ag      = claude{}
	)
	for range max(jobs, 1) {
		wg.Go(func() {
			for r := range queue {
				mu.Lock()
				over := spent >= maxCost
				if over {
					skipped++
				}
				mu.Unlock()
				if over {
					continue
				}
				r = runOne(ag, byName[r.Case], r, termetry, timeout)
				mu.Lock()
				spent += r.Trace.CostUSD
				done = append(done, r)
				fmt.Fprintf(os.Stderr, "%3d/%d  %-28s %-7s %-7s %s  $%.3f\n", len(done), len(todo), r.Case, r.Model, arm(r.Skill), mark(r.Pass), r.Trace.CostUSD)
				mu.Unlock()
			}
		})
	}
	for _, r := range todo {
		queue <- r
	}
	close(queue)
	wg.Wait()

	sort.Slice(done, func(i, j int) bool { return done[i].Dir < done[j].Dir })
	data, _ := json.MarshalIndent(done, "", "  ")
	if err := os.WriteFile(filepath.Join(out, "results.json"), data, 0o644); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(out, "report.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	report(io.MultiWriter(os.Stdout, f), cases, done, spent, skipped)
	return nil
}

func arm(skill bool) string {
	if skill {
		return "with"
	}
	return "without"
}

func mark(pass bool) string {
	if pass {
		return "pass"
	}
	return "FAIL"
}

// buildTermetry builds the binary the agent and the grader use, behind a
// wrapper that sends its network to nowhere: a query can never reach a
// real resource, whatever the agent writes.
func buildTermetry(out string) (string, error) {
	bin := filepath.Join(out, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return "", err
	}
	real := filepath.Join(bin, "termetry-real")
	if b, err := exec.Command("go", "build", "-o", real, "./cmd/termetry").CombinedOutput(); err != nil {
		return "", fmt.Errorf("building termetry: %v\n%s", err, b)
	}
	wrapper := filepath.Join(bin, "termetry")
	// Without the skill, `termetry skills` is refused too: an agent finds
	// it in the help and installs the skill itself, and the arm would no
	// longer be a baseline.
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = skills ] && [ -n \"$TERMETRY_EVAL_NO_SKILL\" ]; then echo \"termetry: unknown command skills\" >&2; exit 2; fi\n" +
		"export HTTPS_PROXY=http://127.0.0.1:9 HTTP_PROXY=http://127.0.0.1:9 https_proxy=http://127.0.0.1:9 http_proxy=http://127.0.0.1:9 NO_PROXY= no_proxy=\n" +
		"exec '" + real + "' \"$@\"\n"
	return wrapper, os.WriteFile(wrapper, []byte(script), 0o755)
}

// runOne sets up a workspace, runs the agent in it and grades the result.
func runOne(ag agent, c Case, r Run, termetry string, timeout time.Duration) Run {
	ws := filepath.Join(r.Dir, "ws")
	home := filepath.Join(r.Dir, "env")
	env := isolatedEnv(home, filepath.Dir(termetry))
	if !r.Skill {
		env = append(env, "TERMETRY_EVAL_NO_SKILL=1")
	}
	fail := func(err error) Run {
		r.Trace.Error = err.Error()
		return r
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return fail(err)
	}
	if c.Seed != "" {
		if err := os.WriteFile(filepath.Join(ws, c.File), []byte(c.Seed), 0o644); err != nil {
			return fail(err)
		}
	}
	if r.Skill {
		cmd := exec.Command(termetry, "skills", "install", "-dir", ag.SkillsDir())
		cmd.Dir, cmd.Env = ws, env
		if b, err := cmd.CombinedOutput(); err != nil {
			return fail(fmt.Errorf("installing the skill: %v: %s", err, b))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	t, err := ag.Run(ctx, ws, c.Prompt, r.Model, env, filepath.Join(r.Dir, "transcript.jsonl"))
	if err != nil {
		return fail(err)
	}
	r.Trace = t
	if !c.ShouldTrigger() {
		r.Checks = []Check{{Name: "skill not loaded", Pass: !t.Triggered}}
	} else {
		r.Checks = grade(c, ws, termetry, env)
		if r.Skill { // the skill can only help once its description fires
			r.Checks = append([]Check{{Name: "skill loaded", Pass: t.Triggered}}, r.Checks...)
		}
	}
	// A file left is graded even when the agent ran out of turns.
	r.Pass = len(r.Checks) > 0
	for _, ch := range r.Checks {
		r.Pass = r.Pass && ch.Pass
	}
	return r
}

// isolatedEnv keeps a run away from the user's dashboards, settings,
// cache and Azure and GitHub sign-ins, while the agent keeps its own.
func isolatedEnv(home, bin string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "PATH", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "AZURE_CONFIG_DIR", "GH_CONFIG_DIR",
			"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "AZURE_CLIENT_ID", "AZURE_CLIENT_SECRET", "AZURE_TENANT_ID":
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"XDG_CONFIG_HOME="+filepath.Join(home, "config"),
		"XDG_STATE_HOME="+filepath.Join(home, "state"),
		"XDG_CACHE_HOME="+filepath.Join(home, "cache"),
		"AZURE_CONFIG_DIR="+filepath.Join(home, "azure"),
		"GH_CONFIG_DIR="+filepath.Join(home, "gh"),
	)
}

// report writes pass rates per case and model, with and without the
// skill, then which checks failed and which references were read.
func report(w io.Writer, cases []Case, runs []Run, spent float64, skipped int) {
	type key struct {
		c, m  string
		skill bool
	}
	type tally struct{ pass, n, trig, check int }
	t := map[key]*tally{}
	var models []string
	for _, r := range runs {
		k := key{r.Case, r.Model, r.Skill}
		if t[k] == nil {
			t[k] = &tally{}
		}
		t[k].n++
		if r.Pass {
			t[k].pass++
		}
		if r.Trace.Triggered {
			t[k].trig++
		}
		if r.Trace.RanCheck {
			t[k].check++
		}
		if !slices.Contains(models, r.Model) {
			models = append(models, r.Model)
		}
	}
	rate := func(a *tally, f func(*tally) int) string {
		if a == nil || a.n == 0 {
			return "–"
		}
		return fmt.Sprintf("%d/%d", f(a), a.n)
	}
	pass := func(a *tally) int { return a.pass }
	fmt.Fprintf(w, "# Skill evals\n\n%d runs, $%.2f", len(runs), spent)
	if skipped > 0 {
		fmt.Fprintf(w, ", %d runs not started (the -max-cost limit)", skipped)
	}
	fmt.Fprint(w, "\n\n| case | model | with skill | without | lift | skill loaded | ran check |\n|---|---|---|---|---|---|---|\n")
	totals := map[bool]*tally{true: {}, false: {}}
	for _, c := range cases {
		for _, m := range models {
			wi, wo := t[key{c.Name, m, true}], t[key{c.Name, m, false}]
			if wi == nil && wo == nil {
				continue
			}
			lift := "–"
			if wi != nil && wo != nil && wi.n > 0 && wo.n > 0 {
				lift = fmt.Sprintf("%+.0f%%", 100*(float64(wi.pass)/float64(wi.n)-float64(wo.pass)/float64(wo.n)))
			}
			trig := rate(wi, func(a *tally) int { return a.trig })
			if !c.ShouldTrigger() {
				trig += " (should be 0)"
			}
			fmt.Fprintf(w, "| %s | %s | %s | %s | %s | %s | %s |\n", c.Name, m, rate(wi, pass), rate(wo, pass), lift, trig, rate(wi, func(a *tally) int { return a.check }))
			for skill, a := range map[bool]*tally{true: wi, false: wo} {
				if a != nil && c.ShouldTrigger() {
					totals[skill].pass += a.pass
					totals[skill].n += a.n
				}
			}
		}
	}
	fmt.Fprintf(w, "\nCases that write a file: %s pass with the skill, %s without.\n", rate(totals[true], pass), rate(totals[false], pass))

	// What the skill costs or saves: a run that knows the format takes
	// fewer turns.
	fmt.Fprint(w, "\n| model | arm | runs | pass | $ per run | turns per run |\n|---|---|---|---|---|---|\n")
	for _, m := range models {
		for _, skill := range []bool{true, false} {
			var n, p, turns int
			var cost float64
			for _, r := range runs {
				if r.Model == m && r.Skill == skill && byCase(cases, r.Case).ShouldTrigger() {
					n++
					turns += r.Trace.Turns
					cost += r.Trace.CostUSD
					if r.Pass {
						p++
					}
				}
			}
			if n > 0 {
				fmt.Fprintf(w, "| %s | %s | %d | %d%% | %.3f | %.1f |\n", m, arm(skill), n, 100*p/n, cost/float64(n), float64(turns)/float64(n))
			}
		}
	}

	fails := map[string]map[bool]int{}
	for _, r := range runs {
		if r.Trace.Error != "" && !r.Pass {
			addFail(fails, "agent: "+r.Trace.Error, r.Skill)
		}
		for _, ch := range r.Checks {
			if !ch.Pass {
				addFail(fails, r.Case+": "+ch.Name, r.Skill)
			}
		}
	}
	if len(fails) > 0 {
		fmt.Fprint(w, "\n## Failed checks\n\n| check | with skill | without |\n|---|---|---|\n")
		for _, k := range sortedKeys(fails) {
			fmt.Fprintf(w, "| %s | %d | %d |\n", k, fails[k][true], fails[k][false])
		}
	}
	refs := map[string]int{}
	n := 0
	for _, r := range runs {
		if r.Skill && r.Trace.Triggered {
			n++
			for _, f := range r.Trace.References {
				refs[f]++
			}
		}
	}
	if n > 0 {
		fmt.Fprintf(w, "\n## References read (of %d runs that loaded the skill)\n\n", n)
		for _, k := range sortedKeys(refs) {
			fmt.Fprintf(w, "- %s: %d\n", k, refs[k])
		}
		if len(refs) == 0 {
			fmt.Fprintln(w, "None: SKILL.md was enough.")
		}
	}
}

func byCase(cases []Case, name string) Case {
	for _, c := range cases {
		if c.Name == name {
			return c
		}
	}
	return Case{}
}

func addFail(m map[string]map[bool]int, k string, skill bool) {
	if m[k] == nil {
		m[k] = map[bool]int{}
	}
	m[k][skill]++
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
