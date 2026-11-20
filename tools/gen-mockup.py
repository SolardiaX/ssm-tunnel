#!/usr/bin/env python3
"""Generate the macOS menu bar UI mockup of SSM Tunnel.

Usage:
    python3 tools/gen-mockup.py [outdir]      # default outdir: docs/

Writes two self-contained pages:
    <outdir>/ssm-tunnel-mockup.html           English
    <outdir>/ssm-tunnel-mockup.zh-CN.html     Simplified Chinese

Every UI label comes from the app's own string tables
(ui/macos/Resources/{en,zh-Hans}.lproj/Localizable.strings); a missing key or an unfilled
{placeholder} aborts the run. The menu, windows and notifications are built by small
Python ports of the Swift code that builds them (AppController.swift, UI.swift,
ScanWindow.swift, AboutWindow.swift, DetailsWindow.swift, Notifier.swift), so keep those
ports in sync when the UI changes. Only the prose that explains the mockup (headings,
captions, legends) lives here, in both languages. All sample data is fictional.

Plain python3, no dependencies, no network; the output is deterministic.
"""
import html
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
RES = os.path.join(ROOT, "ui", "macos", "Resources")
PAGES = [
    # (page language, string table, file name, html lang)
    ("en", "en.lproj", "ssm-tunnel-mockup.html", "en"),
    ("zh", "zh-Hans.lproj", "ssm-tunnel-mockup.zh-CN.html", "zh-CN"),
]

E = html.escape


# ----------------------------------------------------------------------------- string tables

STRING_RE = re.compile(r'"((?:[^"\\]|\\.)*)"\s*=\s*"((?:[^"\\]|\\.)*)"\s*;')
COMMENT_RE = re.compile(r"/\*.*?\*/|^\s*//[^\n]*", re.S | re.M)


def unescape(s):
    out, i = [], 0
    while i < len(s):
        c = s[i]
        if c == "\\" and i + 1 < len(s):
            n = s[i + 1]
            out.append({"n": "\n", "t": "\t", '"': '"', "\\": "\\"}.get(n, n))
            i += 2
            continue
        out.append(c)
        i += 1
    return "".join(out)


def load_strings(table):
    path = os.path.join(RES, table, "Localizable.strings")
    with open(path, encoding="utf-8") as f:
        text = COMMENT_RE.sub("", f.read())
    out = {}
    for k, v in STRING_RE.findall(text):
        out[unescape(k)] = unescape(v)
    if not out:
        sys.exit(f"gen-mockup: no strings parsed from {path}")
    return out


class Fail(Exception):
    pass


# ----------------------------------------------------------------------------- text metrics
# AppKit computes tab stops from the measured width of each column (UI.tabs). We can't measure
# here, so estimate SF Pro / SF Mono advances generously; the result is the same tab-stop layout.

NARROW = set("iljI.,:;'|!()[]` ")
SEMI = set("frt-/")
WIDE = set("mwMW@%")


def char_w(ch, size, mono):
    o = ord(ch)
    wide = (0x1100 <= o <= 0x115F or 0x2E80 <= o <= 0xA4CF or 0xAC00 <= o <= 0xD7A3 or 0xF900 <= o <= 0xFAFF
            or 0xFE30 <= o <= 0xFE4F or 0xFF00 <= o <= 0xFF60 or 0xFFE0 <= o <= 0xFFE6)
    if wide:
        return size * 1.0
    if mono:
        return size * 0.61
    if ch in NARROW:
        return size * 0.27
    if ch in SEMI:
        return size * 0.38
    if ch in WIDE:
        return size * 0.86
    if ch.isupper():
        return size * 0.67
    if ch.isdigit():
        return size * 0.6
    return size * 0.55


FONTS = {"menu": (13, False, 1.0), "bold": (13, False, 1.06), "mono": (12, True, 1.0), "small": (11, False, 1.0)}


def text_w(s, font):
    size, mono, k = FONTS[font]
    return int(sum(char_w(c, size, mono) for c in s) * k * 1.04 + 0.999)


def tabs(columns, gap=16, minimum=60):
    """UI.tabs: tab stops per column, the widest content of the column plus a gap."""
    x, out = 0, []
    for col in columns:
        x += max([minimum] + [text_w(t, f) for t, f in col]) + gap
        out.append(x)
    return out


# UI.duration(1800) as DateComponentsFormatter writes it.
DURATION_30M = {"en": "30 minutes", "zh": "30分钟"}


def short(s, mx=28):
    """UI.short: one menu line, unchanged if it fits; otherwise cut at the first clause break or after mx characters."""
    line = s.split("\n")[0]
    if len(line) <= mx:
        return line
    for i, c in enumerate(line):
        if c in "，。；：（(;:":
            if 6 <= i <= mx:
                return line[:i] + "…"
            break
    return line[:mx] + "…" if len(line) > mx else line


def display_width(s):
    """UI.displayWidth: East Asian wide characters count as two columns."""
    n = 0
    for c in s:
        v = ord(c)
        n += 2 if (0x1100 <= v <= 0x115F or 0x2E80 <= v <= 0xA4CF or 0xAC00 <= v <= 0xD7A3 or 0xF900 <= v <= 0xFAFF
                   or 0xFE30 <= v <= 0xFE4F or 0xFF00 <= v <= 0xFF60 or 0xFFE0 <= v <= 0xFFE6) else 1
    return n


# ----------------------------------------------------------------------------- SF Symbols
# Inline SVG stand-ins for the SF Symbols the app uses (names as in the Swift code).
# 16x16 viewBox, drawn in currentColor; ".circle.fill" symbols get a white glyph (palette colors in UI.symbol).

def _ring(r=6.2, w=1.3, extra=""):
    return f'<circle cx="8" cy="8" r="{r}" fill="none" stroke="currentColor" stroke-width="{w}" {extra}/>'


SYMBOLS = {
    "circle.fill": '<circle cx="8" cy="8" r="6.6" fill="currentColor"/>',
    "circle": _ring(),
    "circle.dotted": _ring(6.2, 1.7, 'stroke-linecap="round" stroke-dasharray="0.01 2.73"'),
    "circle.dashed": _ring(6.2, 1.3, 'stroke-dasharray="2.6 1.3"'),
    "arrow.triangle.2.circlepath":
        '<g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round">'
        '<path d="M2.6 7.2A5.5 5.5 0 0 1 12.4 4.6"/><path d="M13.4 8.8A5.5 5.5 0 0 1 3.6 11.4"/></g>'
        '<path d="M13.6 1.9v4.2h-4.2z M2.4 14.1V9.9h4.2z" fill="currentColor"/>',
    "exclamationmark.triangle.fill":
        '<path d="M8 1.4c.5 0 .9.3 1.2.8l6 10.7c.5.9-.1 1.9-1.1 1.9H1.9c-1 0-1.6-1-1.1-1.9l6-10.7c.3-.5.7-.8 1.2-.8z" fill="currentColor"/>'
        '<rect x="7.2" y="5" width="1.6" height="5" rx=".8" fill="#fff"/><circle cx="8" cy="12" r=".95" fill="#fff"/>',
    "exclamationmark.triangle":
        '<path d="M8 1.9 14.6 13.6H1.4z" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/>'
        '<rect x="7.35" y="5.6" width="1.3" height="4.4" rx=".65" fill="currentColor"/><circle cx="8" cy="11.7" r=".8" fill="currentColor"/>',
    "nosign": _ring(6.2, 1.4) + '<path d="M3.7 3.7 12.3 12.3" stroke="currentColor" stroke-width="1.4"/>',
    "slash.circle": _ring(6.2, 1.3) + '<path d="M10.7 4.2 5.3 11.8" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>',
    "checkmark.circle.fill": '<circle cx="8" cy="8" r="6.8" fill="currentColor"/>'
        '<path d="M4.9 8.2 7.1 10.4 11.2 5.8" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>',
    "checkmark.circle": _ring() + '<path d="M4.9 8.2 7.1 10.4 11.2 5.8" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>',
    "exclamationmark.circle.fill": '<circle cx="8" cy="8" r="6.8" fill="currentColor"/>'
        '<rect x="7.2" y="3.8" width="1.6" height="5.4" rx=".8" fill="#fff"/><circle cx="8" cy="11.4" r=".95" fill="#fff"/>',
    "ellipsis.circle.fill": '<circle cx="8" cy="8" r="6.8" fill="currentColor"/>'
        '<circle cx="4.9" cy="8" r="1" fill="#fff"/><circle cx="8" cy="8" r="1" fill="#fff"/><circle cx="11.1" cy="8" r="1" fill="#fff"/>',
    "xmark.circle": _ring() + '<path d="M5.6 5.6 10.4 10.4M10.4 5.6 5.6 10.4" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>',
    "play.circle": _ring() + '<path d="M6.5 5.2v5.6l4.6-2.8z" fill="currentColor"/>',
    "stop.circle": _ring() + '<rect x="5.6" y="5.6" width="4.8" height="4.8" rx=".8" fill="currentColor"/>',
    "bolt.horizontal.circle": _ring() + '<path d="M3.9 8.6 7.4 6.2v1.5h4.7L8.6 10.1V8.6z" fill="currentColor"/>',
    "person.2": '<g fill="none" stroke="currentColor" stroke-width="1.2"><circle cx="5.8" cy="5.4" r="2.3"/>'
        '<path d="M1.6 13.2c.3-2.4 2-3.7 4.2-3.7s3.9 1.3 4.2 3.7z"/><circle cx="11" cy="5" r="1.9"/>'
        '<path d="M11.4 9.1c1.9.1 3 1.3 3.2 3.4h-2.9"/></g>',
    "terminal": '<rect x="1.6" y="2.6" width="12.8" height="10.8" rx="2.2" fill="none" stroke="currentColor" stroke-width="1.2"/>'
        '<path d="M4.4 6.1 6.5 8 4.4 9.9M7.6 10.2h3.6" fill="none" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>',
    "gearshape": '<circle cx="8" cy="8" r="5.1" fill="none" stroke="currentColor" stroke-width="2.6" stroke-dasharray="2 2"/>'
        '<circle cx="8" cy="8" r="4.1" fill="none" stroke="currentColor" stroke-width="1.2"/><circle cx="8" cy="8" r="1.6" fill="none" stroke="currentColor" stroke-width="1.1"/>',
    "info.circle": _ring() + '<rect x="7.35" y="7" width="1.3" height="4.6" rx=".65" fill="currentColor"/><circle cx="8" cy="5" r=".85" fill="currentColor"/>',
    "power": '<path d="M5.1 4.1A5.3 5.3 0 1 0 10.9 4.1" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>'
        '<path d="M8 1.6v6" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>',
    "doc.on.doc": '<g fill="none" stroke="currentColor" stroke-width="1.15"><rect x="5.2" y="1.6" width="8.4" height="10" rx="1.6"/>'
        '<path d="M3.6 4.4h-.4A1.6 1.6 0 0 0 2.4 6v7.2c0 .9.7 1.4 1.6 1.4h5.6c.9 0 1.6-.6 1.6-1.4v-.3"/></g>',
    "doc.on.clipboard": '<g fill="none" stroke="currentColor" stroke-width="1.15"><path d="M5 2.6H3.6c-.9 0-1.6.7-1.6 1.6v8.8c0 .9.7 1.6 1.6 1.6h3"/>'
        '<rect x="5" y="1.4" width="5" height="2.4" rx="1"/><rect x="7.6" y="6" width="6.6" height="8.4" rx="1.4"/></g>',
    "checkmark.seal.fill": '<path d="M8 .9l1.7 1.3 2.1-.2.6 2 1.8 1.1-.7 2 .7 2-1.8 1.1-.6 2-2.1-.2L8 15.1 6.3 13.8l-2.1.2-.6-2L1.8 10.9l.7-2-.7-2 1.8-1.1.6-2 2.1.2z" fill="currentColor"/>'
        '<path d="M5.2 8.1 7.1 10 10.8 6.2" fill="none" stroke="#fff" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/>',
    "arrow.up.forward.square": '<rect x="2" y="2" width="12" height="12" rx="2.6" fill="none" stroke="currentColor" stroke-width="1.2"/>'
        '<path d="M6 10 10.2 5.8M6.6 5.6h3.8v3.8" fill="none" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>',
    "point.3.connected.trianglepath.dotted": '<path d="M8 3.6 3.6 11.6h8.8z" fill="none" stroke="currentColor" stroke-width="1.1" stroke-dasharray="1.2 1.3"/>'
        '<g fill="#fff" stroke="currentColor" stroke-width="1.2"><circle cx="8" cy="3.2" r="1.9"/><circle cx="3.2" cy="12" r="1.9"/><circle cx="12.8" cy="12" r="1.9"/></g>',
    "point.3.filled.connected.trianglepath.dotted": '<path d="M8 3.6 3.6 11.6h8.8z" fill="none" stroke="currentColor" stroke-width="1.1" stroke-dasharray="1.2 1.3"/>'
        '<g fill="currentColor"><circle cx="8" cy="3.2" r="2.1"/><circle cx="3.2" cy="12" r="2.1"/><circle cx="12.8" cy="12" r="2.1"/></g>',
    "chevron.right": '<path d="M6 3.5 10.5 8 6 12.5" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>',
    "checkmark": '<path d="M3.4 8.4 6.6 11.6 12.6 4.6" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>',
    "minus": '<path d="M4 8h8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/>',
}

