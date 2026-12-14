<!-- The last full baseline: replaced by each full run (go run ./skills/evals -max-cost 40). -->

# Skill evals: baseline

2026-12-13, termetry at af3f025, Claude Code 2.1.332, models haiku and sonnet, 5 runs per case and arm, 24 cases.

420 runs, $29.56

| case | model | with skill | without | lift | skill loaded | ran check |
|---|---|---|---|---|---|---|
| adx-events | haiku | 5/5 | 0/5 | +100% | 5/5 | 5/5 |
| adx-events | sonnet | 5/5 | 0/5 | +100% | 5/5 | 5/5 |
| azure-appservice-metrics | haiku | 5/5 | 3/5 | +40% | 5/5 | 0/5 |
| azure-appservice-metrics | sonnet | 5/5 | 4/5 | +20% | 5/5 | 5/5 |
| azure-capacity-gauge | haiku | 4/5 | 3/5 | +20% | 5/5 | 4/5 |
| azure-capacity-gauge | sonnet | 4/5 | 5/5 | -20% | 5/5 | 5/5 |
| azure-kql-table | haiku | 5/5 | 2/5 | +60% | 5/5 | 5/5 |
| azure-kql-table | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| azure-kql-timeseries | haiku | 5/5 | 0/5 | +100% | 5/5 | 3/5 |
| azure-kql-timeseries | sonnet | 5/5 | 0/5 | +100% | 5/5 | 5/5 |
| azure-latency-heatmap | haiku | 5/5 | 2/5 | +60% | 5/5 | 3/5 |
| azure-latency-heatmap | sonnet | 5/5 | 0/5 | +100% | 5/5 | 5/5 |
| azure-parameters | haiku | 5/5 | 1/5 | +80% | 5/5 | 4/5 |
| azure-parameters | sonnet | 5/5 | 3/5 | +40% | 5/5 | 5/5 |
| azure-stat-total | haiku | 5/5 | 3/5 | +40% | 5/5 | 5/5 |
| azure-stat-total | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| azure-top-operations | haiku | 5/5 | 3/5 | +40% | 5/5 | 5/5 |
| azure-top-operations | sonnet | 5/5 | 4/5 | +20% | 5/5 | 5/5 |
| fix-literal-bin | haiku | 5/5 | 4/5 | +20% | 5/5 | 3/5 |
| fix-literal-bin | sonnet | 5/5 | 2/5 | +60% | 5/5 | 5/5 |
| fix-unknown-key | haiku | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| fix-unknown-key | sonnet | 5/5 | 4/5 | +20% | 5/5 | 5/5 |
| github-ci-failures | haiku | 5/5 | 3/5 | +40% | 5/5 | 4/5 |
| github-ci-failures | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| github-repo-health | haiku | 5/5 | 2/5 | +60% | 5/5 | 5/5 |
| github-repo-health | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| implicit-edit-existing | haiku | 5/5 | 0/5 | +100% | 5/5 | 5/5 |
| implicit-edit-existing | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| implicit-terminal-dashboard | haiku | 3/5 | 0/5 | +60% | 5/5 | 0/5 |
| implicit-terminal-dashboard | sonnet | 4/5 | 3/5 | +20% | 5/5 | 5/5 |
| neg-az-cli | haiku | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-az-cli | sonnet | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-azure-workbook | haiku | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-azure-workbook | sonnet | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-grafana-azure | haiku | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-grafana-azure | sonnet | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-grafana-json | haiku | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-grafana-json | sonnet | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-k8s-manifest | haiku | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-k8s-manifest | sonnet | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-kql-only | haiku | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| neg-kql-only | sonnet | 5/5 | – | – | 0/5 (should be 0) | 0/5 |
| prometheus-pod-cpu | haiku | 5/5 | 1/5 | +80% | 5/5 | 5/5 |
| prometheus-pod-cpu | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| sqlserver-top-queries | haiku | 5/5 | 4/5 | +20% | 5/5 | 5/5 |
| sqlserver-top-queries | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |
| text-runbook | haiku | 5/5 | 0/5 | +100% | 5/5 | 2/5 |
| text-runbook | sonnet | 5/5 | 5/5 | +0% | 5/5 | 5/5 |

