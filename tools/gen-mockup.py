import html, sys
E = html.escape

FONT = "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', 'Segoe UI', sans-serif"
MONO = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"

def menu(x, y, w, items, row=24):
    """items: ('label',t) | ('sep',) | dict(item)"""
    h = 8
    for it in items:
        h += 9 if it[0] == 'sep' else row
    h += 6
    out = [f'<g><rect x="{x}" y="{y}" width="{w}" height="{h}" rx="8" class="menu"/>']
    cy = y + 6
    anchors = {}
    for it in items:
        kind = it[0]
        if kind == 'sep':
            out.append(f'<line x1="{x+10}" x2="{x+w-10}" y1="{cy+4.5}" y2="{cy+4.5}" class="sep"/>')
            cy += 9
            continue
        if kind == 'label':
            out.append(f'<text x="{x+14}" y="{cy+16}" class="mlabel">{E(it[1])}</text>')
            cy += row
            continue
        o = it[1]
        if o.get('hl'):
            out.append(f'<rect x="{x+5}" y="{cy}" width="{w-10}" height="{row}" rx="5" class="hl"/>')
        cls = 'mitem hlt' if o.get('hl') else ('mitem dim' if o.get('dim') else 'mitem')
        tx = x + 14
        if 'icon' in o:
            col = o.get('icolor', '#444')
            if o.get('hl'): col = '#fff'
            out.append(f'<text x="{tx}" y="{cy+16.5}" style="fill:{col}" class="micon">{E(o["icon"])}</text>')
            tx += 20
        # left text possibly multiple columns: list of (offset,text,cls)
        cols = o['cols'] if 'cols' in o else [(0, o['text'], '')]
        for off, t, extra in cols:
            ec = f' {extra}' if extra else ''
            out.append(f'<text x="{tx+off}" y="{cy+16.5}" class="{cls}{ec}">{E(t)}</text>')
        if 'right' in o:
            rc = 'mright hlt' if o.get('hl') else 'mright'
            if o.get('rcls'): rc += ' ' + o['rcls']
            out.append(f'<text x="{x+w-(30 if o.get("arrow") else 14)}" y="{cy+16.5}" text-anchor="end" class="{rc}">{E(o["right"])}</text>')
        if o.get('arrow'):
            ac = 'mright hlt' if o.get('hl') else 'mright'
            out.append(f'<text x="{x+w-14}" y="{cy+16.5}" text-anchor="end" class="{ac}">›</text>')
        if 'id' in o:
            anchors[o['id']] = (x + w, cy)
        cy += row
    out.append('</g>')
    return '\n'.join(out), anchors, h

def I(text=None, **kw):
    d = dict(kw)
    if text is not None: d['text'] = text
    return ('item', d)

# ---------------------------------------------------------------- tray mockup
main_items = [
    ('label', '账号'),
    I(icon='✓', icolor='#1a7f37', cols=[(0, 'global', 'b'), (62, '123456789012', 'mono s')], right='已登录 · 7h 后过期', arrow=True),
    I(icon='✗', icolor='#b42318', cols=[(0, 'corp-sandbox', 'b'), (100, '210987654321', 'mono s')], right='未登录', arrow=True),
    I(cols=[(0, '更多 profile', '')], right='~/.aws/config 里其他的', arrow=True),
    I(icon='☑', icolor='#0a64d8', text='启动时自动登录'),
    ('sep',),
    ('label', 'global · ap-northeast-1'),
    I(icon='●', icolor='#1a7f37', cols=[(0, 'docker-test', 'b'), (98, 'i-0a1b…', 'mono s'), (160, '127.0.0.1:23001', 'mono')], right='2 个连接 · 12m', arrow=True, hl=True, id='docker'),
    I(icon='○', icolor='#666', cols=[(0, 'win-jump', 'b'), (98, 'i-05c3…', 'mono s'), (160, '127.0.0.1:23002', 'mono'), (272, 'RDP 凭据已就绪', 's')], arrow=True),
    I(icon='◌', icolor='#8a6d00', cols=[(0, 'db-1', 'b'), (98, 'i-0123…', 'mono s'), (160, '已空闲断开', 'warn')], arrow=True),
    I(icon='⊘', icolor='#999', cols=[(0, 'old-box', 'b'), (98, 'i-0456…', 'mono s'), (160, '实例离线', 'dimtext')], dim=True),
    I(icon='⚠', icolor='#c4320a', cols=[(0, 'new-box', 'b'), (98, 'i-0789…', 'mono s'), (160, '未注册到 SSM', 'err')]),
    I(icon='●', icolor='#1a7f37', cols=[(0, 'old-agent', 'b'), (98, 'i-0abc…', 'mono s'), (160, '127.0.0.1:23006', 'mono'), (272, '① 仅支持单条连接', 'warn')]),
    I(icon='⊗', icolor='#8c959f', cols=[(0, 'no-access', 'b'), (98, 'i-0fed…', 'mono s'), (160, '无权连接', 'dimtext')], dim=True),
    I(text='刷新实例列表', cols=[(20, '刷新实例列表', '')]),
    ('sep',),
    ('label', 'global · us-west-2'),
    I(icon='○', icolor='#666', cols=[(0, 'web-1', 'b'), (98, 'i-0b7f…', 'mono s'), (160, '127.0.0.1:23003', 'mono')], arrow=True),
    I(text='刷新实例列表', cols=[(20, '刷新实例列表', '')]),
    ('sep',),
    I(text='SSH 密钥', cols=[(20, 'SSH 密钥 ▸  指纹 · 复制公钥 · 轮换 · 打开目录', '')]),
    I(text='SSH 配置', cols=[(20, 'SSH 配置 ▸  Include 行 · ssh_config · 清理 / 全部清除 known_hosts', '')]),
    ('sep',),
    I(cols=[(20, '全部断开', '')]),
    I(cols=[(20, '编辑配置', '')], right='⌘E'),
    I(cols=[(20, '重新加载', '')], right='⌘R'),
    I(cols=[(20, '打开日志目录', '')]),
    I(cols=[(20, '关于 SSM Tunnel', '')]),
    I(cols=[(20, '退出', '')], right='⌘Q'),
]
MX, MY, MW = 30, 52, 500
m_svg, anc, m_h = menu(MX, MY, MW, main_items)
ax, ay = anc['docker']
sub_items = [
    I(cols=[(0, '断开', '')]),
    I(cols=[(0, '连接信息', '')], arrow=True, hl=True, id='info'),
    I(cols=[(0, '详情', '')], arrow=True),
    I(cols=[(0, '清除主机密钥记录', '')]),
]
s_svg, anc2, s_h = menu(ax - 4, ay - 6, 150, sub_items)
bx, by = anc2['info']
info_items = [
    ('label', '点击任意一项即可复制'),
    I(cols=[(0, '主机', 'k'), (110, '127.0.0.1', 'mono')], right='⧉'),
    I(cols=[(0, '端口', 'k'), (110, '23001', 'mono')], right='⧉'),
    I(cols=[(0, '用户名', 'k'), (110, 'ubuntu', 'mono')], right='⧉'),
    I(cols=[(0, '私钥', 'k'), (110, '~/.ssh/ssm-tunnel/id_ed25519', 'mono')], right='⧉'),
    ('label', '    Termius 等导入私钥的工具，轮换密钥后需要重新导入'),
    I(cols=[(0, 'SSH 别名', 'k'), (110, 'docker-test', 'mono')], right='⧉'),
    I(cols=[(0, 'HostKeyAlias', 'k'), (110, 'i-0a1b2c3d4e5f67890', 'mono')], right='⧉'),
    ('sep',),
    I(cols=[(0, '复制 SSH 命令', '')], right='⧉'),
    I(cols=[(0, '复制 scp 命令', '')], right='⧉'),
    I(cols=[(0, '复制全部', 'b')], right='⧉'),
    ('sep',),
    ('label', 'RDP 隧道还会多出（开启 rdp.provision_account 时）'),
    I(cols=[(0, 'RDP 用户名', 'k'), (110, 'ssmt-devuser', 'mono')], right='⧉'),
    ('label', '    可配置：隧道 rdp.os_user → defaults.rdp.os_user → 按身份派生'),
    I(cols=[(0, '复制 RDP 密码', 'k'), (110, '•••••••• 已就绪', 'mono')], right='⧉'),
    ('label', '    界面看不到明文，由 core 直接写剪贴板 · 60 秒后清除'),
]
i_svg, _, i_h = menu(bx - 4, by - 6, 430, info_items)