# Text stand-ins used in the design document's plain-text menu (kept here so the legend can cite them).
TEXT_GLYPH = {
    "circle.fill": "●", "circle": "○", "circle.dotted": "◌", "arrow.triangle.2.circlepath": "↻",
    "exclamationmark.triangle.fill": "⚠", "nosign": "⦸", "slash.circle": "⊘",
}


def sprite():
    out = ['<svg width="0" height="0" style="position:absolute" aria-hidden="true">']
    for name in sorted(SYMBOLS):
        out.append(f'<symbol id="sf-{name}" viewBox="0 0 16 16">{SYMBOLS[name]}</symbol>')
    out.append("</svg>")
    return "\n".join(out)


def sf(name, color="label", cls="sf"):
    if name not in SYMBOLS:
        raise Fail(f"no SVG for SF Symbol {name}")
    return f'<svg class="{cls} k-{color}" aria-label="{E(name)}"><use href="#sf-{name}"/></svg>'


# ----------------------------------------------------------------------------- fictional sample data

KEY_FP = "SHA256:Zm9vYmFyYmF6cXV4ZXhhbXBsZWtleQ"
APP_VERSION, APP_COMMIT, PLUGIN_VERSION, MACOS = "0.3.0", "abc1234", "1.2.835.0", "26.1.0 · arm64"

ACCOUNTS = [
    dict(profile="dev", kind="sso", allowed=True, logged_in=True, account_id="123456789012", left=7 * 3600 + 120, in_config=True),
    dict(profile="prod", kind="sso", allowed=True, logged_in=True, account_id="210987654321", left=45 * 60 + 10, in_config=True),
    dict(profile="sandbox", kind="sso", allowed=True, logged_in=False, in_config=True),
    dict(profile="staging", kind="process", allowed=True, logged_in=False, in_config=False),
    dict(profile="legacy", kind="static", allowed=False, logged_in=False, in_config=False,
         reason=("profile.reason.static_keys", {})),
]


def T(id, name, state="disconnected", port=0, active=0, kind="ssh", user="ec2-user", **kw):
    t = dict(id=id, name=name, state=state, port=port, active=active, kind=kind, user=user,
             target="i-0123456789abcdef" + "0123456789ab"["123456789aw".index(id[-1])], rdp_ready=False, instance=None, last_error=None)
    t.update(kw)
    return t


TUNNELS = [
    T("t1", "web-1", "connected", 23001, active=2, instance=dict(state="running", registered=True, ping="Online")),
    T("t2", "win-jump", "connected", 23002, active=1, kind="rdp", user="ssmt-dev", rdp_ready=True,
      instance=dict(state="running", registered=True, ping="Online")),
    T("t3", "db-1", "idle", 23003, instance=dict(state="running", registered=True, ping="Online")),
    T("t4", "bastion", "connecting", 23004),
    T("t5", "build-1", "disconnected", 23005, user="ubuntu",
      instance=dict(state="running", registered=True, ping="Online", old_agent=True)),
    T("t6", "batch-1", "disconnected", 23006, instance=dict(state="running", registered=False)),
    T("t7", "legacy-1", "disconnected", 23007, instance=dict(state="running", registered=True, ping="ConnectionLost")),
    T("t8", "api-1", "no_access", 23101),
    T("t9", "api-2", "error", 23102, last_error=("reason.port_in_use", {})),
    T("ta", "old-box", "disconnected", 23103, instance=dict(gone=True)),
]
GROUPS = [("dev", "ap-northeast-1", ["t1", "t2", "t3", "t4"]), ("dev", "us-west-2", ["t5", "t6", "t7"]),
          ("prod", "ap-northeast-1", ["t8", "t9", "ta"])]
# A Windows tunnel without RDP provisioning (shown only in the submenu gallery, not in the menu).
TUNNELS.append(T("tw", "win-ops", "disconnected", 23002, kind="rdp", user="Administrator", provision=False,
                 instance=dict(state="running", registered=True, ping="Online")))
REGION_OF = {tid: g[1] for g in GROUPS for tid in g[2]}
REGION_OF["tw"] = "ap-northeast-1"
PROFILE_OF = {tid: g[0] for g in GROUPS for tid in g[2]}
PROFILE_OF["tw"] = "dev"
BY_ID = {t["id"]: t for t in TUNNELS}
BY_NAME = {t["name"]: t for t in TUNNELS}

WARNINGS = [("check.plugin_unverified", {"version": "1.2.707.0", "tested": PLUGIN_VERSION})]
CONFIG_ERROR = ("error", {"error": "yaml: line 12: did not find expected key"})

# Values the app formats with system formatters (RelativeDateTimeFormatter, DateFormatter) or gets from the system.
SYSTEM_TEXT = {
    "en": {"ago1": "1 min. ago", "ago2": "2 min. ago", "launched": "Nov 3, 2026 at 9:41 AM", "sys_lang": "en"},
    "zh": {"ago1": "1分钟前", "ago2": "2分钟前", "launched": "2026年11月3日 09:41", "sys_lang": "zh-Hans"},
}

# ----------------------------------------------------------------------------- prose (not UI labels)

