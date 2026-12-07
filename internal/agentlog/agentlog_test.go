package agentlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAnalyze(t *testing.T) {
	cases := []struct {
		cmd     string
		tool    string
		targets []string
	}{
		{"nmap -sV -oA operators/alice/collected/raw/nmap/x 10.0.0.5", "nmap", []string{"10.0.0.5"}},
		{"sudo nmap -sS 10.0.0.0/24", "nmap", []string{"10.0.0.0/24"}},
		{"sudo -E timeout 60 /usr/bin/nmap 10.0.0.1-50", "nmap", []string{"10.0.0.1-50"}},
		{`sh -c "masscan -p1-65535 10.1.0.0/16 --rate 1000"`, "masscan", []string{"10.1.0.0/16"}},
		{`bash -lc 'cd /tmp && ffuf -u https://app.acme.example/FUZZ -w words.txt'`, "ffuf", []string{"app.acme.example"}},
		{"cd operators/alice && nuclei -u http://10.0.0.7:8080 -o out.jsonl", "nuclei", []string{"10.0.0.7"}},
		{"FOO=1 BAR=2 sqlmap -u 'https://shop.acme.example/item?id=1'", "sqlmap", []string{"shop.acme.example"}},
		{"python3 exploit.py 10.0.0.9 4444", "exploit", []string{"10.0.0.9"}},
		{"python3 -m impacket.secretsdump acme/admin@dc01.acme.local", "impacket.secretsdump", []string{"dc01.acme.local"}},
		{"cat scan.xml | grep open", "cat", nil},
		{"ls -la", "ls", nil},
		{"curl -sk https://127.0.0.1:8443/v1/health", "curl", nil},
		{"proxychains4 -q crackmapexec smb 10.0.0.0/24 -u admin -p 'P@ss w0rd'", "crackmapexec", []string{"10.0.0.0/24"}},
		{"nmap -iL targets.txt -oX out.xml", "nmap", nil},
		{"ssh root@web01.acme.example", "ssh", []string{"web01.acme.example"}},
		{"", "shell", nil},
	}
	for _, c := range cases {
		tool, targets := Analyze(c.cmd)
		if tool != c.tool || !reflect.DeepEqual(targets, c.targets) {
			t.Errorf("Analyze(%q) = %q %v, want %q %v", c.cmd, tool, targets, c.tool, c.targets)
		}
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.0.0/24": "10.0.0.0-24", "../../etc": "etc", "A B:C": "a-b-c", "": "x", "....": "x",
		strings.Repeat("a", 100): strings.Repeat("a", 48),
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAppendInlineFileAndRotate(t *testing.T) {
	root := t.TempDir()
	day1 := time.Date(2026, 11, 18, 23, 59, 0, 0, time.UTC)
	ex := 0
	_, err := Append(root, Record{TS: day1, Operator: "alice", Agent: "claude", Cmd: "nmap 10.0.0.5", Exit: &ex}, []byte("short\n"))
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("A", MaxOutFile+10)
	rec, err := Append(root, Record{TS: day1.Add(2 * time.Minute), Operator: "alice", Agent: "claude", Cmd: "nmap -p- 10.0.0.5"}, []byte(big))
	if err != nil {
		t.Fatal(err)
	}
	if rec.OutFile == "" || !rec.Trunc || !strings.HasPrefix(rec.OutFile, "operators/alice/collected/raw/nmap/") {
		t.Fatalf("out file = %+v", rec)
	}
	if fi, _ := os.Stat(filepath.Join(root, rec.OutFile)); fi.Size() > MaxOutFile+64 {
		t.Fatalf("capped output too big: %d", fi.Size())
	}

	for _, d := range []string{"2026-11-18T23.jsonl", "2026-11-19T00.jsonl"} {
		if _, err := os.Stat(filepath.Join(root, "operators/alice/collected/raw/log", d)); err != nil {
			t.Fatalf("missing %s", d)
		}
	}
	recs, err := ReadRecent(root, "alice", day1.Add(-time.Hour))
	if err != nil || len(recs) != 2 || recs[0].Out != "short" || recs[1].OutFile != rec.OutFile {
		t.Fatalf("ReadRecent = %+v, %v", recs, err)
	}

	rec2, _ := Append(root, Record{TS: rec.TS, Operator: "alice", Agent: "claude", Cmd: "nmap -p- 10.0.0.5"}, []byte(big))
	if rec2.OutFile == rec.OutFile {
		t.Fatal("output file overwritten")
	}
}

func TestAppendConcurrentLinesIntact(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()

			_, _ = Append(root, Record{Operator: "bob", Agent: "codex", Cmd: "nmap 10.0.0." + strconv.Itoa(i)}, []byte("x"))
		}(i)
	}
	wg.Wait()
	recs, err := ReadRecent(root, "bob", time.Now().Add(-time.Hour))
	if err != nil || len(recs) != 50 {
		t.Fatalf("got %d records, %v", len(recs), err)
	}
}

