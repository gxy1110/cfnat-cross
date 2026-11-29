/* CFnat Cross 管理界面 —— 无依赖原生 JS */
'use strict';

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const state = {
  status: null,
  logs: [],
  logSeq: 0,
  dirty: false,
  tab: 'overview',
  evt: null,
  pollTimer: null,
  refreshTimer: null,
  toastTimer: null,
  netmode: null,
  nmBusy: false,
};

const SCHEMA = [
  {
    title: '优选参数',
    desc: '与 cfnat 的 -colo / -delay / -ipnum / -num / -task 等参数一一对应，默认值适合大多数网络。',
    fields: [
      { path: 'scan.colo', label: '数据中心', type: 'colo', hint: '可多选；留空表示不限。移动/广电常用 HKG，电信/联通常用 SJC、LAX' },
      { path: 'scan.delay', label: '有效延迟上限 (ms)', type: 'number', min: 50, max: 10000, hint: '超过该延迟的 IP 会被丢弃' },
      { path: 'scan.ipnum', label: '有效 IP 数', type: 'number', min: 1, max: 500 },
      { path: 'scan.num', label: '负载 IP 数', type: 'number', min: 1, max: 500, hint: '转发时参与负载均衡的 IP 数量' },
      { path: 'scan.task', label: '最大并发', type: 'number', min: 1, max: 2000 },
      { path: 'scan.timeout', label: '单 IP 超时 (ms)', type: 'number', min: 200, max: 20000 },
      { path: 'scan.port', label: '目标端口', type: 'number', min: 1, max: 65535 },
      { path: 'scan.tls', label: '目标端口为 TLS', type: 'checkbox' },
      { path: 'scan.code', label: '期望状态码', type: 'number', min: 100, max: 599 },
      { path: 'scan.domain', label: '校验域名', type: 'text', wide: true, hint: '用该域名的 SNI/Host 发请求，并从 CF-Ray 响应头识别数据中心' },
      { path: 'scan.ip_version', label: 'IP 类型', type: 'select', options: [[4, 'IPv4'], [6, 'IPv6']] },
      { path: 'scan.source', label: 'IP 来源', type: 'select', options: [['official', 'Cloudflare 官方网段'], ['file', '自定义 IP 列表']] },
      { path: 'scan.ip_file', label: '自定义列表路径', type: 'text', wide: true, hint: '每行 IP、IP:端口 或 CIDR；支持 # 注释' },
      { path: 'scan.random', label: '随机抽样', type: 'checkbox', hint: '关闭后展开完整网段，速度很慢' },
      { path: 'scan.sample', label: '抽样数量', type: 'number', min: 16, max: 200000 },
      { path: 'scan.max_runtime', label: '整轮最长耗时 (秒)', type: 'number', min: 0, hint: '0 表示不限制' },
      { path: 'scan.speed_test', label: '下载测速', type: 'checkbox' },
      { path: 'scan.speed_top', label: '测速 IP 数', type: 'number', min: 1, max: 200 },
      { path: 'scan.speed_time', label: '单 IP 测速时长 (秒)', type: 'number', min: 1, max: 30 },
      { path: 'scan.min_speed', label: '最低下载速度 (MB/s)', type: 'number', step: '0.1', min: 0 },
      { path: 'scan.rank', label: '排序依据', type: 'select', options: [['latency', '延迟优先'], ['speed', '速度优先'], ['score', '综合得分（延迟 60% + 速度 40%）']], hint: '速度/综合模式需要开启下载测速，且只测前 speed_top 个低延迟 IP' },
      { path: 'scan.speed_url', label: '测速地址', type: 'text', wide: true },
    ],
  },
  {
    title: '转发服务',
    desc: '在本机监听一个 TCP 端口，把连接转发到当前最优 IP，效果与 cfnat 相同。LAN 内设备把节点地址填成 本机IP:端口 即可。',
    fields: [
      { path: 'serve.enabled', label: '随服务启动', type: 'checkbox' },
      { path: 'serve.addr', label: '监听地址', type: 'text', hint: '0.0.0.0:1234 表示允许局域网访问' },
      { path: 'serve.strategy', label: '负载策略', type: 'select', options: [['least-conn', '最少连接'], ['round-robin', '轮询'], ['random', '随机']] },
      { path: 'serve.dial_timeout', label: '连接超时 (ms)', type: 'number', min: 300 },
      { path: 'serve.idle_timeout', label: '空闲断开 (秒)', type: 'number', min: 30 },
      { path: 'serve.max_conns', label: '最大连接数', type: 'number', min: 1 },
      { path: 'serve.retries', label: '失败重试次数', type: 'number', min: 0, max: 5 },
    ],
  },
  {
    title: '定时优选',
    desc: '支持标准 5 段 cron 或固定间隔（如 30m、6h、1d）。定时任务会把最新结果自动下发。',
    fields: [
      { path: 'schedule.enabled', label: '启用定时优选', type: 'checkbox' },
      { path: 'schedule.cron', label: 'cron 表达式', type: 'text', hint: '分 时 日 月 周，例如 0 */6 * * * 表示每 6 小时' },
      { path: 'schedule.interval', label: '固定间隔', type: 'text', hint: '填写后优先于 cron，例如 6h' },
      { path: 'schedule.jitter', label: '随机抖动 (秒)', type: 'number', min: 0 },
      { path: 'schedule.run_on_start', label: '启动时立即优选', type: 'checkbox' },
    ],
  },
  {
    title: '网络模式（树莓派）',
    desc: '概览页的“直连 / 旁路由 / 切换”按钮会调用该脚本。其他平台可以关闭。',
    fields: [
      { path: 'network.enabled', label: '启用网络模式切换', type: 'checkbox' },
      { path: 'network.command', label: 'netmode 脚本路径', type: 'text', wide: true, placeholder: '/usr/local/sbin/netmode' },
      { path: 'network.timeout', label: '命令超时 (秒)', type: 'number', min: 5 },
    ],
  },
  {
    title: '网络钩子',
    desc: '扫描前后执行命令，适合树莓派在直连/旁路由模式之间自动切换。命令失败不会中断优选。',
    fields: [
      { path: 'hooks.pre_scan', label: '优选前命令', type: 'text', wide: true, placeholder: '/usr/local/sbin/netmode static' },
      { path: 'hooks.post_scan', label: '优选后命令', type: 'text', wide: true, placeholder: '/usr/local/sbin/netmode dhcp' },
      { path: 'hooks.timeout', label: '命令超时 (秒)', type: 'number', min: 5 },
      { path: 'hooks.shell_path', label: '自定义 Shell', type: 'text', hint: '留空使用 /bin/sh（Windows 使用 cmd）' },
    ],
  },
  {
    title: '下发：本地与 Webhook',
    desc: 'best.txt / best.csv / best.json 始终写入数据目录。Webhook 可推到 Telegram Bot、Server 酱、自建接口等。',
    fields: [
      { path: 'publish.webhook.enabled', label: '启用 Webhook', type: 'checkbox' },
      { path: 'publish.webhook.url', label: 'URL', type: 'text', wide: true, placeholder: 'https://example.com/hook' },
      { path: 'publish.webhook.method', label: '方法', type: 'select', options: [['POST', 'POST'], ['PUT', 'PUT'], ['GET', 'GET']] },
      { path: 'publish.webhook.body', label: '请求体模板', type: 'textarea', wide: true, hint: '占位符 {{json}} {{text}} {{ips}} {{count}} {{time}}；留空发送结构化 JSON' },
      { path: 'publish.webhook.headers', label: '请求头 (JSON)', type: 'json', wide: true, placeholder: '{"Authorization":"Bearer xxx"}' },
    ],
  },
  {
    title: '下发：GitHub',
    desc: '把 IP:端口#备注 列表写入仓库文件，可配合公开订阅或 edgetunnel 的远程列表使用。',
    fields: [
      { path: 'publish.github.enabled', label: '启用 GitHub', type: 'checkbox' },
      { path: 'publish.github.repo', label: '仓库', type: 'text', placeholder: 'owner/repo' },
      { path: 'publish.github.token', label: 'Token', type: 'password' },
      { path: 'publish.github.path', label: '文件路径', type: 'text' },
      { path: 'publish.github.branch', label: '分支', type: 'text' },
    ],
  },
  {
    title: '下发：Cloudflare DNS',
    desc: '把最优 IP 写入一个 DNS 记录，客户端直接使用该域名即可。记录建议关闭小黄云（Proxied=false），否则会再次被 CF 代理。',
    fields: [
      { path: 'publish.cloudflare.enabled', label: '启用 DNS 下发', type: 'checkbox' },
      { path: 'publish.cloudflare.api_token', label: 'API Token', type: 'password', wide: true, hint: '需要 Zone.DNS 编辑权限' },
      { path: 'publish.cloudflare.zone_id', label: 'Zone ID', type: 'text' },
      { path: 'publish.cloudflare.record', label: '记录名', type: 'text', placeholder: 'best.example.com' },
      { path: 'publish.cloudflare.type', label: '记录类型', type: 'select', options: [['A', 'A (IPv4)'], ['AAAA', 'AAAA (IPv6)']] },
      { path: 'publish.cloudflare.ttl', label: 'TTL (秒)', type: 'number', min: 60 },
      { path: 'publish.cloudflare.proxied', label: '开启 CF 代理', type: 'checkbox' },
    ],
  },
  {
    title: '下发：cfnew / edgetunnel',
    desc: '上报到 byJoey/cfnew 面板的优选 IP 接口，edgetunnel 的 ADD 列表会自动更新。',
    fields: [
      { path: 'publish.cfnew.enabled', label: '启用 cfnew', type: 'checkbox' },
      { path: 'publish.cfnew.domain', label: 'Worker 域名', type: 'text', placeholder: 'xxx.workers.dev' },
      { path: 'publish.cfnew.uuid', label: 'UUID / 路径', type: 'password' },
      { path: 'publish.cfnew.limit', label: '上报数量', type: 'number', min: 1 },
      { path: 'publish.cfnew.clear', label: '上报前清空', type: 'checkbox' },
    ],
  },
  {
    title: '下发：订阅模板',
    desc: '用模板生成订阅文本，通过 /sub/<token> 提供给客户端。模板占位符：{{ips}} {{ip}} {{port}} {{addr}} {{name}} {{count}} {{time}}。',
    fields: [
      { path: 'publish.sub.enabled', label: '启用订阅', type: 'checkbox' },
      { path: 'publish.sub.token', label: '访问 Token', type: 'password' },
      { path: 'publish.sub.template', label: '模板文件', type: 'text', hint: '相对数据目录或绝对路径；留空用内置模板' },
      { path: 'publish.sub.file', label: '输出文件', type: 'text' },
    ],
  },
  {
    title: '管理界面',
    desc: '默认监听 0.0.0.0:8080。暴露到公网前请设置用户名和密码。',
    fields: [
      { path: 'web.enabled', label: '启用管理界面', type: 'checkbox' },
      { path: 'web.listen', label: '监听地址', type: 'text' },
      { path: 'web.username', label: '用户名', type: 'text' },
      { path: 'web.password', label: '密码', type: 'password' },
    ],
  },
];

