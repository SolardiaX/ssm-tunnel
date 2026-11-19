// 渲染规则：所有来自 core 的文字（尤其是 EC2 Name 标签，账号里任何有 ec2:CreateTags 权限的人都能改）
// 只用 textContent / createElement 写入，绝不用 innerHTML。
import { Call, Events } from "/wails/runtime.js";

const svc = (m, ...args) => Call.ByName("main.UIService." + m, ...args);

function el(tag, props = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k === "class") e.className = v;
    else if (k === "onclick") e.addEventListener("click", v);
    else e.setAttribute(k, v);
  }
  for (const c of children) e.append(c instanceof Node ? c : document.createTextNode(String(c ?? "")));
  return e;
}

const STATE_TEXT = { connected: "已连接", connecting: "连接中…", retrying: "重试中…", idle: "已空闲断开",
  server_idle: "服务端空闲断开", error: "出错", no_access: "无权连接" };

export function render(state) {
  const snap = state.state;
  const byId = new Map(snap.tunnels.map(t => [t.id, t]));
  const root = document.getElementById("accounts");
  root.replaceChildren();
  for (const a of snap.accounts.filter(a => a.inConfig)) {
    const rows = [];
    for (const g of snap.groups.filter(g => g.profile === a.profile)) {
      for (const id of g.tunnels) {
        const t = byId.get(id);
        if (!t) continue;
        const running = ["connected", "connecting", "retrying"].includes(t.state);
        const text = t.state === "connected" && t.active > 0 ? `${t.active} 个连接` : (STATE_TEXT[t.state] ?? "");
        rows.push(el("tr", {},
          el("td", {}, t.name),
          el("td", { class: "port" }, `:${t.localPort}`),
          el("td", {}, g.region),
          el("td", { class: "state " + t.state }, text),
          el("td", {}, el("button", { onclick: () => (running ? svc("Disconnect", t.id) : svc("Connect", t.id)).catch(e => alert(e.message)) },
            running ? "断开" : "连接"))));
      }
    }
    root.append(el("section", {},
      el("h2", {}, a.profile, el("span", { class: "meta" }, `${a.accountId ?? ""} ${a.loggedIn ? (a.expiresIn ?? "已登录") : "未登录"}`)),
      el("table", {}, ...rows)));
  }
  document.getElementById("status").textContent = `${snap.tunnels.length} 条隧道`;
}

async function load() {
  render(await svc("State"));
}

Events.On("state", ev => render(ev.data));

if (new URLSearchParams(location.search).has("selftest")) {
  import("/selftest.js").then(m => m.run(svc, render));
} else {
  load().catch(e => (document.getElementById("status").textContent = "加载失败：" + e.message));
}
