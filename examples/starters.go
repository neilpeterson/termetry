package examples

import _ "embed"

// Starter is what `termetry new <name>` writes (#336, #403): one text pane
// saying how to build it, with e or with the coding agent.
//
//go:embed starter.yaml
var Starter []byte

// StarterBrief is the coding agent's first job on a new dashboard.
const StarterBrief = "This is a new dashboard with one text pane, getting started, that says how to build it. Start by asking me to describe what I'd like to build: what I want to watch, and where that data lives. Then add the connection it needs and the panes on it, and delete the getting started pane once there are real ones."