/* ---------- 工具 ---------- */
function getPath(obj, path) {
  return path.split('.').reduce((o, k) => (o == null ? undefined : o[k]), obj);
}
function setPath(obj, path, val) {
  const parts = path.split('.');
  let cur = obj;
  for (let i = 0; i < parts.length - 1; i++) {
    if (typeof cur[parts[i]] !== 'object' || cur[parts[i]] == null) cur[parts[i]] = {};
    cur = cur[parts[i]];
  }
  cur[parts[parts.length - 1]] = val;
}
function esc(s) {
  return String(s == null ? '' : s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}
function fmtTime(t) {
  if (!t) return '—';
  const d = new Date(t);
  if (isNaN(d.getTime()) || d.getFullYear() < 2000) return '—';
  const p = n => String(n).padStart(2, '0');
  return `${d.getMonth() + 1}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}
function fmtBytes(n) {
  n = Number(n) || 0;
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(i ? 1 : 0)} ${units[i]}`;
}
function fmtDur(sec) {
  sec = Number(sec) || 0;
  const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  if (d) return `${d}天${h}小时`;
  if (h) return `${h}小时${m}分`;
  return `${m}分${Math.floor(sec % 60)}秒`;
}
function toast(msg, isError) {
  const el = $('#toast');
  el.textContent = msg;
  el.className = 'toast show' + (isError ? ' error' : '');
  clearTimeout(state.toastTimer);
  state.toastTimer = setTimeout(() => { el.className = 'toast'; }, 3200);
}

/* ---------- 主题 ---------- */
function applyTheme(theme) {
  theme = theme === 'light' ? 'light' : 'dark';
  document.documentElement.dataset.theme = theme;
  try { localStorage.setItem('cfnat-theme', theme); } catch (e) {}
  const btn = $('#themeBtn');
  if (btn) {
    btn.textContent = theme === 'light' ? '🌙' : '☀️';
    btn.title = theme === 'light' ? '切换到暗色模式' : '切换到亮色模式';
  }
}
function toggleTheme() {
  applyTheme(document.documentElement.dataset.theme === 'light' ? 'dark' : 'light');
}

/* ---------- 网络模式 ---------- */
function netmodeLabel(mode) {
  return ({ static: '直连', dhcp: '旁路由', toggle: '切换', unknown: '未知' })[mode] || mode || '未知';
}
function renderNetmode(st) {
  st = st || { available: false, error: '尚未获取状态' };
  const stateEl = $('#netmodeState');
  const pathEl = $('#netmodePath');
  if (!stateEl || !pathEl) return;
  let value, sub;
  if (!st.available) {
    value = '不可用';
    sub = st.error || '未检测到 netmode 脚本';
    stateEl.style.color = 'var(--muted)';
  } else {
    value = netmodeLabel(st.mode);
    sub = st.path || st.route || st.command || '';
    stateEl.style.color = st.mode === 'static' ? 'var(--green)' : (st.mode === 'dhcp' ? 'var(--accent-2)' : 'var(--muted)');
  }
  if (state.nmBusy) { value = '切换中…'; stateEl.style.color = 'var(--accent-2)'; }
  stateEl.textContent = value;
  pathEl.textContent = sub || '—';
  $$('[data-netmode]').forEach(btn => {
    btn.disabled = !st.available || state.nmBusy;
    btn.classList.toggle('active', !!st.available && st.mode === btn.dataset.netmode);
  });
}
async function loadNetmode() {
  try {
    const st = await api('/api/netmode');
    state.netmode = st;
    renderNetmode(st);
  } catch (e) {
    state.netmode = { available: false, error: e.message };
    renderNetmode(state.netmode);
  }
}
async function switchNetmode(mode) {
  if (state.nmBusy) return;
  const target = netmodeLabel(mode);
  const warn = mode === 'dhcp'
    ? '切换到「旁路由」后，Pi 的出站会经过透明代理，优选和 1234 中转可能失真。确定继续？'
    : (mode === 'static' ? '切换到「直连」后，Pi 将绕过旁路由，直接走主路由。确定继续？' : '将在直连/旁路由之间切换，网络会短暂中断。确定继续？');
  if (!window.confirm(warn + '\n\n切换期间管理页面可能短暂断开，稍后刷新即可。')) return;
  state.nmBusy = true;
  renderNetmode(state.netmode);
  try {
    const r = await api('/api/netmode', { method: 'POST', body: JSON.stringify({ mode: mode }) });
    state.netmode = r.status;
    state.nmBusy = false;
    renderNetmode(r.status);
    toast('网络模式已切换：' + netmodeLabel(r.status.mode));
    setTimeout(loadNetmode, 1500);
    setTimeout(refresh, 1500);
  } catch (e) {
    state.nmBusy = false;
    toast('切换失败: ' + e.message, true);
    loadNetmode();
  }
}
async function api(path, opts = {}) {
  const res = await fetch(path, {
    headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) },
    ...opts,
  });
  let data = null;
  const text = await res.text();
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text }; }
  if (!res.ok) throw new Error((data && data.error) || `HTTP ${res.status}`);
  return data;
}

