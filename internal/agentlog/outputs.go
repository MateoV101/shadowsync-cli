package agentlog

import (
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const MaxOutputs = 500

func ReadOutputs(root, op string, since time.Time, skip map[string]bool) []Record {
	base := filepath.Join(root, filepath.FromSlash(RawDir(op)))
	tools, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Record
	now := time.Now()
	for _, td := range tools {
		tool := td.Name()
		if !td.IsDir() || tool == "log" || strings.HasPrefix(tool, ".") {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(base, tool))
		for _, f := range files {
			name := f.Name()
			if f.IsDir() || strings.HasPrefix(name, ".") {
				continue
			}
			vp := RawDir(op) + "/" + tool + "/" + name
			if skip[vp] {
				continue
			}
			stem := OutputStem(name)
			key := tool + "/" + stem
			if seen[key] {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			ts, target := ParseOutputName(stem)
			if ts.IsZero() || ts.After(now.Add(5*time.Minute)) {
				ts = info.ModTime()
			}
			if ts.Before(since) {
				continue
			}
			seen[key] = true
			rec := Record{TS: ts.UTC(), Operator: op, Tool: Slug(tool), OutFile: vp}
			if target != "" {
				rec.Targets = targetsIn(target)
			}
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	if len(out) > MaxOutputs {
		out = out[len(out)-MaxOutputs:]
	}
	return out
}

func OutputStem(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 {
		if _, err := strconv.Atoi(name[i+1:]); err != nil {
			return name[:i]
		}
	}
	return name
}

func ParseOutputName(stem string) (time.Time, string) {
	tsPart, target, _ := strings.Cut(stem, "-")
	ts, err := time.Parse(TSFormat, tsPart)
	if err != nil {
		return time.Time{}, ""
	}
	if i := strings.LastIndex(target, "_"); i > 0 {
		if _, err := strconv.Atoi(target[i+1:]); err == nil {
			target = target[:i]
		}
	}
	if i := strings.LastIndex(target, "-"); i > 0 {
		if n, err := strconv.Atoi(target[i+1:]); err == nil && n <= 32 {
			if ip := net.ParseIP(target[:i]); ip != nil && ip.To4() != nil {
				target = target[:i] + "/" + target[i+1:]
			}
		}
	}
	return ts, target
}
