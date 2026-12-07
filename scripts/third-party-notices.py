import os, re, subprocess, sys, glob
binary, out, project = sys.argv[1], sys.argv[2], sys.argv[3]
extras = [a.split("=", 2) for a in sys.argv[4:]]
modcache = subprocess.check_output(["go", "env", "GOMODCACHE"], text=True).strip()
goroot = subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
gover = subprocess.check_output(["go", "env", "GOVERSION"], text=True).strip()
info = subprocess.check_output(["go", "version", "-m", binary], text=True)
mods = []
for line in info.splitlines():
    f = line.split()
    if len(f) >= 3 and f[0] == "dep":
        mods.append((f[1], f[2]))
    elif len(f) >= 4 and f[0] == "=>":
        mods[-1] = (f[1], f[2])
def esc(p):
    return re.sub(r"[A-Z]", lambda m: "!" + m.group(0).lower(), p)
parts = [f"Third-party software in {project}\n\n{project} is licensed under FSL-1.1-ALv2 (see LICENSE.md). It includes the following third-party modules, each under its own license, reproduced below.\n"]
missing = []
parts.append("=" * 78 + f"\nGo standard library {gover}\n" + "=" * 78)
parts.append("--- LICENSE ---\n" + open(os.path.join(goroot, "LICENSE")).read().strip() + "\n")
for path, ver in sorted(set(mods)):
    d = os.path.join(modcache, esc(path) + "@" + ver)
    if not os.path.isdir(d):
        missing.append(path); continue
    files = sorted(f for f in os.listdir(d) if re.match(r"(?i)^(licen[cs]e|copying|notice|patents)(\.|$|-)", f))
    if not files:
        missing.append(path); continue
    parts.append("=" * 78 + f"\n{path} {ver}\n" + "=" * 78)
    for f in files:
        parts.append(f"--- {f} ---\n" + open(os.path.join(d, f), encoding="utf-8", errors="replace").read().strip() + "\n")
for name, path in [(e[0], e[1]) for e in extras]:
    parts.append("=" * 78 + f"\n{name}\n" + "=" * 78)
    parts.append(open(path, encoding="utf-8").read().strip() + "\n")
open(out, "w").write("\n".join(parts).rstrip() + "\n")
print(f"{len(set(mods))} modules, missing license: {missing}")
