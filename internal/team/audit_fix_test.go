package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsStayOutOfStatusAndBriefing(t *testing.T) {
	root := t.TempDir()
	write(t, root, "operators/bob/status.md", "---\ntask: web\n---\n## Secret\nadmin:Hunter2pw\n\n## Now\nchecking login\n")
	st, ok := readStatus(filepath.Join(root, "operators/bob/status.md"))
	if !ok || strings.Contains(st.Note, "Hunter2pw") || !strings.Contains(st.Note, "checking login") {
		t.Fatalf("note %q", st.Note)
	}
	write(t, root, "leads.md", "- [ ] visible lead\n\n## Secret\n- [ ] db pw is S3cretLead\n")
	items := openItems(filepath.Join(root, "leads.md"), 5)
	if len(items) != 1 || strings.Contains(strings.Join(items, " "), "S3cret") {
		t.Fatalf("items %q", items)
	}
}

func TestVaultWritesOnlyInKnownRoots(t *testing.T) {
	root, src := vaultNotes(t)
	for _, p := range []string{"json.py", "node_modules/x/index.js", ".vscode/tasks.json", "README.md", "operators"} {
		if o := callTool(t, src, "vault_write", map[string]any{"path": p, "content": "x"}); !o.isErr {
			t.Fatalf("wrote %s", p)
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err == nil && p != "operators" && p != "README.md" {
			t.Fatalf("%s exists", p)
		}
	}
	for _, p := range []string{"facts/x.md", "context/x.md", "engagement/x.md", "operators/alice/x.md"} {
		mustTool(t, src, "vault_write", map[string]any{"path": p, "content": "x"})
	}
}
