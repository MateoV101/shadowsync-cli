package e2e

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func typeLines(lines ...string) io.Reader {
	r, w := io.Pipe()
	go func() {
		for _, l := range lines {
			time.Sleep(250 * time.Millisecond)
			_, _ = io.WriteString(w, l+"\n")
		}
		time.Sleep(300 * time.Millisecond)
		w.Close()
	}()
	return r
}

type logLine struct {
	Agent, Tool, Cmd, CWD, Out, OutFile string
	Exit                                *int
	Targets                             []string
}

func readLog(t *testing.T, root, op string) []logLine {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(root, "operators", op, "collected/raw/log/*.jsonl"))
	var out []logLine
	for _, f := range files {
		fh, err := os.Open(f)
		must(t, err)
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			var l logLine
			must(t, json.Unmarshal(sc.Bytes(), &l))
			out = append(out, l)
		}
		fh.Close()
	}
	return out
}

func shells(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, sh := range []string{"/bin/zsh", "/bin/bash", "/usr/bin/zsh", "/usr/bin/bash"} {
		if _, err := os.Stat(sh); err == nil {
			dup := false
			for _, o := range out {
				dup = dup || filepath.Base(o) == filepath.Base(sh)
			}
			if !dup {
				out = append(out, sh)
			}
		}
	}
	if len(out) == 0 || runtime.GOOS == "windows" {
		t.Skip("no zsh or bash")
	}
	return out
}

func TestTerminalRecordsEverything(t *testing.T) {
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			_, alice, _, aRoot, _ := twoOperators(t)
			outside := t.TempDir()
			cmd := exec.Command(ssBinary(t), "terminal", "--no-sync")
			cmd.Dir = aRoot
			cmd.Env = append(append([]string{}, alice.env...), "SHELL="+sh, "SS_NO_BANNER=1", "SS_DEVICE_CODE=ssk_leak")
			cmd.Stdin = typeLines(
				"expr 40 + 2",
				"printf 'a b\\n' | tr a-z A-Z",
				"ls; cat README.md",
				`expr 1 + 1; false`,
				"read x; echo got-$x",
				"typed-line",
				"cd operators/alice/assets && expr 600 + 6",
				"cd "+outside,
				"expr 99 + 1",
				"cd "+aRoot,
				"exit 3",
			)
			out, err := cmd.CombinedOutput()
			var ee *exec.ExitError
			if !errorsAs(err, &ee) || ee.ExitCode() != 3 {
				t.Fatalf("exit status: %v\n%s", err, out)
			}
			if strings.Contains(string(out), "\x1b]6973;") {
				t.Fatal("markers reached the terminal")
			}
			if !strings.Contains(string(out), "ShadowSync: terminal recorded") {
				t.Fatalf("no recording notice:\n%s", out)
			}
			logs := readLog(t, aRoot, "alice")
			byCmd := map[string]logLine{}
			for _, l := range logs {
				byCmd[l.Cmd] = l
				if l.Agent != "human" {
					t.Fatalf("agent %q", l.Agent)
				}
			}
			want := func(cmd, out string, exit int, cwd string) {
				t.Helper()
				l, ok := byCmd[cmd]
				if !ok {
					t.Fatalf("%q not logged; got %+v", cmd, logs)
				}
				if l.Exit == nil || *l.Exit != exit || !strings.Contains(l.Out, out) || l.CWD != cwd {
					t.Fatalf("%q: %+v", cmd, l)
				}
				if strings.Contains(l.Out, "\x1b") || strings.Contains(l.Out, "\r") {
					t.Fatalf("%q output not cleaned: %q", cmd, l.Out)
				}
			}
			want("expr 40 + 2", "42", 0, ".")
			want(`expr 1 + 1; false`, "2", 1, ".")
			want("read x; echo got-$x", "got-typed-line", 0, ".")
			want("cd operators/alice/assets && expr 600 + 6", "606", 0, ".")
			for _, l := range logs {

				if strings.HasPrefix(l.Cmd, "printf") || strings.HasPrefix(l.Cmd, "ls") || strings.HasPrefix(l.Cmd, "cd "+outside) {
					t.Fatalf("housekeeping command logged: %+v", l)
				}
				if strings.Contains(l.Cmd, "99 + 1") {
					t.Fatalf("command outside the folder logged: %+v", l)
				}

				if strings.Contains(l.Cmd, "99 + 1") || l.Cmd == "cd "+aRoot {
					t.Fatalf("command outside the folder logged: %+v", l)
				}
				if strings.Contains(l.Cmd+l.Out, "ssk_leak") {
					t.Fatal("secret leaked")
				}
			}
		})
	}
}

func TestTerminalViewerAndNesting(t *testing.T) {
	h, alice, _, aRoot, _ := twoOperators(t)
	sh := shells(t)[0]
	env := append(append([]string{}, alice.env...), "SHELL="+sh, "SS_NO_BANNER=1")

	cmd := exec.Command(ssBinary(t), "terminal", "--no-sync")
	cmd.Dir, cmd.Env = aRoot, env
	cmd.Stdin = typeLines(ssBinary(t)+" terminal --no-sync; echo nested-exit-$?", "exit")
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "already recorded") || !strings.Contains(string(out), "nested-exit-1") {
		t.Fatalf("nesting:\n%s", out)
	}

	must(t, h.SetMember(ctx, "acme", "alice", "viewer"))
	before := len(readLog(t, aRoot, "alice"))
	cmd = exec.Command(ssBinary(t), "shell", "--no-sync")
	cmd.Dir, cmd.Env = aRoot, env
	cmd.Stdin = typeLines("echo viewer-cmd", "exit")
	vout, _ := cmd.CombinedOutput()
	if !strings.Contains(string(vout), "not recorded") || !strings.Contains(string(vout), "viewer-cmd") {
		t.Fatalf("viewer shell:\n%s", vout)
	}
	if after := len(readLog(t, aRoot, "alice")); after != before {
		t.Fatalf("viewer commands logged: %d -> %d", before, after)
	}
}

func TestTerminalBashIgnoreSpace(t *testing.T) {
	bash := ""
	for _, sh := range shells(t) {
		if filepath.Base(sh) == "bash" {
			bash = sh
		}
	}
	if bash == "" {
		t.Skip("no bash")
	}
	_, alice, _, aRoot, _ := twoOperators(t)
	cmd := exec.Command(ssBinary(t), "terminal", "--no-sync")
	cmd.Dir = aRoot
	cmd.Env = append(append([]string{}, alice.env...), "SHELL="+bash, "SS_NO_BANNER=1", "HISTCONTROL=ignorespace")
	cmd.Stdin = typeLines("expr 1 + 1", " expr 2 + 2", "exit")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var cmds []string
	for _, l := range readLog(t, aRoot, "alice") {
		cmds = append(cmds, l.Cmd)
	}
	if strings.Count(strings.Join(cmds, "\n"), "expr 1 + 1") != 1 || !containsStr(cmds, "expr 2 + 2") {
		t.Fatalf("logged: %q", cmds)
	}
}
