// Package prepare turns a pane's frames into the shape its widget reads,
// once per fetch, between the connection and the widget (spec, Widgets and
// data connections: the data path). Today that is one step, pivoting
// series-long rows into wide series; pane-level transforms (filter,
// reduce, group, rename) belong here when they come.
package prepare

import (
	"time"

	"github.com/neilpeterson/termetry/internal/frame"
)

// Want is the shape a widget reads.
type Want string

const (
	// Raw is the frames as the connection returned them (table, heatmap).
	Raw Want = "raw"
	// Series is series-long frames pivoted into wide series; series and
	// table frames pass through (line, stat, bar, pie).
	Series Want = "series"
)

// Frames prepares fs for a widget that wants w, over a window starting at
// start (a pivot's grid starts there, truncated to the grain). It returns
// new frames and never changes fs; an error says why a frame can't be
// prepared (for example frame.ErrNoValues), for the pane's "can't show this
// data" message.
func Frames(fs []frame.Frame, w Want, start time.Time) ([]frame.Frame, error) {
	if w != Series {
		return fs, nil
	}
	out := make([]frame.Frame, len(fs))
	for i, f := range fs {
		if f.Meta.Type != frame.SeriesLong {
			out[i] = f
			continue
		}
		p, err := frame.Pivot(f, start)
		if err != nil {
			return nil, err
		}
		out[i] = p
	}
	return out, nil
}
