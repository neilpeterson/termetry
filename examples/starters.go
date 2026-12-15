package examples

import _ "embed"

// Starter is what `termetry new <name>` writes (#336): a line chart and a
// table on sample data (a demo connection), so something draws at once.
//
//go:embed starter.yaml
var Starter []byte

// StarterBrief is the coding agent's first job on a new dashboard.
const StarterBrief = "This is a new dashboard: its panes draw sample data from the `sample` connection (type demo) until they're pointed at a real source. Start by asking me to describe what I'd like to build: what I want to watch, and where that data lives. Then add the connection it needs, replace the sample panes with real ones on it, and delete the sample connection once nothing uses it."
