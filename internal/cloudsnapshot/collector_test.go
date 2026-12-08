package cloudsnapshot

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/demo"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

func TestCollectorSnapshotDoesNotExportHermesAlias(t *testing.T) {
	d := buildDemo(t, "fixture-private-hermes-alias")
	rendered, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(rendered, []byte("fixture-private-hermes-alias")) {
		t.Fatal("fixture did not exercise custom Hermes alias")
	}
	snapshot, err := FromDashboard(d)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(payload, []byte("fixture-private-hermes-alias")) {
		t.Fatal("private tool alias exported")
	}
	for _, period := range periods {
		var hermes int64
		for i, a := range snapshot.Accounts {
			u := a.Usage[period]
			if u.Total != d.Accounts[i].Usage[period].Total {
				t.Fatalf("%s: total changed", period)
			}
			hermes += u.Tools["Hermes"].Output
		}
		if hermes <= 0 {
			t.Fatalf("%s: Hermes totals lost", period)
		}
	}
}

func buildDemo(t *testing.T, alias string) web.Data {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	now := time.Date(2026, 1, 15, 3, 0, 0, 0, time.UTC)
	if err := demo.Seed(s, now); err != nil {
		t.Fatal(err)
	}
	c := demo.Config()
	c.Hermes[0].Name = alias
	d, err := web.Build(s.DB, c, now)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