/* ---------- 标签页 ---------- */
function switchTab(name) {
  state.tab = name;
  $$('.tab').forEach(t => t.classList.toggle('active', t.dataset.tab === name));
  $$('.panel').forEach(p => p.classList.toggle('active', p.id === 'tab-' + name));
}

/* ---------- 状态刷新 ---------- */
async function refresh() {
  let status;
  try {
    status = await api('/api/status');
    $('#healthDot').classList.add('ok');
    $('#healthText').textContent = '运行中';
  } catch (e) {
    $('#healthDot').classList.remove('ok');
    $('#healthText').textContent = '连接失败';
    scheduleRefresh(5000);
    return;
  }
  state.status = status;
  renderStatus(status);
  if (!state.dirty) {
    if (!$('#settingsSections').children.length) renderSettings(status.config);
    else fillForm(status.config);
  }
  scheduleRefresh(status.scanning ? 1200 : 3000);
}
function scheduleRefresh(ms) {
  clearTimeout(state.refreshTimer);
  state.refreshTimer = setTimeout(refresh, ms);
}

function renderStatus(s) {
  $('#platformPill').textContent = s.platform || '—';
  $('#versionPill').textContent = 'v' + (s.version || '—');
  $('#healthText').textContent = `运行 ${fmtDur(s.uptime_sec)}`;

  const p = s.proxy || {};
  $('#proxyState').textContent = p.running ? '运行中' : '已停止';
  $('#proxyState').style.color = p.running ? 'var(--green)' : 'var(--red)';
  $('#proxyAddr').textContent = p.addr || '—';
  $('#poolCount').textContent = (s.pool || []).length;
  $('#poolStrategy').textContent = ({ 'least-conn': '最少连接', 'round-robin': '轮询', 'random': '随机' })[p.strategy] || p.strategy || '—';
  $('#activeConns').textContent = p.active || 0;
  $('#totalConns').textContent = p.total || 0;
  $('#trafficText').textContent = `↑ ${fmtBytes(p.bytes_up)} · ↓ ${fmtBytes(p.bytes_down)}`;
  $('#failText').textContent = `失败 ${p.failed || 0}`;
  $('#poolUpdated').textContent = s.last_scan && s.last_scan.finished_at ? `上次 ${fmtTime(s.last_scan.finished_at)}` : '—';

  const sch = s.schedule || {};
  $('#schedState').textContent = sch.enabled ? '已启用' : '已停用';
  $('#schedState').style.color = sch.enabled ? 'var(--green)' : 'var(--muted)';
  $('#schedNext').textContent = sch.next && sch.enabled ? `下次 ${fmtTime(sch.next)}` : '—';
  $('#schedRule').textContent = sch.interval || sch.cron || '—';

  const ls = s.last_scan || {};
  $('#lastScanText').textContent = ls.finished_at
    ? `上次优选 ${fmtTime(ls.finished_at)} · ${ls.kept || 0} 个 · ${ls.duration_ms ? (ls.duration_ms / 1000).toFixed(1) + 's' : ''}`
    : '尚未优选';

  const pr = s.progress || {};
  const scanning = s.scanning || (pr.phase && pr.phase !== '完成' && pr.phase !== '失败' && pr.phase !== '空闲');
  const pct = Math.max(0, Math.min(100, Number(pr.percent) || (scanning ? 3 : 0)));
  $('#progressBar').style.width = pct + '%';
  $('#progressPhase').textContent = pr.phase || '空闲';
  $('#progressPct').textContent = pct.toFixed(0) + '%';
  $('#progressNote').textContent = pr.note || (scanning ? `已完成 ${pr.done || 0} / ${pr.total || 0}，有效 ${pr.valid || 0}` : '');
  const btn = $('#scanBtn');
  btn.disabled = scanning;
  btn.textContent = scanning ? '优选进行中…' : '立即优选';

  renderPool(s.pool || []);
  renderReports(s.reports || []);
  renderHistory(s.history || []);
  renderResults(s.results || [], s.last_scan);
}

