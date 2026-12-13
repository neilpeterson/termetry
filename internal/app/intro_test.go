package app

import (
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/render/pixels"
)

// incidentRecorder is a demo connection that records when its incident is
// set to start.
type incidentRecorder struct {
	connect.Connection
	at time.Time
}

func (r *incidentRecorder) StartIncident(at time.Time) { r.at = at }

// TestIntroIncident: closing the welcome card starts the demo's incident 5
// seconds later (#317).
func TestIntroIncident(t *testing.T) {
	m, _, _ := edModelWith(t, pixels.New(false, 8, 16))
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	rec := &incidentRecorder{}
	m.o.Demo, m.o.Now = rec, func() time.Time { return now }
	m.intro = true
	m.closeIntro()
	if want := now.Add(5 * time.Second); !rec.at.Equal(want) {
		t.Fatalf("incident starts at %v, want %v", rec.at, want)
	}
}