Cases that write a file: 175/180 pass with the skill, 101/180 without.

| model | arm | runs | pass | $ per run | turns per run |
|---|---|---|---|---|---|
| haiku | with | 90 | 96% | 0.008 | 7.1 |
| haiku | without | 90 | 40% | 0.011 | 10.3 |
| sonnet | with | 90 | 97% | 0.106 | 6.5 |
| sonnet | without | 90 | 72% | 0.180 | 18.2 |

## Failed checks

| check | with skill | without |
|---|---|---|
| adx-events: loads | 0 | 6 |
| adx-events: pane line adx/kql /_grain/ | 0 | 4 |
| adx-events: termetry check | 0 | 6 |
| agent: error_max_turns | 0 | 2 |
| azure-appservice-metrics: loads | 0 | 3 |
| azure-appservice-metrics: termetry check | 0 | 3 |
| azure-capacity-gauge: loads | 2 | 1 |
| azure-capacity-gauge: pane gauge azure/metrics aggregation=max | 0 | 1 |
| azure-capacity-gauge: termetry check | 2 | 1 |
| azure-kql-table: file | 0 | 1 |
| azure-kql-table: loads | 0 | 2 |
| azure-kql-table: termetry check | 0 | 2 |
| azure-kql-timeseries: lacks /ago\(/ | 0 | 1 |
| azure-kql-timeseries: lacks /bin\(\s*TimeGenerated\s*,\s*\d+[smhd]\s*\)/ | 0 | 4 |
| azure-kql-timeseries: loads | 0 | 5 |
| azure-kql-timeseries: pane line logs /_grain/ | 0 | 5 |
| azure-kql-timeseries: termetry check | 0 | 5 |
| azure-latency-heatmap: loads | 0 | 4 |
| azure-latency-heatmap: pane heatmap logs /_grain/ | 0 | 4 |
| azure-latency-heatmap: termetry check | 0 | 4 |
| azure-parameters: file | 0 | 1 |
| azure-parameters: loads | 0 | 5 |
| azure-parameters: termetry check | 0 | 5 |
| azure-stat-total: loads | 0 | 2 |
| azure-stat-total: termetry check | 0 | 2 |
| azure-top-operations: loads | 0 | 3 |
| azure-top-operations: termetry check | 0 | 3 |
| fix-literal-bin: pane line logs /_grain/ | 0 | 4 |
| fix-unknown-key: loads | 0 | 1 |
| fix-unknown-key: termetry check | 0 | 1 |
| github-ci-failures: file | 0 | 1 |
| github-ci-failures: loads | 0 | 1 |
| github-ci-failures: termetry check | 0 | 1 |
| github-repo-health: loads | 0 | 2 |
| github-repo-health: pane github/prs count=merged | 0 | 1 |
| github-repo-health: pane table github/issues | 0 | 1 |
| github-repo-health: termetry check | 0 | 2 |
| implicit-edit-existing: loads | 0 | 5 |
| implicit-edit-existing: termetry check | 0 | 5 |
| implicit-terminal-dashboard: loads | 3 | 6 |
| implicit-terminal-dashboard: pane azure/metrics | 0 | 1 |
| implicit-terminal-dashboard: termetry check | 3 | 6 |
| prometheus-pod-cpu: loads | 0 | 4 |
| prometheus-pod-cpu: termetry check | 0 | 4 |
| sqlserver-top-queries: loads | 0 | 1 |
| sqlserver-top-queries: termetry check | 0 | 1 |
| text-runbook: loads | 0 | 5 |
| text-runbook: termetry check | 0 | 5 |

## References read (of 180 runs that loaded the skill)

- adx.md: 10
- azure.md: 38
- github.md: 20
- panes.md: 23
- prometheus.md: 9
- sqlserver.md: 10