tray_h = max(MY + m_h, by - 6 + i_h) + 20
tray = f'''<svg viewBox="0 0 1100 {tray_h}" class="fig" role="img" aria-label="托盘菜单示例">
<rect x="0" y="0" width="1100" height="28" class="menubar"/>
<text x="16" y="19" class="mbtext b"></text>
<text x="40" y="19" class="mbtext b">Finder</text>
<text x="100" y="19" class="mbtext">文件  编辑  显示  前往  窗口  帮助</text>
<g transform="translate(866,5)">
  <rect x="-6" y="-2" width="30" height="22" rx="5" class="trayhl"/>
  <path d="M2 4 h14 a3 3 0 0 1 3 3 v4 a3 3 0 0 1 -3 3 h-14 a3 3 0 0 1 -3 -3 v-4 a3 3 0 0 1 3 -3z" class="trayicon"/>
  <path d="M5 9 h8 M10 6.5 l3 2.5 l-3 2.5" class="trayicon2"/>
  <circle cx="18" cy="15" r="3.2" fill="#1a7f37" stroke="#fff" stroke-width="1"/>
</g>
<text x="910" y="19" class="mbtext">🔋 Wi-Fi  11月17日 周一 10:24</text>
<line x1="{866+9}" y1="28" x2="{MX+MW-40}" y2="{MY}" class="callout"/>
{m_svg}
{s_svg}
{i_svg}
</svg>'''

# ---------------------------------------------------------------- notifications
def toast(x, y, title, body, kind, action=None):
    col = {'ok': '#1a7f37', 'warn': '#b54708', 'err': '#b42318', 'info': '#0a64d8'}[kind]
    out = [f'<g><rect x="{x}" y="{y}" width="500" height="78" rx="12" class="toast"/>',
           f'<rect x="{x+14}" y="{y+16}" width="34" height="34" rx="8" fill="{col}"/>',
           f'<path d="M{x+22} {y+28} h14 M{x+30} {y+23} l6 5 l-6 5" stroke="#fff" stroke-width="2.4" fill="none" stroke-linecap="round" stroke-linejoin="round"/>',
           f'<text x="{x+60}" y="{y+24}" class="tapp">SSM TUNNEL · 现在</text>',
           f'<text x="{x+60}" y="{y+44}" class="ttitle">{E(title)}</text>',
           f'<text x="{x+60}" y="{y+64}" class="tbody">{E(body)}</text>']
    if action:
        out.append(f'<rect x="{x+404}" y="{y+12}" width="82" height="24" rx="6" class="tbtn"/>'
                   f'<text x="{x+445}" y="{y+28.5}" text-anchor="middle" class="tbtntext">{E(action)}</text>')
    out.append('</g>')
    return '\n'.join(out)

