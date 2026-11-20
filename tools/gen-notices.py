#!/usr/bin/env python3
"""Prints the licenses and NOTICE files of every Go module linked into ssmt.

Binary distributions (the app bundle) must carry them: BSD and MIT require reproducing the notice, Apache-2.0
requires the license and any NOTICE. Identical license texts are printed once and referenced by the other modules.

Usage: python3 -I tools/gen-notices.py > THIRD-PARTY-NOTICES.txt
"""
import hashlib
import os
import re
import subprocess
import sys

root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
run = lambda *a: subprocess.check_output(a, cwd=root, text=True).strip()
cache = run("go", "env", "GOMODCACHE")
fmt = "{{if not .Standard}}{{with .Module}}{{.Path}}@{{.Version}}{{end}}{{end}}"
mods = sorted({m for m in run("go", "list", "-deps", "-f", fmt, "./cmd/ssmt").split() if not m.startswith("ssm-tunnel@")})

out = ["Third-party software in ssmt (the SSM Tunnel core)", "=" * 51, "",
       "session-manager-plugin, bundled separately, ships its own LICENSE, NOTICE and THIRD-PARTY files.", ""]
seen = {}
for m in mods:
    path, ver = m.rsplit("@", 1)
    d = os.path.join(cache, re.sub(r"[A-Z]", lambda c: "!" + c.group().lower(), path) + "@" + ver)
    files = sorted(os.listdir(d))
    lic = [f for f in files if re.match(r"(?i)(licen[cs]e|copying)", f)]
    if not lic:
        sys.exit(f"no license file for {m}")
    text = open(os.path.join(d, lic[0]), encoding="utf-8").read().strip()
    key = hashlib.sha256(text.encode()).hexdigest()
    out += ["-" * 70, f"{path} {ver}"]
    if key in seen:
        out.append(f"License: same text as {seen[key]}")
    else:
        seen[key] = path
        out += ["", text]
    for n in (f for f in files if re.match(r"(?i)notice", f)):
        out += ["", "NOTICE:", open(os.path.join(d, n), encoding="utf-8").read().strip()]
    out.append("")
print("\n".join(out))
