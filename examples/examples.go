// Package examples embeds the example dashboard, which `termetry demo` opens
// on built-in data, and the starter `termetry new` writes (#336).
package examples

import _ "embed"

// Cluster is examples/cluster.yaml: a Kubernetes cluster on Prometheus,
// showing most pane types.
//
//go:embed cluster.yaml
var Cluster []byte

// Named is an embedded dashboard, the name `termetry new -from` and `termetry
// demo` know it by, and its file in examples/.
type Named struct {
	Name string
	File string
	YAML []byte
}

// The sample each command opens when none is named.
const (
	DefaultDemo = "cluster"
)

// Samples are the embedded dashboards: the one example.
var Samples = []Named{
	{"cluster", "cluster.yaml", Cluster},
}

// Find returns the sample called name.
func Find(name string) (Named, bool) {
	for _, s := range Samples {
		if s.Name == name {
			return s, true
		}
	}
	return Named{}, false
}

// Names are the samples' names, in order.
func Names() []string {
	out := make([]string, len(Samples))
	for i, s := range Samples {
		out[i] = s.Name
	}
	return out
}