PROSE = {
    "en": {
        "switch": 'English | <a href="ssm-tunnel-mockup.zh-CN.html">简体中文</a>',
        "title": "SSM Tunnel · macOS menu bar UI mockup",
        "intro": "An illustration of the macOS menu bar app. It is generated by <code>tools/gen-mockup.py</code> "
                 "from the app's own string tables and a port of the code that builds the menu, so the wording, order, "
                 "icons and colors follow the implementation. All profiles, account IDs, instance IDs and names are made up. "
                 "Hover a row to see its tooltip. Design: <a href=\"ssm-tunnel-design.md\">ssm-tunnel-design.md</a> 4.4.",
        "nav": ["Menu", "⌥ alternates", "Tunnel states", "Account rows", "Submenus", "Other menu states",
                "Instance discovery", "Details", "About", "Notifications", "Copy All"],
        "h_menu": "1. The menu",
        "l_menu": "Grouped by account: the account row (sign-in state, account ID, time left), then its tunnels. "
                  "Region subheaders appear only when an account's tunnels span regions. The port column is shown only "
                  "for a healthy connected or disconnected tunnel. Shown here: web-1 ▸ Connection Info ▸.",
        "h_alt": "2. Holding ⌥",
        "l_alt": "With ⌥ held, each tunnel row is replaced by its alternate, which connects or disconnects with one "
                 "click. A tunnel whose instance no longer exists has no alternate and keeps its normal row.",
        "h_states": "3. Tunnel rows by state",
        "l_states": "When a tunnel isn't running, instance problems take precedence: gone > stopped > not registered "
                    "with SSM > offline > the tunnel's own state. ① (old SSM Agent) is appended to the status text "
                    "in the status color; while connected, \"RDP credentials ready\" is prepended for a provisioned "
                    "Windows tunnel.",
        "c_case": "Case", "c_row": "Menu row", "c_symbol": "SF Symbol",
        "cases": {
            "connected2": "Connected, 2 client connections", "connected0": "Connected, no client connection yet",
            "rdp": "Connected, RDP credentials provisioned", "connecting": "Connecting", "retrying": "Retrying",
            "disconnected": "Not connected", "old": "Not connected, SSM Agent older than 3.0.222",
            "idle": "Disconnected after the local idle timeout", "server_idle": "Disconnected by the server-side idle timeout",
            "error": "Ended with an error (full text in the tooltip and Details)",
            "no_access": "StartSession returned AccessDenied", "not_registered": "Instance not registered with SSM",
            "offline": "SSM Agent not Online (cached PingStatus)", "stopped": "Instance stopped",
            "gone": "Instance no longer exists",
        },
        "h_accounts": "4. Account rows",
        "l_accounts": "The right-hand text is small; red and orange are kept for real problems, so \"Not signed in\" "
                      "is gray. The account ID column is dropped when no account has an ID. Unusable profiles have no "
                      "submenu; the full reason is in the tooltip.",
        "acases": {
            "in_h": "Signed in, expires in hours", "in_m": "Signed in, expires within the hour",
            "in": "Signed in, no expiry known", "expired": "Credentials expired", "out": "Not signed in",
            "busy_sso": "Signing in (SSO, in the browser)", "busy_scan": "Refreshing instances",
            "unusable": "Profile can't be used", "missing": "Used in config.yaml, missing from ~/.aws/config",
        },
        "h_sub": "5. Submenus",
        "s_account": "Account submenu, idle and while a scan runs (only Sign In and Refresh Instances are disabled while busy)",
        "s_rdp": "RDP tunnel: Copy RDP Password appears only while credentials are ready",
        "s_rdp_own": "RDP tunnel without provisioning: the remark is a header row",
        "s_gone": "Tunnel whose instance no longer exists",
        "s_ssh": "SSH",
        "s_ssh_none": "SSH, before the key exists",
        "s_settings": "Settings ▸ Language",
        "s_other": "Other Profiles (profiles not used in config.yaml)",
        "s_problems": "Issues: self-check warnings and config errors, cut to one line (full text in the tooltip)",
        "h_states2": "6. Other menu states",
        "s_starting": "Before the first state arrives",
        "s_failed": "The state couldn't be read",
        "s_down": "The core exited or failed to start",
        "s_new": "New user: no profile in config.yaml yet, so every profile is listed",
        "h_scan": "7. Instance discovery window",
        "l_scan": "Refresh Instances opens the window at once with progress pushed by the core, then shows the "
                  "result in place. Existing instances and instances not registered with SSM can't be selected; "
                  "notes for selectable rows are listed under the table.",
        "s_progress": "While scanning", "s_result": "Result (regions configured, so Scan All Regions is offered)",
        "h_details": "8. Details window",
        "l_details": "Tunnel, instance and account sections. Opens from the cache, then refreshes once in the background.",
        "h_about": "9. About window",
        "l_about": "No account or instance IDs. Open Logs Folder lives here (and in the menu when the core is down).",
        "h_notify": "10. Notifications",
        "l_notify": "Title: the translated message · tunnel; body: the untranslated detail (AWS error etc.), if any. "
                    "The suggested action becomes a button.",
        "ncases": ["Silent sign-in at launch failed", "Connect failed: credentials invalid",
                   "Preflight: instance offline", "Server-side idle timeout", "Config file has errors",
                   "RDP credentials provisioned"],
        "h_copy": "11. Copy All",
        "l_copy": "The text that Connection Info ▸ Copy All puts on the clipboard: aligned columns in the UI language, "
                  "the remark (if any) on the last line.",
        "menubar": "Menu bar icon",
        "tooltip": "Tooltip",
        "footer": "Generated file; edit tools/gen-mockup.py and run <code>python3 tools/gen-mockup.py</code>.",
    },
    "zh": {
        "switch": '<a href="ssm-tunnel-mockup.html">English</a> | 简体中文',
        "title": "SSM Tunnel · macOS 菜单栏界面示意稿",
        "intro": "macOS 菜单栏 app 的示意稿，由 <code>tools/gen-mockup.py</code> 根据 app 自己的字符串表和构建菜单的代码生成，"
                 "所以文字、顺序、图标和颜色都与实现一致。所有 profile、账号 ID、实例 ID 和名字都是虚构的。"
                 "鼠标悬停在菜单行上可以看到 tooltip。设计见 <a href=\"ssm-tunnel-design.zh-CN.md\">ssm-tunnel-design.zh-CN.md</a> 4.4。",
        "nav": ["菜单", "⌥ 替换项", "隧道状态", "账号行", "子菜单", "其他菜单状态", "实例发现", "详情", "关于", "通知", "复制全部"],
        "h_menu": "1. 菜单",
        "l_menu": "按账号分组：账号行（登录状态、账号 ID、剩余时间）下面是它的隧道。同一账号的隧道跨 region 时才有 region 小标题。"
                  "只有正常的已连接 / 未连接隧道才显示端口列。这里展开的是 web-1 ▸ 连接信息 ▸。",
        "h_alt": "2. 按住 ⌥",
        "l_alt": "按住 ⌥ 时每条隧道行换成替换项，点一下直接连接或断开。实例已不存在的隧道没有替换项，保持原样。",
        "h_states": "3. 各状态下的隧道行",
        "l_states": "隧道没在运行时，实例层面的问题优先：已不存在 > 已停止 > 未注册到 SSM > 离线 > 隧道自己的状态。"
                    "①（旧版 SSM Agent）追加在状态文字后面，颜色与状态文字相同；已连接且下发了 RDP 凭据的 Windows 隧道，"
                    "状态前面加\"RDP 凭据已就绪\"。",
        "c_case": "情形", "c_row": "菜单行", "c_symbol": "SF Symbol",
        "cases": {
            "connected2": "已连接，2 个客户端连接", "connected0": "已连接，还没有客户端连接",
            "rdp": "已连接，已下发 RDP 凭据", "connecting": "连接中", "retrying": "重试中",
            "disconnected": "未连接", "old": "未连接，SSM Agent 低于 3.0.222",
            "idle": "本地空闲超时后断开", "server_idle": "服务端空闲超时断开",
            "error": "出错结束（完整信息在 tooltip 和详情里）",
            "no_access": "StartSession 返回过 AccessDenied", "not_registered": "实例未注册到 SSM",
            "offline": "SSM Agent 不是 Online（PingStatus 缓存值）", "stopped": "实例已停止",
            "gone": "实例已不存在",
        },
        "h_accounts": "4. 账号行",
        "l_accounts": "右侧是小字；红色、橙色只留给真正的问题，所以\"未登录\"是灰色。没有任何账号有 ID 时去掉账号 ID 列。"
                      "不可用的 profile 没有子菜单，完整原因在 tooltip 里。",
        "acases": {
            "in_h": "已登录，几小时后过期", "in_m": "已登录，一小时内过期", "in": "已登录，过期时间未知",
            "expired": "凭证已过期", "out": "未登录", "busy_sso": "登录中（SSO，在浏览器里完成）",
            "busy_scan": "刷新实例列表中", "unusable": "profile 不可用",
            "missing": "config.yaml 里用到了，但 ~/.aws/config 里没有",
        },
        "h_sub": "5. 子菜单",
        "s_account": "账号子菜单，空闲时和扫描中（进行中只禁用登录和刷新实例列表）",
        "s_rdp": "RDP 隧道：凭据就绪时才有\"复制 RDP 密码\"",
        "s_rdp_own": "没开凭据下发的 RDP 隧道：说明是一行小标题",
        "s_gone": "实例已不存在的隧道",
        "s_ssh": "SSH",
        "s_ssh_none": "SSH，密钥还没生成时",
        "s_settings": "设置 ▸ 语言",
        "s_other": "其他 profile（config.yaml 没用到的 profile）",
        "s_problems": "问题：自检警告和配置错误，截成一行（完整内容在 tooltip 里）",
        "h_states2": "6. 其他菜单状态",
        "s_starting": "收到第一份状态之前",
        "s_failed": "读取状态失败",
        "s_down": "core 退出或启动失败",
        "s_new": "新用户：config.yaml 里还没有 profile，列出全部 profile",
        "h_scan": "7. 实例发现窗口",
        "l_scan": "点\"刷新实例列表\"立刻打开窗口，显示 core 推送的进度，扫完原地换成结果。已有的实例和未注册到 SSM 的实例不能勾选；"
                  "可勾选行的说明列在表格下面。",
        "s_progress": "扫描中", "s_result": "结果（配置里写了 regions，所以提供\"扫描全部 region\"）",
        "h_details": "8. 详情窗口",
        "l_details": "隧道、实例、账号三块。打开时先显示缓存，再在后台刷新一次。",
        "h_about": "9. 关于窗口",
        "l_about": "不显示账号 ID 和实例 ID。\"打开日志目录\"在这里（core 出问题时菜单里也有）。",
        "h_notify": "10. 系统通知",
        "l_notify": "标题：翻译后的消息 · 隧道名；正文：未翻译的详细信息（AWS 错误等），没有就空着。建议的操作是通知上的按钮。",
        "ncases": ["启动时静默登录失败", "连接失败：凭证无效", "连接前检查：实例离线", "服务端空闲超时", "配置文件有错误", "已下发 RDP 凭据"],
        "h_copy": "11. 复制全部",
        "l_copy": "连接信息 ▸ 复制全部 写进剪贴板的内容：按界面语言对齐的两列，有说明时放在最后一行。",
        "menubar": "菜单栏图标",
        "tooltip": "Tooltip",
        "footer": "生成的文件；改 tools/gen-mockup.py 后运行 <code>python3 tools/gen-mockup.py</code>。",
    },
}


# ----------------------------------------------------------------------------- page builder

