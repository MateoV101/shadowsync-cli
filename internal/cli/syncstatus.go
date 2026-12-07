package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"

	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

const StatusFile = "status.json"

const (
	stSyncing = "syncing"
	stIdle    = "idle"
	stOffline = "offline"
	stError   = "error"
	stStopped = "stopped"
)

type syncStatus struct {
	V      int    `json:"v"`
	PID    int    `json:"pid"`
	State  string `json:"state"`
	Phase  string `json:"phase,omitempty"`
	Done   int    `json:"done,omitempty"`
	Total  int    `json:"total,omitempty"`
	Live   bool   `json:"live"`
	LastOK string `json:"last_ok,omitempty"`
	Error  string `json:"error,omitempty"`

	Last *cycleJSON `json:"last,omitempty"`
	Held *heldJSON  `json:"held,omitempty"`
	Seq  int        `json:"seq,omitempty"`

	Inbox   int64  `json:"inbox"`
	Updated string `json:"updated"`

	SSVersion     string      `json:"ss_version,omitempty"`
	ServerVersion string      `json:"server_version,omitempty"`
	Update        *updateJSON `json:"update,omitempty"`
}

type updateJSON struct {
	SS       string `json:"ss,omitempty"`
	Plugin   string `json:"plugin,omitempty"`
	Required bool   `json:"required,omitempty"`
}

type heldJSON struct {
	Deletes int    `json:"deletes"`
	Tracked int    `json:"tracked"`
	Folder  string `json:"folder,omitempty"`
}

type cycleJSON struct {
	At        string `json:"at"`
	Pulled    int    `json:"pulled"`
	Pushed    int    `json:"pushed"`
	Deleted   int    `json:"deleted"`
	Merged    int    `json:"merged"`
	Conflicts int    `json:"conflicts"`
	Reverted  int    `json:"reverted"`
	Skipped   int    `json:"skipped"`
}

const (
	statusHeartbeat = 10 * time.Second
	statusMinGap    = 250 * time.Millisecond
)

type statusWriter struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	st      syncStatus
	written time.Time
	dirty   bool
	stop    chan struct{}
	done    chan struct{}
}

func newStatusWriter(root string) *statusWriter {
	w := &statusWriter{
		path: filepath.Join(root, vaultsync.StateDir, StatusFile),
		now:  time.Now,
		st:   syncStatus{V: 1, PID: os.Getpid(), State: stSyncing, SSVersion: plainVersion()},
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	w.flushLocked()
	go w.loop()
	return w
}

func (w *statusWriter) loop() {
	defer close(w.done)
	t := time.NewTicker(statusMinGap)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
			w.mu.Lock()
			if w.dirty || w.now().Sub(w.written) >= statusHeartbeat {
				w.flushLocked()
			}
			w.mu.Unlock()
		}
	}
}

func (w *statusWriter) update(f func(*syncStatus)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	state, seq := w.st.State, w.st.Seq
	f(&w.st)
	if w.st.State != state || w.st.Seq != seq || w.now().Sub(w.written) >= statusMinGap {
		w.flushLocked()
	} else {
		w.dirty = true
	}
}

func (w *statusWriter) progress(phase string, done, total int) {
	w.update(func(s *syncStatus) {
		s.State, s.Phase, s.Done, s.Total, s.Error = stSyncing, phase, done, total, ""
	})
}

func (w *statusWriter) idle(rep vaultsync.Report) {
	w.update(func(s *syncStatus) {
		s.State, s.Phase, s.Done, s.Total, s.Error = stIdle, "", 0, 0, ""
		s.LastOK = w.now().UTC().Format(time.RFC3339)
		if rep.Changed() {
			s.Seq++
			s.Last = &cycleJSON{At: s.LastOK, Pulled: rep.Pulled, Pushed: rep.Pushed, Deleted: rep.Deleted,
				Merged: rep.Merged, Conflicts: rep.Conflicts, Reverted: rep.Reverted, Skipped: rep.Skipped}
		}
	})
}

func (w *statusWriter) held(h vaultsync.Held) {
	w.update(func(s *syncStatus) {
		if h.Deletes == 0 {
			s.Held = nil
			return
		}
		s.Held = &heldJSON{Deletes: h.Deletes, Tracked: h.Tracked, Folder: h.Folder}
	})
}

func (w *statusWriter) versions(b *client.VersionsBrief) {
	if b == nil {
		return
	}
	w.update(func(s *syncStatus) {
		s.ServerVersion = b.Server
		var u updateJSON
		if b.Client.Required || (b.Client.UpdateAvailable && b.RecommendedSS != "") {
			u.SS, u.Required = b.RecommendedSS, b.Client.Required
		}
		if b.RecommendedPlugin != "" {
			u.Plugin = b.RecommendedPlugin
		}
		if u.SS == "" && !u.Required && (u.Plugin == "" || !versionLess(pluginVersionHere(), u.Plugin)) {
			s.Update = nil
			return
		}
		s.Update = &u
	})
}

func (w *statusWriter) failed(state string, err error) {
	w.update(func(s *syncStatus) {
		s.State, s.Phase, s.Done, s.Total = state, "", 0, 0
		if state == stOffline {
			s.Live = false
		}
		s.Error = ""
		if err != nil {
			s.Error = err.Error()
		}
	})
}

func (w *statusWriter) inboxLatest(id int64) {
	w.update(func(s *syncStatus) { s.Inbox = id })
}

func (w *statusWriter) live(on bool) {
	w.update(func(s *syncStatus) { s.Live = on })
}

func (w *statusWriter) Close(err error) {
	if w == nil {
		return
	}
	close(w.stop)
	<-w.done
	w.mu.Lock()
	defer w.mu.Unlock()
	w.st.State, w.st.Phase, w.st.Done, w.st.Total, w.st.Live = stStopped, "", 0, 0, false
	w.st.Error = ""
	if err != nil {
		w.st.Error = err.Error()
	}
	w.flushLocked()
}

func (w *statusWriter) flushLocked() {
	now := w.now()
	w.st.Updated = now.UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(w.st)
	tmp := w.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		if os.Rename(tmp, w.path) != nil {
			_ = os.Remove(tmp)
		}
	}
	w.written, w.dirty = now, false
}
