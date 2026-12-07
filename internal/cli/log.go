package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"
)

var syncLog = newSyncLogger(os.Stderr, isTerminal(os.Stderr))

func newSyncLogger(w io.Writer, human bool) *slog.Logger {
	if human {
		return slog.New(&humanHandler{w: w})
	}
	return slog.New(slog.NewTextHandler(w, nil))
}

func logf(format string, a ...any) { syncLog.Info(fmt.Sprintf(format, a...)) }

func warnf(format string, a ...any) { syncLog.Warn(fmt.Sprintf(format, a...)) }

type humanHandler struct {
	mu    sync.Mutex
	w     io.Writer
	attrs []slog.Attr
}

func (h *humanHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelInfo }

func (h *humanHandler) Handle(_ context.Context, r slog.Record) error {
	line := r.Time.Format(time.TimeOnly) + " " + r.Message
	add := func(a slog.Attr) bool { line += " " + a.String(); return true }
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(add)
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := fmt.Fprintln(h.w, line)
	return err
}

func (h *humanHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &humanHandler{w: h.w, attrs: append(append([]slog.Attr(nil), h.attrs...), as...)}
}

func (h *humanHandler) WithGroup(string) slog.Handler { return h }