class Page:
    def __init__(self, lang, table, other_table_keys):
        self.lang = lang
        self.s = load_strings(table)
        self.other = other_table_keys
        self.sys = SYSTEM_TEXT[lang]
        self.p = PROSE[lang]

    # --- strings

    def L(self, key, **args):
        """L(): look up a UI string; fail loudly when it is missing from either table or a placeholder stays empty."""
        if key not in self.s:
            raise Fail(f"string key {key!r} missing from the {self.lang} table")
        if key not in self.other:
            raise Fail(f"string key {key!r} missing from the other table")
        return self.fmt(self.s[key], args, key)

    def fmt(self, template, args, key="?"):
        out = template
        for k, v in args.items():
            if isinstance(v, (list, tuple)):
                v = self.s["list.separator"].join(str(x) for x in v)
            out = out.replace("{" + k + "}", str(v))
        left = re.findall(r"\{[a-z_]+\}", out)
        if left:
            raise Fail(f"unfilled placeholder {left} in {key!r}")
        return out

    def msg_text(self, m):
        key, args = m
        tmpl = self.L("msg." + key, **{k: v for k, v in args.items() if "{" + k + "}" in self.s.get("msg." + key, "")})
        return tmpl

    def msg_detail(self, m):
        key, args = m
        e = args.get("error")
        if not e or "{error}" in self.s["msg." + key]:
            return None
        return e

    def msg_full(self, m):
        d = self.msg_detail(m)
        return self.msg_text(m) + (self.L("detail.separator") + d if d else "")

    def region_label(self, r):
        return f'{self.L("region." + r)} · {r}'

    # --- UI.display / stateText / stateIcon ports

    def state_icon(self, state):
        return {"connected": ("circle.fill", "green"), "connecting": ("arrow.triangle.2.circlepath", "blue"),
                "retrying": ("arrow.triangle.2.circlepath", "blue"), "idle": ("circle.dotted", "yellow"),
                "server_idle": ("circle.dotted", "yellow"), "error": ("exclamationmark.triangle.fill", "orange"),
                "no_access": ("nosign", "gray")}.get(state, ("circle", "sec"))

    def state_text(self, t):
        st = t["state"]
        if st == "connected":
            n = t["active"]
            if n > 0:
                return self.L("state.connections.one") if n == 1 else self.L("state.connections", count=n)
            return self.L("state.connected")
        keys = {"connecting": "state.connecting", "retrying": "state.retrying", "idle": "state.idle",
                "server_idle": "state.server_idle", "error": "state.error", "no_access": "state.no_access"}
        return self.L(keys[st]) if st in keys else ""

    def display(self, t):
        running = t["state"] in ("connected", "connecting", "retrying")
        i = t.get("instance")
        if not running and i:
            if i.get("gone"):
                return ("nosign", "ter"), self.L("state.instance_gone"), "ter", True
            if i.get("state") == "stopped":
                return ("slash.circle", "gray"), self.L("state.instance_stopped"), "sec", True
            if i.get("registered") is False:
                return ("exclamationmark.triangle.fill", "orange"), self.L("state.not_registered"), "red", False
            if i.get("ping") and i["ping"] != "Online":
                return ("slash.circle", "gray"), self.L("state.instance_offline"), "sec", True
        st = t["state"]
        # Status text: UI.connectedText / UI.idleText, darker on light menus than the icon colors.
        color = "ctext" if st == "connected" else "orange" if st == "error" else "itext" if st in ("idle", "server_idle") else "sec"
        return self.state_icon(st), self.state_text(t), color, st == "no_access"

    # --- connection info (connectinfo.Build)

    def info(self, t):
        port = str(t["port"])
        items = [("host", "127.0.0.1", None), ("port", port, None)]
        remark = None
        if t["kind"] == "rdp":
            items.append(("address", "127.0.0.1:" + port, None))
            if t.get("provision", True):
                items.append(("rdp_user", t["user"], ("info.note.rdp_user", {})))
            else:
                remark = ("info.remark.own_accounts", {})
        else:
            o = f"-i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias={t['target']} -o HashKnownHosts=no"
            dest = f"{t['user']}@127.0.0.1"
            items += [("user", t["user"], None),
                      ("identity_file", "~/.ssh/ssm-tunnel/id_ed25519", ("info.note.identity_file", {})),
                      ("ssh_alias", t["name"], ("info.note.ssh_alias", {"include": "Include ~/.ssh/ssm-tunnel/ssh_config"})),
                      ("host_key_alias", t["target"], None),
                      ("ssh_command", f"ssh -p {port} {o} {dest}", None),
                      ("scp_command", f"scp -P {port} {o} <local-file> {dest}:<remote-path>", None)]
        return dict(tunnel=t["name"], profile=PROFILE_OF.get(t["id"], "dev"), region=REGION_OF.get(t["id"], "ap-northeast-1"),
                    target=t["target"], kind=t["kind"], items=items, remark=remark)

    def info_text(self, info):
        """AppController.infoText (Copy All)."""
        s = f'{info["tunnel"]} ({info["profile"]} · {info["region"]} · {info["target"]})\n'
        labels = [self.L("info." + k) for k, _, _ in info["items"]]
        w = max(display_width(x) for x in labels)
        for lab, (_, v, _) in zip(labels, info["items"]):
            s += lab + " " * (w - display_width(lab) + 2) + v + "\n"
        if info["remark"]:
            s += self.msg_text(info["remark"]) + "\n"
        return s

    # --- menu items (dicts rendered by render_menu)

    @staticmethod
    def item(title=None, **kw):
        d = dict(kind="item", title=title)
        d.update(kw)
        return d

    SEP = dict(kind="sep")

    def header(self, text, indent=0):
        return dict(kind="header", title=text, indent=indent)

    def account_tabs(self, rows):
        ids = [((a or {}).get("account_id") or "", "mono") for _, a in rows]
        names = [(p, "bold") for p, _ in rows]
        return tabs([names], gap=20) if all(not x for x, _ in ids) else tabs([names, ids], gap=20)

    def expires_in(self, left):
        if left is None:
            return None
        if left <= 0:
            return self.L("account.expired")
        if left < 3600:
            return self.L("account.expires_minutes", n=max(1, left // 60))
        return self.L("account.expires_hours", n=left // 3600)

    def account_item(self, a, profile, tb, busy=None, hl=False, sid=None):
        allowed = bool(a and a["allowed"])
        if busy:
            mark, right = ("ellipsis.circle.fill", "blue"), busy
        elif a and not a["allowed"]:
            mark = ("xmark.circle", "ter")
            right = short(self.msg_text(a["reason"]) if a.get("reason") else self.L("account.unavailable"), 20)
        elif a is None:
            mark, right = ("xmark.circle", "ter"), self.L("account.not_in_aws_config")
        elif a["logged_in"]:
            mark, right = ("checkmark.circle.fill", "green"), self.expires_in(a.get("left")) or self.L("account.signed_in")
        elif a.get("expired"):
            mark, right = ("exclamationmark.circle.fill", "orange"), self.L("account.expired")
        else:
            mark, right = ("circle.dashed", "sec"), self.L("account.signed_out")
        cols = [(profile, "bold", "label" if allowed else "ter")]
        if len(tb) > 1:
            cols.append(((a or {}).get("account_id") or "", "mono", "sec"))
        cols.append((right, "small", "blue" if busy else ("sec" if allowed else "ter")))
        tip = self.msg_full(a["reason"]) if a and a.get("reason") and not allowed else None
        return self.item(icon=mark, cols=cols, tabs=tb, submenu=allowed, disabled=not allowed, hl=hl, tip=tip, sid=sid)

    def tunnel_item(self, t, tb, hl=False, sid=None):
        icon, text, color, dim = self.display(t)
        status = text
        if t.get("rdp_ready"):
            status = self.L("tunnel.rdp_ready") + ("" if not status else " · " + status)
        old = (t.get("instance") or {}).get("old_agent")
        if old:
            status += ("" if not status else " · ") + "①"
        healthy = t["state"] in ("connected", "disconnected") and not dim and text == self.state_text(t)
        cols = [(t["name"], "bold", "ter" if dim else "label"), (f':{t["port"]}' if healthy else "", "mono", "label"),
                (status, "small", color)]
        running = t["state"] in ("connected", "connecting", "retrying")
        tip = " · ".join([t["target"], self.region_label(REGION_OF.get(t["id"], "ap-northeast-1"))])
        tip += "\n" + self.L("tunnel.tip_option_disconnect" if running else "tunnel.tip_option_connect")
        if old:
            tip += "\n① " + self.L("tunnel.old_agent")
        if t.get("last_error"):
            tip += "\n" + self.msg_full(t["last_error"])
        return self.item(icon=icon, cols=cols, tabs=tb, indent=1, submenu=True, hl=hl, tip=tip, sid=sid)

    def alt_item(self, t):
        running = t["state"] in ("connected", "connecting", "retrying")
        if not running and (t.get("instance") or {}).get("gone"):
            return None
        title = self.L("tunnel.disconnect_named" if running else "tunnel.connect_named", name=t["name"])
        return self.item(title, icon=("stop.circle", "red") if running else ("play.circle", "green"), indent=1)

    def main_menu(self, accounts=ACCOUNTS, groups=GROUPS, busy=None, problems=True, hl=None, alt=False):
        """AppController.rebuild for a loaded snapshot. hl: sid of the highlighted row."""
        busy = busy or {}
        out = []
        p = self.problems_rows() if problems else []
        if p:
            out.append(self.item(cols=[("⚠ " + (self.L("menu.problems.one") if len(p) == 1 else self.L("menu.problems", count=len(p))), "menu", "orange")],
                                 submenu=True, sid="problems", hl=hl == "problems"))
            out.append(self.SEP)
        used = [a for a in accounts if a["in_config"]]
        main = used or accounts
        profiles = [a["profile"] for a in main]
        for g in groups:
            if g[0] not in profiles:
                profiles.append(g[0])
        find = lambda name: next((a for a in accounts if a["profile"] == name), None)
        atabs = self.account_tabs([(n, find(n)) for n in profiles])
        for n, name in enumerate(profiles):
            if n:
                out.append(self.SEP)
            a = find(name)
            out.append(self.account_item(a, name, atabs, busy.get(name), hl=hl == "acct:" + name, sid="acct:" + name))
            gs = [g for g in groups if g[0] == name]
            multi = len({g[1] for g in gs}) > 1
            names = [BY_ID[i]["name"] for g in gs for i in g[2]]
            ttabs = tabs([[(x, "bold") for x in names], [(":00000", "mono")]], gap=16, minimum=80)
            for g in gs:
                if multi:
                    out.append(self.header(self.region_label(g[1]), indent=1))
                for tid in g[2]:
                    t = BY_ID[tid]
                    a2 = self.alt_item(t) if alt else None
                    out.append(a2 if a2 else self.tunnel_item(t, ttabs, hl=hl == "tun:" + t["name"], sid="tun:" + t["name"]))
            if not gs and a and a["allowed"]:
                out.append(self.item(self.L("menu.no_tunnels"), indent=1))
        out.append(self.SEP)
        if any(BY_ID[i]["state"] in ("connected", "connecting", "retrying") for g in groups for i in g[2]):
            out.append(self.item(self.L("menu.disconnect_all"), icon=("bolt.horizontal.circle", "tmpl")))
        if used and any(not a["in_config"] for a in accounts):
            out.append(self.item(self.L("menu.other_profiles"), icon=("person.2", "tmpl"), submenu=True, sid="other", hl=hl == "other"))
        out.append(self.item("SSH", icon=("terminal", "tmpl"), submenu=True, sid="ssh", hl=hl == "ssh"))
        out.append(self.item(self.L("menu.settings"), icon=("gearshape", "tmpl"), submenu=True, sid="settings", hl=hl == "settings"))
        out.append(self.SEP)
        out.append(self.item(self.L("menu.about"), icon=("info.circle", "tmpl")))
        out.append(self.item(self.L("menu.quit"), icon=("power", "tmpl"), key="⌘Q"))
        return out

    def problems_rows(self):
        rows = [self.msg_full(w) for w in WARNINGS]
        rows.append(self.L("menu.config_error", error=self.msg_full(CONFIG_ERROR)))
        return rows

    def problems_menu(self):
        return [self.item(short(r, 60), tip=r) for r in self.problems_rows()]

    def account_menu(self, a, busy=False):
        idle = not busy
        out = [self.item(self.L("account.sign_in_again") if a["logged_in"] else self.L("account.sign_in"), disabled=not idle),
               self.item(self.L("account.refresh_instances"), disabled=not idle)]
        if a["logged_in"]:
            out += [self.SEP, self.item(self.L("account.sign_out"))]
        return out

    def tunnel_menu(self, t, hl_info=False):
        running = t["state"] in ("connected", "connecting", "retrying")
        if running:
            out = [self.item(self.L("tunnel.disconnect"))]
        elif not (t.get("instance") or {}).get("gone"):
            out = [self.item(self.L("tunnel.connect"))]
        else:
            out = [self.item(self.L("state.instance_gone"), disabled=True, tip=self.L("tunnel.gone_tip"))]
        out.append(self.item(self.L("tunnel.connection_info"), submenu=True, hl=hl_info, sid="info"))
        out.append(self.item(self.L("tunnel.details")))
        if t["kind"] == "rdp" and (t.get("rdp_ready") or t.get("provision", True)):
            out.append(self.SEP)
            if t.get("rdp_ready"):
                out.append(self.item(self.L("tunnel.copy_rdp_password")))
            if t.get("provision", True):  # only where the app manages accounts (rdpProvision)
                out.append(self.item(self.L("tunnel.delete_rdp_accounts")))
        return out

    def info_menu(self, info):
        commands = {"ssh_command": self.L("info.copy_ssh_command"), "scp_command": self.L("info.copy_scp_command")}
        rows = [it for it in info["items"] if it[0] not in commands]
        tb = tabs([[(self.L("info." + k), "menu") for k, _, _ in rows]], gap=16, minimum=40)
        out = []
        for k, v, note in rows:
            tip = (self.msg_full(note) + "\n" if note else "") + self.L("info.click_to_copy")
            out.append(self.item(icon=("doc.on.doc", "tmpl"), cols=[(self.L("info." + k), "menu", "sec"), (v, "mono", "label")], tabs=tb, tip=tip))
        if info["remark"]:
            out.append(self.header(short(self.msg_text(info["remark"]), 40)))
        out.append(self.SEP)
        for k, v, _ in info["items"]:
            if k in commands:
                out.append(self.item(commands[k], icon=("terminal", "tmpl"), tip=v))
        out.append(self.item(self.L("info.copy_all"), icon=("doc.on.clipboard", "tmpl")))
        return out

    def ssh_menu(self, have_key=True):
        out = [self.header(self.L("ssh.key"))]
        if have_key:
            out += [self.item(KEY_FP[:30] + "…" if len(KEY_FP) > 30 else KEY_FP, disabled=True, tip=KEY_FP), self.item(self.L("ssh.copy_public_key")),
                    self.item(self.L("ssh.rotate"))]
        else:
            out += [self.item(self.L("ssh.not_generated"), disabled=True, tip=self.L("ssh.not_generated.tip")),
                    self.item(self.L("ssh.generate"))]
        out += [self.item(self.L("ssh.open_key_folder")), self.SEP, self.header("ssh_config"),
                self.item(self.L("ssh.copy_include")), self.item(self.L("ssh.open_ssh_config")), self.SEP,
                self.header("known_hosts"), self.item(self.L("ssh.clean_stale")), self.item(self.L("ssh.clear_all"))]
        return out

    def settings_menu(self, hl_lang=False):
        return [self.item(self.L("settings.auto_login"), state="on"), self.item(self.L("settings.launch_at_login")),
                self.item(self.L("settings.language"), submenu=True, hl=hl_lang, sid="lang"), self.SEP,
                self.item(self.L("settings.edit_config"), key="⌘E"), self.item(self.L("settings.reload_config"), key="⌘R")]

    def language_menu(self):
        names = {"en": "English", "zh-Hans": "简体中文"}
        return [self.item(self.L("settings.language.system", language=names[self.sys["sys_lang"]]), state="on"), self.SEP,
                self.item("English"), self.item("简体中文")]

    def other_menu(self):
        more = [a for a in ACCOUNTS if not a["in_config"]]
        tb = self.account_tabs([(a["profile"], a) for a in more])
        return [self.account_item(a, a["profile"], tb) for a in more]

    # ------------------------------------------------------------------------- rendering

    def render_row(self, it, flags):
        if it["kind"] == "sep":
            return '<div class="ms"></div>'
        if it["kind"] == "header":
            pad = it.get("indent", 0) * 14
            return f'<div class="mh" style="padding-left:{pad}px">{self.lead(flags, None, None)}<span>{E(it["title"])}</span></div>'
        cls = ["mi"]
        if it.get("hl"):
            cls.append("hl")
        if it.get("disabled") and not it.get("cols"):
            cls.append("dis")
        tip = f' title="{E(it["tip"])}"' if it.get("tip") else ""
        pad = it.get("indent", 0) * 14
        body = []
        if it.get("cols"):
            start = 0
            for n, (text, font, color) in enumerate(it["cols"]):
                last = n == len(it["cols"]) - 1
                w = "" if last else f' style="width:{it["tabs"][n] - start}px"'
                body.append(f'<span class="c f-{font} k-{color}"{w}>{E(text)}</span>')
                if not last:
                    start = it["tabs"][n]
        else:
            body.append(f'<span class="c f-menu">{E(it["title"])}</span>')
        tail = ""
        if it.get("key"):
            tail += f'<span class="ke">{E(it["key"])}</span>'
        if it.get("submenu"):
            tail += sf("chevron.right", "sec", "sf ar")
        return (f'<div class="{" ".join(cls)}" style="padding-left:{pad}px"{tip}>{self.lead(flags, it.get("state"), it.get("icon"))}'
                f'<span class="tx">{"".join(body)}</span>{tail}</div>')

    def lead(self, flags, state, icon):
        out = ""
        if flags["state"]:
            mark = sf("checkmark", "label", "sf st") if state == "on" else sf("minus", "label", "sf st") if state == "mixed" else '<span class="st"></span>'
            out += mark
        if flags["image"]:
            out += sf(icon[0], icon[1], "sf im") if icon else '<span class="im"></span>'
        return out

    ROW_H, SEP_H, HEAD_H, PAD = 24, 11, 22, 6

    def row_top(self, items, sid):
        y = self.PAD
        for it in items:
            if it.get("sid") == sid:
                return y
            y += self.SEP_H if it["kind"] == "sep" else self.HEAD_H if it["kind"] == "header" else self.ROW_H
        raise Fail(f"no row {sid}")

    def height(self, items):
        return self.PAD * 2 + sum(self.SEP_H if it["kind"] == "sep" else self.HEAD_H if it["kind"] == "header" else self.ROW_H for it in items)

    def panel(self, items, top=0, cls="", extra=""):
        flags = {"state": any(it.get("state") for it in items),
                 "image": any(it.get("icon") for it in items if it["kind"] == "item")}
        rows = "".join(self.render_row(it, flags) for it in items)
        return f'<div class="menu {cls}" style="margin-top:{top}px">{rows}{extra}</div>'

    def cascade(self, chain, menubar=False, crop="", tip=""):
        """A menu with open submenus: chain = [items, (sid in previous, items), ...].
        crop: "top" / "bottom" when the first panel is only a slice of the menu (drawn faded at that edge)."""
        tops, panels = [0], []
        y = 0
        prev = chain[0]
        panels.append(self.panel(prev, 0, cls="crop-" + crop if crop else "", extra=tip))
        for sid, items in chain[1:]:
            y = y + self.row_top(prev, sid) - self.PAD
            tops.append(y)
            panels.append(self.panel(items, y))
            prev = items
        h = max(t + self.height(c if isinstance(c, list) else c[1]) for t, c in zip(tops, chain))
        bar = ""
        if menubar:
            bar = (f'<div class="menubar"><span class="mbi">{sf("point.3.filled.connected.trianglepath.dotted", "label", "sf mb")}</span>'
                   f'<span class="mbcap">{E(self.p["menubar"])}: point.3.filled.connected.trianglepath.dotted</span></div>')
        return f'<div class="scene">{bar}<div class="cascade" style="min-height:{h}px">{"".join(panels)}</div></div>'

    def fig(self, caption, content):
        return f'<figure>{content}<figcaption>{caption}</figcaption></figure>'

    # ------------------------------------------------------------------------- sections

    def s_menu(self):
        web = BY_NAME["web-1"]
        main = self.main_menu(hl="tun:web-1")
        sub = self.tunnel_menu(web, hl_info=True)
        info = self.info_menu(self.info(web))
        tip = self.tunnel_item(BY_NAME["build-1"], [0, 0, 0])["tip"]
        # The tooltip sits under the open submenus, level with the build-1 row or below the Connection Info panel.
        info_bottom = self.row_top(main, "tun:web-1") - self.PAD + self.row_top(sub, "info") - self.PAD + self.height(info)
        y = max(self.row_top(main, "tun:build-1") + self.ROW_H, info_bottom + 14)
        tipbox = (f'<div class="tooltip" style="top:{y}px;left:calc(100% - 30px)"><b>{E(self.p["tooltip"])} · build-1</b><br>'
                  f'{"<br>".join(E(x) for x in tip.split(chr(10)))}</div>')
        return self.cascade([main, ("tun:web-1", sub), ("info", info)], menubar=True, tip=tipbox)

    def s_alt(self):
        return self.cascade([self.main_menu(problems=False, alt=True)])

    def s_states(self):
        c = self.p["cases"]
        on = dict(state="running", registered=True, ping="Online")
        cases = [
            ("connected2", T("x1", "web-1", "connected", 23001, active=2, instance=on)),
            ("connected0", T("x1", "web-1", "connected", 23001, instance=on)),
            ("rdp", T("x1", "win-jump", "connected", 23002, active=1, kind="rdp", rdp_ready=True, instance=on)),
            ("connecting", T("x1", "bastion", "connecting", 23004)),
            ("retrying", T("x1", "bastion", "retrying", 23004)),
            ("disconnected", T("x1", "web-1", "disconnected", 23001, instance=on)),
            ("old", T("x1", "build-1", "disconnected", 23005, instance=dict(on, old_agent=True))),
            ("idle", T("x1", "db-1", "idle", 23003, instance=on)),
            ("server_idle", T("x1", "db-1", "server_idle", 23003, instance=on)),
            ("error", T("x1", "api-2", "error", 23102, last_error=("reason.port_in_use", {}))),
            ("no_access", T("x1", "api-1", "no_access", 23101)),
            ("not_registered", T("x1", "batch-1", "disconnected", 23006, instance=dict(state="running", registered=False))),
            ("offline", T("x1", "legacy-1", "disconnected", 23007, instance=dict(state="running", registered=True, ping="ConnectionLost"))),
            ("stopped", T("x1", "web-3", "disconnected", 23008, instance=dict(state="stopped", registered=True, ping="ConnectionLost"))),
            ("gone", T("x1", "old-box", "disconnected", 23103, instance=dict(gone=True))),
        ]
        tb = tabs([[(t["name"], "bold") for _, t in cases], [(":00000", "mono")]], gap=16, minimum=80)
        rows = []
        for key, t in cases:
            it = self.tunnel_item(t, tb)
            it["submenu"] = True
            icon = self.display(t)[0]
            row = self.panel([it], cls="one")
            rows.append(f'<tr><td>{E(c[key])}</td><td>{row}</td><td><code>{E(icon[0])}</code></td></tr>')
        return (f'<table class="legend"><thead><tr><th>{E(self.p["c_case"])}</th><th>{E(self.p["c_row"])}</th>'
                f'<th>{E(self.p["c_symbol"])}</th></tr></thead><tbody>{"".join(rows)}</tbody></table>')

    def s_accounts(self):
        c = self.p["acases"]
        base = dict(kind="sso", allowed=True, in_config=True)
        cases = [
            ("in_h", dict(base, profile="dev", logged_in=True, account_id="123456789012", left=7 * 3600 + 60), None),
            ("in_m", dict(base, profile="prod", logged_in=True, account_id="210987654321", left=45 * 60 + 10), None),
            ("in", dict(base, profile="staging", kind="process", logged_in=True, account_id="123456789012"), None),
            ("expired", dict(base, profile="dev", logged_in=False, expired=True, account_id="123456789012"), None),
            ("out", dict(base, profile="sandbox", logged_in=False), None),
            ("busy_sso", dict(base, profile="sandbox", logged_in=False), self.L("account.signing_in_browser")),
            ("busy_scan", dict(base, profile="dev", logged_in=True, account_id="123456789012", left=7 * 3600), self.L("account.scanning")),
            ("unusable", dict(base, profile="legacy", allowed=False, logged_in=False, reason=("profile.reason.static_keys", {})), None),
            ("missing", None, None),
        ]
        names = [(a or {}).get("profile", "old-profile") for _, a, _ in cases]
        tb = self.account_tabs([(n, a) for n, (_, a, _) in zip(names, cases)])
        rows = []
        for (key, a, busy), name in zip(cases, names):
            it = self.account_item(a, name, tb, busy)
            sym = it["icon"][0]
            rows.append(f'<tr><td>{E(c[key])}</td><td>{self.panel([it], cls="one")}</td><td><code>{E(sym)}</code></td></tr>')
        return (f'<table class="legend"><thead><tr><th>{E(self.p["c_case"])}</th><th>{E(self.p["c_row"])}</th>'
                f'<th>{E(self.p["c_symbol"])}</th></tr></thead><tbody>{"".join(rows)}</tbody></table>')

    def s_submenus(self):
        dev = ACCOUNTS[0]
        main = self.main_menu(hl="acct:dev")
        acct_idle = self.cascade([main[:4], ("acct:dev", self.account_menu(dev))], crop="bottom")
        busy = self.L("account.scanning")
        main_b = self.main_menu(busy={"dev": busy}, hl="acct:dev")
        acct_busy = self.cascade([main_b[:4], ("acct:dev", self.account_menu(dev, busy=True))], crop="bottom")
        win = BY_NAME["win-jump"]
        m = self.main_menu(hl="tun:win-jump")
        rdp = self.cascade([m[:8], ("tun:win-jump", self.tunnel_menu(win, hl_info=True)), ("info", self.info_menu(self.info(win)))], crop="bottom")
        win_own = BY_ID["tw"]
        own = self.cascade([self.tunnel_menu(win_own, hl_info=True), ("info", self.info_menu(self.info(win_own)))])
        gone = self.cascade([self.tunnel_menu(BY_NAME["old-box"])])
        main_s = self.main_menu(hl="ssh")
        tail = main_s[-8:]
        ssh = self.cascade([tail, ("ssh", self.ssh_menu())], crop="top")
        ssh_none = self.cascade([self.ssh_menu(have_key=False)])
        main_set = self.main_menu(hl="settings")[-8:]
        settings = self.cascade([main_set, ("settings", self.settings_menu(hl_lang=True)), ("lang", self.language_menu())], crop="top")
        main_o = self.main_menu(hl="other")[-8:]
        other = self.cascade([main_o, ("other", self.other_menu())], crop="top")
        main_p = self.main_menu(hl="problems")[:4]
        probs = self.cascade([main_p, ("problems", self.problems_menu())], crop="bottom")
        p = self.p
        return "".join([
            f'<div class="row">{self.fig(E(p["s_account"]), acct_idle)}{self.fig("", acct_busy)}</div>',
            f'<div class="row">{self.fig(E(p["s_rdp"]), rdp)}</div>',
            f'<div class="row">{self.fig(E(p["s_rdp_own"]), own)}{self.fig(E(p["s_gone"]), gone)}</div>',
            f'<div class="row">{self.fig(E(p["s_ssh"]), ssh)}{self.fig(E(p["s_ssh_none"]), ssh_none)}</div>',
            f'<div class="row">{self.fig(E(p["s_settings"]), settings)}</div>',
            f'<div class="row">{self.fig(E(p["s_other"]), other)}{self.fig(E(p["s_problems"]), probs)}</div>',
        ])

    def s_states2(self):
        starting = [self.item(self.L("menu.starting"), disabled=True), self.item(self.L("menu.quit"), key="⌘Q")]
        failed = [self.item("⚠ " + self.L("menu.state_failed"), disabled=True, tip="broken pipe"),
                  self.item(self.L("menu.open_logs")), self.item(self.L("menu.quit"), key="⌘Q")]
        down_text = self.L("ui.core_exited", code=2)
        down = [self.item("⚠ " + short(down_text), disabled=True), self.item(self.L("menu.restart_core")),
                self.item(self.L("menu.open_logs")), self.SEP, self.item(self.L("menu.quit"), key="⌘Q")]
        bar = lambda sym: (f'<div class="menubar"><span class="mbi">{sf(sym, "label", "sf mb")}</span>'
                           f'<span class="mbcap">{E(self.p["menubar"])}: {E(sym)}</span></div>')
        scene = lambda items, sym: f'<div class="scene">{bar(sym)}<div class="cascade">{self.panel(items)}</div></div>'
        fresh = [dict(profile="dev", kind="sso", allowed=True, logged_in=False, in_config=False),
                 dict(profile="prod", kind="sso", allowed=True, logged_in=False, in_config=False)]
        new = self.main_menu(accounts=fresh, groups=[], problems=False)
        p = self.p
        return (f'<div class="row">{self.fig(E(p["s_starting"]), scene(starting, "point.3.connected.trianglepath.dotted"))}'
                f'{self.fig(E(p["s_failed"]), scene(failed, "point.3.connected.trianglepath.dotted"))}'
                f'{self.fig(E(p["s_down"]), scene(down, "exclamationmark.triangle"))}'
                f'{self.fig(E(p["s_new"]), scene(new, "point.3.connected.trianglepath.dotted"))}</div>')

    # --- windows

    def window(self, title, body, width, cls=""):
        return (f'<div class="win {cls}" style="width:{width}px"><div class="titlebar"><span class="tl r"></span>'
                f'<span class="tl y"></span><span class="tl g"></span><span class="wt">{E(title)}</span></div>'
                f'<div class="wbody">{body}</div></div>')

    def btn(self, text, default=False, disabled=False):
        cls = "btn" + (" def" if default else "") + (" dis" if disabled else "")
        return f'<span class="{cls}">{E(text)}</span>'

    def scan_view(self):
        regions = ["ap-northeast-1", "us-west-2"]
        cands = [
            dict(id="i-0fedcba9876543210", region="ap-northeast-1", label="web-2", platform="Amazon Linux 2023", ping="Online",
                 name="web-2", rport=22, user="ec2-user", lport=23008, writable=True, notes=[]),
            dict(id="i-0fedcba9876543211", region="ap-northeast-1", label="win-2",
                 platform="Microsoft Windows Server 2022 Datacenter 10.0.20348", ping="Online",
                 name="win-2", rport=3389, user=None, lport=23009, writable=True, notes=[("scan.note.windows", {})]),
            dict(id="i-0fedcba9876543212", region="us-west-2", label="build-2", platform="Ubuntu 22.04", ping="ConnectionLost",
                 name="build-2", rport=22, user="ubuntu", lport=23010, writable=True,
                 notes=[("scan.note.old_agent", {"version": "3.0.222"})]),
            dict(id="i-0123456789abcdef0", region="ap-northeast-1", label="web-1", platform="Amazon Linux 2023", ping="Online",
                 writable=False, existing="dev / web-1", notes=[]),
            dict(id="i-0fedcba9876543213", region="us-west-2", label="", platform="", ping=None,
                 writable=False, notes=[("scan.note.not_registered", {})]),
        ]
        new = sum(1 for c in cands if c["writable"])
        head = self.L("scan.header", regions=regions, found=len(cands), new=new)
        th = ["", self.L("scan.col.name"), self.L("scan.col.instance_id"), self.L("scan.col.region"), self.L("scan.col.platform"),
              self.L("scan.col.port_user"), self.L("scan.col.local_port"), self.L("scan.col.status")]
        rows = []
        for n, c in enumerate(cands):
            if c.get("existing"):
                status, color = self.L("scan.existing", where=c["existing"]), "sec"
            elif c["writable"]:
                status, color = c["ping"] or "", "green" if c["ping"] == "Online" else "sec"
            else:
                status, color = self.msg_text(c["notes"][0]) if c["notes"] else "", "red"
            name = c.get("name") or (c["label"] or "—")
            pu = "—" if not c.get("rport") else (f'{c["rport"]} · {c["user"]}' if c.get("user") else str(c["rport"]))
            box = f'<span class="cb{" on" if c["writable"] else " off"}">{sf("checkmark", "white", "sf") if c["writable"] else ""}</span>'
            rows.append(f'<tr class="{"z" if n % 2 else ""}"><td>{box}</td><td>{E(name)}</td><td class="mono">{E(c["id"])}</td>'
                        f'<td>{E(c["region"])}</td><td>{E(c["platform"])}</td><td>{E(pu)}</td>'
                        f'<td class="mono">{E(str(c["lport"])) if c.get("lport") else "—"}</td><td class="k-{color}">{E(status)}</td></tr>')
        notes = [(c.get("name") or c["id"]) + self.L("detail.separator") + self.msg_full(m) for c in cands if c["writable"] for m in c["notes"]]
        body = (f'<div class="sv"><div class="h">{E(head)}</div><div class="cap">{E(self.L("scan.explain"))}</div>'
                f'<table class="tbl"><thead><tr>{"".join(f"<th>{E(x)}</th>" for x in th)}</tr></thead><tbody>{"".join(rows)}</tbody></table>'
                + "".join(f'<div class="cap s">{E(x)}</div>' for x in notes)
                + f'<div class="cap s">{E(self.L("scan.account_level"))}</div>'
                f'<div class="bar">{self.btn(self.L("scan.scan_all"))}<span class="sp"></span>{self.btn(self.L("button.cancel"))}'
                f'{self.btn(self.L("scan.add", count=new), default=True)}</div></div>')
        title = self.L("scan.title", profile="dev")
        progress = (f'<div class="prog"><span class="spin"></span><div class="k-sec">'
                    f'{E(self.L("scan.progress.region_done", done=1, total=2, region="ap-northeast-1"))}</div>'
                    f'{self.btn(self.L("button.cancel"))}</div>')
        return (self.fig(E(self.p["s_progress"]), self.window(title, progress, 1180)) +
                self.fig(E(self.p["s_result"]), self.window(title, body, 1180)))

    def details_view(self):
        t = BY_NAME["web-1"]
        icon, text, color, _ = self.display(t)
        copy = sf("doc.on.doc", "sec", "sf cp")

        def row(k, v, mono=False, cp=False, color=None, note=None):
            vv = f'<span class="{"mono" if mono else ""} {"k-" + color if color else ""}">{E(v)}</span>' + (copy if cp else "")
            n = f'<div class="note">{E(note)}</div>' if note else ""
            return f'<div class="dl"><span class="dk">{E(k)}</span><span class="dv"><span>{vv}</span>{n}</span></div>'

        sec = lambda title, rows: f'<div class="dsec"><div class="dst">{E(title)}</div><div class="dbox">{"".join(rows)}</div></div>'
        tunnel = [row(self.L("details.local_address"), "127.0.0.1:23001", True, True),
                  row(self.L("details.remote_port"), "22", True),
                  row(self.L("details.os_user"), "ec2-user", True, True),
                  row(self.L("details.idle"), self.L("details.idle.after", duration=DURATION_30M[self.lang])),
                  row(self.L("details.last_key_push"), self.sys["ago2"])]
        inst = [row(self.L("details.instance_id"), t["target"], True, True),
                row(self.L("details.name_tag"), "web-server", note=self.L("details.name_tag.note")),
                row(self.L("details.instance_type"), "t3.micro · x86_64"),
                row(self.L("details.ec2_state"), "running", color="green"),
                row(self.L("details.platform"), "Amazon Linux"),
                row(self.L("details.private_ip"), "10.0.1.23", True, True),
                row(self.L("details.az"), "ap-northeast-1a", True),
                row(self.L("details.launch_time"), self.sys["launched"]),
                row(self.L("details.instance_profile"), "ssm-instance-role", True),
                row("SSM", "Online · agent 3.3.1142.0", color="green"),
                row(self.L("details.last_ping"), self.sys["ago1"])]
        acct = [row(self.L("details.profile"), "dev", True), row(self.L("details.region"), self.region_label("ap-northeast-1")),
                row(self.L("details.account_id"), "123456789012", True, True)]
        body = (f'<div class="dhead">{sf(icon[0], icon[1], "sf big")}<div><div class="dn">{E(t["name"])}</div>'
                f'<div class="mono k-sec">SSH · 127.0.0.1:{t["port"]}</div></div><span class="sp"></span><span class="k-{color}">{E(text)}</span></div>'
                + sec(self.L("details.section.tunnel"), tunnel) + sec(self.L("details.section.instance"), inst)
                + sec(self.L("details.section.account"), acct)
                + f'<div class="bar"><span class="cap s">{E(self.L("details.checked_at", when=self.sys["ago1"]))}</span><span class="sp"></span>'
                f'{self.btn(self.L("button.refresh"))}</div>'
                f'<div class="bar">{self.btn(self.L("tunnel.disconnect"), default=True)}{self.btn(self.L("details.copy_info"))}'
                f'{self.btn(self.L("details.forget_host_key"))}<span class="sp"></span>'
                f'<span class="link">{sf("arrow.up.forward.square", "accent", "sf")} {E(self.L("details.console"))}</span></div>')
        return self.window(self.L("details.title", name=t["name"]), f'<div class="dv-wrap">{body}</div>', 480)

    def about_view(self):
        g = lambda k, v: f'<div class="dl"><span class="dk ak">{k}</span><span class="dv">{v}</span></div>'
        grid = (g("core", E(self.L("about.core.matches")))
                + g("session-manager-plugin", f'<span class="mono">{PLUGIN_VERSION}</span> <span class="k-green">'
                    f'{sf("checkmark.seal.fill", "green", "sf")} {E(self.L("about.verified"))}</span>')
                + g("", f'<span class="cap s">{E(self.L("about.plugin.bundled"))}</span>')
                + g("macOS", E(MACOS)))
        body = (f'<div class="about"><div class="appicon">{sf("point.3.filled.connected.trianglepath.dotted", "white", "sf")}</div>'
                f'<div class="an">SSM Tunnel</div><div class="k-sec">{E(self.L("about.version", version=APP_VERSION, commit=APP_COMMIT))}</div>'
                f'<div class="dbox">{grid}</div>'
                f'<div class="bar c"><span class="btn" title="{E(self.L("about.copy_diagnostics.tip"))}">{E(self.L("about.copy_diagnostics"))}</span>'
                f'{self.btn(self.L("menu.open_logs"))}</div>'
                f'<div class="cap s ctr">{E(self.L("about.privacy"))}</div>'
                f'<div class="bar c s"><span class="link">{E(self.L("about.homepage"))}</span><span class="link">{E(self.L("about.licenses"))}</span></div>'
                f'<div class="cap xs ctr">{E(self.L("about.copyright"))}<br><span class="link">{E(self.L("about.license"))}</span></div></div>')
        return self.window(self.L("menu.about"), body, 400)

    def notifications(self):
        events = [
            dict(tunnel=None, key="profile.sign_in_needed", args={"profile": "dev", "error": "the SSO session has expired"}, action="login"),
            dict(tunnel="web-1", key="profile.credentials_invalid", args={"profile": "dev", "error": "ExpiredTokenException: the security token included in the request is expired"}, action="login"),
            dict(tunnel="legacy-1", key="instance.ping_status", args={"status": "ConnectionLost"}, action="force-connect"),
            dict(tunnel="db-1", key="reason.server_idle", args={}, action=None),
            dict(tunnel=None, key="config.invalid", args={"error": "yaml: line 12: did not find expected key"}, action="edit-config"),
            dict(tunnel="win-jump", key="rdp.password_set", args={"user": "ssmt-dev"}, action=None),
        ]
        actions = {"login": "notify.action.login", "force-connect": "notify.action.force_connect", "edit-config": "notify.action.edit_config"}
        out = []
        for e, case in zip(events, self.p["ncases"]):
            m = (e["key"], e["args"])
            title = " · ".join(x for x in [self.msg_text(m), e["tunnel"] or ""] if x)
            body = self.msg_detail(m) or ""
            btn = f'<div class="nact">{E(self.L(actions[e["action"]]))}</div>' if e["action"] else ""
            out.append(f'<figure><div class="notif"><div class="nicon">{sf("point.3.filled.connected.trianglepath.dotted", "white", "sf")}</div>'
                       f'<div class="ntext"><div class="ntitle">{E(title)}</div>{f"<div class=nbody>{E(body)}</div>" if body else ""}</div>{btn}</div>'
                       f'<figcaption>{E(case)}</figcaption></figure>')
        return f'<div class="ngrid">{"".join(out)}</div>'

    def copy_all(self):
        return "".join(f'<pre class="copy">{E(self.info_text(self.info(BY_NAME[n])))}</pre>' for n in ("web-1", "win-jump"))

    # ------------------------------------------------------------------------- page

    def build(self, html_lang):
        p = self.p
        ids = ["menu", "alt", "states", "accounts", "submenus", "states2", "scan", "details", "about", "notify", "copy"]
        nav = "".join(f'<a href="#{i}">{E(n)}</a>' for i, n in zip(ids, p["nav"]))
        sections = [
            ("menu", p["h_menu"], p["l_menu"], self.s_menu()),
            ("alt", p["h_alt"], p["l_alt"], self.s_alt()),
            ("states", p["h_states"], p["l_states"], self.s_states()),
            ("accounts", p["h_accounts"], p["l_accounts"], self.s_accounts()),
            ("submenus", p["h_sub"], "", self.s_submenus()),
            ("states2", p["h_states2"], "", self.s_states2()),
            ("scan", p["h_scan"], p["l_scan"], f'<div class="col">{self.scan_view()}</div>'),
            ("details", p["h_details"], p["l_details"], self.details_view()),
            ("about", p["h_about"], p["l_about"], self.about_view()),
            ("notify", p["h_notify"], p["l_notify"], self.notifications()),
            ("copy", p["h_copy"], p["l_copy"], f'<div class="row">{self.copy_all()}</div>'),
        ]
        body = "".join(f'<section id="{i}"><h2>{E(h)}</h2>{f"<p class=lead>{E(l)}</p>" if l else ""}<div class="stage">{c}</div></section>'
                       for i, h, l, c in sections)
        return f'''<!doctype html>
<html lang="{html_lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{E(p["title"])}</title>
<style>{CSS}</style>
</head>
<body>
{sprite()}
<header>
<p class="switch">{p["switch"]}</p>
<h1>{E(p["title"])}</h1>
<p class="intro">{p["intro"]}</p>
<nav>{nav}</nav>
</header>
<main>
{body}
</main>
<footer>{p["footer"]}</footer>
</body>
</html>
'''


CSS = """
:root {
  --font: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Helvetica Neue", sans-serif;
  --mono: ui-monospace, "SF Mono", SFMono-Regular, Menlo, monospace;
  --fg: #1d1d1f; --muted: #6e6e73; --line: #d2d2d7; --page: #f5f5f7;
  --label: rgba(0,0,0,.85); --sec: rgba(0,0,0,.5); --ter: rgba(0,0,0,.26);
  --green: #34c759; --blue: #007aff; --orange: #ff9500; --yellow: #ffcc00; --red: #ff3b30; --gray: #8e8e93;
  --ctext: #1f7a34; --itext: #8a6500;
  --accent: #0a7aff;
  --menu-bg: rgba(242,242,244,.74); --menu-line: rgba(0,0,0,.12); --sep: rgba(0,0,0,.1);
  --wall: radial-gradient(120% 90% at 10% 0%, #c7d8f5 0%, transparent 55%), radial-gradient(90% 80% at 100% 100%, #f3d3e4 0%, transparent 60%), linear-gradient(135deg, #e4ebf6, #efe7f3);
  --win: #ececee; --win-title: #e3e3e6; --box: rgba(0,0,0,.045); --btn: #ffffff; --tip: #fafafa;
}
@media (prefers-color-scheme: dark) {
  :root {
    --fg: #f5f5f7; --muted: #a1a1a6; --line: #3a3a3c; --page: #161618;
    --label: rgba(255,255,255,.86); --sec: rgba(255,255,255,.55); --ter: rgba(255,255,255,.25);
    --green: #30d158; --blue: #0a84ff; --orange: #ff9f0a; --yellow: #ffd60a; --red: #ff453a; --gray: #98989d;
    --ctext: var(--green); --itext: var(--yellow);
    --accent: #0a84ff;
    --menu-bg: rgba(44,44,48,.72); --menu-line: rgba(255,255,255,.14); --sep: rgba(255,255,255,.12);
    --wall: radial-gradient(120% 90% at 10% 0%, #23345a 0%, transparent 55%), radial-gradient(90% 80% at 100% 100%, #4a2440 0%, transparent 60%), linear-gradient(135deg, #1b2030, #24192a);
    --win: #2a2a2d; --win-title: #323236; --box: rgba(255,255,255,.06); --btn: #4a4a4f; --tip: #3a3a3c;
  }
}
* { box-sizing: border-box; }
body { margin: 0; font: 14px/1.55 var(--font); color: var(--fg); background: var(--page); -webkit-font-smoothing: antialiased; }
a { color: var(--accent); }
code { font-family: var(--mono); font-size: 12px; }
header { padding: 20px 40px 10px; border-bottom: 1px solid var(--line); }
header h1 { margin: 4px 0; font-size: 26px; letter-spacing: -.01em; }
.switch { margin: 0; font-size: 13px; color: var(--muted); }
.intro { margin: 4px 0 12px; color: var(--muted); max-width: 980px; }
nav a { margin-right: 14px; font-size: 13px; text-decoration: none; }
main { padding: 0 40px 40px; }
section { margin-top: 34px; }
h2 { font-size: 19px; margin: 0 0 4px; }
.lead { margin: 0 0 12px; color: var(--muted); max-width: 980px; }
footer { padding: 16px 40px 32px; color: var(--muted); font-size: 12px; border-top: 1px solid var(--line); }
.stage { background: var(--wall); border-radius: 18px; padding: 22px; overflow-x: auto; }
.row { display: flex; flex-wrap: wrap; gap: 26px; align-items: flex-start; }
.row + .row { margin-top: 22px; }
.col { display: flex; flex-direction: column; gap: 22px; }
figure { margin: 0; }
figcaption { font-size: 12px; color: var(--muted); margin-top: 8px; max-width: 520px; }
.scene { display: inline-block; vertical-align: top; }
.cascade { display: flex; align-items: flex-start; position: relative; }
.cascade > .menu + .menu { margin-left: -6px; }

/* menu bar */
.menubar { display: flex; align-items: center; gap: 10px; height: 26px; margin: 0 0 6px; }
.mbi { display: inline-flex; align-items: center; justify-content: center; width: 34px; height: 24px; border-radius: 6px; background: rgba(127,127,127,.28); }
.mbcap { font-size: 11px; color: var(--muted); font-family: var(--mono); }
.sf.mb { width: 17px; height: 17px; }

/* menus (macOS 26) */
.menu { position: relative; min-width: 150px; width: max-content; padding: 6px; border-radius: 13px;
  background: var(--menu-bg); -webkit-backdrop-filter: blur(28px) saturate(1.8); backdrop-filter: blur(28px) saturate(1.8);
  border: .5px solid var(--menu-line); box-shadow: 0 0 0 .5px rgba(0,0,0,.05), 0 12px 34px rgba(0,0,0,.2), 0 2px 6px rgba(0,0,0,.08);
  font-size: 13px; color: var(--label); }
.menu.crop-bottom { -webkit-mask-image: linear-gradient(#000 60%, transparent); mask-image: linear-gradient(#000 60%, transparent); border-bottom-left-radius: 0; border-bottom-right-radius: 0; }
.menu.crop-top { -webkit-mask-image: linear-gradient(transparent, #000 40%); mask-image: linear-gradient(transparent, #000 40%); }
.menu.one { width: 100%; min-width: 0; padding: 3px; box-shadow: none; border-radius: 9px; }
.mi, .mh { display: flex; align-items: center; height: 24px; padding-right: 8px; border-radius: 7px; white-space: nowrap; cursor: default; }
.mi { padding-left: 0; }
.mi > :first-child, .mh > :first-child { margin-left: 8px; }
.mh { height: 22px; font-size: 11px; font-weight: 600; color: var(--sec); }
.mi.hl { background: var(--accent); color: #fff; }
.mi.hl .c, .mi.hl .ke, .mi.hl .sf { color: #fff !important; }
.mi.dis .c, .mi.dis .im { color: var(--ter); }
.ms { height: 11px; margin: 0 10px; position: relative; }
.ms::after { content: ""; position: absolute; left: 0; right: 0; top: 5px; border-top: 1px solid var(--sep); }
.tx { display: flex; align-items: baseline; flex: 1 0 auto; padding-right: 18px; }
.c { display: inline-block; flex: 0 0 auto; }
.f-menu { font-size: 13px; } .f-bold { font-size: 13px; font-weight: 600; }
.f-mono { font-family: var(--mono); font-size: 12px; } .f-small { font-size: 11px; }
.ke { color: var(--ter); font-size: 13px; margin-left: 6px; letter-spacing: .04em; }
.sf { width: 14px; height: 14px; flex: 0 0 auto; color: var(--label); }
.sf.im { margin-right: 6px; } span.im { width: 14px; margin-right: 6px; flex: 0 0 auto; }
.sf.st, span.st { width: 12px; height: 12px; margin-right: 4px; flex: 0 0 auto; }
.sf.ar { width: 11px; height: 11px; margin-left: auto; color: var(--sec); }
.k-label, .k-tmpl { color: var(--label); } .k-sec { color: var(--sec); } .k-ter { color: var(--ter); }
.k-green { color: var(--green); } .k-blue { color: var(--blue); } .k-orange { color: var(--orange); }
.k-yellow { color: var(--yellow); } .k-ctext { color: var(--ctext); } .k-itext { color: var(--itext); } .k-red { color: var(--red); } .k-gray { color: var(--gray); }
.k-white { color: #fff; } .k-accent { color: var(--accent); }
.tooltip { position: absolute; white-space: nowrap; z-index: 5; padding: 5px 8px; font-size: 11px; line-height: 1.45; color: var(--label);
  background: var(--tip); border: .5px solid var(--menu-line); border-radius: 6px; box-shadow: 0 4px 14px rgba(0,0,0,.18); }

/* legend tables */
table.legend { border-collapse: separate; border-spacing: 0 4px; font-size: 13px; }
table.legend th { text-align: left; font-size: 12px; color: var(--muted); font-weight: 600; padding: 0 14px 0 4px; }
table.legend td { padding: 0 16px 0 4px; vertical-align: middle; }
table.legend td code { color: var(--muted); }

/* windows */
.win { border-radius: 16px; overflow: hidden; background: var(--win); color: var(--label);
  border: .5px solid var(--menu-line); box-shadow: 0 22px 50px rgba(0,0,0,.25), 0 0 0 .5px rgba(0,0,0,.08); font-size: 13px; }
.titlebar { position: relative; height: 34px; display: flex; align-items: center; gap: 8px; padding: 0 14px; background: var(--win-title); }
.tl { width: 12px; height: 12px; border-radius: 50%; } .tl.r { background: #ff5f57; } .tl.y { background: #febc2e; } .tl.g { background: #28c840; }
.wt { position: absolute; left: 0; right: 0; text-align: center; font-weight: 600; font-size: 13px; pointer-events: none; }
.wbody { padding: 20px; }
.btn { display: inline-block; padding: 3px 14px; border-radius: 999px; background: var(--btn); font-size: 13px; color: var(--label);
  box-shadow: 0 .5px 1.5px rgba(0,0,0,.25), inset 0 0 0 .5px rgba(0,0,0,.06); white-space: nowrap; }
.btn.def { background: var(--accent); color: #fff; }
.bar { display: flex; align-items: center; gap: 8px; margin-top: 12px; }
.bar.c { justify-content: center; } .bar.s { font-size: 12px; gap: 14px; }
.sp { flex: 1; }
.link { color: var(--accent); white-space: nowrap; display: inline-flex; align-items: center; gap: 4px; }
.cap { font-size: 12px; color: var(--sec); margin-top: 6px; } .cap.s { font-size: 11px; } .cap.xs { font-size: 10px; color: var(--ter); }
.ctr { text-align: center; }
.mono { font-family: var(--mono); font-size: 12px; }
.sv .h { font-size: 13px; font-weight: 700; }
.tbl { width: 100%; border-collapse: collapse; margin: 10px 0 6px; font-size: 12.5px; background: var(--box); border-radius: 6px; overflow: hidden; }
.tbl th { text-align: left; font-weight: 500; font-size: 11.5px; color: var(--sec); padding: 4px 8px; border-bottom: 1px solid var(--sep); }
.tbl td, .tbl th { padding: 4px 8px; white-space: nowrap; }
.tbl tr.z td { background: var(--box); }
.cb { display: inline-flex; width: 14px; height: 14px; border-radius: 4px; vertical-align: middle; align-items: center; justify-content: center; }
.cb.on { background: var(--accent); } .cb.on .sf { width: 11px; height: 11px; }
.cb.off { border: 1px solid var(--ter); opacity: .6; }
.prog { min-height: 240px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 14px; }
.spin { width: 22px; height: 22px; border-radius: 50%; background: conic-gradient(from 0deg, transparent 0 8%, var(--sec) 8% 100%);
  -webkit-mask: radial-gradient(circle, transparent 45%, #000 46%); mask: radial-gradient(circle, transparent 45%, #000 46%); opacity: .8; }
.dv-wrap { font-size: 13px; }
.dhead { display: flex; align-items: center; gap: 10px; margin-bottom: 14px; }
.sf.big { width: 18px; height: 18px; } .dn { font-size: 16px; font-weight: 600; }
.dsec { margin-bottom: 12px; } .dst { font-size: 11px; font-weight: 600; color: var(--sec); margin-bottom: 6px; }
.dbox { background: var(--box); border-radius: 8px; padding: 10px 12px; width: 100%; }
.dl { display: flex; align-items: baseline; gap: 14px; padding: 2.5px 0; }
.dk { flex: 0 0 110px; color: var(--sec); } .dk.ak { flex-basis: 150px; }
.dv { display: flex; flex-direction: column; min-width: 0; }
.dv .note { font-size: 11px; color: var(--sec); }
.sf.cp { width: 12px; height: 12px; margin-left: 6px; vertical-align: -1px; }
.about { display: flex; flex-direction: column; align-items: center; gap: 8px; }
.about .dbox { margin-top: 8px; }
.appicon { width: 80px; height: 80px; border-radius: 18px; background: linear-gradient(160deg, #3f8cff, #1a4fd6); display: flex; align-items: center; justify-content: center; box-shadow: 0 4px 12px rgba(0,0,0,.25); }
.appicon .sf { width: 46px; height: 46px; }
.an { font-size: 20px; font-weight: 600; }
.ngrid { display: grid; grid-template-columns: repeat(auto-fill, minmax(380px, 1fr)); gap: 18px; }
.notif { display: flex; align-items: center; gap: 10px; padding: 10px 12px; border-radius: 18px; background: var(--menu-bg);
  -webkit-backdrop-filter: blur(28px) saturate(1.8); backdrop-filter: blur(28px) saturate(1.8); border: .5px solid var(--menu-line);
  box-shadow: 0 8px 24px rgba(0,0,0,.16); font-size: 13px; color: var(--label); }
.nicon { flex: 0 0 34px; height: 34px; border-radius: 8px; background: linear-gradient(160deg, #3f8cff, #1a4fd6); display: flex; align-items: center; justify-content: center; }
.nicon .sf { width: 22px; height: 22px; }
.ntext { flex: 1; min-width: 0; } .ntitle { font-weight: 600; } .nbody { color: var(--sec); font-size: 12px; }
.nact { flex: 0 0 auto; padding: 3px 10px; border-radius: 999px; background: var(--box); font-size: 12px; }
pre.copy { margin: 0; padding: 12px 14px; border-radius: 10px; background: var(--win); color: var(--label); font: 12px/1.55 var(--mono);
  box-shadow: 0 8px 24px rgba(0,0,0,.14); overflow-x: auto; max-width: 100%; }
"""


def main():
    outdir = sys.argv[1] if len(sys.argv) > 1 else os.path.join(ROOT, "docs")
    if len(sys.argv) > 2:
        sys.exit("usage: python3 tools/gen-mockup.py [outdir]")
    tables = {tbl: load_strings(tbl) for _, tbl, _, _ in PAGES}
    if set(tables["en.lproj"]) != set(tables["zh-Hans.lproj"]):
        diff = sorted(set(tables["en.lproj"]) ^ set(tables["zh-Hans.lproj"]))
        sys.exit(f"gen-mockup: the string tables have different keys: {diff}")
    os.makedirs(outdir, exist_ok=True)
    for lang, tbl, name, html_lang in PAGES:
        other = tables["zh-Hans.lproj" if tbl == "en.lproj" else "en.lproj"]
        try:
            page = Page(lang, tbl, other).build(html_lang)
        except Fail as e:
            sys.exit(f"gen-mockup: {e}")
        path = os.path.join(outdir, name)
        with open(path, "w", encoding="utf-8", newline="\n") as f:
            f.write(page)
        print(f"wrote {path} ({len(page)} bytes)")


if __name__ == "__main__":
    main()
