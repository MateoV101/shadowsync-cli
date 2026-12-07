package cli

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
)

func TestSyncLogFormats(t *testing.T) {
	var b bytes.Buffer
	newSyncLogger(&b, true).Info("sync: pulled 1")
	if !regexp.MustCompile(`^\d\d:\d\d:\d\d sync: pulled 1\n$`).MatchString(b.String()) {
		t.Fatalf("terminal: %q", b.String())
	}
	b.Reset()
	newSyncLogger(&b, false).Warn("sync error (retrying in 3s): boom")
	if out := b.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, `msg="sync error (retrying in 3s): boom"`) {
		t.Fatalf("file: %q", out)
	}
}
