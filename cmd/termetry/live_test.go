package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neilpeterson/termetry/internal/catalog"
	"github.com/neilpeterson/termetry/internal/config"
	"github.com/neilpeterson/termetry/internal/connect"
	connazure "github.com/neilpeterson/termetry/internal/connect/azure"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/guard"
)

// TestLiveSample runs testdata/dashboards/edge.yaml against real Azure (read-only,
// through the guard). It needs TERMETRY_LIVE=1, `az login`, and the resource
// IDs in TERMETRY_AFD (a Front Door profile) and TERMETRY_APIM (an API
// Management service). Never run in CI.
func TestLiveSample(t *testing.T) {
	afd, apim := os.Getenv("TERMETRY_AFD"), os.Getenv("TERMETRY_APIM")
	if os.Getenv("TERMETRY_LIVE") != "1" || afd == "" || apim == "" {
		t.Skip("set TERMETRY_LIVE=1, TERMETRY_AFD and TERMETRY_APIM to run")
	}
	guard.SetAuditPath(t.TempDir() + "/audit.log")
	raw, err := os.ReadFile("../../testdata/dashboards/edge.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := config.Parse(raw, catalog.Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range d.Panes {
		p := &d.Panes[i]
		id := apim
		if strings.Contains(p.Query.String("resource"), "Microsoft.Cdn") {
			id = afd
		}
		p.Query.Set("resource", id)
	}
	if errs := config.Validate(d, catalog.Catalog{}); len(errs) > 0 {
		t.Fatal(errs)
	}
	conn, err := (&connazure.Connector{}).Open(connazure.Type, nil, connect.Env{}) // clients from az login; if they can't be built, each query says why
	if err != nil {
		t.Fatal(err)
	}
	w := data.PresetWindow("4h", time.Now())
	for _, p := range d.Panes {
		ctx, cancel := context.WithTimeout(context.Background(), data.Timeout)
		fs, err := conn.Query(ctx, connect.FromConfig(*p.Query), w)
		cancel()
		if err != nil {
			t.Errorf("%s: %v", p.Title, err)
			continue
		}
		for _, f := range fs {
			var labels []string
			for _, fl := range f.Fields {
				for k, v := range fl.Labels {
					labels = append(labels, k+"="+v)
				}
			}
			t.Logf("%s: %d rows, %d fields %v, capped %d", p.Title, f.Len(), len(f.Fields), labels, f.Meta.Capped)
			if f.Len() == 0 {
				t.Errorf("%s: no data", p.Title)
			}
		}
	}
	log, _ := os.ReadFile(guard.AuditPath())
	if strings.Contains(string(log), "BLOCK") || strings.Count(string(log), "allow") < 3 {
		t.Errorf("audit log:\n%s", log)
	}
}
