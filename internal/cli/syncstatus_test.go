package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func readStatus(t *testing.T, root string) syncStatus {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, vaultsync.StateDir, StatusFile))
	if err != nil {
		t.Fatal(err)
	}
	var st syncStatus
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatalf("status.json isn't JSON (%v): %s", err, b)
	}
	return st
}

func TestStatusWriter(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, vaultsync.StateDir), 0o700); err != nil {
		t.Fatal(err)
	}
	w := newStatusWriter(root)
	if st := readStatus(t, root); st.State != stSyncing || st.PID != os.Getpid() || st.V != 1 {
		t.Fatalf("starting status: %+v", st)
	}

	w.progress("download", 1, 10)
	w.progress("download", 2, 10)
	w.progress("download", 3, 10)
	deadline := time.Now().Add(2 * time.Second)
	for {
		st := readStatus(t, root)
		if st.Done == 3 && st.Total == 10 && st.Phase == "download" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("held-back progress never written: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}

	w.live(true)
	w.idle(vaultsync.Report{})
	st := readStatus(t, root)
	if st.State != stIdle || st.Done != 0 || st.LastOK == "" || st.Last != nil || st.Seq != 0 {
		t.Fatalf("idle status: %+v", st)
	}
	w.idle(vaultsync.Report{Pulled: 24, Pushed: 3, Conflicts: 1})
	st = readStatus(t, root)
	if st.Seq != 1 || st.Last == nil || st.Last.Pulled != 24 || st.Last.Pushed != 3 || st.Last.Conflicts != 1 {
		t.Fatalf("idle status after a cycle that changed files: %+v %+v", st, st.Last)
	}
	w.idle(vaultsync.Report{Waiting: 2})
	if st := readStatus(t, root); st.Seq != 1 || st.Last.Pulled != 24 {
		t.Fatalf("quiet cycle replaced the last one: %+v", st)
	}
	w.failed(stOffline, errors.New("dial tcp: connection refused"))
	if st := readStatus(t, root); st.State != stOffline || st.Error == "" || st.Live {
		t.Fatalf("offline status: %+v", st)
	}

	w.Close(errors.New("this device must be re-linked"))
	st = readStatus(t, root)
	if st.State != stStopped || st.Live || st.Error != "this device must be re-linked" {
		t.Fatalf("stopped status: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(root, vaultsync.StateDir, StatusFile+".tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file left behind: %v", err)
	}

	var none *statusWriter
	none.progress("upload", 1, 1)
	none.idle(vaultsync.Report{})
	none.Close(nil)
}

func TestStatusWriterHeldDeletes(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, vaultsync.StateDir), 0o700); err != nil {
		t.Fatal(err)
	}
	w := newStatusWriter(root)
	defer w.Close(nil)
	w.idle(vaultsync.Report{})
	wait := func(ok func(syncStatus) bool) syncStatus {
		deadline := time.Now().Add(2 * time.Second)
		for {
			st := readStatus(t, root)
			if ok(st) || time.Now().After(deadline) {
				return st
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	w.held(vaultsync.Held{Deletes: 12, Tracked: 20, Folder: "context", ID: "x"})
	if st := wait(func(st syncStatus) bool { return st.Held != nil }); st.Held == nil || st.Held.Deletes != 12 || st.Held.Tracked != 20 || st.Held.Folder != "context" || st.State != stIdle {
		t.Fatalf("held deletes not in status.json: %+v", st)
	}
	w.held(vaultsync.Held{})
	if st := wait(func(st syncStatus) bool { return st.Held == nil }); st.Held != nil {
		t.Fatalf("held deletes not cleared: %+v", st.Held)
	}
}