function renderPool(pool) {
  const tb = $('#poolTable');
  if (!pool.length) {
    tb.innerHTML = '<tr><td colspan="6" class="empty">暂无数据，点右上角“立即优选”</td></tr>';
    return;
  }
  tb.innerHTML = pool.map((r, i) => `<tr>
    <td class="muted">${i + 1}</td>
    <td class="mono">${esc(r.ip)}</td>
    <td>${r.port}</td>
    <td>${r.colo ? `<span class="tag hot">${esc(r.colo)}</span>` : '<span class="muted">—</span>'}</td>
    <td class="delay">${r.delay_ms} ms</td>
    <td class="speed">${r.speed_mbps ? r.speed_mbps.toFixed(2) + ' MB/s' : '—'}</td>
  </tr>`).join('');
}

function renderReports(reports) {
  const ul = $('#reportList');
  if (!reports.length) {
    ul.innerHTML = '<li class="empty">还没有下发记录</li>';
    $('#reportTime').textContent = '—';
    return;
  }
  ul.innerHTML = reports.map(r => `<li>
    <span>${r.ok ? '✅' : '⚠️'} <strong>${esc(r.target)}</strong></span>
    <span class="${r.ok ? 'ok' : 'bad'}">${esc(r.message)}</span>
  </li>`).join('');
  $('#reportTime').textContent = state.status && state.status.now ? fmtTime(state.status.now) : '';
}

