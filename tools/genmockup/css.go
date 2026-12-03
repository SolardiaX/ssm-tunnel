package main

// css is the page style sheet (light and dark), carried over verbatim from the former Python generator.
const css = `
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
.hint { display: flex; align-items: flex-start; gap: 10px; width: 320px; box-sizing: border-box; padding: 12px; border-radius: 10px;
  background: var(--menu-bg); -webkit-backdrop-filter: blur(28px) saturate(1.8); backdrop-filter: blur(28px) saturate(1.8);
  border: .5px solid var(--menu-line); box-shadow: 0 8px 24px rgba(0,0,0,.16); font-size: 13px; color: var(--label); }
.hint > .sf { flex: 0 0 18px; width: 18px; height: 18px; }
.hact { display: inline-block; margin-top: 6px; padding: 1px 8px; border-radius: 5px; background: var(--box); font-size: 12px; }
.hmore { margin-top: 4px; font-size: 11px; color: var(--muted); }
.hx { flex: 0 0 auto; color: var(--sec); font-size: 14px; line-height: 1; }
.nact { flex: 0 0 auto; padding: 3px 10px; border-radius: 999px; background: var(--box); font-size: 12px; }
pre.copy { margin: 0; padding: 12px 14px; border-radius: 10px; background: var(--win); color: var(--label); font: 12px/1.55 var(--mono);
  box-shadow: 0 8px 24px rgba(0,0,0,.14); overflow-x: auto; max-width: 100%; }
`