func TestReadRecentToleratesGarbage(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "operators/eve/collected/raw/log")
	_ = os.MkdirAll(dir, 0o755)
	today := time.Now().UTC().Format("2006-01-02")
	_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, today+".jsonl"), []byte("not json\n{\"ts\":\"bad\"}\n{\"ts\":\""+time.Now().UTC().Format(time.RFC3339)+"\",\"cmd\":\"nmap x\",\"tool\":\"nmap\"}\n{\"ts\":"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "evil.jsonl"), []byte("{}"), 0o644)
	recs, err := ReadRecent(root, "eve", time.Now().Add(-time.Hour))
	if err != nil || len(recs) != 1 {
		t.Fatalf("got %+v %v", recs, err)
	}
}

func TestLongCommandTruncated(t *testing.T) {
	root := t.TempDir()
	rec, err := Append(root, Record{Operator: "a", Agent: "x", Cmd: strings.Repeat("é", MaxCmd)}, nil)
	if err != nil || len(rec.Cmd) > MaxCmd+4 {
		t.Fatalf("cmd len %d %v", len(rec.Cmd), err)
	}
}

func TestPerDeviceFilesAndConflictCopies(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 11, 18, 10, 30, 0, 0, time.UTC)
	_, _ = Append(root, Record{TS: at, Operator: "alice", Device: "aaaaaaaa-1111", Agent: "claude", Cmd: "nmap 10.0.0.1"}, nil)
	_, _ = Append(root, Record{TS: at.Add(time.Second), Operator: "alice", Device: "bbbbbbbb-2222", Agent: "codex", Cmd: "nmap 10.0.0.2"}, nil)
	dir := filepath.Join(root, "operators/alice/collected/raw/log")
	for _, n := range []string{"2026-11-18T10--aaaaaaaa.jsonl", "2026-11-18T10--bbbbbbbb.jsonl"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("missing %s", n)
		}
	}

	a, _ := os.ReadFile(filepath.Join(dir, "2026-11-18T10--aaaaaaaa.jsonl"))
	extra, _ := json.Marshal(Record{TS: at.Add(2 * time.Second), Operator: "alice", Tool: "ffuf", Cmd: "ffuf -u http://x.acme.example"})
	_ = os.WriteFile(filepath.Join(dir, "2026-11-18T10--aaaaaaaa.conflict-cccccccc-20261118T103100Z.jsonl"), append(a, append(extra, '\n')...), 0o644)
	recs, err := ReadRecent(root, "alice", at.Add(-time.Minute))
	if err != nil || len(recs) != 3 || recs[0].Cmd != "nmap 10.0.0.1" || recs[2].Tool != "ffuf" {
		t.Fatalf("got %+v %v", recs, err)
	}

	if recs, _ := ReadRecent(root, "alice", at.Add(3*time.Hour)); len(recs) != 0 {
		t.Fatalf("old files read: %+v", recs)
	}
}

func TestRedactsShadowSyncSecrets(t *testing.T) {
	t.Setenv("SS_OBSIDIAN_KEY", "0123456789abcdef0123456789abcdef")
	root := t.TempDir()
	key := "ssk_0123456789abcdef_ABCDEFGHIJKLMNOPQRSTUVWXYZ234567.fedcba9876543210"
	pem := "-----BEGIN EC PRIVATE KEY-----\nMHcCAQEEIBx\n-----END EC PRIVATE KEY-----"
	out := "api_key: " + key + "\n" + pem + "\nobsidian 0123456789abcdef0123456789abcdef\n" + strings.Repeat("pad\n", 200) + "\nadmin:Winter2026! (target cred stays)"
	rec, err := Append(root, Record{Operator: "alice", Agent: "claude", Cmd: "cat ~/.config/shadowsync/profile.json # " + key}, []byte(out))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, rec.OutFile))
	all := rec.Cmd + string(b)
	for _, leak := range []string{"ABCDEFGHIJKLMNOP", "MHcCAQEEIBx", "0123456789abcdef0123456789abcdef"} {
		if strings.Contains(all, leak) {
			t.Fatalf("secret %q leaked:\n%s", leak, all)
		}
	}
	if !strings.Contains(all, "Winter2026!") {
		t.Fatal("target loot must not be redacted")
	}

	code := "ssc_0123456789abcdef_abcdefghijklmnopqrstuvwxyz234567." + strings.Repeat("ab", 32)
	for _, in := range []string{"ss login ss.example.com " + code, "SS_DEVICE_CODE=" + code, "code=" + code[:len(code)-65] + " (no pin)"} {
		if r := Redact(in); strings.Contains(r, "abcdefghijklmnop") || !strings.Contains(r, "ssc_[redacted]") {
			t.Errorf("Redact(%q) = %q", in, r)
		}
	}
	if r := Redact("ssc_notacode and ssk_short"); r != "ssc_notacode and ssk_short" {
		t.Errorf("non-codes changed: %q", r)
	}

	if r := Redact("x -----BEGIN PRIVATE KEY-----\nabc"); strings.Contains(r, "abc") {
		t.Fatalf("unterminated pem: %q", r)
	}
}

