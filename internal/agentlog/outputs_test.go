package agentlog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadOutputs(t *testing.T) {
	root := t.TempDir()
	put := func(rel string) {
		p := filepath.Join(root, "operators/alice/collected/raw", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	ts := now.Add(-time.Hour).Format(TSFormat)
	old := now.Add(-48 * time.Hour).Format(TSFormat)
	for _, ext := range []string{"xml", "nmap", "gnmap"} {
		put("nmap/" + ts + "-10.10.20.0-24." + ext)
	}
	put("ffuf/" + ts + "-app.acme.example.json")
	put("exploit/" + ts + "-10.10.20.15")
	put("curl/" + ts + "-10.10.20.16_443.txt")
	put("httpx/" + ts + "-app.acme.example_8443.json")
	put("masscan/" + ts + "-10.10.30.0_24.txt")
	put("nmap/" + old + "-10.0.0.1.xml")
	put("log/" + ts[:11] + "--dev.jsonl")
	put("curl/" + ts + "-covered.out")
	put("notes/readme.txt")

	got := ReadOutputs(root, "alice", now.Add(-6*time.Hour), map[string]bool{"operators/alice/collected/raw/curl/" + ts + "-covered.out": true})
	want := map[string]string{"nmap": "10.10.20.0/24", "ffuf": "app.acme.example", "exploit": "10.10.20.15", "notes": "",
		"curl": "10.10.20.16", "httpx": "app.acme.example", "masscan": "10.10.30.0"}
	if len(got) != len(want) {
		t.Fatalf("got %d records: %+v", len(got), got)
	}
	for _, r := range got {
		w, ok := want[r.Tool]
		if !ok {
			t.Fatalf("unexpected %+v", r)
		}
		if (w == "" && len(r.Targets) != 0) || (w != "" && (len(r.Targets) != 1 || r.Targets[0] != w)) {
			t.Errorf("%s targets %v, want %q", r.Tool, r.Targets, w)
		}
	}
	if got[len(got)-1].Tool != "notes" {
		t.Errorf("not sorted oldest first: %+v", got)
	}
}