function renderHistory(history) {
  const tb = $('#historyTable');
  if (!history.length) {
    tb.innerHTML = '<tr><td colspan="4" class="empty">暂无历史</td></tr>';
    return;
  }
  tb.innerHTML = history.slice(0, 10).map(h => `<tr>
    <td>${fmtTime(h.finished_at || h.started_at)}</td>
    <td>${({ schedule: '定时', manual: '手动', startup: '启动' })[h.trigger] || esc(h.trigger)}</td>
    <td>${h.error ? `<span style="color:var(--red)">失败</span>` : (h.kept || 0)}</td>
    <td class="muted">${h.duration_ms ? (h.duration_ms / 1000).toFixed(1) + 's' : '—'}</td>
  </tr>`).join('');
}

function renderResults(results, last) {
  $('#resultsMeta').textContent = last && last.finished_at ? `上次优选 ${fmtTime(last.finished_at)}，共 ${results.length} 个` : '—';
  const tb = $('#resultsTable');
  if (!results.length) {
    tb.innerHTML = '<tr><td colspan="8" class="empty">暂无结果</td></tr>';
    return;
  }
  tb.innerHTML = results.map((r, i) => `<tr>
    <td class="muted">${i + 1}</td>
    <td class="mono">${esc(r.ip)}</td>
    <td>${r.port}</td>
    <td>${r.colo ? `<span class="tag hot">${esc(r.colo)}</span>` : '—'}</td>
    <td class="delay">${r.delay_ms}</td>
    <td class="speed">${r.speed_mbps ? r.speed_mbps.toFixed(2) : '—'}</td>
    <td>${r.code}</td>
    <td class="muted">${esc(r.checked_at || '')}</td>
  </tr>`).join('');
}

/* ---------- 设置表单 ---------- */
const COLO_DATA = Array.isArray(window.CF_COLOS) ? window.CF_COLOS : [];
const COLO_MAP = new Map(COLO_DATA.map(c => [c.code, c]));