notes = [
    ('凭证已过期 · docker-test', 'global（123456789012）的 SSO 会话已过期，隧道重连失败', 'warn', '重新登录'),
    ('公钥推送失败 · docker-test', 'i-0a1b2c3d4e5f67890 上没有安装 ec2-instance-connect', 'err', '查看详情'),
    ('配置已重新加载', '新增 1 / 修改 1 / 删除 0 · ssh_config 已更新', 'ok', None),
    ('RDP 凭据已就绪 · win-jump', '已为 ssmt-devuser 设置新密码 · 断开后自动失效', 'ok', '复制密码'),
    ('RDP 凭据下发失败 · win-jump', '实例密码策略拒绝了生成的密码 · 隧道仍可用', 'warn', '查看详情'),
    ('配置有错误，仍使用上一份配置', 'config.yaml 第 18 行：local_port 23001 已被 docker-test 使用', 'err', '编辑配置'),
]
tw = []
for i, n in enumerate(notes):
    cx = 20 + (i % 2) * 520
    cy = 16 + (i // 2) * 94
    tw.append(toast(cx, cy, *n))
toasts = f'<svg viewBox="0 0 1060 {16 + 3*94}" class="fig" role="img" aria-label="系统通知示例">{"".join(tw)}</svg>'

# ---------------------------------------------------------------- scan dialog
rows = [
    ('☑', 'docker-test', 'i-0a1b2c3d4e5f67890', 'ap-northeast-1', 'Ubuntu 24.04', '22 · ubuntu', '23001', 'Online', 'new'),
    ('☑', 'win-jump', 'i-05c3e9a7b1d2f4e68', 'ap-northeast-1', 'Windows Server 2022', '3389', '23002', 'Online', 'new'),
    ('☑', 'db-1', 'i-0123a45b67c89d0e1', 'ap-northeast-1', 'Amazon Linux 2023', '22 · ec2-user', '23004', 'Online', 'new'),
    ('☑', 'old-box', 'i-0456b78c90d12e3f4', 'ap-northeast-1', 'Amazon Linux 2', '22 · ec2-user', '23005', 'Offline', 'new'),
    ('—', 'web-1', 'i-0b7f6e5d4c3b2a190', 'us-west-2', 'Ubuntu 22.04', '22 · ubuntu', '23003', '已在配置中', 'exist'),
    ('☐', 'new-box', 'i-0789c01d23e45f678', 'ap-northeast-1', 'Linux/UNIX', '—', '—', '未注册到 SSM', 'nossm'),
    ('☑', 'no-access', 'i-0fedcba987654321f', 'ap-northeast-1', 'Ubuntu 24.04', '22 · ubuntu', '23007', 'Online', 'new'),
]
dl = ['<rect x="20" y="16" width="1000" height="470" rx="12" class="dialog"/>',
      '<circle cx="42" cy="36" r="6" fill="#ff5f57"/><circle cx="62" cy="36" r="6" fill="#febc2e"/><circle cx="82" cy="36" r="6" fill="#28c840"/>',
      '<text x="520" y="41" text-anchor="middle" class="dtitle">实例发现 · global</text>',
      '<text x="44" y="78" class="dhead">扫描了账号里所有已启用的 17 个 region，发现 7 台实例，其中 5 台是新的</text>',
      '<text x="44" y="100" class="dsub">勾选的实例会追加到 config.yaml。已有隧道的端口和设置不会改动；Name 标签只用作显示名，连接始终以实例 ID 为准</text>']
hdr = ['', '显示名', '实例 ID', 'Region', '平台', '远程端口 · 用户', '本地端口', 'SSM 状态']
xs = [48, 78, 200, 370, 490, 660, 790, 880]
y0 = 128
dl.append(f'<rect x="40" y="{y0-18}" width="960" height="26" class="thead"/>')
for xx, t in zip(xs, hdr):
    dl.append(f'<text x="{xx}" y="{y0}" class="th">{E(t)}</text>')
for r, row in enumerate(rows):
    yy = y0 + 30 + r * 30
    if r % 2 == 0:
        dl.append(f'<rect x="40" y="{yy-19}" width="960" height="30" class="zebra"/>')
    kind = row[8]
    for c, (xx, t) in enumerate(zip(xs, row[:8])):
        cls = 'td'
        if c in (2, 6): cls += ' mono'
        if kind == 'exist': cls += ' dimtext'
        if c == 7:
            cls += ' ok' if t == 'Online' else (' dimtext' if t in ('Offline', '已在配置中') else ' err')
        if c == 0: cls = 'td chk' + (' dimtext' if kind != 'new' else '')
        dl.append(f'<text x="{xx}" y="{yy}" class="{cls}">{E(t)}</text>')
dl.append('<text x="44" y="372" class="dsub">跳过了 2 个无权访问的 region（eu-south-2、me-central-1，被 SCP 禁止）。写入时会把 ap-northeast-1 记进 global 的 regions，以后刷新只扫配置里写的 region。</text>')
dl.append('<text x="44" y="390" class="dsub">端口从 port_base = 23000 开始分配，已跳过被占用的 23000 和配置中已有的 23003；new-box 需要先注册到 SSM 才能使用。</text>')
dl.append('<text x="44" y="408" class="dsub">实例发现是账号级的（两个 Describe 都只能 Resource:*），所以列表里可能出现 StartSession 无权连接的实例——连接时才会知道</text>')
dl.append('<text x="44" y="426" class="dsub">配置里写了 regions 时只扫那几个；新实例开在别的 region 时，确认框左下角会有"扫描全部 region"。</text>')
dl.append('<rect x="760" y="450" width="110" height="26" rx="6" class="btn2"/><text x="815" y="468" text-anchor="middle" class="btntext2">取消</text>')
dl.append('<rect x="884" y="450" width="120" height="26" rx="6" class="btn1"/><text x="944" y="468" text-anchor="middle" class="btntext1">写入 5 台实例</text>')
dialog = f'<svg viewBox="0 0 1040 500" class="fig" role="img" aria-label="实例发现确认框">{"".join(dl)}</svg>'

# ---------------------------------------------------------------- architecture
arch = """<svg viewBox="0 0 1100 560" class="fig" role="img" aria-label="架构图">
<defs><marker id="ar" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10z" fill="#555"/></marker>
<marker id="arb" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10z" fill="#0a64d8"/></marker></defs>

<rect x="14" y="14" width="700" height="532" rx="14" class="zone"/>
<text x="30" y="40" class="zonet">你的电脑（只监听回环地址）</text>
<rect x="744" y="14" width="342" height="532" rx="14" class="zone aws"/>
<text x="760" y="40" class="zonet">AWS</text>

<g><rect x="34" y="58" width="300" height="92" rx="10" class="box ui"/>
<text x="50" y="82" class="bt">界面层（每个平台原生）</text>
<text x="50" y="104" class="bs">macOS：Swift / AppKit · SwiftUI</text>
<text x="50" y="124" class="bs">Windows：C# / WPF　Linux：暂无</text>
<text x="50" y="143" class="bs">只显示菜单和通知，不碰凭证和配置</text></g>

<g><rect x="380" y="58" width="300" height="92" rx="10" class="box"/>
<text x="396" y="82" class="bt">客户端工具</text>
<text x="396" y="104" class="bs">ssh / scp / rsync · VS Code Remote-SSH</text>
<text x="396" y="124" class="bs">Termius / Royal TSX / WinSCP</text>
<text x="396" y="143" class="bs mono">→ 127.0.0.1:23001</text></g>

<g><rect x="34" y="200" width="646" height="150" rx="10" class="box app"/>
<text x="50" y="226" class="bt">core（Go）· 同一个二进制也就是 CLI ssmt</text>
<text x="50" y="250" class="bs mono">监听 127.0.0.1:23001 和 [::1]:23001（双栈）</text>
<text x="50" y="272" class="bs">① 新连接 → 推送公钥（仅 SSH，45 秒内复用）　② 转发给 plugin</text>
<text x="50" y="292" class="bs">③ 统计连接数 → 空闲断开　④ 凭证登录 · 实例发现 · 配置读写</text>
<text x="50" y="312" class="bs">⑤ 生成 ssh_config 片段 · 维护 known_hosts</text>
<text x="50" y="336" class="bs">plugin 只监听 IPv4，所以 IPv6 客户端要靠 core 这层中继</text></g>

<text x="192" y="178" text-anchor="middle" class="tiny">stdin/stdout 管道（JSON-RPC）</text>
<line x1="184" y1="150" x2="184" y2="198" class="flow" marker-start="url(#ar)" marker-end="url(#ar)"/>
<line x1="530" y1="150" x2="530" y2="198" class="flow" marker-end="url(#ar)"/>
<text x="548" y="178" class="tiny">TCP</text>

<g><rect x="380" y="400" width="300" height="118" rx="10" class="box"/>
<text x="396" y="424" class="bt">session-manager-plugin（随 app 打包）</text>
<text x="396" y="448" class="bs mono xs">argv: 响应JSON · region · StartSession</text>
<text x="396" y="466" class="bs mono xs">      · profile · 请求JSON · endpoint</text>
<text x="396" y="488" class="bs mono">监听 127.0.0.1:&lt;随机端口&gt;（仅 IPv4）</text>
<text x="396" y="508" class="bs">SSM 数据通道（WebSocket）</text></g>
<line x1="530" y1="350" x2="530" y2="398" class="flow" marker-end="url(#ar)"/>

<g><rect x="34" y="400" width="300" height="118" rx="10" class="box file"/>
<text x="50" y="424" class="bt">本地文件</text>
<text x="50" y="446" class="bs mono xs">~/.config/ssm-tunnel/config.yaml</text>
<text x="50" y="462" class="bs mono xs">~/.ssh/ssm-tunnel/id_ed25519 · known_hosts</text>
<text x="50" y="478" class="bs mono xs">~/.ssh/ssm-tunnel/ssh_config · ~/.aws/config（只读）</text>
<text x="50" y="502" class="bs">状态文件只记 profile 名，不存 token</text></g>
<line x1="184" y1="350" x2="184" y2="398" class="flow dashed" marker-start="url(#ar)" marker-end="url(#ar)"/>

<g><rect x="766" y="58" width="150" height="80" rx="10" class="box awsbox"/>
<text x="841" y="88" text-anchor="middle" class="bt">SSM / EC2 /</text>
<text x="841" y="106" text-anchor="middle" class="bt">Instance Connect</text>
<text x="841" y="128" text-anchor="middle" class="bs">控制面 API（IAM）</text></g>
<g><rect x="766" y="430" width="150" height="80" rx="10" class="box awsbox"/>
<text x="841" y="462" text-anchor="middle" class="bt">ssmmessages</text>
<text x="841" y="486" text-anchor="middle" class="bs">数据通道端点</text></g>
<g><rect x="940" y="150" width="134" height="266" rx="10" class="box inst"/>
<text x="1007" y="176" text-anchor="middle" class="bt">EC2 实例</text>
<text x="1007" y="198" text-anchor="middle" class="bs">私有子网</text>
<text x="1007" y="216" text-anchor="middle" class="bs">无公网 IP</text>
<text x="1007" y="234" text-anchor="middle" class="bs">无 key pair</text>
<text x="1007" y="252" text-anchor="middle" class="bs">无入站规则</text>
<rect x="954" y="268" width="106" height="38" rx="8" class="inner"/>
<text x="1007" y="292" text-anchor="middle" class="bs">SSM Agent</text>
<rect x="954" y="320" width="106" height="38" rx="8" class="inner"/>
<text x="1007" y="337" text-anchor="middle" class="bs mono xs">sshd :22</text>
<text x="1007" y="352" text-anchor="middle" class="bs mono xs">RDP :3389</text>
<text x="1007" y="384" text-anchor="middle" class="bs">公钥 60 秒</text>
<text x="1007" y="402" text-anchor="middle" class="bs">内有效</text></g>

<path d="M680 250 C 720 250, 730 110, 764 100" class="flow blue" marker-end="url(#arb)"/>
<text x="700" y="180" class="tiny blue">SDK</text>
<path d="M680 470 L 764 470" class="flow" marker-end="url(#ar)"/>
<path d="M916 460 C 940 460, 960 440, 962 418" class="flow" marker-end="url(#ar)"/>
<path d="M916 100 C 950 100, 1000 120, 1005 148" class="flow blue dashed" marker-end="url(#arb)"/>
<text x="1007" y="432" text-anchor="middle" class="tiny">出站 443</text>
</svg>"""

# ---------------------------------------------------------------- state machine
def node(x, y, w, t, cls='st'):
    return f'<rect x="{x}" y="{y}" width="{w}" height="40" rx="20" class="{cls}"/><text x="{x+w/2}" y="{y+25}" text-anchor="middle" class="stt">{E(t)}</text>'
sm = ['<svg viewBox="0 0 1100 270" class="fig" role="img" aria-label="隧道状态">',
      '<defs><marker id="ar2" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0 L10 5 L0 10z" fill="#555"/></marker></defs>',
      node(30, 110, 120, '○ 未连接'), node(230, 110, 120, '连接中…', 'st mid'), node(440, 110, 130, '● 已连接', 'st ok'),
      node(780, 30, 160, '◌ 已空闲断开', 'st idle'), node(780, 110, 160, '重试中（最多 5 次）', 'st mid'), node(780, 190, 160, '⚠ 出错', 'st err')]
arrows = [
    ('M150 130 L228 130', '点击“连接”', 189, 122, 'middle'),
    ('M350 130 L438 130', '会话建立', 394, 122, 'middle'),
    ('M505 110 C 505 50, 620 50, 778 50', '空闲超时 / 服务端空闲超时', 640, 42, 'middle'),
    ('M570 136 L778 136', '网络中断 / 实例重启 / 唤醒后进程退出', 674, 152, 'middle'),
    ('M800 110 C 760 88, 620 92, 572 122', '重试成功', 690, 88, 'middle'),
    ('M860 150 L860 188', '重试失败', 870, 174, 'start'),
    ('M505 150 L505 212 L778 212', '凭证过期 / 无权限', 640, 206, 'middle'),
    ('M290 150 L290 250 L860 250 L860 232', '实例离线 / 端口被占用 / 凭证无效', 575, 244, 'middle'),
    ('M860 30 C 860 24, 90 24, 90 108', '用户再次点击“连接”（app 不会自动重连；出错后同样）', 470, 16, 'middle'),
]
for d, label, lx, ly, anchor in arrows:
    sm.append(f'<path d="{d}" class="flow" marker-end="url(#ar2)"/>')
    sm.append(f'<text x="{lx}" y="{ly}" text-anchor="{anchor}" class="tiny">{E(label)}</text>')
sm.append('</svg>')
statem = '\n'.join(sm)

# ---------------------------------------------------------------- files
def code(t): return E(t)
config_yaml = '''# ~/.config/ssm-tunnel/config.yaml
defaults:
  port_base: 23000            # 自动分配本地端口的起点
  idle_timeout: 30s           # 无连接多久后断开；0 = 不断开
  startup_grace: 120s         # 等待第一个连接的宽限期
  idle_session_window: 60s    # 判断服务端空闲超时的窗口
  generate_ssh_config: true   # 生成 ~/.ssh/ssm-tunnel/ssh_config
  notify_on_idle: false
  ssh:
    # public_key: ~/.ssh/my_key.pub   # 不写就用 app 管理的密钥
    key_rotation: 0                   # 例如 30d；0 = 不自动轮换
  rdp:                        # RDP 凭据下发的默认值（开关在每条隧道上）
    # os_user: ssmt-devuser   # 不写就按 AWS 调用者身份派生
    group: Remote Desktop Users   # 最小权限；需要管理权限时写 Administrators
    scramble_on_disconnect: true

profiles:
  - profile: global           # ~/.aws/config 里的 profile 名（SSO）
    regions: [ap-northeast-1, us-west-2]
    tunnels:
      - name: docker-test
        region: ap-northeast-1
        target: i-0a1b2c3d4e5f67890
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ubuntu
      - name: win-jump
        region: ap-northeast-1
        target: i-05c3e9a7b1d2f4e68
        remote_port: 3389
        local_port: 23002
        idle_timeout: 5m      # RDP 单独放宽
        rdp:                  # 不写这一项就完全不碰实例（默认）
          provision_account: true      # 唯一的开关，只能写在隧道上
          # os_user: ssmt-win-jump     # 覆盖 defaults.rdp.os_user
          # group: [Remote Desktop Users, Administrators]
      - name: db-1
        region: ap-northeast-1
        target: i-0123a45b67c89d0e1
        remote_port: 22
        local_port: 23004
        ssh:
          os_user: ec2-user
      - name: web-1
        region: us-west-2
        target: i-0b7f6e5d4c3b2a190
        remote_port: 22
        local_port: 23003
        ssh:
          os_user: ubuntu

  - profile: corp-sandbox      # credential_process（企业凭证工具）
    regions: [us-east-1]
    tunnels: []
'''
ssh_config = '''# 由 SSM Tunnel 自动生成，请勿手动修改。
# 使用方法：在 ~/.ssh/config 的开头加一行
#   Include ~/.ssh/ssm-tunnel/ssh_config

Host docker-test i-0a1b2c3d4e5f67890
  HostName 127.0.0.1
  Port 23001
  User ubuntu
  IdentityFile ~/.ssh/ssm-tunnel/id_ed25519
  IdentitiesOnly yes
  HostKeyAlias i-0a1b2c3d4e5f67890
  HashKnownHosts no

Host db-1 i-0123a45b67c89d0e1
  HostName 127.0.0.1
  Port 23004
  User ec2-user
  IdentityFile ~/.ssh/ssm-tunnel/id_ed25519
  IdentitiesOnly yes
  HostKeyAlias i-0123a45b67c89d0e1
  HashKnownHosts no

Host web-1 i-0b7f6e5d4c3b2a190
  HostName 127.0.0.1
  Port 23003
  User ubuntu
  IdentityFile ~/.ssh/ssm-tunnel/id_ed25519
  IdentitiesOnly yes
  HostKeyAlias i-0b7f6e5d4c3b2a190
  HashKnownHosts no

# win-jump 是 RDP 隧道，不生成 Host 块
'''
user_ssh = '''# ~/.ssh/config（用户自己维护，app 不修改）
Include ~/.ssh/ssm-tunnel/ssh_config     # ← 必须放在第一个 Host 块之前

Host github.com
  IdentityFile ~/.ssh/id_ed25519_github
...
'''
state_json = '''// ~/Library/Application Support/ssm-tunnel/state.json（0600）
{
  "logged_in_profiles": ["global"],
  "auto_login": true,
  "ssh_key": {
    "fingerprint": "SHA256:3q2+7w...Xk",
    "created_at": "2026-11-13T09:12:44Z"
  }
}
// 没有任何 token；SSO token 由 AWS CLI / SDK 自己缓存在 ~/.aws/sso/cache
'''
tree = '''~/.config/ssm-tunnel/
└── config.yaml                 唯一的配置来源（用户编辑；app 只在确认扫描结果时追加隧道、记下 regions）

~/.ssh/ssm-tunnel/              0700
├── id_ed25519                  0600  app 管理的私钥（生成后 app 不再读取）
├── id_ed25519.pub              0644  推送时使用
└── ssh_config                  0600  只含数据的 SSH 配置片段，供 Include

~/.ssh/known_hosts              系统默认文件：主机密钥按实例 ID 记录（HostKeyAlias）
                                app 只删除实例 ID 形状且在自己配置里的条目

~/Library/Application Support/ssm-tunnel/state.json   运行状态（macOS）
~/Library/Logs/ssm-tunnel/                            日志（轮转，不含 token）
'''
copy_all = '''docker-test（global · ap-northeast-1 · i-0a1b2c3d4e5f67890）
主机          127.0.0.1
端口          23001
用户名        ubuntu
私钥          ~/.ssh/ssm-tunnel/id_ed25519
SSH 别名      docker-test（需要 Include ~/.ssh/ssm-tunnel/ssh_config）
HostKeyAlias  i-0a1b2c3d4e5f67890
SSH 命令      ssh -p 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no ubuntu@127.0.0.1
scp 命令      scp -P 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no <本地文件> ubuntu@127.0.0.1:<远程路径>
'''
copy_rdp = '''win-jump（global · ap-northeast-1 · i-05c3e9a7b1d2f4e68）
主机          127.0.0.1
端口          23002
地址          127.0.0.1:23002

# 以下两项仅在开启了 rdp.provision_account 时出现，
# 隧道断开后立即从内存和菜单里清除，不落盘。
RDP 用户名    ssmt-devuser
RDP 密码      ••••••••••••••••   （界面看不到明文；点"复制"由 core 写剪贴板，60 秒后清除）

# 没开这一项时，这里显示的是：
# 用户名和密码由实例自己的账号体系提供，app 不参与
'''

def term(lines):
    out = []
    for kind, t in lines:
        cls = {'p': 'tp', 'o': 'to', 'e': 'te', 'c': 'tc'}[kind]
        if kind == 'p':
            out.append(f'<span class="tprompt">❯ </span><span class="{cls}">{E(t)}</span>')
        else:
            out.append(f'<span class="{cls}">{E(t)}</span>')
    return '\n'.join(out)

cli = term([
    ('c', '# 第 1 阶段只有 CLI，所有逻辑都在 core 里'),
    ('p', 'ssmt login global'),
    ('o', '✓ global (123456789012) 已登录 · 7h 后过期'),
    ('p', 'ssmt scan global'),
    ('o', '扫描中…（配置里没写 regions、或者加了 --all-regions 时，会扫描账号里所有已启用的 region）'),
    ('o', '扫描了 ap-east-1、ap-northeast-1、…、us-west-2，发现 5 台实例，其中 4 台是新的'),
    ('o', '  + docker-test  i-0a1b2c3d4e5f67890  ap-northeast-1  Ubuntu 24.04          22 · ubuntu    23001'),
    ('o', '  + win-jump     i-05c3e9a7b1d2f4e68  ap-northeast-1  Windows Server 2022   3389           23002'),
    ('o', '  + db-1         i-0123a45b67c89d0e1  ap-northeast-1  Amazon Linux 2023     22 · ec2-user  23004'),
    ('o', '  + g-sg         i-025f8d8015a6747ad  ap-southeast-1  Amazon Linux 2023     22 · ec2-user  23005'),
    ('o', '  ! new-box      i-0789c01d23e45f678  ap-northeast-1  未注册到 SSM'),
    ('o', '跳过了 2 个无权访问的 region（eu-south-2、me-central-1）'),
    ('o', '加 --apply 才会写入 config.yaml（同时把有实例的 region 记进这个 profile 的 regions）'),
    ('p', 'ssmt scan global --apply'),
    ('o', '已写入 4 台实例，有实例的 region 已记进 global 的 regions'),
    ('o', 'ssh_config 已更新'),
    ('p', 'ssmt up docker-test'),
    ('o', 'docker-test  i-0a1b2c3d4e5f67890  ap-northeast-1'),
    ('o', '监听 127.0.0.1:23001 和 [::1]:23001 · plugin 随机端口 62195'),
    ('o', '等待连接…（Ctrl-C 退出）'),
    ('o', '10:24:31  新连接 ← ssh (pid 4471) · 已推送公钥 SHA256:3q2+7w…Xk'),
    ('o', '10:25:02  连接关闭 · 当前 0 个连接'),
    ('e', '10:25:32  空闲 30 秒，已断开会话'),
    ('o', '$ echo $?'),
    ('o', '4'),
])

session = term([
    ('c', '# 隧道在菜单里已连接（● docker-test）'),
    ('p', 'ssh docker-test'),
    ('o', 'Welcome to Ubuntu 24.04.1 LTS (GNU/Linux 6.8.0-1015-aws x86_64)'),
    ('o', 'ubuntu@ip-10-20-35-17:~$ exit'),
    ('p', 'scp ./release.tar.gz docker-test:/tmp/'),
    ('o', 'release.tar.gz                         100%   18MB   2.1MB/s   00:08'),
    ('p', 'rsync -av ./site/ db-1:~/site/'),
    ('o', 'sending incremental file list'),
    ('o', 'sent 1,204,381 bytes  received 1,183 bytes  160,742.13 bytes/sec'),
    ('c', '# 隧道空闲 30 秒后自动断开 → 立即失败，不会卡住'),
    ('p', 'ssh docker-test'),
    ('e', 'ssh: connect to host 127.0.0.1 port 23001: Connection refused'),
    ('c', '# 在菜单里点"连接"后，同一条命令立即恢复可用'),
])

page = f'''<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>SSM Tunnel · 配置与界面示例</title>
<style>
:root {{ --fg:#1f2328; --muted:#59636e; --line:#d1d9e0; --bg:#f6f8fa; --accent:#0a64d8; }}
* {{ box-sizing: border-box; }}
body {{ margin:0; font-family:{FONT}; color:var(--fg); background:#fff; line-height:1.6; }}
header {{ padding:32px 40px 8px; border-bottom:1px solid var(--line); }}
header h1 {{ margin:0 0 4px; font-size:26px; }}
header p {{ margin:0 0 16px; color:var(--muted); }}
nav a {{ margin-right:16px; color:var(--accent); text-decoration:none; font-size:14px; }}
main {{ max-width:1180px; margin:0 auto; padding:8px 40px 60px; }}
section {{ margin-top:36px; }}
h2 {{ font-size:20px; border-left:4px solid var(--accent); padding-left:10px; margin:0 0 6px; }}
.lead {{ color:var(--muted); margin:0 0 14px; font-size:14px; }}
.fig {{ width:100%; height:auto; display:block; background:linear-gradient(135deg,#e8eef7,#f4f1fa); border:1px solid var(--line); border-radius:12px; }}
.grid {{ display:grid; grid-template-columns:1fr 1fr; gap:16px; }}
@media (max-width:900px) {{ .grid {{ grid-template-columns:1fr; }} }}
.card {{ border:1px solid var(--line); border-radius:10px; overflow:hidden; background:#fff; }}
.card h3 {{ margin:0; padding:8px 12px; font-size:13px; font-family:{MONO}; background:var(--bg); border-bottom:1px solid var(--line); }}
.card h3 span {{ float:right; font-family:{FONT}; color:var(--muted); font-weight:normal; }}
pre {{ margin:0; padding:12px 14px; font-family:{MONO}; font-size:12.5px; line-height:1.55; overflow-x:auto; white-space:pre; }}
pre.term {{ background:#0d1117; color:#e6edf3; border-radius:10px; }}
.tprompt {{ color:#7ee787; }} .tp {{ color:#e6edf3; font-weight:600; }} .to {{ color:#c9d1d9; }} .te {{ color:#ff7b72; }} .tc {{ color:#8b949e; font-style:italic; }}
.cm {{ color:#6e7781; }} .ky {{ color:#0550ae; }} .st {{ color:#0a3069; }}
.note {{ font-size:13px; color:var(--muted); margin-top:8px; }}
table.legend {{ border-collapse:collapse; font-size:13px; margin-top:10px; }}
table.legend td {{ border:1px solid var(--line); padding:4px 10px; }}
/* svg */
svg text {{ font-family:{FONT}; }}
.menubar {{ fill:rgba(255,255,255,.72); }}
.mbtext {{ font-size:13px; fill:#1f2328; }}
.trayhl {{ fill:rgba(0,0,0,.12); }}
.trayicon {{ fill:none; stroke:#1f2328; stroke-width:1.6; }}
.trayicon2 {{ fill:none; stroke:#1f2328; stroke-width:1.6; stroke-linecap:round; stroke-linejoin:round; }}
.callout {{ stroke:#9aa4b2; stroke-dasharray:3 3; }}
.menu {{ fill:rgba(246,246,248,.97); stroke:rgba(0,0,0,.14); filter:drop-shadow(0 8px 18px rgba(0,0,0,.18)); }}
.sep {{ stroke:rgba(0,0,0,.12); }}
.hl {{ fill:#0a64d8; }}
.mlabel {{ font-size:11.5px; fill:#6e7781; font-weight:600; }}
.mitem {{ font-size:13px; fill:#1f2328; }}
.mitem.b, .b {{ font-weight:600; }}
.mitem.dim {{ fill:#8c959f; }}
.mitem.hlt, .mright.hlt, .hlt {{ fill:#fff !important; }}
.micon {{ font-size:13px; }}
.mright {{ font-size:12px; fill:#6e7781; }}
.mright.link {{ fill:#0a64d8; }}
.mono {{ font-family:{MONO} !important; font-size:12px; }}
.xs {{ font-size:11px !important; }}
.s {{ font-size:11.5px; fill:#6e7781; }}
.k {{ fill:#59636e; }}
.warn {{ fill:#8a6d00; }} .err {{ fill:#b42318; }} .ok {{ fill:#1a7f37; }} .dimtext {{ fill:#8c959f; }}
.toast {{ fill:rgba(250,250,252,.97); stroke:rgba(0,0,0,.1); filter:drop-shadow(0 4px 12px rgba(0,0,0,.14)); }}
.tapp {{ font-size:10.5px; fill:#6e7781; letter-spacing:.5px; }}
.ttitle {{ font-size:13.5px; font-weight:600; fill:#1f2328; }}
.tbody {{ font-size:12.5px; fill:#424a53; }}
.tbtn {{ fill:#e7ebf0; stroke:#d0d7de; }} .tbtntext {{ font-size:12px; fill:#1f2328; }}
.dialog {{ fill:#fbfbfc; stroke:rgba(0,0,0,.14); filter:drop-shadow(0 10px 24px rgba(0,0,0,.18)); }}
.dtitle {{ font-size:13px; font-weight:600; fill:#1f2328; }}
.dhead {{ font-size:15px; font-weight:600; fill:#1f2328; }}
.dsub {{ font-size:12.5px; fill:#59636e; }}
.thead {{ fill:#eef1f5; }} .zebra {{ fill:#f5f7fa; }}
.th {{ font-size:12px; font-weight:600; fill:#424a53; }}
.td {{ font-size:12.5px; fill:#1f2328; }} .td.chk {{ fill:#0a64d8; }}
.btn1 {{ fill:#0a64d8; }} .btntext1 {{ font-size:12.5px; fill:#fff; font-weight:600; }}
.btn2 {{ fill:#fff; stroke:#d0d7de; }} .btntext2 {{ font-size:12.5px; fill:#1f2328; }}
.zone {{ fill:rgba(255,255,255,.55); stroke:#c5cdd8; stroke-dasharray:6 4; }}
.zone.aws {{ fill:rgba(255,247,235,.7); stroke:#e3b35b; }}
.zonet {{ font-size:13px; font-weight:700; fill:#59636e; }}
.box {{ fill:#fff; stroke:#c5cdd8; }} .box.app {{ stroke:#0a64d8; stroke-width:2; fill:#f2f7ff; }}
.box.ui {{ stroke:#8250df; fill:#faf7ff; }}
.box.file {{ fill:#fafbfc; }} .box.awsbox {{ stroke:#e3b35b; }} .box.inst {{ stroke:#1a7f37; fill:#f4fbf6; }}
.inner {{ fill:#fff; stroke:#9fd3ae; }}
.bt {{ font-size:13.5px; font-weight:700; fill:#1f2328; }}
.bs {{ font-size:12px; fill:#424a53; }}
.tiny {{ font-size:11.5px; fill:#59636e; }}
.flow {{ stroke:#555; stroke-width:1.6; fill:none; }}
.flow.dashed {{ stroke-dasharray:5 4; }}
.flow.blue, .tiny.blue {{ stroke:#0a64d8; }} .tiny.blue {{ fill:#0a64d8; stroke:none; }}
.st {{ fill:#fff; stroke:#8c959f; stroke-width:1.5; }} .st.ok {{ stroke:#1a7f37; fill:#effaf2; }}
.st.idle {{ stroke:#bf8700; fill:#fff8e5; }} .st.err {{ stroke:#b42318; fill:#fff1f0; }} .st.mid {{ stroke:#0a64d8; fill:#f2f7ff; }}
.stt {{ font-size:13px; font-weight:600; fill:#1f2328; }}
svg text.warn {{ fill:#8a6d00; }} svg text.err {{ fill:#b42318; }} svg text.ok {{ fill:#1a7f37; }} svg text.dimtext {{ fill:#8c959f; }}
svg text.chk {{ fill:#0a64d8; }} svg text.chk.dimtext {{ fill:#8c959f; }}
</style>
</head>
<body>
<header>
<h1>SSM Tunnel · 配置与界面示例</h1>
<p>对应设计文档 <code>ssm-tunnel-design.md</code> v6.2。界面为示意稿（macOS 外观），数据为示例数据。</p>
<nav><a href="#arch">架构</a><a href="#tray">托盘菜单</a><a href="#scan">实例发现</a><a href="#notify">通知</a><a href="#state">隧道状态</a><a href="#files">配置文件</a><a href="#info">连接信息</a><a href="#cli">CLI</a><a href="#use">使用效果</a></nav>
</header>
<main>

<section id="arch"><h2>1. 架构</h2>
<p class="lead">逻辑全部在 core（Go，同时就是 CLI <code>ssmt</code>）里，界面只是一层外壳，两者通过 stdin/stdout 管道交换 JSON-RPC。客户端只连 <code>127.0.0.1:端口</code>；core 双栈监听，SSH 连接进来时先推送公钥再转发给 plugin，并统计连接数用于空闲断开。</p>
{arch}
</section>

<section id="tray"><h2>2. 托盘菜单</h2>
<p class="lead">按 profile 和 region 分组。展开的是 docker-test → 连接信息，每一项点击即可复制。</p>
{tray}
<table class="legend"><tr><td>● 已连接</td><td>○ 未连接</td><td>◌ 已空闲断开</td><td>⊘ 实例离线 / 已停止</td><td>⚠ 未注册到 SSM 或出错</td><td>① agent &lt; 3.0.222，仅单条连接</td><td>⊗ 无权连接（StartSession 被拒）</td></tr><tr><td colspan="6">会修改实例的操作（RDP 凭据下发、删账号）才弹确认</td></tr></table>
</section>

<section id="scan"><h2>3. 实例发现确认</h2>
<p class="lead">首次登录 profile 或点击"刷新实例列表"时弹出。只追加新实例，不改动已有隧道。</p>
{dialog}
</section>

<section id="notify"><h2>4. 系统通知</h2>
<p class="lead">只在需要用户知道或处理时通知。空闲断开的通知默认关闭（<code>notify_on_idle</code>），这里一并展示。</p>
{toasts}
</section>

<section id="state"><h2>5. 隧道状态</h2>
<p class="lead">会话结束就是结束：空闲断开和出错之后，app 都不会自动重新建立会话，由用户在菜单里重新连接。</p>
{statem}
</section>

<section id="files"><h2>6. 配置文件</h2>
<p class="lead">配置文件是唯一的配置来源；SSH 相关文件统一放在 <code>~/.ssh/ssm-tunnel/</code>。</p>
<div class="card"><h3>目录结构<span>权限 · 用途</span></h3><pre>{code(tree)}</pre></div>
<div class="grid" style="margin-top:16px">
<div class="card"><h3>~/.config/ssm-tunnel/config.yaml<span>用户编辑</span></h3><pre>{code(config_yaml)}</pre></div>
<div>
<div class="card"><h3>~/.ssh/ssm-tunnel/ssh_config<span>app 生成 · 只含数据</span></h3><pre>{code(ssh_config)}</pre></div>
<div class="card" style="margin-top:16px"><h3>~/.ssh/config<span>用户加一行 Include</span></h3><pre>{code(user_ssh)}</pre></div>
<div class="card" style="margin-top:16px"><h3>state.json<span>运行状态</span></h3><pre>{code(state_json)}</pre></div>
</div>
</div>
<p class="note">生成的 <code>ssh_config</code> 里只允许 <code>Host</code>、<code>HostName</code>、<code>Port</code>、<code>User</code>、<code>IdentityFile</code>、<code>IdentitiesOnly</code>、<code>HostKeyAlias</code>、<code>HashKnownHosts</code> 和注释；不含 <code>ProxyCommand</code> 等任何会被执行的指令。</p>
</section>

<section id="info"><h2>7. 连接信息（"复制全部"的内容）</h2>
<p class="lead">手动配置 Termius、Royal TSX、WinSCP、Windows App 等工具时使用。</p>
<div class="grid" style="grid-template-columns:2fr 1fr">
<div class="card"><h3>SSH 隧道 · docker-test</h3><pre>{code(copy_all)}</pre></div>
<div class="card"><h3>RDP 隧道 · win-jump</h3><pre>{code(copy_rdp)}</pre></div>
</div>
</section>

<section id="cli"><h2>8. CLI（第 1 阶段的交付形态）</h2>
<p class="lead">core 和 CLI 是同一个二进制。<code>ssmt up</code> 在前台运行，空闲断开或会话异常结束时打印原因并以非 0 退出码退出。</p>
<pre class="term">{cli}</pre>
</section>

<section id="use"><h2>9. 使用效果</h2>
<p class="lead">Include 之后，ssh、scp、rsync、VS Code 都直接用别名；隧道断开时立即失败。</p>
<pre class="term">{session}</pre>
</section>

</main>
</body>
</html>
'''
open(sys.argv[1], 'w').write(page)
print("ok", len(page))
