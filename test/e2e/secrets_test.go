package e2e

import (
	"encoding/json"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func TestSyncRefusesToUploadDeviceKey(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	creds := ops["alice"].Credentials()
	other := ops["bob"].Credentials()
	a := openVault(t, ops["alice"], "acme")
	a.s.Secrets = func() [][]byte { return vaultsync.SecretNeedles(creds.KeyPEM) }
	quoted, _ := json.Marshal(map[string]string{"key": creds.KeyPEM})
	a.write("operators/alice/leak.md", "found this:\n"+creds.KeyPEM)
	a.write("operators/alice/leak.json", string(quoted))
	a.write("operators/alice/target-key.md", other.KeyPEM)
	a.write("operators/alice/notes.md", "nothing secret")
	r := a.cycle()
	if r.Skipped != 2 || r.Pushed != 2 {
		t.Fatalf("pushed %d, skipped %d; logs %v", r.Pushed, r.Skipped, a.logs)
	}
	snap, err := ops["bob"].Snapshot(ctx, "acme")
	must(t, err)
	for _, f := range snap.Files {
		if f.Path == "operators/alice/leak.md" || f.Path == "operators/alice/leak.json" {
			t.Fatalf("device key reached the server in %s", f.Path)
		}
	}
	if r := a.cycle(); r.Skipped != 0 || r.Pushed != 0 {
		t.Fatalf("second cycle retried the skipped files: %+v", r)
	}
}