function parseColoCodes(v) {
  const out = [];
  String(v || '').split(',').forEach(p => {
    const code = p.trim().toUpperCase();
    if (code && !out.includes(code)) out.push(code);
  });
  return out;
}
function coloFieldValue(field) {
  const hidden = field.querySelector('[data-path]');
  return parseColoCodes(hidden ? hidden.value : '');
}
function setColoValue(field, codes, mark) {
  const hidden = field.querySelector('[data-path]');
  const unique = [];
  codes.forEach(c => {
    const code = String(c || '').trim().toUpperCase();
    if (code && !unique.includes(code)) unique.push(code);
  });
  if (hidden) hidden.value = unique.join(',');
  renderColoChips(field);
  if (!field.querySelector('[data-colo-menu]').hidden) renderColoMenu(field);
  if (mark) {
    state.dirty = true;
    const hint = $('#saveHint');
    if (hint) hint.textContent = '有未保存的修改';
  }
}
function renderColoChips(field) {
  const chips = field.querySelector('[data-colo-chips]');
  if (!chips) return;
  const codes = coloFieldValue(field);
  chips.innerHTML = codes.map(code => {
    const info = COLO_MAP.get(code);
    const label = info
      ? `${esc(info.name)} <b>${esc(code)}</b>`
      : `<b>${esc(code)}</b>`;
    return `<span class="colo-chip" title="${esc(info ? info.country + ' · ' + info.name + ' ' + code : code)}">${label}<button type="button" data-colo-remove="${esc(code)}" aria-label="移除 ${esc(code)}">×</button></span>`;
  }).join('') + (codes.length ? '<button type="button" class="colo-clear" data-colo-clear>清空</button>' : '');
}
function coloSearchList(query) {
  const q = String(query || '').trim().toLowerCase();
  if (!q) return COLO_DATA.slice();
  const list = COLO_DATA.filter(c =>
    c.code.toLowerCase().includes(q) ||
    c.name.toLowerCase().includes(q) ||
    c.country.toLowerCase().includes(q) ||
    c.region.toLowerCase().includes(q)
  );
  const rank = c => {
    const code = c.code.toLowerCase();
    const name = c.name.toLowerCase();
    if (code === q || name === q) return 0;
    if (code.startsWith(q) || name.startsWith(q)) return 1;
    return 2;
  };
  list.sort((a, b) => rank(a) - rank(b));
  return list;
}
function renderColoMenu(field) {
  const menu = field.querySelector('[data-colo-menu]');
  const search = field.querySelector('[data-colo-search]');
  if (!menu) return;
  const q = search ? search.value.trim() : '';
  const selected = new Set(coloFieldValue(field));
  const list = coloSearchList(q);
  const head = `<div class="colo-menu-head">
    <span>${q ? `匹配 ${list.length} 个` : `全部 ${COLO_DATA.length} 个`}</span>
    <span><button type="button" class="colo-link" data-colo-select-all>全选结果</button><button type="button" class="colo-link" data-colo-clear>清空</button></span>
  </div>`;
  let body = '';
  if (!list.length) {
    body = `<div class="colo-empty">没有匹配的城市或机场码${/^[a-z0-9]{2,4}$/i.test(q) ? `；按 Enter 添加自定义机场码 <b>${esc(q.toUpperCase())}</b>` : ''}</div>`;
  } else {
    body = list.map(c => `<button type="button" class="colo-item${selected.has(c.code) ? ' selected' : ''}" data-colo-pick="${esc(c.code)}">
      <span class="colo-main"><span class="colo-city">${esc(c.name)}</span><span class="colo-code">${esc(c.code)}</span></span>
      <span class="colo-country">${esc(c.country)}${selected.has(c.code) ? ' <span class="colo-check">✓</span>' : ''}</span>
    </button>`).join('');
  }
  menu.innerHTML = head + body;
}
function openColoMenu(field) {
  const menu = field.querySelector('[data-colo-menu]');
  if (!menu) return;
  menu.hidden = false;
  renderColoMenu(field);
}
function closeColoMenu(field) {
  const menu = field.querySelector('[data-colo-menu]');
  if (menu) menu.hidden = true;
}
function toggleColo(field, code) {
  const codes = coloFieldValue(field);
  const i = codes.indexOf(code);
  if (i >= 0) codes.splice(i, 1);
  else codes.push(code);
  setColoValue(field, codes, true);
  renderColoMenu(field);
}
function initColo() {
  const root = $('#settingsSections');
  if (!root) return;
  root.addEventListener('click', ev => {
    const field = ev.target.closest('[data-colo]');
    if (!field) return;
    const pick = ev.target.closest('[data-colo-pick]');
    if (pick) {
      ev.preventDefault();
      // 菜单项点击后会重绘，目标节点从 DOM 移除；阻止冒泡以免 document 误判为“点击外部”而关闭菜单。
      ev.stopPropagation();
      toggleColo(field, pick.dataset.coloPick);
      return;
    }
    const remove = ev.target.closest('[data-colo-remove]');
    if (remove) {
      ev.preventDefault();
      ev.stopPropagation();
      setColoValue(field, coloFieldValue(field).filter(c => c !== remove.dataset.coloRemove), true);
      return;
    }
    const clear = ev.target.closest('[data-colo-clear]');
    if (clear) {
      ev.preventDefault();
      ev.stopPropagation();
      setColoValue(field, [], true);
      return;
    }
    const selectAll = ev.target.closest('[data-colo-select-all]');
    if (selectAll) {
      ev.preventDefault();
      ev.stopPropagation();
      const codes = coloFieldValue(field);
      $$('[data-colo-pick]', field).forEach(el => {
        const code = el.dataset.coloPick;
        if (!codes.includes(code)) codes.push(code);
      });
      setColoValue(field, codes, true);
      return;
    }
    if (ev.target.closest('[data-colo-box]')) {
      openColoMenu(field);
      const search = field.querySelector('[data-colo-search]');
      if (search) search.focus();
    }
  });
  root.addEventListener('input', ev => {
    const field = ev.target.closest('[data-colo]');
    if (!field || !ev.target.matches('[data-colo-search]')) return;
    openColoMenu(field);
  });
  root.addEventListener('focusin', ev => {
    const field = ev.target.closest('[data-colo]');
    if (field && ev.target.matches('[data-colo-search]')) openColoMenu(field);
  });
  root.addEventListener('keydown', ev => {
    const field = ev.target.closest('[data-colo]');
    if (!field || !ev.target.matches('[data-colo-search]')) return;
    if (ev.key === 'Escape') {
      closeColoMenu(field);
      ev.target.blur();
      return;
    }
    if (ev.key === 'Backspace' && !ev.target.value) {
      const codes = coloFieldValue(field);
      if (codes.length) {
        codes.pop();
        setColoValue(field, codes, true);
      }
      return;
    }
    if (ev.key === 'Enter') {
      ev.preventDefault();
      const first = field.querySelector('[data-colo-pick]');
      if (first) {
        toggleColo(field, first.dataset.coloPick);
        return;
      }
      const code = ev.target.value.trim().toUpperCase();
      if (/^[A-Z0-9]{2,4}$/.test(code)) {
        const codes = coloFieldValue(field);
        if (!codes.includes(code)) codes.push(code);
        setColoValue(field, codes, true);
        ev.target.value = '';
      }
    }
  });
  document.addEventListener('click', ev => {
    if (!ev.target.closest('[data-colo]')) {
      $$('[data-colo-menu]').forEach(menu => { menu.hidden = true; });
    }
  });
}

