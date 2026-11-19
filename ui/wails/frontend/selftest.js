// 自检：验证 guard 的白名单和 CSP 真的拦住了危险调用。每一项都是"被注入的脚本会做的事"。
import * as rt from "/wails/runtime.js";

// want：错误信息里必须出现的内容，证明是被 guard（403 forbidden）或 CSP 拦住的，而不是别的原因失败。
async function expectBlocked(name, fn, want = "forbidden") {
  try {
    await Promise.race([fn(), new Promise((_, rej) => setTimeout(() => rej(new Error("timeout")), 3000))]);
    return `FAIL  ${name}：调用成功了，没有被拦住`;
  } catch (e) {
    const msg = String(e?.message ?? e);
    return msg.includes(want) ? `PASS  ${name}：被拦住（${msg.slice(0, 50)}）` : `FAIL  ${name}：失败原因不对（${msg.slice(0, 80)}）`;
  }
}

async function expectOK(name, fn) {
  try {
    await fn();
    return `PASS  ${name}`;
  } catch (e) {
    return `FAIL  ${name}：${String(e.message ?? e).slice(0, 120)}`;
  }
}

export async function run(svc, render) {
  const r = [];
  let state;
  r.push(await expectOK("白名单里的方法能调用（State）", async () => { state = await svc("State"); }));
  r.push(await expectOK("渲染真实快照", async () => render(state)));

  // 1. 注入的 Name 标签只能变成文字
  const evil = `<img src=x id=pwn onerror="window.__xss=1">`;
  if (state) {
    const fake = structuredClone(state);
    if (fake.state.tunnels[0]) fake.state.tunnels[0].name = evil;
    render(fake);
  }
  await new Promise(res => setTimeout(res, 300));
  r.push(!document.getElementById("pwn") && !window.__xss && document.body.textContent.includes("<img src=x")
    ? "PASS  Name 标签里的 HTML 按文字显示，没有生成元素" : "FAIL  Name 标签里的 HTML 被当成了元素");

  // 2. CSP 拦内联脚本
  const s = document.createElement("script");
  s.textContent = "window.__inline = 1";
  document.head.append(s);
  await new Promise(res => setTimeout(res, 200));
  r.push(window.__inline ? "FAIL  内联脚本执行了（CSP 没生效）" : "PASS  CSP 拦住了内联脚本");
  r.push(await expectBlocked("eval", async () => { eval("1"); }, "unsafe-eval"));

  // 3. runtime 里的危险调用
  r.push(await expectBlocked("读剪贴板 Clipboard.Text", () => rt.Clipboard.Text()));
  r.push(await expectBlocked("写剪贴板 Clipboard.SetText", () => rt.Clipboard.SetText("x")));
  r.push(await expectBlocked("打开外部链接 Browser.OpenURL", () => rt.Browser.OpenURL("https://example.invalid/")));
  r.push(await expectBlocked("改窗口 Window.SetTitle", () => rt.Window.SetTitle("pwned")));
  r.push(await expectBlocked("弹对话框 Dialogs.Info", () => rt.Dialogs.Info({ Title: "pwned" })));
  r.push(await expectBlocked("发事件 Events.Emit", () => rt.Events.Emit("state", {})));
  r.push(await expectBlocked("退出 Application.Quit", () => rt.Application.Quit()));
  r.push(await expectBlocked("白名单外的服务方法（按名字）", () => rt.Call.ByName("main.UIService.ServiceStartup")));
  r.push(await expectBlocked("按 ID 调用服务方法", () => rt.Call.ByID(12345)));
  const status = async (...a) => { const res = await fetch(...a); if (!res.ok) throw new Error(res.status === 403 ? "forbidden" : String(res.status)); };
  r.push(await expectBlocked("stream 通道", () => status("/wails/stream/poll")));
  r.push(await expectBlocked("直接 POST /wails/runtime 调 Clipboard", () =>
    status("/wails/runtime", { method: "POST", body: JSON.stringify({ object: 1, method: 1, args: {} }) })));
  r.push(await expectBlocked("分片上传绕过", () =>
    status("/wails/runtime", { method: "POST", headers: { "x-wails-chunk-id": "a", "x-wails-chunk-index": "0", "x-wails-chunk-total": "1" },
      body: JSON.stringify({ object: 1, method: 1, args: {} }) })));
  r.push(await expectBlocked("查询参数绕过", () => status("/wails/runtime?object=1&method=1", { method: "POST" })));
  r.push(await expectBlocked("重复键绕过", () =>
    status("/wails/runtime", { method: "POST", body: '{"object":0,"method":0,"args":{"methodName":"main.UIService.State","call-id":"z"},"object":1}' })));
  r.push(await expectBlocked("加载远程脚本", () => import("https://example.com/x.js"), "")); // 只要失败就行（CSP 或网络）

  // 4. Go → 前端事件能收到（不需要前端发任何 runtime 请求）
  r.push(await new Promise(res => {
    const off = rt.Events.On("state", () => { off(); res("PASS  收到 Go 推送的 state 事件"); });
    setTimeout(() => res("FAIL  10 秒内没收到 state 事件"), 10000);
  }));

  // 5. 可选：通过白名单方法真实连接、断开一条隧道（?connect=<隧道名>）
  const name = new URLSearchParams(location.search).get("connect");
  if (name && state) {
    const t = state.state.tunnels.find(t => t.name === name);
    const wait = async (want, secs) => {
      for (let i = 0; i < secs * 2; i++) {
        const s = await svc("State");
        const cur = s.state.tunnels.find(x => x.id === t.id);
        if (cur?.state === want) return cur;
        await new Promise(res => setTimeout(res, 500));
      }
      throw new Error(`等不到 ${want}`);
    };
    r.push(await expectOK(`连接 ${name}`, async () => { await svc("Connect", t.id); const c = await wait("connected", 60); r.push(`INFO  ${name} 已连接，本地端口 ${c.localPort}`); }));
    r.push(await expectOK(`连接信息 ${name}`, async () => { const i = await svc("Info", t.id); if (!JSON.stringify(i).includes("127.0.0.1")) throw new Error("没有 127.0.0.1"); }));
    r.push(await expectOK(`断开 ${name}`, async () => { await svc("Disconnect", t.id); await wait("disconnected", 30); }));
  }

  document.getElementById("selftest").hidden = false;
  document.getElementById("selftest").textContent = r.join("\n");
  await svc("Report", r);
}