func TestExcludeFlagsAreNotTargets(t *testing.T) {
	for cmd, want := range map[string][]string{
		"nmap -sV 10.0.0.0/24 --exclude 10.0.0.1,10.0.0.2": {"10.0.0.0/24"},
		"masscan 10.0.0.0/24 --exclude=10.0.0.1 -p80":      {"10.0.0.0/24"},
		"nmap --excludefile ex.txt 10.0.0.0/24":            {"10.0.0.0/24"},
	} {
		if _, got := Analyze(cmd); !reflect.DeepEqual(got, want) {
			t.Errorf("Analyze(%q) targets = %v, want %v", cmd, got, want)
		}
	}
}

func TestTrivial(t *testing.T) {
	for cmd, want := range map[string]bool{
		"cat notes.md":                     true,
		"ls -la":                           true,
		"cd scans && ls":                   true,
		"head -50 x | grep open | sort -u": true,
		"bash -lc 'cat SKILL.md'":          true,
		"sed -n 1,40p README.md":           true,
		"grep 10.0.0.5 scan.txt":           false,
		"cd x && nmap -sV 10.0.0.5":        false,
		"git clone https://github.com/x/y": false,
		"curl -s http://example.com":       false,
		"python3 exploit.py":               false,
		"cat hosts.txt | httpx -silent":    false,
		"":                                 false,
	} {
		if got := Trivial(cmd); got != want {
			t.Errorf("Trivial(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestAppendRejectsBadOperator(t *testing.T) {
	root := t.TempDir()
	for _, op := range []string{"../../x", "", "Alice", "a/b"} {
		if _, err := Append(root, Record{Operator: op, Cmd: "nmap 10.0.0.1"}, []byte("x")); err == nil {
			t.Errorf("operator %q accepted", op)
		}
	}
}

func TestRedactsCommonSecrets(t *testing.T) {
	t.Setenv("MY_SERVICE_TOKEN", "tok-1234567890-value")
	for in, gone := range map[string]string{
		"export AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG":                    "wJalrXUtnFEMI",
		"GITHUB_TOKEN=abc123def456 gh pr list":                                  "abc123def456",
		"aws configure set aws_access_key_id AKIAIOSFODNN7EXAMPLE":              "AKIAIOSFODNN7EXAMPLE",
		"curl -H 'Authorization: Bearer abc.def.ghi' https://x.test":            "abc.def.ghi",
		"curl -H 'X-Api-Key: k3y-v4lue' https://x.test":                         "k3y-v4lue",
		"mysql --password=hunter22 -h db":                                       "hunter22",
		"tool --token s3cr3tvalue run":                                          "s3cr3tvalue",
		"git clone https://bob:pa55word@git.example.test/r.git":                 "pa55word",
		"echo $MY_SERVICE_TOKEN -> tok-1234567890-value":                        "tok-1234567890-value",
		"OPENAI_API_KEY: sk-proj-AAAAAAAAAAAAAAAAAAAAAAAA":                      "sk-proj-AAAA",
		"token ghp_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":                        "ghp_aaaa",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmN": "eyJzdWIi",
	} {
		if r := Redact(in); strings.Contains(r, gone) || !strings.Contains(r, "redacted") {
			t.Errorf("Redact(%q) = %q", in, r)
		}
	}
	for _, keep := range []string{"nmap -sV -p 443 10.0.0.5", "ls -la /etc/passwd", "grep -r password src/", "cat auth.log | head"} {
		if r := Redact(keep); r != keep {
			t.Errorf("Redact(%q) = %q, want unchanged", keep, r)
		}
	}
}