function fieldHTML(f, cfg) {
  const v = getPath(cfg, f.path);
  const id = 'f_' + f.path.replace(/\./g, '_');
  const wide = f.wide ? ' wide' : '';
  let control = '';
  if (f.type === 'checkbox') {
    return `<div class="field${wide}"><label class="check"><input type="checkbox" id="${id}" data-path="${f.path}" ${v ? 'checked' : ''}> <span>${esc(f.label)}</span></label>${f.hint ? `<span class="hint">${esc(f.hint)}</span>` : ''}</div>`;
  }
  if (f.type === 'colo') {
    return `<div class="field wide colo-field" data-colo>
      <label for="${id}_search">${esc(f.label)}</label>
      <div class="colo-wrap">
        <div class="colo-box" data-colo-box>
          <div class="colo-chips" data-colo-chips></div>
          <input class="colo-search" id="${id}_search" data-colo-search placeholder="搜索城市 / 机场码 / 国家，可多选" autocomplete="off" spellcheck="false">
        </div>
        <div class="colo-menu" data-colo-menu hidden></div>
      </div>
      <input type="hidden" id="${id}" data-path="${f.path}" value="${esc(v || '')}">
      ${f.hint ? `<span class="hint">${esc(f.hint)}</span>` : ''}
    </div>`;
  }
  if (f.type === 'select') {
    control = `<select class="input" id="${id}" data-path="${f.path}">` +
      f.options.map(([val, label]) => `<option value="${esc(val)}" ${String(v) === String(val) ? 'selected' : ''}>${esc(label)}</option>`).join('') + '</select>';
  } else if (f.type === 'textarea') {
    control = `<textarea class="input" id="${id}" data-path="${f.path}" placeholder="${esc(f.placeholder || '')}">${esc(v || '')}</textarea>`;
  } else if (f.type === 'json') {
    let text = '';
    try { text = v && Object.keys(v).length ? JSON.stringify(v, null, 2) : ''; } catch { text = ''; }
    control = `<textarea class="input" id="${id}" data-path="${f.path}" data-json="1" placeholder="${esc(f.placeholder || '{}')}">${esc(text)}</textarea>`;
  } else {
    const type = f.type === 'password' ? 'password' : (f.type === 'number' ? 'number' : 'text');
    const attrs = [];
    if (f.min != null) attrs.push(`min="${f.min}"`);
    if (f.max != null) attrs.push(`max="${f.max}"`);
    if (f.step != null) attrs.push(`step="${f.step}"`);
    if (f.placeholder) attrs.push(`placeholder="${esc(f.placeholder)}"`);
    control = `<input class="input" type="${type}" id="${id}" data-path="${f.path}" value="${esc(v == null ? '' : v)}" ${attrs.join(' ')}>`;
  }
  return `<div class="field${wide}">
    <label for="${id}">${esc(f.label)}</label>
    ${control}
    ${f.hint ? `<span class="hint">${esc(f.hint)}</span>` : ''}
  </div>`;
}

function renderSettings(cfg) {
  const wrap = $('#settingsSections');
  wrap.innerHTML = SCHEMA.map(sec => `<article class="card pad settings-block">
    <div class="card-head"><div><h2>${esc(sec.title)}</h2><p>${esc(sec.desc)}</p></div></div>
    <div class="form-grid">${sec.fields.map(f => fieldHTML(f, cfg)).join('')}</div>
  </article>`).join('');
  if (cfg.publish && cfg.publish.sub && cfg.publish.sub.enabled && cfg.publish.sub.token) {
    // 订阅地址提示由概览页展示
  }
  $$('#settingsSections input:not([data-colo-search]), #settingsSections select, #settingsSections textarea').forEach(el => {
    el.addEventListener('input', () => { state.dirty = true; $('#saveHint').textContent = '有未保存的修改'; });
    el.addEventListener('change', () => { state.dirty = true; });
  });
  $$('#settingsSections [data-colo]').forEach(renderColoChips);
}

function fillForm(cfg) {
  $$('#settingsSections [data-path]').forEach(el => {
    const v = getPath(cfg, el.dataset.path);
    if (el.type === 'checkbox') el.checked = !!v;
    else if (el.dataset.json === '1') {
      try { el.value = v && Object.keys(v).length ? JSON.stringify(v, null, 2) : ''; } catch { el.value = ''; }
    } else el.value = v == null ? '' : v;
  });
  $$('#settingsSections [data-colo]').forEach(renderColoChips);
}

