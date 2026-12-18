package importer

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Visal-Sok/task-tracker/internal/config"
	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/tracker"
)

const history = `Index of notes on shipped, closed or parked work. See [release state](project_prod.md).

## Billing and Odoo
- [billables export](project_billables_export.md) — Billables XLSX export mirroring the product export
- [billing profile query spec](project_billing_profile_query_spec.md) — BillingProfile query surface — BUILT + committed

## CFS
- [cfs storage](project_cfs_storage.md)

## Something new
- [odd one](project_odd.md) — no mapped tag
`

const memory = `# Memory

## Current state
- In flight: [Table Query V2](project_table_query_v2.md) · [Direct calls](project_direct.md) · [Pick zone + top-ups](project_pick_zone.md) · [Coherence audit / hubs](project_coherence.md)
- Built, awaiting prod: [Portal dashboard](project_portal_dashboard.md) · [Portal product performance](project_portal_perf.md) — repeat the §5.13 check on prod first
- Some other line: [Not imported](project_no.md)
`

func TestParseHistory(t *testing.T) {
	es := ParseHistory(strings.NewReader(history))
	if len(es) != 4 {
		t.Fatalf("%d entries: %+v", len(es), es)
	}
	want := Entry{Title: "billing profile query spec", Note: "project_billing_profile_query_spec.md",
		Desc: "BillingProfile query surface — BUILT + committed", Section: "Billing and Odoo", Status: "done",
		Tags: []string{"imported", "billing"}}
	if !reflect.DeepEqual(es[1], want) {
		t.Fatalf("got  %+v\nwant %+v", es[1], want)
	}
	if es[2].Desc != "" || !reflect.DeepEqual(es[2].Tags, []string{"imported", "cfs"}) {
		t.Fatalf("%+v", es[2])
	}
	if !reflect.DeepEqual(es[3].Tags, []string{"imported"}) {
		t.Fatalf("unmapped section tags %v", es[3].Tags)
	}
}

func TestParseMemorySplitsDots(t *testing.T) {
	es := ParseMemory(strings.NewReader(memory))
	if len(es) != 6 {
		t.Fatalf("%d entries: %+v", len(es), es)
	}
	if es[2].Title != "Pick zone + top-ups" || es[2].Note != "project_pick_zone.md" || es[2].Status != "doing" || es[2].Desc != "" {
		t.Fatalf("%+v", es[2])
	}
	if es[3].Title != "Coherence audit / hubs" {
		t.Fatalf("%+v", es[3])
	}
	for _, e := range es[4:] {
		if e.Status != "doing" || e.Desc != "repeat the §5.13 check on prod first" || !reflect.DeepEqual(e.Tags, []string{"imported", "awaiting-prod"}) {
			t.Fatalf("%+v", e)
		}
	}
}

func setup(t *testing.T) *tracker.Tracker {
	t.Helper()
	root := filepath.Join(t.TempDir(), "root")
	st := store.Store{Root: root}
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "wms"), 0o755)
	os.WriteFile(filepath.Join(root, "wms", "project.yaml"), []byte("name: wms\npaths: [/w/wms]\ntags: [billing, cfs]\n"), 0o644)
	cfg, _ := config.Load(root)
	return &tracker.Tracker{Cfg: cfg, Store: st}
}

func entries() []Entry {
	return append(ParseHistory(strings.NewReader(history)), ParseMemory(strings.NewReader(memory))...)
}

func TestImportCreatesArchivedEpics(t *testing.T) {
	tr := setup(t)
	var out bytes.Buffer
	n, err := Import(tr, "wms", "/home/u/wms/.memory", entries(), false, &out)
	if err != nil || n != 10 {
		t.Fatalf("added %d %v\n%s", n, err, out.String())
	}
	all, _, _ := tr.Store.All("wms")
	if len(all) != 10 {
		t.Fatalf("%d items", len(all))
	}
	done, doing := 0, 0
	for _, x := range all {
		if x.Type != "epic" || x.ClaimedBy != "" || x.Jira {
			t.Fatalf("%+v", x)
		}
		switch x.Status {
		case "done":
			done++
			if !store.IsArchived(x) {
				t.Fatalf("%s not archived", x.ID)
			}
		case "doing":
			doing++
			if store.IsArchived(x) {
				t.Fatalf("%s archived", x.ID)
			}
		}
	}
	if done != 4 || doing != 6 {
		t.Fatalf("done %d doing %d", done, doing)
	}
	e, _ := tr.Store.Get("wms-2")
	if e.Section("Summary") != "Imported from memory; see /home/u/wms/.memory/project_billing_profile_query_spec.md." {
		t.Fatalf("summary %q", e.Section("Summary"))
	}
	if !strings.HasPrefix(e.Body, "BillingProfile query surface — BUILT + committed\n\nMemory note: /home/u/wms/.memory/project_billing_profile_query_spec.md\n") {
		t.Fatalf("body %q", e.Body)
	}
	if !strings.Contains(e.Body, "(import)") {
		t.Fatalf("log actor: %q", e.Body)
	}
	hits, _, _ := tr.Find("wms", "pick zone")
	if len(hits) != 1 || hits[0].Task.Status != "doing" {
		t.Fatalf("hits %+v", hits)
	}
}

func TestImportIdempotent(t *testing.T) {
	tr := setup(t)
	var out bytes.Buffer
	Import(tr, "wms", "/m", entries(), false, &out)
	n, err := Import(tr, "wms", "/m", entries(), false, &out)
	if err != nil || n != 0 {
		t.Fatalf("second import added %d %v", n, err)
	}
	all, _, _ := tr.Store.All("wms")
	if len(all) != 10 {
		t.Fatalf("%d items", len(all))
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	tr := setup(t)
	before, _ := exec.Command("git", "-C", tr.Store.Root, "rev-parse", "HEAD").Output()
	var out bytes.Buffer
	n, err := Import(tr, "wms", "/m", entries(), true, &out)
	if err != nil || n != 10 {
		t.Fatalf("dry run counted %d %v", n, err)
	}
	after, _ := exec.Command("git", "-C", tr.Store.Root, "rev-parse", "HEAD").Output()
	if string(before) != string(after) {
		t.Fatal("dry run committed")
	}
	if all, _, _ := tr.Store.All("wms"); len(all) != 0 {
		t.Fatalf("dry run wrote %d items", len(all))
	}
	if !strings.Contains(out.String(), "Pick zone + top-ups") {
		t.Fatalf("dry run output %q", out.String())
	}
}