async function saveConfig(ev) {
  ev.preventDefault();
  const base = JSON.parse(JSON.stringify(state.status.config));
  let bad = null;
  $$('#settingsSections [data-path]').forEach(el => {
    let v;
    if (el.type === 'checkbox') v = el.checked;
    else if (el.type === 'number') v = el.value === '' ? 0 : Number(el.value);
    else if (el.tagName === 'SELECT') {
      v = el.value;
      // 形如 4 / 6 的枚举值在 Go 里是 int（例如 scan.ip_version），需要转成数字。
      if (/^-?\d+$/.test(v)) v = Number(v);
    } else v = el.value;
    if (el.dataset.json === '1') {
      try { v = el.value.trim() ? JSON.parse(el.value) : {}; }
      catch (e) { bad = el.previousElementSibling ? el.previousElementSibling.textContent : el.dataset.path; }
    }
    setPath(base, el.dataset.path, v);
  });
  if (bad) { toast('JSON 格式错误: ' + bad, true); return; }
  try {
    await api('/api/config', { method: 'PUT', body: JSON.stringify(base) });
    state.dirty = false;
    $('#saveHint').textContent = '已保存';
    toast('配置已保存并生效');
    await refresh();
    loadNetmode();
  } catch (e) {
    toast('保存失败: ' + e.message, true);
  }
}

/* ---------- 日志 ---------- */
function appendLogs(lines) {
  for (const line of lines) {
    if (line.seq <= state.logSeq) continue;
    state.logs.push(line);
    state.logSeq = line.seq;
  }
  if (state.logs.length > 3000) state.logs = state.logs.slice(-3000);
  renderLogs();
}
function renderLogs() {
  const view = $('#logView');
  const filter = ($('#logFilter').value || '').trim().toLowerCase();
  const lines = filter ? state.logs.filter(l => (l.text || '').toLowerCase().includes(filter)) : state.logs;
  view.innerHTML = lines.slice(-800).map(l =>
    `<span class="ts">${esc(l.time)}</span> <span class="lvl-${esc(l.level)}">[${esc(l.level)}]</span> ${esc(l.text)}`
  ).join('\n');
  view.scrollTop = view.scrollHeight;
}
async function loadLogs() {
  try {
    const data = await api('/api/logs?since=' + state.logSeq);
    appendLogs(data.lines || []);
  } catch { /* ignore */ }
}
function startEvents() {
  if (state.evt) state.evt.close();
  try {
    const es = new EventSource('/api/events');
    state.evt = es;
    es.onmessage = ev => {
      try { appendLogs([JSON.parse(ev.data)]); } catch { /* ignore */ }
    };
    es.onerror = () => {
      es.close();
      state.evt = null;
      // 认证或代理环境下 SSE 可能不可用，退化为轮询。
      clearInterval(state.pollTimer);
      state.pollTimer = setInterval(loadLogs, 2500);
    };
  } catch {
    state.pollTimer = setInterval(loadLogs, 2500);
  }
}

/* ---------- 操作 ---------- */
async function action(path, okMsg) {
  try {
    await api(path, { method: 'POST' });
    toast(okMsg);
    await refresh();
  } catch (e) {
    toast(e.message, true);
  }
}

function copyIps() {
  const s = state.status;
  if (!s || !s.results || !s.results.length) { toast('没有可复制的 IP', true); return; }
  const text = s.results.map(r => `${r.ip}:${r.port}`).join('\n');
  navigator.clipboard.writeText(text).then(() => toast(`已复制 ${s.results.length} 个 IP`)).catch(() => toast('复制失败', true));
}
function downloadBest() {
  const s = state.status;
  if (!s || !s.results || !s.results.length) { toast('没有可下载的结果', true); return; }
  const text = s.results.map(r => `${r.ip}:${r.port}`).join('\n') + '\n';
  const blob = new Blob([text], { type: 'text/plain' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = 'best.txt';
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

/* ---------- 初始化 ---------- */
function init() {
  applyTheme(document.documentElement.dataset.theme);
  initColo();
  $$('.tab').forEach(t => t.addEventListener('click', () => switchTab(t.dataset.tab)));
  $('#themeBtn').addEventListener('click', toggleTheme);
  $('#scanBtn').addEventListener('click', () => action('/api/scan', '已开始优选'));
  $('#serveStart').addEventListener('click', () => action('/api/serve/start', '转发服务已启动'));
  $('#serveStop').addEventListener('click', () => action('/api/serve/stop', '转发服务已停止'));
  $('#serveRestart').addEventListener('click', () => action('/api/serve/restart', '转发服务已重启'));
  $('#publishBtn').addEventListener('click', () => action('/api/publish', '已执行下发'));
  $$('[data-netmode]').forEach(btn => btn.addEventListener('click', () => switchNetmode(btn.dataset.netmode)));
  $('#copyIps').addEventListener('click', copyIps);
  $('#downloadBest').addEventListener('click', downloadBest);
  $('#settingsForm').addEventListener('submit', saveConfig);
  $('#logFilter').addEventListener('input', renderLogs);
  $('#clearLogs').addEventListener('click', () => { state.logs = []; renderLogs(); });

  loadLogs().then(startEvents);
  loadNetmode();
  setInterval(loadNetmode, 20000);
  refresh();
}
document.addEventListener('DOMContentLoaded', init);
