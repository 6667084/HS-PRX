const TEXT = {
  'action.probe': '立即检测',
  'action.probeAll': '测真实延迟',
  'action.probing': '测试中…',
  'action.save': '保存',
  'action.cancel': '取消',
  'action.edit': '编辑',
  'action.delete': '删除',
  'action.copy': '复制',
  'ports.empty': '暂无代理端口',
  'ports.noNodes': '未绑定节点',
  'ports.bindAdd': '+ 绑定备用节点',
  'ports.lan': '局域网',
  'ports.local': '本机',
  'ports.authOn': '已认证',
  'ports.allDown': '全部节点故障',
  'ports.disabled': '已停用',
  'ports.serving': '当前出口',
  'ports.standby': '备用',
  'ports.down': '故障',
  'ports.inOrder': '按序转移',
  'ports.live': '按优先级热切',
  'ports.metricPorts': '代理端口',
  'ports.metricHealthy': '在线节点',
  'ports.metricToday': '今日流量',
  'ports.metricDown': '故障端口',
  'nodes.empty': '暂无节点，点击右上角导入链接或添加节点',
  'nodes.copyUri': '链接',
  'nodes.probeAll': '全测',
  'routing.bypass_cn': '绕过中国大陆',
  'routing.whitelist': '白名单',
  'routing.blacklist': '黑名单',
  'routing.sub.bypass_cn': '中国大陆 / 局域网 → 直连 · 其他流量 → 代理',
  'routing.sub.whitelist': '白名单 / 局域网 → 直连 · 其他流量 → 代理',
  'routing.sub.blacklist': '黑名单 → 命中动作 · 其他流量 → 代理',
  'sys.updateNow': '立即更新',
  'sys.updating': '更新中…',
  'core.running': '运行中',
  'core.stopped': '已停止',
  'msg.saved': '已保存',
  'msg.copied': '已复制到剪贴板',
  'msg.probed': '测速完成',
  'msg.criticalPrefix': '全部节点故障：',
  'modal.addPort': '添加代理端口',
  'modal.editPort': '编辑代理端口',
  'modal.addNode': '添加 AnyTLS 节点',
  'modal.editNode': '编辑 AnyTLS 节点',
  'modal.importNode': '导入 AnyTLS 链接或订阅',
  'form.name': '名称',
  'form.protocol': '协议',
  'form.listen': '监听地址',
  'form.port': '端口',
  'form.authEnable': '开启账号密码认证',
  'form.username': '用户名',
  'form.password': '密码',
  'form.passwordKeep': '密码（留空不修改）',
  'form.enabled': '启用',
  'form.bindNodes': '故障转移队列（按优先级顺序）',
  'form.server': '服务器地址',
  'form.sni': 'SNI 域名',
  'form.insecure': '跳过证书校验（insecure）',
  'form.alpn': 'ALPN（逗号分隔）',
  'form.fp': 'uTLS 指纹',
  'form.bindTarget': '导入后自动绑定到端口',
  'form.none': '暂不绑定',
  'form.importInput': 'anytls:// 链接（可多行）、Base64、Clash YAML 或订阅地址',
  'form.importBtn': '立即导入',
};

const URL_PARAMS = new URLSearchParams(window.location.search);
const IS_POPOVER = URL_PARAMS.get('view') === 'popover';
let apiToken = (() => {
  const fromURL = URL_PARAMS.get('token') || '';
  if (fromURL) {
    try { localStorage.setItem('hs-prx-api-token', fromURL); } catch {}
    if (!IS_POPOVER && !URL_PARAMS.get('desktop')) {
      try {
        const clean = new URL(window.location.href);
        clean.searchParams.delete('token');
        window.history.replaceState({}, '', clean.toString());
      } catch {}
    }
    return fromURL;
  }
  try { return localStorage.getItem('hs-prx-api-token') || ''; } catch { return ''; }
})();

let status = null;
let statsReport = null;
let activeTab = 'ports';
let focusedEndpointId = '';
let routingDirty = false;
let sysDirty = false;
let toastTimer = null;
let lastStatsFetchAt = 0;
let statsFetchPending = false;
let lastFlowSig = '';
let sseSource = null;
let authGateOpen = false;
const activeNodeTests = new Set(); // `${nodeId}:${mode}`
const expandedPopPorts = new Set(); // Menu bar popover: ports are collapsed by default; tracks expanded IDs

function postNative(payload) {
  try {
    if (window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.hsprx) {
      window.webkit.messageHandlers.hsprx.postMessage(payload);
      return true;
    }
  } catch {}
  return false;
}

function openStandaloneWindow(tab = '') {
  if (postNative({ action: 'openWindow', tab })) {
    return;
  }
  const u = new URL(window.location.href);
  u.searchParams.delete('view');
  if (tab) {
    u.searchParams.set('tab', tab);
  } else {
    u.searchParams.delete('tab');
  }
  window.open(u.toString(), '_blank');
}

function applyThemeLocal(mode, syncNative = true, persist = true) {
  document.documentElement.classList.add('theme-switching');
  if (mode === 'dark' || mode === 'light') {
    document.documentElement.setAttribute('data-theme', mode);
    if (persist) {
      try { localStorage.setItem('hs-prx-theme', mode); } catch {}
    }
  } else {
    document.documentElement.removeAttribute('data-theme');
    if (persist) {
      try { localStorage.removeItem('hs-prx-theme'); } catch {}
    }
  }
  void document.documentElement.offsetHeight;
  document.documentElement.classList.remove('theme-switching');
  if (syncNative) {
    postNative({ action: 'setTheme', theme: mode || 'auto' });
  }
  if (!IS_POPOVER) {
    lastFlowSig = '';
    drawFlowLines(true);
    requestAnimationFrame(() => drawFlowLines(true));
  }
}

function initTheme() {
  const qp = URL_PARAMS.get('theme');
  if (qp === 'dark' || qp === 'light') {
    applyThemeLocal(qp, false, false);
    return;
  }
  const saved = localStorage.getItem('hs-prx-theme');
  if (saved === 'dark' || saved === 'light') {
    applyThemeLocal(saved, true, false);
  }
}

function isDarkMode() {
  const attr = document.documentElement.getAttribute('data-theme');
  if (attr === 'dark') return true;
  if (attr === 'light') return false;
  return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
}

function toggleTheme() {
  applyThemeLocal(isDarkMode() ? 'light' : 'dark', true);
}

initTheme();

// Configure shell visibility immediately before first paint.
if (IS_POPOVER) {
  document.body.classList.add('is-popover');
  document.getElementById('popoverShell').classList.remove('hidden');
  document.getElementById('appShell').classList.add('hidden');
} else {
  document.getElementById('popoverShell').classList.add('hidden');
  document.getElementById('appShell').classList.remove('hidden');
}

// WebKit-safe switch helper: keeps both `.checked` and parent `.switch.is-on` in sync.
function setSwitch(el, checked) {
  if (!el) return;
  const val = !!checked;
  el.checked = val;
  if (val) {
    el.setAttribute('checked', '');
  } else {
    el.removeAttribute('checked');
  }
  const wrap = el.closest('.switch');
  if (wrap) wrap.classList.toggle('is-on', val);
}

document.addEventListener('change', e => {
  const inp = e.target;
  if (inp && inp.type === 'checkbox') {
    const wrap = inp.closest('.switch');
    if (wrap) wrap.classList.toggle('is-on', !!inp.checked);
  }
});

function t(key) {
  return TEXT[key] || key;
}

function esc(str) {
  return String(str ?? '').replace(/[&<>"']/g, s => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
  }[s]));
}

function toast(msg) {
  const el = document.getElementById('toast');
  if (!el) return;
  el.textContent = msg;
  el.classList.remove('hidden');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.add('hidden'), 3200);
}

let authInfoState = { web_auth_enabled: true, token_protected: false, username: '' };
let authLoginMode = 'password'; // 'password' | 'token'

function renderAuthGateMode() {
  const userPassBox = document.getElementById('authUserPassFields');
  const tokBox = document.getElementById('authTokenField');
  const subEl = document.getElementById('authGateSub');
  const swBtn = document.getElementById('authModeSwitchBtn');
  if (!userPassBox || !tokBox) return;

  const hasPass = !!authInfoState.web_auth_enabled;
  const hasTok = !!authInfoState.token_protected;
  if (!hasPass && hasTok) {
    authLoginMode = 'token';
  } else if (hasPass && !hasTok) {
    authLoginMode = 'password';
  }

  const useToken = authLoginMode === 'token';
  userPassBox.classList.toggle('hidden', useToken);
  tokBox.classList.toggle('hidden', !useToken);
  if (subEl) {
    subEl.textContent = useToken ? '请输入管理访问令牌完成身份验证' : '请输入管理账号与密码完成身份验证';
  }
  if (swBtn) {
    const canSwitch = hasPass && hasTok;
    swBtn.classList.toggle('hidden', !canSwitch);
    swBtn.textContent = useToken ? '改用账号密码登录' : '改用令牌登录';
  }
  const uInp = document.getElementById('authUserInput');
  if (uInp && !uInp.value && authInfoState.username) {
    uInp.value = authInfoState.username;
  }
}

async function fetchAuthInfo() {
  try {
    const resp = await fetch('/api/auth/info', { credentials: 'same-origin' });
    if (resp.ok) {
      authInfoState = await resp.json();
    }
  } catch {}
  return authInfoState;
}

async function showAuthGate(errMsg = '') {
  const gate = document.getElementById('authGate');
  if (!gate) return;
  authGateOpen = true;
  document.body.classList.add('auth-locked');
  await fetchAuthInfo();
  if (authInfoState.web_auth_enabled) {
    authLoginMode = 'password';
  } else if (authInfoState.token_protected) {
    authLoginMode = 'token';
  }
  renderAuthGateMode();
  gate.classList.remove('hidden');
  const errEl = document.getElementById('authGateErr');
  if (errEl) {
    if (errMsg) {
      errEl.textContent = errMsg;
      errEl.classList.remove('hidden');
    } else {
      errEl.classList.add('hidden');
    }
  }
  const focusTarget = authLoginMode === 'token'
    ? document.getElementById('authTokenInput')
    : (document.getElementById('authUserInput')?.value ? document.getElementById('authPassInput') : document.getElementById('authUserInput'));
  if (focusTarget) {
    setTimeout(() => focusTarget.focus(), 60);
  }
}

function hideAuthGate() {
  const gate = document.getElementById('authGate');
  if (!gate) return;
  authGateOpen = false;
  document.body.classList.remove('auth-locked');
  gate.classList.add('hidden');
  const errEl = document.getElementById('authGateErr');
  if (errEl) errEl.classList.add('hidden');
  const passInp = document.getElementById('authPassInput');
  if (passInp) passInp.value = '';
}

async function api(method, path, body) {
  const opts = { method, headers: {}, credentials: 'same-origin' };
  if (apiToken) {
    opts.headers['Authorization'] = `Bearer ${apiToken}`;
  }
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const resp = await fetch(path, opts);
  const text = await resp.text();
  let data = {};
  try { data = text ? JSON.parse(text) : {}; } catch {}
  if (resp.status === 401) {
    showAuthGate('');
    const err = new Error('需要登录身份验证');
    err.status = 401;
    throw err;
  }
  if (!resp.ok) {
    const err = new Error(data.error || `请求失败（HTTP ${resp.status}）`);
    err.status = resp.status;
    throw err;
  }
  return data;
}

function dotClass(st) {
  if (st === 'healthy') return 'ok';
  if (st === 'degraded') return 'warn';
  if (st === 'down') return 'down';
  return '';
}

function latencyTierClass(ms, failed) {
  if (failed) return 'down';
  if (!ms || ms <= 0) return '';
  if (ms < 180) return 'ok';
  if (ms < 450) return 'warn';
  return 'down';
}

function speedTierClass(mbps, failed) {
  if (failed) return 'down';
  if (!mbps || mbps <= 0) return '';
  if (mbps >= 30) return 'ok';
  if (mbps >= 8) return 'warn';
  return 'down';
}

function fmtSpeed(mbps) {
  if (!mbps || mbps <= 0) return '待测';
  if (mbps >= 100) return `${mbps.toFixed(0)} Mbps`;
  return `${mbps.toFixed(1)} Mbps`;
}

function fmtBytes(bytes) {
  const n = Number(bytes) || 0;
  if (n <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  if (idx === 0) return `${Math.round(val)} B`;
  if (val >= 100) return `${val.toFixed(0)} ${units[idx]}`;
  if (val >= 10) return `${val.toFixed(1)} ${units[idx]}`;
  return `${val.toFixed(2)} ${units[idx]}`;
}

function fmtBytesCompact(bytes) {
  const n = Number(bytes) || 0;
  if (n <= 0) return '0B';
  const units = ['B', 'K', 'M', 'G', 'T'];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  if (idx === 0 || val >= 10) return `${Math.round(val)}${units[idx]}`;
  return `${val.toFixed(1)}${units[idx]}`;
}

function fmtRate(bps) {
  return `${fmtBytes(bps)}/s`;
}

function nodeFlagHtml(h, sizeClass = '') {
  const flag = (h && h.country_flag) || '';
  const name = (h && h.country_name) || '';
  const ip = (h && h.exit_ip) || '';
  const srcLabel = h && h.geo_source === 'server' ? '服务器 IP' : '出口 IP';
  const tip = flag
    ? `${flag} ${name || h.country_code}${ip ? ` · ${srcLabel} ${ip}` : ''}`
    : '归属地识别中';
  if (flag) {
    return `<span class="node-flag ${sizeClass}" title="${esc(tip)}">${esc(flag)}</span>`;
  }
  return `<span class="node-flag is-unknown ${sizeClass}" title="${esc(tip)}">🌐</span>`;
}

function fmtNodeTooltip(h) {
  const parts = [];
  if (h && h.country_flag) {
    const srcLabel = h.geo_source === 'server' ? '服务器' : '出口';
    parts.push(`${h.country_flag} ${h.country_name || h.country_code}${h.exit_ip ? ` (${srcLabel} ${h.exit_ip})` : ''}`);
  }
  if (h.latency_ms > 0) parts.push(`真实延迟：${h.latency_ms} ms`);
  else if (h.last_error) parts.push(`真实延迟：失败（${h.last_error}）`);
  if (h.tcp_ping_ms > 0) parts.push(`TCP Ping：${h.tcp_ping_ms} ms`);
  else if (h.tcp_ping_error) parts.push(`TCP Ping：失败（${h.tcp_ping_error}）`);
  if (h.speed_mbps > 0) parts.push(`真实速度：${fmtSpeed(h.speed_mbps)}`);
  else if (h.speed_error) parts.push(`真实速度：失败（${h.speed_error}）`);
  return parts.join(' · ') || '点击切换为当前出口节点';
}

const DRAG_HANDLE_SVG = `<svg viewBox="0 0 12 16" width="11" height="14" fill="currentColor" aria-hidden="true"><circle cx="3.5" cy="3.5" r="1.25"/><circle cx="8.5" cy="3.5" r="1.25"/><circle cx="3.5" cy="8" r="1.25"/><circle cx="8.5" cy="8" r="1.25"/><circle cx="3.5" cy="12.5" r="1.25"/><circle cx="8.5" cy="12.5" r="1.25"/></svg>`;
const CHEVRON_SVG = `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m4 6 4 4 4-4"/></svg>`;

// Pointer-event vertical drag-and-drop sorter (WKWebView / Safari / Chrome / Firefox safe, zero ghost flicker).
function attachVerticalDragSort(container, itemSelector, onReorder) {
  if (!container || container.dataset.dragWired === '1') return;
  container.dataset.dragWired = '1';

  let draggingEl = null;
  let targetEl = null;
  let insertAfter = false;
  let pointerId = null;

  const clearIndicators = () => {
    container.querySelectorAll('.drop-before, .drop-after').forEach(el => {
      el.classList.remove('drop-before', 'drop-after');
    });
  };

  container.addEventListener('pointerdown', e => {
    const handle = e.target.closest('.drag-handle');
    if (!handle || e.button !== 0) return;
    const item = handle.closest(itemSelector);
    if (!item || !container.contains(item)) return;
    if (container.querySelectorAll(itemSelector).length < 2) return;

    e.preventDefault();
    e.stopPropagation();
    draggingEl = item;
    targetEl = null;
    insertAfter = false;
    pointerId = e.pointerId;
    draggingEl.classList.add('is-dragging');
    try { handle.setPointerCapture(pointerId); } catch {}
  });

  container.addEventListener('pointermove', e => {
    if (!draggingEl) return;
    e.preventDefault();
    clearIndicators();
    targetEl = null;
    const items = Array.from(container.querySelectorAll(itemSelector));
    const y = e.clientY;
    for (const item of items) {
      if (item === draggingEl) continue;
      const r = item.getBoundingClientRect();
      if (y >= r.top - 8 && y <= r.bottom + 8) {
        targetEl = item;
        insertAfter = y > r.top + r.height / 2;
        item.classList.add(insertAfter ? 'drop-after' : 'drop-before');
        break;
      }
    }
    if (!targetEl && items.length) {
      const first = items[0];
      const last = items[items.length - 1];
      if (y < first.getBoundingClientRect().top && first !== draggingEl) {
        targetEl = first;
        insertAfter = false;
        first.classList.add('drop-before');
      } else if (y > last.getBoundingClientRect().bottom && last !== draggingEl) {
        targetEl = last;
        insertAfter = true;
        last.classList.add('drop-after');
      }
    }
  });

  const finishDrag = () => {
    if (!draggingEl) return;
    const moved = draggingEl;
    const ref = targetEl;
    const after = insertAfter;
    moved.classList.remove('is-dragging');
    clearIndicators();
    draggingEl = null;
    targetEl = null;
    pointerId = null;

    if (ref && ref !== moved && container.contains(ref)) {
      if (after) {
        ref.after(moved);
      } else {
        ref.before(moved);
      }
      if (onReorder) {
        const ids = Array.from(container.querySelectorAll(itemSelector)).map(el => el.dataset.sortId);
        onReorder(ids);
      }
    }
  };

  container.addEventListener('pointerup', finishDrag);
  container.addEventListener('pointercancel', finishDrag);
}

async function selectRoutingMode(mode) {
  if (!status || !mode || status.routing.mode === mode) return;
  syncRouteSelectors(mode);
  try {
    await api('PUT', '/api/routing', { ...status.routing, mode });
    routingDirty = false;
    toast(`已切换至「${t('routing.' + mode)}」模式`);
    await refresh();
  } catch (err) {
    toast(err.message);
    if (status && status.routing) syncRouteSelectors(status.routing.mode);
  }
}

function syncRouteSelectors(mode) {
  ['#popRouteSeg .route-seg-btn', '#routeQuickSeg .route-seg-btn'].forEach(sel => {
    document.querySelectorAll(sel).forEach(btn => {
      const on = btn.dataset.mode === mode;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-checked', on ? 'true' : 'false');
    });
  });
}

function fmtTime(iso) {
  if (!iso || iso.startsWith('0001-')) return '—';
  return new Date(iso).toLocaleTimeString('zh-CN', { hour12: false });
}

function fmtDateTime(iso) {
  if (!iso || iso.startsWith('0001-')) return '—';
  return new Date(iso).toLocaleString('zh-CN', { hour12: false });
}

function countNonEmptyLines(text) {
  return String(text || '').split('\n').map(s => s.trim()).filter(s => s && !s.startsWith('#')).length;
}

function protoLabel(p) {
  if (p === 'mixed') return '混合端口';
  if (p === 'http') return 'HTTP';
  if (p === 'socks5') return 'SOCKS5';
  return p || '混合端口';
}

function buildModeLabel(mode) {
  if (mode === 'desktop') return '桌面版';
  if (mode === 'headless') return '无头服务版';
  return '命令行版';
}

function stepLabel(step) {
  if (step === 'real') return '真实延迟';
  if (step === 'tcp') return 'TCP Ping';
  if (step === 'speed') return '真实速度';
  return '检测中';
}

function switchTab(tab) {
  if (IS_POPOVER) {
    openStandaloneWindow(tab);
    return;
  }
  const btn = document.querySelector(`#navTabs .tab[data-tab="${tab}"]`);
  if (!btn) return;
  const changed = activeTab !== tab;
  activeTab = tab;
  document.querySelectorAll('#navTabs .tab').forEach(b => b.classList.toggle('active', b === btn));
  document.querySelectorAll('.view').forEach(v => {
    const isTarget = v.id === 'view-' + activeTab;
    v.classList.toggle('active', isTarget);
    v.classList.remove('view-enter');
    if (isTarget && changed && document.body.classList.contains('ui-ready')) {
      void v.offsetWidth;
      v.classList.add('view-enter');
    }
  });
  if (activeTab === 'ports') {
    lastFlowSig = '';
    drawFlowLines(true);
    requestAnimationFrame(() => drawFlowLines(true));
  }
  if (activeTab === 'stats') {
    refreshStats(true);
  }
  if (activeTab === 'system') {
    refreshDaemonStatus();
    refreshNotifyPermission();
  }
}

window.hsprxNavigateTab = switchTab;
window.hsprxApplyTheme = mode => applyThemeLocal(mode, false);
window.hsprxOnPopoverShow = () => {
  refresh().catch(() => {});
};
window.hsprxOnWindowShow = () => {
  refresh().then(() => {
    if (activeTab === 'ports') {
      lastFlowSig = '';
      drawFlowLines(true);
    }
    if (activeTab === 'stats') refreshStats(true);
  }).catch(() => {});
};

// ============================================================
// Menu Bar Popover Renderer (Magpie-inspired compact collapsible view)
// ============================================================
function renderPopover() {
  if (!status || !IS_POPOVER) return;

  const hasCrit = !!(status.critical_down && status.critical_down.length > 0);
  const running = !!status.core.running;
  const nodes = status.nodes || [];
  const eps = status.endpoints || [];
  const healthyNodes = nodes.filter(nr => nr.health.status === 'healthy').length;
  const st = status.stats || {};

  document.getElementById('popCoreDot').className = 'dot ' + (running ? (hasCrit ? 'down' : 'ok') : '');
  document.getElementById('popCoreState').textContent = running ? (hasCrit ? '节点故障' : '运行中') : '已停止';

  const critBar = document.getElementById('popCriticalBar');
  if (hasCrit) {
    critBar.classList.remove('hidden');
    document.getElementById('popCriticalText').textContent = t('msg.criticalPrefix') + status.critical_down.join('、');
  } else {
    critBar.classList.add('hidden');
  }

  setSwitch(document.getElementById('popCoreSwitch'), running);
  const coreVer = status.core.version ? `sing-box ${status.core.version}` : (running ? '内核运行中' : '内核已停止');
  document.getElementById('popServiceSub').textContent = `${coreVer} · ${healthyNodes}/${nodes.length} 节点在线`;

  document.getElementById('popTodayTotal').textContent = fmtBytes(st.today_total || 0);
  document.getElementById('popTodaySplit').textContent = `↑${fmtBytesCompact(st.today_upload || 0)} ↓${fmtBytesCompact(st.today_download || 0)}`;
  document.getElementById('popLiveRate').textContent = `↓ ${fmtRate(st.down_bps || 0)}`;
  document.getElementById('popActiveConns').textContent = `↑${fmtBytesCompact(st.up_bps || 0)}/s · ${st.active_connections || 0}连接`;
  syncRouteSelectors(status.routing.mode);

  // Mini 14-day heatmap
  const mini = Array.isArray(st.recent_heatmap) ? st.recent_heatmap : [];
  const days = st.active_days || 0;
  const streak = st.current_streak_days || 0;
  document.getElementById('popHeatMeta').textContent = days > 0 ? `活跃 ${days} 天 · 连续 ${streak} 天 ›` : '查看统计 ›';
  const heatEl = document.getElementById('popMiniHeat');
  if (mini.length) {
    heatEl.innerHTML = mini.map(c => {
      const tip = `${c.date}：${fmtBytes(c.total_bytes)}（↑ ${fmtBytes(c.upload_bytes)} / ↓ ${fmtBytes(c.download_bytes)}）`;
      return `<div class="pop-mini-cell lvl-${c.level || 0}" title="${esc(tip)}"></div>`;
    }).join('');
  } else {
    heatEl.innerHTML = Array.from({ length: 14 }, () => `<div class="pop-mini-cell lvl-0"></div>`).join('');
  }

  // Ports & bound nodes (collapsed by default; click port header to expand/collapse; ONLY real latency shown)
  const nodeById = {};
  nodes.forEach(n => { nodeById[n.node.id] = n; });

  const portsWrap = document.getElementById('popPortsWrap');
  const enabledEps = eps.filter(e => e.endpoint.enabled);
  const showEps = enabledEps.length ? enabledEps : eps;
  if (!showEps.length) {
    portsWrap.innerHTML = `<div class="surface empty">暂无代理端口</div>`;
  } else {
    portsWrap.innerHTML = showEps.map(item => {
      const ep = item.endpoint;
      const isExpanded = expandedPopPorts.has(ep.id);
      const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
      const rawHost = isLan ? '127.0.0.1' : ep.listen;
      const hostForCopy = rawHost.includes(':') ? `[${rawHost}]` : rawHost;
      const authPrefix = ep.auth?.enabled ? `${encodeURIComponent(ep.auth.username)}:<密码>@` : '';
      const httpUrl = `http://${authPrefix}${hostForCopy}:${ep.port}`;
      const socksUrl = `socks5h://${authPrefix}${hostForCopy}:${ep.port}`;
      const dCls = !ep.enabled ? '' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn'));
      const boundIds = ep.node_ids || [];

      const activeNr = item.active_node_id ? nodeById[item.active_node_id] : null;
      let summaryHtml = `<span class="muted">${esc(t('ports.noNodes'))}</span>`;
      if (item.all_down) {
        summaryHtml = `<span class="danger">${esc(t('ports.allDown'))}</span>`;
      } else if (activeNr) {
        const aMS = activeNr.health.latency_ms || 0;
        const aLat = aMS > 0 ? `${aMS} ms` : (activeNr.health.status === 'down' ? '故障' : '—');
        const aCls = latencyTierClass(aMS, activeNr.health.status === 'down');
        summaryHtml = `
          ${nodeFlagHtml(activeNr.health, 'sm')}
          <span class="pop-port-active-name">${esc(activeNr.node.name)}</span>
          <span class="pop-lat mono ${aCls}" style="min-width:auto;">${esc(aLat)}</span>`;
      }

      const rows = boundIds.map((nid, idx) => {
        const nr = nodeById[nid];
        if (!nr) return '';
        const isActive = item.active_node_id === nid && !item.all_down;
        const isDown = nr.health.status === 'down';
        const realMS = nr.health.latency_ms || 0;
        const latText = realMS > 0 ? `${realMS} ms` : (isDown ? '故障' : '—');
        const latCls = latencyTierClass(realMS, isDown);
        const leadDot = isActive ? 'dot ok' : (isDown ? 'dot down' : 'dot ring');
        return `
          <div class="pop-node-row ${isActive ? 'is-active' : ''}" data-pop-select-ep="${esc(ep.id)}" data-pop-select-node="${esc(nid)}" title="${esc(fmtNodeTooltip(nr.health))}">
            <div class="pop-node-left">
              <span class="${leadDot}"></span>
              <span class="mono muted small">#${idx + 1}</span>
              ${nodeFlagHtml(nr.health, 'sm')}
              <span class="pop-node-name">${esc(nr.node.name)}</span>
            </div>
            <div class="pop-node-right">
              ${isActive ? '<span class="pop-active-tag">当前</span>' : ''}
              <span class="pop-lat mono ${latCls}">${esc(latText)}</span>
            </div>
          </div>`;
      }).join('');

      return `
        <div class="surface pop-port-card ${isExpanded ? 'is-expanded' : ''}" data-pop-port-card="${esc(ep.id)}">
          <div class="pop-port-head" data-pop-toggle-ep="${esc(ep.id)}" role="button" tabindex="0" aria-expanded="${isExpanded ? 'true' : 'false'}" title="点击展开或折叠节点列表">
            <div class="pop-port-head-left">
              <div class="pop-port-title">
                <span class="dot ${dCls}"></span>
                <span class="pop-port-name">${esc(ep.name)}</span>
                <span class="pop-port-addr mono">:${ep.port}</span>
                <span class="pop-port-count mono">${boundIds.length} 节点</span>
              </div>
              <div class="pop-port-summary">${summaryHtml}</div>
            </div>
            <div class="pop-port-head-right">
              <div class="pop-port-copy">
                ${ep.protocol !== 'socks5' ? `<button type="button" class="copy-pill" data-copy="${esc(httpUrl)}" title="复制 HTTP 代理地址">HTTP</button>` : ''}
                ${ep.protocol !== 'http' ? `<button type="button" class="copy-pill" data-copy="${esc(socksUrl)}" title="复制 SOCKS5 代理地址">S5</button>` : ''}
              </div>
              <span class="pop-port-chev">${CHEVRON_SVG}</span>
            </div>
          </div>
          <div class="pop-port-collapse">
            <div class="pop-port-collapse-inner">
              ${rows || `<div class="empty" style="padding:12px;">${esc(t('ports.noNodes'))}</div>`}
            </div>
          </div>
        </div>`;
    }).join('');
  }

  document.getElementById('popVersionText').textContent = `v${status.version || '—'}`;
  const us = status.update_state || {};
  const updPill = document.getElementById('popUpdatePill');
  if (us.app_has_update && us.app_latest) {
    updPill.textContent = `新版 v${us.app_latest}`;
    updPill.classList.remove('hidden');
  } else {
    updPill.classList.add('hidden');
  }
}

// ============================================================
// Main Window Renderers
// ============================================================
function renderDesktopChrome() {
  const desk = status.desktop || { popover_mode: true, hide_dock_icon: true, hide_menu_bar_icon: false, hide_status_bar: false };
  const shell = document.getElementById('appShell');
  shell.classList.toggle('hide-status-bar', !!desk.hide_status_bar);

  setSwitch(document.getElementById('deskPopoverChk'), !!desk.popover_mode);
  setSwitch(document.getElementById('deskHideDockChk'), !!desk.hide_dock_icon);
  setSwitch(document.getElementById('deskHideMenuBarChk'), !!desk.hide_menu_bar_icon);
  setSwitch(document.getElementById('deskHideStatusBarChk'), !!desk.hide_status_bar);

  document.getElementById('deskPopoverChk').disabled = !!desk.hide_menu_bar_icon;
  document.getElementById('deskHideDockChk').disabled = !!desk.hide_menu_bar_icon;
}

function renderAll() {
  if (!status) return;
  document.documentElement.lang = 'zh-CN';

  if (IS_POPOVER) {
    renderPopover();
    return;
  }

  renderDesktopChrome();

  const hasCrit = !!(status.critical_down && status.critical_down.length > 0);
  const coreDot = document.getElementById('coreDot');
  coreDot.className = 'dot ' + (status.core.running ? (hasCrit ? 'down' : 'ok') : '');
  document.getElementById('coreVer').textContent = status.core.running
    ? (status.core.version ? `sing-box ${status.core.version}` : t('core.running'))
    : t('core.stopped');
  setSwitch(document.getElementById('corePowerSwitch'), !!status.core.running);
  syncRouteSelectors(status.routing.mode);

  const webBadge = document.getElementById('webListenBadge');
  const webAuthBadge = document.getElementById('webAuthBadge');
  const webAuthEditBtn = document.getElementById('webAuthEditBtn');
  const webLogoutBtn = document.getElementById('webLogoutBtn');
  if (webBadge) {
    webBadge.textContent = status.api_listen || window.location.host || '127.0.0.1:23330';
  }
  const hasAnyAuth = !!(status.web_auth_enabled || status.token_protected);
  if (webAuthBadge) {
    if (status.web_auth_enabled) {
      webAuthBadge.textContent = `账号保护 · ${status.web_username || 'admin'}`;
      webAuthBadge.classList.remove('hidden');
    } else if (status.token_protected) {
      webAuthBadge.textContent = '令牌保护';
      webAuthBadge.classList.remove('hidden');
    } else {
      webAuthBadge.classList.add('hidden');
    }
  }
  if (webAuthEditBtn) {
    webAuthEditBtn.textContent = status.web_auth_enabled ? '修改账号密码' : '设置账号密码';
  }
  if (webLogoutBtn) {
    webLogoutBtn.classList.toggle('hidden', !(hasAnyAuth && !URL_PARAMS.get('desktop')));
  }

  const flowLiveDot = document.getElementById('flowLiveDot');
  flowLiveDot.className = 'dot ' + (status.core.running ? (hasCrit ? 'down' : 'ok') : '');
  document.getElementById('flowLiveSub').textContent = status.core.running ? t('ports.live') : t('core.stopped');

  const critBar = document.getElementById('criticalBar');
  if (hasCrit) {
    critBar.classList.remove('hidden');
    document.getElementById('criticalText').textContent = t('msg.criticalPrefix') + status.critical_down.join('、');
  } else {
    critBar.classList.add('hidden');
  }

  const us = status.update_state || {};
  const tabDot = document.getElementById('tabSystemDot');
  if (tabDot) tabDot.classList.toggle('hidden', !us.app_has_update);

  renderPorts();
  renderNodes();
  if (!routingDirty) renderRouting();
  if (!sysDirty) renderSystem();
  renderAppUpdateCard();
  renderDNSProviders();
  if (status.notification_permission) renderNotifyPermission(status.notification_permission);
  renderEvents();

  if (activeTab === 'stats') {
    refreshStats(false);
  }
}

function renderPorts() {
  const eps = status.endpoints || [];
  const nodes = status.nodes || [];
  const nodeById = {};
  nodes.forEach(n => { nodeById[n.node.id] = n; });

  if (!eps.length) {
    document.getElementById('flowCard').classList.add('hidden');
    document.getElementById('portsList').innerHTML = `<div class="empty">${esc(t('ports.empty'))}</div>`;
    return;
  }
  document.getElementById('flowCard').classList.remove('hidden');

  if (!focusedEndpointId || !eps.some(e => e.endpoint.id === focusedEndpointId)) {
    const critEp = eps.find(e => e.all_down);
    focusedEndpointId = (critEp || eps[0]).endpoint.id;
  }
  const focused = eps.find(e => e.endpoint.id === focusedEndpointId) || eps[0];
  const fep = focused.endpoint;
  const boundIds = fep.node_ids || [];
  const unboundNodes = nodes.filter(nr => nr.node.enabled && !boundIds.includes(nr.node.id));

  document.getElementById('flowHead').innerHTML = `
    <div class="flow-head-title">
      <span>${esc(fep.name)}</span>
      <span class="mono muted small">${esc(fep.listen)}:${fep.port} · ${esc(protoLabel(fep.protocol))} · 已绑定 ${boundIds.length} 个节点</span>
    </div>`;

  document.getElementById('flowEndpoints').innerHTML = eps.map(item => {
    const ep = item.endpoint;
    const isSel = ep.id === focused.endpoint.id;
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const dCls = !ep.enabled ? '' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn'));
    const tags = [protoLabel(ep.protocol), isLan ? t('ports.lan') : t('ports.local'), ep.auth?.enabled ? t('ports.authOn') : ''].filter(Boolean).join(' · ');
    return `
      <div class="flow-ep-box ${isSel ? 'selected' : ''} ${item.all_down ? 'all-down' : ''}" data-focus-ep="${esc(ep.id)}">
        <div class="flow-ep-top">
          <span class="dot ${dCls}"></span>
          <span>${esc(ep.name)}</span>
        </div>
        <div class="flow-ep-addr mono">${esc(ep.listen)}:${ep.port}</div>
        <div class="flow-ep-addr">${esc(tags)}</div>
      </div>`;
  }).join('');

  const hubLive = !!(status.core.running && fep.enabled && !focused.all_down && focused.active_node_id);
  document.getElementById('flowCenter').innerHTML = `
    <div class="flow-hub ${hubLive ? 'is-live' : ''}" id="flowHub">
      <svg viewBox="0 0 24 24" width="22" height="22" fill="none">
        <rect width="24" height="24" rx="6" fill="currentColor"/>
        <path d="M7 8.5h4.2l1.8 3.5-1.8 3.5H7l1.8-3.5L7 8.5Z" fill="var(--mark-fg)"/>
        <circle cx="16.4" cy="12" r="2.2" fill="${focused.all_down ? '#ef4444' : (status.core.running ? '#22c55e' : '#a1a1aa')}"/>
      </svg>
      <div class="flow-hub-title">HS-PRX</div>
      <div class="flow-hub-addr mono">${esc(fep.listen)}:${fep.port}</div>
      <span class="flow-hub-pill">${esc(t('ports.inOrder'))}</span>
    </div>`;

  // 第一状态页默认仅显示真实延迟（清晰不截断；完整三项指标见悬停提示或「节点」页）
  const nodeRowsHtml = boundIds.map((nid, idx) => {
    const nr = nodeById[nid];
    if (!nr) return '';
    const isActive = focused.active_node_id === nid && !focused.all_down;
    const isDown = nr.health.status === 'down';
    const realMS = nr.health.latency_ms || 0;
    const realStr = realMS > 0 ? `${realMS} ms` : '';
    let stateText = t('ports.standby');
    if (isActive) {
      stateText = realStr ? `${t('ports.serving')} · ${realStr}` : t('ports.serving');
    } else if (isDown) {
      stateText = nr.health.last_error ? `${t('ports.down')} · ${nr.health.last_error}` : t('ports.down');
    } else if (realStr) {
      stateText = `${t('ports.standby')} · ${realStr}`;
    }
    const leadDot = isActive ? (status.core.running ? 'dot ok pulse-ok' : 'dot ink') : (isDown ? 'dot down' : 'dot ring');
    return `
      <div class="flow-node-row ${isActive ? 'is-active' : ''} ${isDown ? 'is-down' : ''}" data-select-ep="${esc(fep.id)}" data-select-node="${esc(nid)}" data-flow-node="${esc(nid)}" data-flow-state="${isActive ? 'active' : (isDown ? 'down' : 'idle')}" title="${esc(fmtNodeTooltip(nr.health))}">
        <div class="flow-node-left">
          <span class="${leadDot}"></span>
          <span class="flow-node-rank mono">#${idx + 1}</span>
          ${nodeFlagHtml(nr.health)}
          <span class="flow-node-name">${esc(nr.node.name)}</span>
          <span class="flow-node-host mono">${esc(nr.node.server)}:${nr.node.port}</span>
        </div>
        <div class="flow-node-right">
          <span class="flow-node-state mono">${esc(stateText)}</span>
          <span class="node-ops">
            ${idx > 0 ? `<button class="chip-op" data-move-ep="${esc(fep.id)}" data-move-idx="${idx}" data-move-dir="-1" title="上移优先级">↑</button>` : ''}
            ${idx < boundIds.length - 1 ? `<button class="chip-op" data-move-ep="${esc(fep.id)}" data-move-idx="${idx}" data-move-dir="1" title="下移优先级">↓</button>` : ''}
            <button class="chip-op" data-unbind-ep="${esc(fep.id)}" data-unbind-node="${esc(nid)}" title="解绑该节点">×</button>
          </span>
        </div>
      </div>`;
  }).join('');

  const bindSelect = unboundNodes.length > 0 ? `
    <select class="flow-bind-select" data-bind-select="${esc(fep.id)}">
      <option value="">${esc(t('ports.bindAdd'))}</option>
      ${unboundNodes.map(nr => `<option value="${esc(nr.node.id)}">${esc((nr.health.country_flag ? nr.health.country_flag + ' ' : '') + nr.node.name)}</option>`).join('')}
    </select>` : '';

  document.getElementById('flowNodes').innerHTML =
    (nodeRowsHtml || `<div class="empty">${esc(t('ports.noNodes'))}</div>`) + bindSelect;

  const activeNr = focused.active_node_id ? nodeById[focused.active_node_id] : null;
  let leadLine = t('ports.noNodes');
  if (focused.all_down) {
    leadLine = `${fep.name} (:${fep.port}) · ${t('ports.allDown')}`;
  } else if (activeNr) {
    const fl = activeNr.health.country_flag ? `${activeNr.health.country_flag} ` : '';
    const l = activeNr.health.latency_ms > 0 ? `（${activeNr.health.latency_ms} ms）` : '';
    leadLine = `${fep.name} (:${fep.port}) 当前由 ${fl}${activeNr.node.name}${l} 承载流量`;
  }
  const evs = (status.recent_events || []).slice(0, 3);
  const healthyNodes = nodes.filter(nr => nr.health.status === 'healthy').length;
  const downPorts = eps.filter(e => e.all_down).length;
  const stSummary = status.stats || {};

  document.getElementById('flowFoot').innerHTML = `
    <div class="flow-trace">
      <div class="flow-trace-lead">${esc(leadLine)}</div>
      <div class="flow-trace-list">
        ${evs.map(ev => {
          const dc = ev.severity === 'critical' ? 'down' : (ev.severity === 'warning' ? 'warn' : 'ok');
          return `<div class="flow-trace-item"><span class="dot ${dc}"></span><span class="mono">${esc(fmtTime(ev.timestamp))}</span><span>${esc(ev.message || ev.title)}</span></div>`;
        }).join('')}
      </div>
    </div>
    <div class="flow-metrics">
      <div>
        <div class="metric-val mono">${eps.length}</div>
        <div class="metric-lbl">${esc(t('ports.metricPorts'))}</div>
      </div>
      <div>
        <div class="metric-val mono">${healthyNodes}/${nodes.length}</div>
        <div class="metric-lbl">${esc(t('ports.metricHealthy'))}</div>
      </div>
      ${downPorts > 0 ? `
      <div>
        <div class="metric-val mono down">${downPorts}</div>
        <div class="metric-lbl">${esc(t('ports.metricDown'))}</div>
      </div>` : `
      <div>
        <div class="metric-val mono">${esc(fmtBytes(stSummary.today_total || 0))}</div>
        <div class="metric-lbl">${esc(t('ports.metricToday'))}</div>
      </div>`}
    </div>`;

  const portsListEl = document.getElementById('portsList');
  const canSortPorts = eps.length > 1;
  portsListEl.innerHTML = eps.map(item => {
    const ep = item.endpoint;
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const rawHost = isLan ? '127.0.0.1' : ep.listen;
    const hostForCopy = rawHost.includes(':') ? `[${rawHost}]` : rawHost;
    const authPrefix = ep.auth?.enabled ? `${encodeURIComponent(ep.auth.username)}:<密码>@` : '';
    const httpUrl = `http://${authPrefix}${hostForCopy}:${ep.port}`;
    const socksUrl = `socks5h://${authPrefix}${hostForCopy}:${ep.port}`;

    const protoIcon = ep.protocol === 'http' ? 'HTTP' : (ep.protocol === 'socks5' ? 'S5' : '混合');
    const dCls = !ep.enabled ? '' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn'));
    const activeNrForEp = item.active_node_id ? nodeById[item.active_node_id] : null;
    const activeFlag = activeNrForEp && activeNrForEp.health.country_flag ? `${activeNrForEp.health.country_flag} ` : '';
    const activeName = item.active_node_name ? `${activeFlag}${item.active_node_name}` : (item.all_down ? t('ports.allDown') : t('ports.noNodes'));
    const subParts = [
      protoLabel(ep.protocol),
      isLan ? t('ports.lan') : t('ports.local'),
      ep.auth?.enabled ? t('ports.authOn') : '',
      ep.enabled ? activeName : t('ports.disabled')
    ].filter(Boolean).join(' · ');

    return `
      <div class="group-row clickable ${item.all_down ? 'all-down' : ''}" data-focus-ep="${esc(ep.id)}" data-sort-id="${esc(ep.id)}">
        <div class="row-leading">
          ${canSortPorts ? `<span class="drag-handle" data-stop-prop="1" title="上下拖动调整端口顺序">${DRAG_HANDLE_SVG}</span>` : ''}
          <span class="row-icon ${item.all_down ? 'down' : ''}">${protoIcon}</span>
          <div class="row-main">
            <div class="row-title">
              <span class="mono">${esc(ep.listen)}:${ep.port}</span>
              <span>${esc(ep.name)}</span>
              ${ep.auth?.enabled ? `<span class="pill-badge ok">${esc(t('ports.authOn'))}</span>` : ''}
              ${item.all_down ? `<span class="pill-badge down">${esc(t('ports.allDown'))}</span>` : ''}
            </div>
            <div class="row-sub">
              <span class="dot ${dCls}"></span>
              <span>${esc(subParts)}</span>
            </div>
          </div>
        </div>
        <div class="row-trailing">
          ${ep.protocol !== 'socks5' ? `<button class="copy-pill" data-copy="${esc(httpUrl)}" title="复制 HTTP 代理地址">HTTP</button>` : ''}
          ${ep.protocol !== 'http' ? `<button class="copy-pill" data-copy="${esc(socksUrl)}" title="复制 SOCKS5 代理地址（防 DNS 泄露）">SOCKS5</button>` : ''}
          <button class="ghost-text" data-edit-ep="${esc(ep.id)}">${esc(t('action.edit'))}</button>
          <button class="ghost-text danger" data-del-ep="${esc(ep.id)}">${esc(t('action.delete'))}</button>
          <label class="switch ${ep.enabled ? 'is-on' : ''}" data-stop-prop="1" title="启用 / 停用该代理端口">
            <input type="checkbox" data-toggle-ep="${esc(ep.id)}" ${ep.enabled ? 'checked' : ''} />
            <span class="switch-track"></span>
          </label>
        </div>
      </div>`;
  }).join('');

  attachVerticalDragSort(portsListEl, '.group-row[data-sort-id]', async orderedIds => {
    try {
      await api('POST', '/api/endpoints/reorder', { endpoint_ids: orderedIds });
      toast('已更新代理端口顺序');
      await refresh();
    } catch (err) {
      toast(err.message);
      await refresh();
    }
  });

  drawFlowLines(false);
  requestAnimationFrame(() => drawFlowLines(false));
}

function drawFlowLines(force = false) {
  if (IS_POPOVER) return;
  const stage = document.getElementById('flowStage');
  const svg = document.getElementById('flowSvg');
  const hub = document.getElementById('flowHub');
  if (!stage || !svg || !hub || stage.offsetParent === null) return;

  const sRect = stage.getBoundingClientRect();
  if (sRect.width === 0 || sRect.height === 0) return;

  // Adjust flow animation speed smoothly based on real-time traffic throughput without restarting SVG motion.
  const st = (status && status.stats) || {};
  const liveBps = (st.down_bps || 0) + (st.up_bps || 0);
  let dashDur = '1.9s';
  let pktDur = 2.4;
  if (liveBps >= 1024 * 1024) {
    dashDur = '0.75s';
    pktDur = 1.15;
  } else if (liveBps >= 64 * 1024) {
    dashDur = '1.15s';
    pktDur = 1.65;
  } else if (liveBps > 0) {
    dashDur = '1.45s';
    pktDur = 2.0;
  }
  svg.style.setProperty('--flow-dur', dashDur);

  const running = !!(status && status.core && status.core.running);
  const hRect = hub.getBoundingClientRect();
  const hubL = { x: hRect.left - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };
  const hubR = { x: hRect.right - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };

  const epBoxes = Array.from(stage.querySelectorAll('.flow-ep-box'));
  const nodeRows = Array.from(stage.querySelectorAll('.flow-node-row'));

  // Build layout + state signature so 2s SSE stat ticks never reset SVG <animateMotion> particles.
  const sigParts = [
    Math.round(sRect.width), Math.round(sRect.height),
    Math.round(hubL.x), Math.round(hubL.y), Math.round(hubR.x),
    running ? 1 : 0,
    isDarkMode() ? 'd' : 'l',
    ...epBoxes.map(el => {
      const r = el.getBoundingClientRect();
      return `e:${el.dataset.focusEp}:${Math.round(r.top - sRect.top)}:${el.classList.contains('selected') ? 1 : 0}:${el.classList.contains('all-down') ? 1 : 0}`;
    }),
    ...nodeRows.map(el => {
      const r = el.getBoundingClientRect();
      return `n:${el.dataset.flowNode}:${Math.round(r.top - sRect.top)}:${el.dataset.flowState}`;
    })
  ];
  const sig = sigParts.join('|');
  if (!force && sig === lastFlowSig && svg.childNodes.length > 0) {
    return;
  }
  lastFlowSig = sig;

  const cs = getComputedStyle(document.documentElement);
  const cIdle = cs.getPropertyValue('--line-idle').trim() || '#d4d4d8';
  const cActive = cs.getPropertyValue('--line-active').trim() || '#18181b';
  const cDown = cs.getPropertyValue('--line-down').trim() || '#ef4444';
  const cOk = cs.getPropertyValue('--ok').trim() || '#16a34a';

  const els = [];
  const curveD = (x1, y1, x2, y2) => {
    const dx = Math.abs(x2 - x1) * 0.52;
    return `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${(x1 + dx).toFixed(1)} ${y1.toFixed(1)}, ${(x2 - dx).toFixed(1)} ${y2.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`;
  };
  const animatedPackets = (pathD, color, count, durSec) => {
    let out = '';
    for (let i = 0; i < count; i++) {
      const begin = (-(durSec / count) * i).toFixed(2);
      out += `
        <circle r="3.1" fill="${color}" opacity="0.92">
          <animateMotion dur="${durSec.toFixed(2)}s" begin="${begin}s" repeatCount="indefinite" path="${pathD}" />
        </circle>
        <circle r="6" fill="${color}" opacity="0.18">
          <animateMotion dur="${durSec.toFixed(2)}s" begin="${begin}s" repeatCount="indefinite" path="${pathD}" />
        </circle>`;
    }
    return out;
  };

  let hasLiveOut = false;
  nodeRows.forEach(el => {
    if (el.dataset.flowState === 'active') hasLiveOut = true;
  });

  epBoxes.forEach(el => {
    const r = el.getBoundingClientRect();
    const x1 = r.right - sRect.left;
    const y1 = r.top - sRect.top + r.height / 2;
    const selected = el.classList.contains('selected');
    const down = el.classList.contains('all-down');
    const d = curveD(x1, y1, hubL.x, hubL.y);
    if (selected && running && !down && hasLiveOut) {
      els.push(`<path d="${d}" fill="none" stroke="${cActive}" stroke-width="4" class="flow-line-glow" stroke-linecap="round"/>`);
      els.push(`<path d="${d}" fill="none" stroke="${cActive}" stroke-width="1.7" stroke-dasharray="5 4" class="flow-line-moving-in" stroke-linecap="round"/>`);
      els.push(animatedPackets(d, cActive, 1, pktDur * 0.92));
      els.push(`<circle cx="${x1.toFixed(1)}" cy="${y1.toFixed(1)}" r="2.6" fill="${cActive}"/>`);
      els.push(`<circle cx="${hubL.x.toFixed(1)}" cy="${hubL.y.toFixed(1)}" r="2.6" fill="${cActive}"/>`);
    } else if (down) {
      els.push(`<path d="${d}" fill="none" stroke="${cDown}" stroke-width="1.35" stroke-dasharray="3 4" stroke-linecap="round"/>`);
    } else if (selected) {
      els.push(`<path d="${d}" fill="none" stroke="${cActive}" stroke-width="1.5" stroke-dasharray="4 4" stroke-linecap="round"/>`);
    } else {
      els.push(`<path d="${d}" fill="none" stroke="${cIdle}" stroke-width="1.1" stroke-linecap="round"/>`);
    }
  });

  nodeRows.forEach(el => {
    const r = el.getBoundingClientRect();
    const x2 = r.left - sRect.left;
    const y2 = r.top - sRect.top + r.height / 2;
    const stState = el.dataset.flowState;
    const d = curveD(hubR.x, hubR.y, x2, y2);
    if (stState === 'active') {
      if (running) {
        els.push(`<path d="${d}" fill="none" stroke="${cOk}" stroke-width="5" class="flow-line-glow" stroke-linecap="round"/>`);
        els.push(`<path d="${d}" fill="none" stroke="${cOk}" stroke-width="2" stroke-dasharray="6 5" class="flow-line-moving-out" stroke-linecap="round"/>`);
        els.push(animatedPackets(d, cOk, 2, pktDur));
        els.push(`<circle cx="${hubR.x.toFixed(1)}" cy="${hubR.y.toFixed(1)}" r="2.8" fill="${cOk}"/>`);
        els.push(`<circle cx="${x2.toFixed(1)}" cy="${y2.toFixed(1)}" r="2.8" fill="${cOk}"/>`);
      } else {
        els.push(`<path d="${d}" fill="none" stroke="${cActive}" stroke-width="1.6" stroke-dasharray="4 4" stroke-linecap="round"/>`);
      }
    } else if (stState === 'down') {
      els.push(`<path d="${d}" fill="none" stroke="${cDown}" stroke-width="1.25" stroke-dasharray="3 4" stroke-linecap="round"/>`);
    } else {
      els.push(`<path d="${d}" fill="none" stroke="${cIdle}" stroke-width="1.1" stroke-dasharray="2.5 4" opacity="0.78" stroke-linecap="round"/>`);
    }
  });

  svg.setAttribute('viewBox', `0 0 ${sRect.width} ${sRect.height}`);
  svg.innerHTML = els.join('');
}

window.addEventListener('resize', () => requestAnimationFrame(() => drawFlowLines(true)));
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && !IS_POPOVER && activeTab === 'ports') {
    drawFlowLines(true);
  }
});
if (typeof ResizeObserver !== 'undefined') {
  const stageEl = document.getElementById('flowStage');
  if (stageEl) {
    new ResizeObserver(() => drawFlowLines(true)).observe(stageEl);
  }
}

function renderNodes() {
  const wrap = document.getElementById('nodesList');
  const list = status.nodes || [];
  const eps = status.endpoints || [];
  const prog = status.probe_progress || {};

  // Update batch progress bar & cancel button
  const progBar = document.getElementById('probeProgressBar');
  const cancelBtn = document.getElementById('nodesProbeCancelBtn');
  if (prog.active && prog.total > 0) {
    progBar.classList.remove('hidden');
    cancelBtn.classList.remove('hidden');
    const curNum = Math.min(prog.completed + 1, prog.total);
    document.getElementById('probeProgressText').textContent =
      `正在逐一测试：${prog.current_node || prog.current_node_id} · ${stepLabel(prog.current_step)}…`;
    document.getElementById('probeProgressCount').textContent = `${curNum} / ${prog.total}`;
    const pct = Math.round(((prog.completed + 0.35) / prog.total) * 100);
    document.getElementById('probeProgressFill').style.width = `${Math.min(pct, 96)}%`;
  } else {
    progBar.classList.add('hidden');
    cancelBtn.classList.add('hidden');
  }

  if (!list.length) {
    wrap.innerHTML = `<div class="empty">${esc(t('nodes.empty'))}</div>`;
    return;
  }

  wrap.innerHTML = list.map(nr => {
    const n = nr.node;
    const h = nr.health;
    const isDown = h.status === 'down';
    const realFailed = isDown || (h.latency_ms === 0 && !!h.last_error);
    const tcpFailed = h.tcp_ping_ms === 0 && !!h.tcp_ping_error;
    const spdFailed = h.speed_mbps === 0 && !!h.speed_error;

    const testingReal = activeNodeTests.has(`${n.id}:real`) || (prog.active && prog.current_node_id === n.id && prog.current_step === 'real');
    const testingTcp = activeNodeTests.has(`${n.id}:tcp`) || (prog.active && prog.current_node_id === n.id && prog.current_step === 'tcp');
    const testingSpd = activeNodeTests.has(`${n.id}:speed`) || (prog.active && prog.current_node_id === n.id && prog.current_step === 'speed');
    const testingAll = activeNodeTests.has(`${n.id}:all`);

    const realText = testingReal ? '测试中…' : (h.latency_ms > 0 ? `${h.latency_ms} ms` : (realFailed ? '故障' : '待测'));
    const tcpText = testingTcp ? '测试中…' : (h.tcp_ping_ms > 0 ? `${h.tcp_ping_ms} ms` : (tcpFailed ? '不通' : '待测'));
    const spdText = testingSpd ? '测速中…' : (h.speed_mbps > 0 ? fmtSpeed(h.speed_mbps) : (spdFailed ? '失败' : '待测'));

    const realCls = testingReal ? 'testing' : latencyTierClass(h.latency_ms, realFailed);
    const tcpCls = testingTcp ? 'testing' : latencyTierClass(h.tcp_ping_ms, tcpFailed);
    const spdCls = testingSpd ? 'testing' : speedTierClass(h.speed_mbps, spdFailed);

    const errNotes = [
      h.last_error,
      (!h.last_error || h.last_error !== h.tcp_ping_error) ? h.tcp_ping_error : '',
      h.speed_error && h.speed_error !== h.last_error ? `速度：${h.speed_error}` : ''
    ].filter(Boolean).join(' · ');

    const geoMeta = h.country_name
      ? `${h.country_name}${h.exit_ip ? ` (${h.exit_ip})` : ''}`
      : '';
    const subMeta = [
      geoMeta,
      `${n.server}:${n.port}`,
      n.sni && n.sni !== n.server ? `SNI:${n.sni}` : '',
      n.fingerprint ? `指纹:${n.fingerprint}` : '',
      n.insecure ? '跳过证书校验' : '',
      errNotes
    ].filter(Boolean).join(' · ');

    const boundPorts = eps
      .filter(e => (e.endpoint.node_ids || []).includes(n.id))
      .map(e => `<span class="pill-badge mono">:${e.endpoint.port}</span>`)
      .join('');

    const hasFlag = !!h.country_flag;
    const flagTip = hasFlag
      ? `${h.country_flag} ${h.country_name || h.country_code}${h.exit_ip ? ` · ${h.geo_source === 'server' ? '服务器 IP' : '出口 IP'} ${h.exit_ip}` : ''}`
      : '自动识别出口 IP 归属地国旗';

    return `
      <div class="group-row clickable">
        <div class="row-leading" data-edit-node="${esc(n.id)}">
          <span class="row-flag ${isDown ? 'down' : ''} ${hasFlag ? '' : 'is-unknown'}" title="${esc(flagTip)}">${hasFlag ? esc(h.country_flag) : '🌐'}</span>
          <div class="row-main">
            <div class="row-title">
              <span class="dot ${dotClass(h.status)}"></span>
              <span>${esc(n.name)}</span>
              ${boundPorts}
            </div>
            <div class="row-sub mono" title="${esc(subMeta)}">${esc(subMeta)}</div>
          </div>
        </div>
        <div class="row-trailing">
          <div class="latency-group mono">
            <button type="button" class="lat-pill clickable ${realCls}" data-probe-node="${esc(n.id)}" data-probe-mode="real" title="点击单独测试真实代理延迟${h.last_error ? '（上次错误：' + h.last_error + '）' : ''}">
              <span class="lat-k">真实</span>${esc(realText)}
            </button>
            <button type="button" class="lat-pill clickable ${tcpCls}" data-probe-node="${esc(n.id)}" data-probe-mode="tcp" title="点击单独测试直连 TCP Ping 延迟${h.tcp_ping_error ? '（上次错误：' + h.tcp_ping_error + '）' : ''}">
              <span class="lat-k">TCP</span>${esc(tcpText)}
            </button>
            <button type="button" class="lat-pill clickable ${spdCls}" data-probe-node="${esc(n.id)}" data-probe-mode="speed" title="点击单独测试真实下载速度${h.speed_error ? '（上次错误：' + h.speed_error + '）' : ''}">
              <span class="lat-k">速度</span>${esc(spdText)}
            </button>
          </div>
          <button type="button" class="ghost-text" data-probe-node="${esc(n.id)}" data-probe-mode="all" ${testingAll ? 'disabled' : ''} title="依次测试真实延迟、TCP Ping 与真实速度">${testingAll ? '全测中…' : esc(t('nodes.probeAll'))}</button>
          <button type="button" class="ghost-text" data-uri-node="${esc(n.id)}" title="复制 anytls:// 节点链接">${esc(t('nodes.copyUri'))}</button>
          <button type="button" class="ghost-text" data-edit-node="${esc(n.id)}">${esc(t('action.edit'))}</button>
          <button type="button" class="ghost-text danger" data-del-node="${esc(n.id)}">${esc(t('action.delete'))}</button>
        </div>
      </div>`;
  }).join('');
}

// ============================================================
// Statistics & Usage Heatmap View
// ============================================================
async function refreshStats(force = false) {
  if (IS_POPOVER) return;
  const now = Date.now();
  if (!force && (statsFetchPending || now - lastStatsFetchAt < 1800)) return;
  statsFetchPending = true;
  try {
    statsReport = await api('GET', '/api/stats');
    lastStatsFetchAt = Date.now();
    renderStats();
  } catch {}
  finally {
    statsFetchPending = false;
  }
}

const WEEKDAY_ZH = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'];

function renderStats() {
  if (!statsReport || IS_POPOVER) return;
  const r = statsReport;

  document.getElementById('statsLiveStrip').textContent = `↑ ${fmtRate(r.up_bps)} · ↓ ${fmtRate(r.down_bps)}`;
  document.getElementById('stTodayTotal').textContent = fmtBytes(r.today_total);
  document.getElementById('stTodaySplit').textContent = `↑ ${fmtBytes(r.today_upload)} · ↓ ${fmtBytes(r.today_download)}`;
  document.getElementById('st30dTotal').textContent = fmtBytes(r.last_30d_bytes);
  document.getElementById('st7dSub').textContent = `近 7 天 ${fmtBytes(r.last_7d_bytes)}`;
  document.getElementById('stAllTotal').textContent = fmtBytes(r.total_bytes);
  document.getElementById('stConnsSub').textContent = `累计 ${r.total_connections || 0} 连接 · 当前 ${r.active_connections || 0} 活跃`;
  document.getElementById('stActiveDays').textContent = `${r.active_days || 0} 天`;
  document.getElementById('stStreakMem').textContent = `连续 ${r.current_streak_days || 0} 天 · 内核内存 ${r.memory_bytes > 0 ? fmtBytes(r.memory_bytes) : '—'}`;

  // 26-week usage heatmap
  const peakEl = document.getElementById('stHeatmapPeak');
  peakEl.textContent = r.peak_day_bytes > 0 ? `峰值 ${r.peak_day_date} · ${fmtBytes(r.peak_day_bytes)}` : '暂无用量记录，经代理上网后自动生成热力图';

  const cells = Array.isArray(r.heatmap) ? r.heatmap : [];
  const totalCols = Math.ceil(cells.length / 7);
  const monthLabels = new Array(totalCols).fill('');
  let prevMonth = '';
  for (let col = 0; col < totalCols; col++) {
    const c = cells[col * 7];
    if (c && c.date) {
      const m = c.date.slice(0, 7);
      if (m !== prevMonth) {
        monthLabels[col] = `${Number(c.date.slice(5, 7))}月`;
        prevMonth = m;
      }
    }
  }
  document.getElementById('heatmapMonths').innerHTML = monthLabels.map(lbl => `<span>${esc(lbl)}</span>`).join('');

  const padEnd = totalCols * 7 - cells.length;
  const tilesHtml = cells.map((c, idx) =>
    `<div class="heatmap-tile lvl-${c.level || 0}" data-heat-idx="${idx}"></div>`
  ).join('') + Array.from({ length: padEnd }, () => `<div class="heatmap-tile is-empty-pad"></div>`).join('');
  document.getElementById('heatmapGrid').innerHTML = tilesHtml;

  // Live 2-minute speed sparkline SVG
  const live = Array.isArray(r.live) ? r.live : [];
  document.getElementById('stCurDown').textContent = fmtRate(r.down_bps);
  document.getElementById('stCurUp').textContent = fmtRate(r.up_bps);

  let maxBps = 1024;
  live.forEach(pt => {
    if (pt.down_bps > maxBps) maxBps = pt.down_bps;
    if (pt.up_bps > maxBps) maxBps = pt.up_bps;
  });
  document.getElementById('stSpeedPeak').textContent = live.some(pt => pt.down_bps > 0 || pt.up_bps > 0)
    ? `峰值 ${fmtRate(maxBps)}`
    : '等待流量';

  const svg = document.getElementById('liveSparkSvg');
  const W = 420, H = 118, padT = 10, padB = 8;
  const plotH = H - padT - padB;
  const pts = live.length >= 2 ? live : [{ down_bps: 0, up_bps: 0 }, { down_bps: r.down_bps || 0, up_bps: r.up_bps || 0 }];
  const stepX = W / Math.max(pts.length - 1, 1);

  const downCoords = pts.map((p, i) => [i * stepX, padT + plotH * (1 - (p.down_bps || 0) / maxBps)]);
  const upCoords = pts.map((p, i) => [i * stepX, padT + plotH * (1 - (p.up_bps || 0) / maxBps)]);
  const toLine = arr => arr.map(([x, y], i) => `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`).join(' ');
  const downLine = toLine(downCoords);
  const upLine = toLine(upCoords);
  const downArea = `${downLine} L${W},${H - padB} L0,${H - padB} Z`;

  svg.innerHTML = `
    <defs>
      <linearGradient id="hsSparkDownGrad" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="var(--spark-down)" stop-opacity="0.24"/>
        <stop offset="100%" stop-color="var(--spark-down)" stop-opacity="0.01"/>
      </linearGradient>
    </defs>
    <line x1="0" y1="${(padT + plotH * 0.5).toFixed(1)}" x2="${W}" y2="${(padT + plotH * 0.5).toFixed(1)}" stroke="var(--divider)" stroke-dasharray="3 3" stroke-width="1"/>
    <path d="${downArea}" fill="url(#hsSparkDownGrad)"/>
    <path d="${downLine}" fill="none" stroke="var(--spark-down)" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round"/>
    <path d="${upLine}" fill="none" stroke="var(--spark-up)" stroke-width="1.35" stroke-dasharray="4 3" stroke-linejoin="round" stroke-linecap="round"/>`;

  // 24-hour distribution bars
  const hourly = Array.isArray(r.hourly) ? r.hourly : [];
  let maxHour = 0;
  hourly.forEach(h => { if (h.total_bytes > maxHour) maxHour = h.total_bytes; });
  document.getElementById('stHourlyPeak').textContent = maxHour > 0 ? `单小时峰值 ${fmtBytes(maxHour)}` : '近 24 小时无流量';
  document.getElementById('hourlyBars').innerHTML = hourly.map((h, idx) => {
    const pct = maxHour > 0 ? Math.max(h.total_bytes > 0 ? 8 : 3, Math.round((h.total_bytes / maxHour) * 100)) : 3;
    const showLbl = idx % 6 === 0 || idx === hourly.length - 1;
    const tip = `${h.label}：${fmtBytes(h.total_bytes)}（↑ ${fmtBytes(h.upload_bytes)} / ↓ ${fmtBytes(h.download_bytes)}）`;
    return `
      <div class="hour-col" title="${esc(tip)}">
        <div class="hour-bar ${h.total_bytes > 0 ? '' : 'is-zero'}" style="height:${pct}%"></div>
        <span class="hour-lbl mono">${showLbl ? esc(h.label.slice(0, 2)) : ''}</span>
      </div>`;
  }).join('');

  // Proxy vs Direct split
  const proxyB = r.proxy_bytes || 0;
  const directB = r.direct_bytes || 0;
  const splitTot = proxyB + directB;
  if (splitTot > 0) {
    const pPct = Math.round((proxyB / splitTot) * 100);
    document.getElementById('stProxyRatioText').textContent = `代理 ${pPct}%（${fmtBytes(proxyB)}） · 直连 ${100 - pPct}%（${fmtBytes(directB)}）`;
    document.getElementById('stProxyRatioBar').style.width = `${pPct}%`;
  } else {
    document.getElementById('stProxyRatioText').textContent = '暂无分流流量';
    document.getElementById('stProxyRatioBar').style.width = '0%';
  }

  // Node usage ranking (prefixed with country flags)
  const flagByNodeId = {};
  ((status && status.nodes) || []).forEach(nr => {
    if (nr.health && nr.health.country_flag) {
      flagByNodeId[nr.node.id] = nr.health.country_flag;
    }
  });
  const nodeList = Array.isArray(r.nodes) ? r.nodes : [];
  const nodeMax = nodeList.length ? Math.max(nodeList[0].total_bytes, 1) : 1;
  document.getElementById('statsNodeRank').innerHTML = nodeList.length
    ? nodeList.slice(0, 8).map(n => {
        const pct = Math.max(3, Math.round((n.total_bytes / nodeMax) * 100));
        const fl = flagByNodeId[n.node_id] ? `${flagByNodeId[n.node_id]} ` : '';
        return `
          <div class="rank-item">
            <div class="rank-top">
              <span class="rank-name">${esc(fl + (n.node_name || n.node_id))}</span>
              <span class="rank-val mono">${esc(fmtBytes(n.total_bytes))} · ${n.connections} 次</span>
            </div>
            <div class="rank-track"><div class="rank-fill" style="width:${pct}%"></div></div>
          </div>`;
      }).join('')
    : `<div class="empty" style="padding:18px;">暂无节点代理用量记录</div>`;

  // Endpoint usage ranking
  const epList = Array.isArray(r.endpoints) ? r.endpoints : [];
  const epMax = epList.length ? Math.max(epList[0].total_bytes, 1) : 1;
  document.getElementById('statsEpRank').innerHTML = epList.length
    ? epList.slice(0, 8).map(e => {
        const pct = Math.max(3, Math.round((e.total_bytes / epMax) * 100));
        return `
          <div class="rank-item">
            <div class="rank-top">
              <span class="rank-name">${esc(e.endpoint_name || e.endpoint_id)}</span>
              <span class="rank-val mono">${esc(fmtBytes(e.total_bytes))} · ${e.connections} 次</span>
            </div>
            <div class="rank-track"><div class="rank-fill" style="width:${pct}%"></div></div>
          </div>`;
      }).join('')
    : `<div class="empty" style="padding:18px;">暂无代理端口用量记录</div>`;
}

// Heatmap floating tooltip
const heatTooltip = document.getElementById('heatTooltip');
const heatmapGridEl = document.getElementById('heatmapGrid');
if (heatmapGridEl && heatTooltip) {
  heatmapGridEl.addEventListener('mousemove', e => {
    const tile = e.target.closest('.heatmap-tile[data-heat-idx]');
    if (!tile || !statsReport || !statsReport.heatmap) {
      heatTooltip.classList.add('hidden');
      return;
    }
    const c = statsReport.heatmap[Number(tile.dataset.heatIdx)];
    if (!c) {
      heatTooltip.classList.add('hidden');
      return;
    }
    const wd = WEEKDAY_ZH[c.weekday] || '';
    heatTooltip.innerHTML = `
      <div class="mono" style="font-weight:600;">${esc(c.date)} · ${wd}</div>
      <div class="mono">总用量：${esc(fmtBytes(c.total_bytes))}（${c.connections || 0} 次连接）</div>
      <div class="mono" style="opacity:0.82;">↑ ${esc(fmtBytes(c.upload_bytes))} · ↓ ${esc(fmtBytes(c.download_bytes))}</div>`;
    heatTooltip.classList.remove('hidden');
    const pad = 14;
    const tw = heatTooltip.offsetWidth || 190;
    const th = heatTooltip.offsetHeight || 58;
    let left = e.clientX + pad;
    let top = e.clientY - th - 10;
    if (left + tw > window.innerWidth - 10) left = e.clientX - tw - pad;
    if (top < 8) top = e.clientY + pad;
    heatTooltip.style.left = `${Math.max(8, left)}px`;
    heatTooltip.style.top = `${Math.max(8, top)}px`;
  });
  heatmapGridEl.addEventListener('mouseleave', () => {
    heatTooltip.classList.add('hidden');
  });
}

function updateRuleCounts() {
  document.getElementById('wlCount').textContent = countNonEmptyLines(document.getElementById('whitelistArea').value);
  document.getElementById('blCount').textContent = countNonEmptyLines(document.getElementById('blacklistArea').value);
  document.getElementById('blkCount').textContent = countNonEmptyLines(document.getElementById('blockArea').value);
}

function renderRouting() {
  const rt = status.routing;
  document.querySelectorAll('#routeModeSeg .seg-btn').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.mode === rt.mode);
  });
  document.getElementById('routeModeSub').textContent = t('routing.sub.' + rt.mode);
  setSwitch(document.getElementById('bypassPrivateChk'), !!rt.bypass_private);

  const blAct = rt.blacklist_action || 'proxy';
  document.getElementById('blacklistActionSel').value = blAct;
  document.querySelectorAll('#blacklistActionSeg .seg-btn').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.bl === blAct);
  });
  document.getElementById('blacklistActionWrap').classList.toggle('hidden', rt.mode !== 'blacklist');

  document.getElementById('whitelistArea').value = (rt.whitelist || []).join('\n');
  document.getElementById('blacklistArea').value = (rt.blacklist || []).join('\n');
  document.getElementById('blockArea').value = (rt.block || []).join('\n');
  updateRuleCounts();

  const loaded = status.core.loaded_rule_sets || [];
  document.getElementById('ruleSetsSummary').textContent = loaded.length ? `已加载 ${loaded.length} 套规则` : '未加载规则集';
}

function renderSystem() {
  const uc = status.update_config;
  const us = status.update_state;
  const hc = status.health_config;
  const ac = status.alert_config;

  document.getElementById('sysCoreVer').textContent = status.core.version || us.core_version || '—';
  setSwitch(document.getElementById('coreAutoChk'), !!uc.core_auto_update);
  document.getElementById('coreIntervalNum').value = uc.core_interval_hours || 24;
  const coreTimeText = fmtDateTime(us.core_updated_at || us.core_checked_at);
  const coreIsBundled = (status.core.binary_source || us.core_source) === 'bundled';
  document.getElementById('coreMetaLine').textContent = us.core_error || (
    coreTimeText !== '—' ? `最近检查：${coreTimeText}` : (
      coreIsBundled ? '内置内核 · 接入节点后自动更新' : '—'
    )
  );

  document.getElementById('sysRulesCount').textContent = `${(us.rules_installed || []).length} / 3 套`;
  setSwitch(document.getElementById('rulesAutoChk'), !!uc.rules_auto_update);
  document.getElementById('rulesIntervalNum').value = uc.rules_interval_hours || 24;
  const rulesTimeText = fmtDateTime(us.rules_updated_at || us.rules_checked_at);
  document.getElementById('rulesMetaLine').textContent = us.rules_error || (
    rulesTimeText !== '—' ? `最近检查：${rulesTimeText}` : (
      (us.rules_installed || []).length >= 3 ? '内置规则 · 接入节点后自动更新' : '—'
    )
  );

  document.getElementById('hInterval').value = hc.interval_sec;
  document.getElementById('hTimeout').value = hc.timeout_ms;
  document.getElementById('hFailThr').value = hc.fail_threshold;
  document.getElementById('hRecThr').value = hc.recover_threshold;
  document.getElementById('hProbeUrl').value = hc.probe_url;
  setSwitch(document.getElementById('hAutoRecover'), !!hc.auto_recover);

  setSwitch(document.getElementById('aDesktopChk'), !!ac.desktop_notify);
  setSwitch(document.getElementById('aCriticalChk'), !!ac.critical_popup);
  document.getElementById('aWebhook').value = ac.webhook_url || '';
  document.getElementById('uMirror').value = uc.github_mirror || '';

  const dns = status.dns || {};
  document.getElementById('dnsDirect').value = dns.direct_dns || 'local';
  document.getElementById('dnsStrategy').value = dns.strategy ?? 'prefer_ipv4';
  document.getElementById('dnsCacheCapNum').value = dns.cache_capacity || 8192;
  setSwitch(document.getElementById('dnsAutoFailoverChk'), dns.auto_failover !== false);
  setSwitch(document.getElementById('dnsOptimisticChk'), dns.optimistic_cache !== false);
  setSwitch(document.getElementById('dnsHijackChk'), !!dns.hijack_dns);
  setSwitch(document.getElementById('dnsResolveIPChk'), !!dns.resolve_for_ip_rules);
  document.getElementById('sysPlatform').textContent = `v${status.version} · ${status.os}/${status.arch} · ${buildModeLabel(status.build_mode)}`;
}

function renderAppUpdateCard() {
  if (!status) return;
  const us = status.update_state || {};
  const badge = document.getElementById('appUpdateBadge');
  const meta = document.getElementById('appUpdateMetaLine');
  const upgradeBtn = document.getElementById('upgradeAppBtn');
  if (!badge || !meta || !upgradeBtn) return;

  const curVer = status.version || us.app_version || '—';
  const archNote = status.os === 'darwin' && status.arch === 'arm64' ? '纯原生 M 系列 arm64' : `${status.os}/${status.arch}`;

  if (us.app_updating) {
    badge.textContent = '正在升级…';
    badge.className = 'pill-badge warn';
  } else if (us.app_has_update && us.app_latest) {
    badge.textContent = `发现新版 v${us.app_latest}`;
    badge.className = 'pill-badge warn';
    upgradeBtn.textContent = `一键升级至 v${us.app_latest}`;
  } else {
    badge.textContent = `当前 v${curVer}`;
    badge.className = 'pill-badge ok';
    upgradeBtn.textContent = '一键升级';
  }

  if (us.app_error) {
    meta.textContent = `检查/升级异常：${us.app_error}`;
  } else if (us.app_has_update && us.app_latest) {
    meta.textContent = `当前 v${curVer}（${archNote}）→ 最新 v${us.app_latest}；点击一键升级将经 SHA-256 校验后原地替换并自动重启，配置全保留`;
  } else {
    const chkTime = fmtDateTime(us.app_updated_at || us.app_checked_at);
    meta.textContent = chkTime !== '—'
      ? `已是最新版（${archNote}）· 最近检查：${chkTime}`
      : `当前 v${curVer}（${archNote}）· 支持经代理通道一键下载、SHA-256 校验并原地重启升级`;
  }
}

const DEFAULT_REMOTE_DNS_PRESETS = [
  'https://1.1.1.1/dns-query',
  'https://8.8.8.8/dns-query',
  'https://9.9.9.9/dns-query',
  'https://94.140.14.14/dns-query'
];

function guessDNSProviderName(addr) {
  const low = String(addr || '').toLowerCase();
  if (low.includes('1.1.1.1') || low.includes('1.0.0.1') || low.includes('cloudflare')) return 'Cloudflare';
  if (low.includes('8.8.8.8') || low.includes('8.8.4.4') || low.includes('dns.google')) return 'Google';
  if (low.includes('9.9.9.9') || low.includes('149.112.112.112') || low.includes('quad9')) return 'Quad9';
  if (low.includes('94.140.14.14') || low.includes('94.140.15.15') || low.includes('adguard')) return 'AdGuard';
  if (low.includes('208.67.222.222') || low.includes('opendns')) return 'OpenDNS';
  if (low.includes('nextdns')) return 'NextDNS';
  return '自定义 DNS';
}

function renderDNSProviders() {
  const wrap = document.getElementById('dnsProvidersList');
  if (!wrap || !status) return;
  const dns = status.dns || {};
  const activeAddr = dns.remote_dns || DEFAULT_REMOTE_DNS_PRESETS[0];
  let rows = Array.isArray(status.dns_status) && status.dns_status.length ? status.dns_status : null;
  if (!rows) {
    const list = (Array.isArray(dns.remote_dns_list) && dns.remote_dns_list.length) ? dns.remote_dns_list : [activeAddr];
    rows = list.map(addr => ({
      address: addr,
      provider: guessDNSProviderName(addr),
      active: addr === activeAddr,
      status: 'unknown',
      latency_ms: 0
    }));
  }

  wrap.innerHTML = rows.map(srv => {
    const isActive = !!srv.active || srv.address === activeAddr;
    const isDown = srv.status === 'down';
    const isHealthy = srv.status === 'healthy';
    const dCls = isDown ? 'down' : (isHealthy ? 'ok' : '');
    let latCls = '';
    let latText = '待测速';
    if (isHealthy && srv.latency_ms > 0) {
      latText = `${srv.latency_ms} ms`;
      latCls = latencyTierClass(srv.latency_ms, false);
    } else if (isDown) {
      latText = srv.last_error ? `异常 · ${srv.last_error}` : '探测失败';
      latCls = 'down';
    }
    const canRemove = rows.length > 1;
    return `
      <div class="dns-row ${isActive ? 'is-active' : ''}">
        <div class="dns-row-main">
          <span class="dot ${dCls}"></span>
          <span class="dns-vendor">${esc(srv.provider || guessDNSProviderName(srv.address))}</span>
          <span class="dns-url mono" title="${esc(srv.address)}">${esc(srv.address)}</span>
          ${isActive ? '<span class="pill-badge ok">当前生效</span>' : ''}
        </div>
        <div class="dns-row-right">
          <span class="lat-pill mono ${latCls}" title="经代理出口真实 DNS 解析耗时">${esc(latText)}</span>
          ${isActive ? '' : `<button type="button" class="ghost-text" data-dns-select="${esc(srv.address)}">设为主用</button>`}
          ${canRemove ? `<button type="button" class="ghost-text danger" data-dns-remove="${esc(srv.address)}">移除</button>` : ''}
        </div>
      </div>`;
  }).join('');
}

function renderNotifyPermission(info) {
  if (!info) return;
  const badge = document.getElementById('notifyPermBadge');
  const msg = document.getElementById('notifyPermMsg');
  const btn = document.getElementById('requestNotifyPermBtn');
  if (!badge || !msg || !btn) return;

  const st = info.status || 'unsupported';
  if (st === 'authorized') {
    badge.textContent = '已授权';
    badge.className = 'pill-badge ok';
    btn.textContent = '刷新状态';
    btn.disabled = false;
  } else if (st === 'system_native') {
    badge.textContent = '系统原生就绪';
    badge.className = 'pill-badge ok';
    btn.textContent = '刷新状态';
    btn.disabled = false;
  } else if (st === 'not_determined') {
    badge.textContent = '待授权';
    badge.className = 'pill-badge warn';
    btn.textContent = '请求通知权限';
    btn.disabled = false;
  } else if (st === 'denied') {
    badge.textContent = '已关闭';
    badge.className = 'pill-badge down';
    btn.textContent = '打开系统通知设置';
    btn.disabled = false;
  } else {
    badge.textContent = '无头模式';
    badge.className = 'pill-badge';
    btn.textContent = '刷新状态';
    btn.disabled = false;
  }
  btn.dataset.permStatus = st;
  msg.textContent = info.message || '系统通知状态未知';
}

async function refreshNotifyPermission() {
  try {
    const info = await api('GET', '/api/alerts/permission');
    renderNotifyPermission(info);
  } catch {}
}

async function refreshDaemonStatus() {
  try {
    const info = await api('GET', '/api/daemon/status');
    const badge = document.getElementById('daemonBadge');
    const detail = document.getElementById('daemonDetailLine');
    const meta = document.getElementById('daemonMetaLine');
    const warnRow = document.getElementById('daemonWarnRow');
    const warn = document.getElementById('daemonWarnLine');

    detail.textContent = info.detail || (info.installed ? '开机自启已配置' : '未开启开机自动启动');

    if (info.installed) {
      if (info.scope === 'both') {
        badge.textContent = '系统+托盘已就绪';
      } else if (info.scope === 'system') {
        badge.textContent = info.reboot_ready ? '系统开机自启已就绪' : '系统服务已安装';
      } else {
        badge.textContent = info.reboot_ready ? '登录自启已就绪' : '已安装';
      }
      badge.className = 'pill-badge ' + (info.reboot_ready ? 'ok' : '');
      const files = [];
      if (info.system_installed && info.system_file) files.push(`系统服务：${info.system_file}`);
      if (info.user_installed && info.user_file) files.push(`登录托盘：${info.user_file}`);
      meta.textContent = files.join(' · ') || info.service_file || '—';
    } else {
      badge.textContent = '未开启';
      badge.className = 'pill-badge';
      meta.textContent = info.service_file ? `配置路径：${info.service_file}` : '—';
    }

    if (info.warning) {
      warn.textContent = info.warning;
      warnRow.classList.remove('hidden');
    } else {
      warn.textContent = '';
      warnRow.classList.add('hidden');
    }
  } catch {}
}

function renderEvents() {
  const el = document.getElementById('eventsList');
  const evs = status.recent_events || [];
  if (!evs.length) {
    el.innerHTML = `<div class="empty">暂无运行事件</div>`;
    return;
  }
  el.innerHTML = evs.slice(0, 30).map(ev => {
    const dc = ev.severity === 'critical' ? 'down' : (ev.severity === 'warning' ? 'warn' : 'ok');
    return `<div class="event-row">
      <span class="dot ${dc}"></span>
      <span class="mono muted">${esc(fmtTime(ev.timestamp))}</span>
      <span>${esc(ev.message || ev.title)}</span>
    </div>`;
  }).join('');
}

async function refresh() {
  status = await api('GET', '/api/status');
  renderAll();
}

function openModal(title, html) {
  document.getElementById('modalTitle').textContent = title;
  document.getElementById('modalBody').innerHTML = html;
  document.getElementById('modalBackdrop').classList.remove('hidden');
}
function closeModal() {
  document.getElementById('modalBackdrop').classList.add('hidden');
}

async function copyText(str) {
  try {
    await navigator.clipboard.writeText(str);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = str;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
  }
  toast(t('msg.copied'));
}

function showEndpointModal(ep) {
  const isEdit = !!ep;
  const data = ep || {
    name: '',
    protocol: 'mixed',
    listen: '127.0.0.1',
    port: 23334,
    auth: { enabled: false, username: '', password: '' },
    node_ids: [],
    enabled: true
  };
  const nodes = status.nodes || [];
  const nodeById = {};
  nodes.forEach(nr => { nodeById[nr.node.id] = nr; });

  // Order nodes: currently bound nodes in exact priority order first, followed by unbound nodes.
  const boundSet = new Set(data.node_ids || []);
  const orderedNodes = [];
  (data.node_ids || []).forEach(id => {
    if (nodeById[id]) orderedNodes.push(nodeById[id]);
  });
  nodes.forEach(nr => {
    if (!boundSet.has(nr.node.id)) orderedNodes.push(nr);
  });

  const nodeSortableRows = orderedNodes.map(nr => {
    const chk = boundSet.has(nr.node.id);
    const ms = nr.health.latency_ms || 0;
    const latText = ms > 0 ? `${ms}ms` : '';
    return `
      <div class="sortable-item ${chk ? '' : 'is-unchecked'}" data-sort-id="${esc(nr.node.id)}">
        <div class="sortable-item-left">
          <span class="drag-handle" title="上下拖动调整节点优先级">${DRAG_HANDLE_SVG}</span>
          <span class="rank-badge mono" data-rank-badge>—</span>
          ${nodeFlagHtml(nr.health, 'sm')}
          <div class="sortable-item-meta">
            <span class="sortable-item-name">${esc(nr.node.name)}</span>
            <span class="sortable-item-sub mono">${esc(latText || `${nr.node.server}:${nr.node.port}`)}</span>
          </div>
        </div>
        <div class="sortable-item-right">
          <div class="order-btns">
            <button type="button" class="order-mini-btn" data-move-item="up" title="上移">↑</button>
            <button type="button" class="order-mini-btn" data-move-item="down" title="下移">↓</button>
          </div>
          <label class="switch ${chk ? 'is-on' : ''}">
            <input type="checkbox" name="node_ids" value="${esc(nr.node.id)}" ${chk ? 'checked' : ''} />
            <span class="switch-track"></span>
          </label>
        </div>
      </div>`;
  }).join('');

  const allEps = status.endpoints || [];
  const origEpOrder = allEps.map(x => x.endpoint.id);
  const showPortsOrder = isEdit && allEps.length > 1;
  const portSortableRows = showPortsOrder ? allEps.map(item => {
    const itemEp = item.endpoint;
    const isCur = itemEp.id === ep.id;
    return `
      <div class="sortable-item ${isCur ? 'is-current-ep' : ''}" data-sort-id="${esc(itemEp.id)}">
        <div class="sortable-item-left">
          <span class="drag-handle" title="上下拖动调整代理端口顺序">${DRAG_HANDLE_SVG}</span>
          <span class="rank-badge mono ${isCur ? 'is-primary' : ''}" data-port-rank>—</span>
          <div class="sortable-item-meta">
            <span class="sortable-item-name">${esc(itemEp.name)}</span>
            <span class="sortable-item-sub mono">${esc(itemEp.listen)}:${itemEp.port}</span>
            ${isCur ? '<span class="pill-badge ok">当前编辑</span>' : ''}
          </div>
        </div>
        <div class="sortable-item-right">
          <div class="order-btns">
            <button type="button" class="order-mini-btn" data-move-item="up" title="上移端口">↑</button>
            <button type="button" class="order-mini-btn" data-move-item="down" title="下移端口">↓</button>
          </div>
        </div>
      </div>`;
  }).join('') : '';

  openModal(isEdit ? t('modal.editPort') : t('modal.addPort'), `
    <form id="epForm" class="stack-sm">
      <div class="form-grid">
        <label><span>${esc(t('form.name'))}</span><input type="text" name="name" value="${esc(data.name)}" placeholder="例如：局域网共享" required /></label>
        <label><span>${esc(t('form.protocol'))}</span>
          <select name="protocol">
            <option value="mixed" ${data.protocol === 'mixed' ? 'selected' : ''}>混合端口（HTTP + SOCKS5）</option>
            <option value="http" ${data.protocol === 'http' ? 'selected' : ''}>仅 HTTP</option>
            <option value="socks5" ${data.protocol === 'socks5' ? 'selected' : ''}>仅 SOCKS5</option>
          </select>
        </label>
        <label><span>${esc(t('form.listen'))}</span>
          <input type="text" name="listen" class="mono" value="${esc(data.listen)}" list="listenPresets" required />
          <datalist id="listenPresets"><option value="127.0.0.1"><option value="0.0.0.0"><option value="::"></datalist>
        </label>
        <label><span>${esc(t('form.port'))}</span><input type="number" name="port" min="1" max="65535" class="mono" value="${data.port}" required /></label>
      </div>
      <div class="switch-row">
        <span>${esc(t('form.enabled'))}</span>
        <label class="switch ${data.enabled ? 'is-on' : ''}"><input type="checkbox" name="enabled" ${data.enabled ? 'checked' : ''} /><span class="switch-track"></span></label>
      </div>
      <div class="switch-row">
        <span>${esc(t('form.authEnable'))}</span>
        <label class="switch ${data.auth?.enabled ? 'is-on' : ''}"><input type="checkbox" name="auth_enabled" id="epAuthChk" ${data.auth?.enabled ? 'checked' : ''} /><span class="switch-track"></span></label>
      </div>
      <div class="form-grid ${data.auth?.enabled ? '' : 'hidden'}" id="epAuthFields">
        <label><span>${esc(t('form.username'))}</span><input type="text" name="auth_user" value="${esc(data.auth?.username || '')}" /></label>
        <label><span>${esc(isEdit ? t('form.passwordKeep') : t('form.password'))}</span><input type="password" name="auth_pass" value="" /></label>
      </div>
      ${nodes.length ? `
      <div class="field">
        <div class="modal-section-head">
          <span>${esc(t('form.bindNodes'))}</span>
          <span class="modal-section-tip">上下拖动 ⋮⋮ 调整节点优先级</span>
        </div>
        <div class="sortable-list" id="epNodesSortable">${nodeSortableRows}</div>
      </div>` : ''}
      ${showPortsOrder ? `
      <div class="field">
        <div class="modal-section-head">
          <span>代理端口顺序</span>
          <span class="modal-section-tip">上下拖动 ⋮⋮ 调整端口展示顺序</span>
        </div>
        <div class="sortable-list" id="epPortsSortable">${portSortableRows}</div>
      </div>` : ''}
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">${esc(t('action.cancel'))}</button>
        <button type="submit" class="btn sm primary">${esc(t('action.save'))}</button>
      </div>
    </form>`);

  document.getElementById('epAuthChk').addEventListener('change', e => {
    document.getElementById('epAuthFields').classList.toggle('hidden', !e.target.checked);
  });

  // Wire node priority drag-sort + live rank badge updates
  const nodesSortEl = document.getElementById('epNodesSortable');
  const syncNodeBadges = () => {
    if (!nodesSortEl) return;
    let rank = 0;
    const rows = Array.from(nodesSortEl.querySelectorAll('.sortable-item'));
    rows.forEach((row, idx) => {
      const inp = row.querySelector('input[name="node_ids"]');
      const checked = !!(inp && inp.checked);
      row.classList.toggle('is-unchecked', !checked);
      const badge = row.querySelector('[data-rank-badge]');
      if (badge) {
        if (checked) {
          rank++;
          badge.textContent = rank === 1 ? '#1 主' : `#${rank}`;
          badge.classList.toggle('is-primary', rank === 1);
        } else {
          badge.textContent = '未选';
          badge.classList.remove('is-primary');
        }
      }
      const upBtn = row.querySelector('[data-move-item="up"]');
      const dnBtn = row.querySelector('[data-move-item="down"]');
      if (upBtn) upBtn.disabled = idx === 0;
      if (dnBtn) dnBtn.disabled = idx === rows.length - 1;
    });
  };
  if (nodesSortEl) {
    syncNodeBadges();
    attachVerticalDragSort(nodesSortEl, '.sortable-item', syncNodeBadges);
    nodesSortEl.addEventListener('change', syncNodeBadges);
    nodesSortEl.addEventListener('click', e => {
      const mv = e.target.closest('[data-move-item]');
      if (!mv) return;
      const item = mv.closest('.sortable-item');
      if (!item) return;
      if (mv.dataset.moveItem === 'up' && item.previousElementSibling) {
        item.previousElementSibling.before(item);
      } else if (mv.dataset.moveItem === 'down' && item.nextElementSibling) {
        item.nextElementSibling.after(item);
      }
      syncNodeBadges();
    });
  }

  // Wire endpoint order drag-sort inside edit modal
  const portsSortEl = document.getElementById('epPortsSortable');
  const syncPortBadges = () => {
    if (!portsSortEl) return;
    const rows = Array.from(portsSortEl.querySelectorAll('.sortable-item'));
    rows.forEach((row, idx) => {
      const badge = row.querySelector('[data-port-rank]');
      if (badge) badge.textContent = `#${idx + 1}`;
      const upBtn = row.querySelector('[data-move-item="up"]');
      const dnBtn = row.querySelector('[data-move-item="down"]');
      if (upBtn) upBtn.disabled = idx === 0;
      if (dnBtn) dnBtn.disabled = idx === rows.length - 1;
    });
  };
  if (portsSortEl) {
    syncPortBadges();
    attachVerticalDragSort(portsSortEl, '.sortable-item', syncPortBadges);
    portsSortEl.addEventListener('click', e => {
      const mv = e.target.closest('[data-move-item]');
      if (!mv) return;
      const item = mv.closest('.sortable-item');
      if (!item) return;
      if (mv.dataset.moveItem === 'up' && item.previousElementSibling) {
        item.previousElementSibling.before(item);
      } else if (mv.dataset.moveItem === 'down' && item.nextElementSibling) {
        item.nextElementSibling.after(item);
      }
      syncPortBadges();
    });
  }

  document.getElementById('epForm').addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.target);

    // Read node_ids in exact visual drag-sorted DOM order!
    const ordered = [];
    if (nodesSortEl) {
      nodesSortEl.querySelectorAll('.sortable-item').forEach(row => {
        const inp = row.querySelector('input[name="node_ids"]');
        if (inp && inp.checked) ordered.push(inp.value);
      });
    }

    const payload = {
      name: fd.get('name').trim(),
      protocol: fd.get('protocol'),
      listen: fd.get('listen').trim(),
      port: Number(fd.get('port')),
      enabled: fd.get('enabled') === 'on',
      auth: {
        enabled: fd.get('auth_enabled') === 'on',
        username: (fd.get('auth_user') || '').trim(),
        password: fd.get('auth_pass') || ''
      },
      node_ids: ordered
    };
    try {
      if (isEdit) {
        await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, payload);
        if (portsSortEl) {
          const nextEpOrder = Array.from(portsSortEl.querySelectorAll('.sortable-item')).map(el => el.dataset.sortId);
          if (nextEpOrder.length === origEpOrder.length && nextEpOrder.some((id, i) => id !== origEpOrder[i])) {
            await api('POST', '/api/endpoints/reorder', { endpoint_ids: nextEpOrder });
          }
        }
      } else {
        await api('POST', '/api/endpoints', payload);
      }
      closeModal();
      toast(t('msg.saved'));
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  });
}

function showNodeModal(node) {
  const isEdit = !!node;
  const data = node || {
    name: '',
    server: '',
    port: 443,
    password: '',
    sni: '',
    insecure: false,
    alpn: [],
    fingerprint: '',
    enabled: true
  };
  const eps = status.endpoints || [];

  openModal(isEdit ? t('modal.editNode') : t('modal.addNode'), `
    <form id="nodeForm" class="stack-sm">
      <div class="form-grid">
        <label><span>${esc(t('form.name'))}</span><input type="text" name="name" value="${esc(data.name)}" placeholder="例如：香港-01" /></label>
        <label><span>${esc(t('form.server'))}</span><input type="text" name="server" class="mono" value="${esc(data.server)}" required /></label>
        <label><span>${esc(t('form.port'))}</span><input type="number" name="port" min="1" max="65535" class="mono" value="${data.port}" required /></label>
        <label><span>${esc(isEdit ? t('form.passwordKeep') : t('form.password'))}</span><input type="password" name="password" ${isEdit ? '' : 'required'} /></label>
        <label><span>${esc(t('form.sni'))}</span><input type="text" name="sni" class="mono" value="${esc(data.sni || '')}" /></label>
        <label><span>${esc(t('form.fp'))}</span><input type="text" name="fingerprint" class="mono" value="${esc(data.fingerprint || '')}" placeholder="chrome" /></label>
      </div>
      <label class="field"><span>${esc(t('form.alpn'))}</span><input type="text" name="alpn" class="mono" value="${esc((data.alpn || []).join(','))}" placeholder="h2,http/1.1" /></label>
      <div class="switch-row">
        <span>${esc(t('form.insecure'))}</span>
        <label class="switch ${data.insecure ? 'is-on' : ''}"><input type="checkbox" name="insecure" ${data.insecure ? 'checked' : ''} /><span class="switch-track"></span></label>
      </div>
      ${!isEdit && eps.length ? `
        <label class="field"><span>${esc(t('form.bindTarget'))}</span>
          <select name="bind_endpoint_id">
            ${eps.map(e => `<option value="${esc(e.endpoint.id)}">${esc(e.endpoint.name)} (:${e.endpoint.port})</option>`).join('')}
            <option value="">${esc(t('form.none'))}</option>
          </select>
        </label>` : ''}
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">${esc(t('action.cancel'))}</button>
        <button type="submit" class="btn sm primary">${esc(t('action.save'))}</button>
      </div>
    </form>`);

  document.getElementById('nodeForm').addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.target);
    const alpn = (fd.get('alpn') || '').split(',').map(s => s.trim()).filter(Boolean);
    const payload = {
      name: (fd.get('name') || '').trim(),
      server: fd.get('server').trim(),
      port: Number(fd.get('port')),
      password: fd.get('password') || '',
      sni: (fd.get('sni') || '').trim(),
      insecure: fd.get('insecure') === 'on',
      alpn,
      fingerprint: (fd.get('fingerprint') || '').trim(),
      idle_session_check_interval: data.idle_session_check_interval || '',
      idle_session_timeout: data.idle_session_timeout || '',
      min_idle_session: data.min_idle_session || 0,
      enabled: isEdit ? !!data.enabled : true
    };
    if (!isEdit) payload.bind_endpoint_id = fd.get('bind_endpoint_id') || '';
    try {
      if (isEdit) {
        await api('PUT', `/api/nodes/${encodeURIComponent(node.id)}`, payload);
      } else {
        await api('POST', '/api/nodes', payload);
      }
      closeModal();
      toast(t('msg.saved'));
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  });
}

function showImportModal() {
  const eps = status.endpoints || [];
  openModal(t('modal.importNode'), `
    <form id="importForm" class="stack-sm">
      <label class="field">
        <span>${esc(t('form.importInput'))}</span>
        <textarea name="input" class="code-area" style="min-height:150px;" required placeholder="anytls://密码@服务器:443/?sni=域名#香港-01"></textarea>
      </label>
      ${eps.length ? `
        <label class="field"><span>${esc(t('form.bindTarget'))}</span>
          <select name="bind_endpoint_id">
            ${eps.map(e => `<option value="${esc(e.endpoint.id)}">${esc(e.endpoint.name)} (:${e.endpoint.port})</option>`).join('')}
            <option value="">${esc(t('form.none'))}</option>
          </select>
        </label>` : ''}
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">${esc(t('action.cancel'))}</button>
        <button type="submit" class="btn sm primary">${esc(t('form.importBtn'))}</button>
      </div>
    </form>`);

  document.getElementById('importForm').addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.target);
    try {
      const res = await api('POST', '/api/nodes/import', {
        input: fd.get('input'),
        bind_endpoint_id: fd.get('bind_endpoint_id') || ''
      });
      closeModal();
      toast(`已成功导入 ${res.count} 个节点`);
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  });
}

// ============================================================
// Menu Bar Popover Event Wiring (Refresh / New Window / Settings)
// ============================================================
document.getElementById('popRefreshBtn').addEventListener('click', async e => {
  const btn = e.currentTarget;
  btn.classList.add('is-spinning');
  btn.disabled = true;
  try {
    await api('POST', '/api/nodes/probe', { mode: 'real' });
    await refresh();
    const list = (status && status.nodes) || [];
    const okCount = list.filter(x => x.health.status === 'healthy').length;
    toast(`已刷新：${okCount}/${list.length} 个节点在线`);
  } catch (err) {
    toast(err.message);
  } finally {
    btn.classList.remove('is-spinning');
    btn.disabled = false;
  }
});

document.getElementById('popOpenWinBtn').addEventListener('click', () => openStandaloneWindow(''));
document.getElementById('popSettingsBtn').addEventListener('click', () => openStandaloneWindow('system'));
document.getElementById('popHeatCard').addEventListener('click', () => openStandaloneWindow('stats'));
document.getElementById('popOpenStatsBtn').addEventListener('click', () => openStandaloneWindow('stats'));
document.getElementById('popOpenNodesBtn').addEventListener('click', () => openStandaloneWindow('nodes'));
document.getElementById('popUpdatePill').addEventListener('click', () => openStandaloneWindow('system'));
document.getElementById('popQuitBtn').addEventListener('click', () => {
  if (!postNative({ action: 'quit' })) {
    window.close();
  }
});

document.getElementById('popCoreSwitch').addEventListener('change', async e => {
  if (!status) return;
  const wantRun = e.target.checked;
  try {
    await api('POST', wantRun ? '/api/core/start' : '/api/core/stop');
    toast(wantRun ? '代理内核已启动' : '代理内核已停止');
    await refresh();
  } catch (err) {
    setSwitch(e.target, !!status.core.running);
    toast(err.message);
  }
});

document.getElementById('popRouteSeg').addEventListener('click', e => {
  const btn = e.target.closest('.route-seg-btn[data-mode]');
  if (!btn) return;
  selectRoutingMode(btn.dataset.mode);
});

document.getElementById('popPortsWrap').addEventListener('click', async e => {
  const copyBtn = e.target.closest('[data-copy]');
  if (copyBtn) {
    e.stopPropagation();
    copyText(copyBtn.dataset.copy);
    return;
  }
  const toggleHead = e.target.closest('[data-pop-toggle-ep]');
  if (toggleHead) {
    const epId = toggleHead.dataset.popToggleEp;
    const card = toggleHead.closest('.pop-port-card');
    if (expandedPopPorts.has(epId)) {
      expandedPopPorts.delete(epId);
      if (card) card.classList.remove('is-expanded');
      toggleHead.setAttribute('aria-expanded', 'false');
    } else {
      expandedPopPorts.add(epId);
      if (card) card.classList.add('is-expanded');
      toggleHead.setAttribute('aria-expanded', 'true');
    }
    return;
  }
  const row = e.target.closest('[data-pop-select-ep]');
  if (row) {
    try {
      await api('POST', `/api/endpoints/${encodeURIComponent(row.dataset.popSelectEp)}/select`, {
        node_id: row.dataset.popSelectNode
      });
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  }
});

document.getElementById('popPortsWrap').addEventListener('keydown', e => {
  if (e.key !== 'Enter' && e.key !== ' ') return;
  const toggleHead = e.target.closest('[data-pop-toggle-ep]');
  if (!toggleHead) return;
  e.preventDefault();
  toggleHead.click();
});

// ============================================================
// Main Window Event Wiring
// ============================================================
document.getElementById('navTabs').addEventListener('click', e => {
  const btn = e.target.closest('.tab');
  if (!btn) return;
  switchTab(btn.dataset.tab);
});

document.getElementById('themeBtn').addEventListener('click', toggleTheme);

async function saveDesktopConfig(partial) {
  const cur = (status && status.desktop) || { popover_mode: true, hide_dock_icon: true, hide_menu_bar_icon: false, hide_status_bar: false };
  const next = { ...cur, ...partial };
  if (next.hide_menu_bar_icon) {
    next.hide_dock_icon = false;
    next.popover_mode = false;
  }
  try {
    await api('PUT', '/api/desktop', next);
    await refresh();
    toast('窗口与状态栏设置已生效');
  } catch (err) {
    toast(err.message);
    await refresh();
  }
}

document.getElementById('deskPopoverChk').addEventListener('change', e => {
  saveDesktopConfig({ popover_mode: e.target.checked, hide_menu_bar_icon: false });
});
document.getElementById('deskHideDockChk').addEventListener('change', e => {
  saveDesktopConfig({ hide_dock_icon: e.target.checked });
});
document.getElementById('deskHideMenuBarChk').addEventListener('change', e => {
  const hideBar = e.target.checked;
  saveDesktopConfig(hideBar
    ? { hide_menu_bar_icon: true, hide_dock_icon: false, popover_mode: false }
    : { hide_menu_bar_icon: false }
  );
});
document.getElementById('deskHideStatusBarChk').addEventListener('change', e => {
  saveDesktopConfig({ hide_status_bar: e.target.checked });
});

document.getElementById('routeQuickSeg').addEventListener('click', e => {
  const btn = e.target.closest('.route-seg-btn[data-mode]');
  if (!btn) return;
  selectRoutingMode(btn.dataset.mode);
});

function showWebAuthModal() {
  const hasExisting = !!(status && status.web_auth_enabled);
  const curUser = (status && status.web_username) || 'admin';
  openModal(hasExisting ? '修改 Web 管理账号与密码' : '设置 Web 管理账号与密码', `
    <form id="webAuthForm" class="stack-sm">
      <div class="small muted">开启账号密码验证后，通过浏览器访问 Web 管理界面需登录验证；修改密码后其他已登录浏览器将自动失效。</div>
      <label class="field">
        <span>管理账号</span>
        <input type="text" name="username" value="${esc(curUser)}" autocomplete="username" required />
      </label>
      ${hasExisting ? `
      <label class="field">
        <span>当前密码</span>
        <input type="password" name="current_password" autocomplete="current-password" placeholder="验证当前密码" required />
      </label>` : ''}
      <label class="field">
        <span>${hasExisting ? '新密码（留空则仅修改账号）' : '设置登录密码（至少 4 位）'}</span>
        <input type="password" name="new_password" autocomplete="new-password" placeholder="至少 4 位字符" ${hasExisting ? '' : 'required'} />
      </label>
      <label class="field">
        <span>确认密码</span>
        <input type="password" name="confirm_password" autocomplete="new-password" placeholder="再次输入新密码" ${hasExisting ? '' : 'required'} />
      </label>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="submit" class="btn sm primary">保存并生效</button>
      </div>
    </form>`);

  document.getElementById('webAuthForm').addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.target);
    const username = (fd.get('username') || '').trim();
    const currentPassword = fd.get('current_password') || '';
    const newPassword = fd.get('new_password') || '';
    const confirmPassword = fd.get('confirm_password') || '';
    if (!username) {
      toast('管理账号不能为空');
      return;
    }
    if (newPassword !== confirmPassword) {
      toast('两次输入的新密码不一致');
      return;
    }
    if (newPassword && newPassword.length < 4) {
      toast('登录密码长度至少为 4 位');
      return;
    }
    try {
      await api('PUT', '/api/auth/credentials', {
        username,
        current_password: currentPassword,
        new_password: newPassword
      });
      closeModal();
      toast('Web 管理账号密码已更新并立即生效');
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  });
}

const authModeSwitchBtn = document.getElementById('authModeSwitchBtn');
if (authModeSwitchBtn) {
  authModeSwitchBtn.addEventListener('click', () => {
    authLoginMode = authLoginMode === 'token' ? 'password' : 'token';
    renderAuthGateMode();
    const errEl = document.getElementById('authGateErr');
    if (errEl) errEl.classList.add('hidden');
  });
}

const authPassToggle = document.getElementById('authPassToggle');
if (authPassToggle) {
  authPassToggle.addEventListener('click', () => {
    const inp = document.getElementById('authPassInput');
    if (!inp) return;
    inp.type = inp.type === 'password' ? 'text' : 'password';
    inp.focus();
  });
}

const authGateForm = document.getElementById('authGateForm');
if (authGateForm) {
  authGateForm.addEventListener('submit', async e => {
    e.preventDefault();
    const errEl = document.getElementById('authGateErr');
    const submitBtn = document.getElementById('authGateSubmitBtn');
    const payload = authLoginMode === 'token'
      ? { token: (document.getElementById('authTokenInput')?.value || '').trim() }
      : {
          username: (document.getElementById('authUserInput')?.value || '').trim(),
          password: document.getElementById('authPassInput')?.value || ''
        };
    if (authLoginMode === 'token' && !payload.token) return;
    if (authLoginMode !== 'token' && (!payload.username || !payload.password)) {
      if (errEl) {
        errEl.textContent = '请输入管理账号与登录密码';
        errEl.classList.remove('hidden');
      }
      return;
    }
    if (submitBtn) {
      submitBtn.disabled = true;
      submitBtn.textContent = '正在验证…';
    }
    try {
      const resp = await fetch('/api/auth/login', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      const text = await resp.text();
      let data = {};
      try { data = text ? JSON.parse(text) : {}; } catch {}
      if (!resp.ok) {
        throw new Error(data.error || '账号或密码不正确');
      }
      if (authLoginMode === 'token' && payload.token) {
        apiToken = payload.token;
        try { localStorage.setItem('hs-prx-api-token', payload.token); } catch {}
      }
      hideAuthGate();
      status = await api('GET', '/api/status');
      renderAll();
      if (!IS_POPOVER) {
        if (initTab) switchTab(initTab);
        refreshDaemonStatus();
        refreshNotifyPermission();
      }
      connectSSE();
      toast('身份验证通过，欢迎回来');
    } catch (err) {
      if (errEl) {
        errEl.textContent = err.message || '验证失败，请重试';
        errEl.classList.remove('hidden');
      }
    } finally {
      if (submitBtn) {
        submitBtn.disabled = false;
        submitBtn.textContent = '登录管理界面';
      }
    }
  });
}

const webAuthEditBtn = document.getElementById('webAuthEditBtn');
if (webAuthEditBtn) {
  webAuthEditBtn.addEventListener('click', showWebAuthModal);
}

const webLogoutBtn = document.getElementById('webLogoutBtn');
if (webLogoutBtn) {
  webLogoutBtn.addEventListener('click', async () => {
    try {
      await fetch('/api/auth/logout', { method: 'POST', credentials: 'same-origin' });
    } catch {}
    apiToken = '';
    try { localStorage.removeItem('hs-prx-api-token'); } catch {}
    if (sseSource) {
      sseSource.close();
      sseSource = null;
    }
    await showAuthGate('');
    toast('已退出当前登录会话');
  });
}

document.getElementById('corePowerSwitch').addEventListener('change', async e => {
  if (!status) return;
  const wantRun = e.target.checked;
  try {
    await api('POST', wantRun ? '/api/core/start' : '/api/core/stop');
    toast(wantRun ? '代理内核已启动' : '代理内核已停止');
    await refresh();
  } catch (err) {
    setSwitch(e.target, !!status.core.running);
    toast(err.message);
  }
});

document.getElementById('modalCloseBtn').addEventListener('click', closeModal);
document.getElementById('modalBackdrop').addEventListener('click', e => {
  if (e.target.id === 'modalBackdrop') closeModal();
});
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && !document.getElementById('modalBackdrop').classList.contains('hidden')) {
    closeModal();
  }
});

document.getElementById('addPortBtn').addEventListener('click', () => showEndpointModal(null));
document.getElementById('addNodeBtn').addEventListener('click', () => showNodeModal(null));
document.getElementById('addNodeFootBtn').addEventListener('click', () => showNodeModal(null));
document.getElementById('importNodeBtn').addEventListener('click', () => showImportModal());
document.getElementById('importNodeFootBtn').addEventListener('click', () => showImportModal());

async function probeRealAllAction(btnEl) {
  if (btnEl) btnEl.classList.add('is-spinning');
  toast('正在检测全部节点真实延迟…');
  try {
    await api('POST', '/api/nodes/probe', { mode: 'real' });
    await refresh();
    const list = (status && status.nodes) || [];
    const okCount = list.filter(x => x.health.status === 'healthy').length;
    toast(`真实延迟检测完成：${okCount}/${list.length} 个节点在线`);
  } catch (err) {
    toast(err.message);
  } finally {
    if (btnEl) btnEl.classList.remove('is-spinning');
  }
}

document.getElementById('topProbeBtn').addEventListener('click', e => probeRealAllAction(e.currentTarget));
document.getElementById('portsProbeBtn').addEventListener('click', () => probeRealAllAction(null));
document.getElementById('criticalProbeBtn').addEventListener('click', () => probeRealAllAction(null));

// 节点页批量四模式测速（真实延迟 / TCP Ping / 真实速度 / 自动逐一全测）
document.getElementById('nodesProbeRealBtn').addEventListener('click', () => probeRealAllAction(null));

document.getElementById('nodesProbeTcpBtn').addEventListener('click', async e => {
  const btn = e.currentTarget;
  btn.disabled = true;
  toast('正在检测全部节点 TCP Ping 延迟…');
  try {
    await api('POST', '/api/nodes/probe', { mode: 'tcp' });
    await refresh();
    toast('全部节点 TCP Ping 检测完成');
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
  }
});

document.getElementById('nodesProbeSpeedBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/nodes/probe', { mode: 'speed', async: true });
    toast('已启动顺序测速：将逐一测试每个节点的真实下载速度');
    await refresh();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('nodesProbeAllBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/nodes/probe', { mode: 'all', async: true });
    toast('已启动自动逐一全测：按节点顺序依次测真实延迟 → TCP Ping → 真实速度');
    await refresh();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('nodesProbeCancelBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/nodes/probe/cancel', {});
    toast('已停止批量测速');
    await refresh();
  } catch (err) {
    toast(err.message);
  }
});

// 统计页交互
document.getElementById('statsRefreshBtn').addEventListener('click', async () => {
  await refreshStats(true);
  toast('统计数据已刷新');
});

document.getElementById('statsResetBtn').addEventListener('click', async () => {
  openModal('清空流量统计', `
    <div class="stack-sm">
      <div class="small muted">确认清空全部历史流量统计、26 周用量热力图以及节点/端口累计用量记录？该操作不可撤销。</div>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="button" class="btn sm danger-outline" id="confirmResetStatsBtn">确认清空</button>
      </div>
    </div>`);
  document.getElementById('confirmResetStatsBtn').addEventListener('click', async () => {
    try {
      await api('POST', '/api/stats/reset', {});
      closeModal();
      await refreshStats(true);
      await refresh();
      toast('已清空统计与热力图记录');
    } catch (err) {
      toast(err.message);
    }
  });
});

// 实时拓扑交互
document.getElementById('flowCard').addEventListener('click', async e => {
  const focusEp = e.target.closest('[data-focus-ep]');
  if (focusEp) {
    focusedEndpointId = focusEp.dataset.focusEp;
    renderPorts();
    return;
  }

  const moveBtn = e.target.closest('[data-move-ep]');
  if (moveBtn) {
    e.stopPropagation();
    const item = status.endpoints.find(x => x.endpoint.id === moveBtn.dataset.moveEp);
    if (!item) return;
    const ep = { ...item.endpoint, node_ids: [...(item.endpoint.node_ids || [])] };
    const idx = Number(moveBtn.dataset.moveIdx);
    const target = idx + Number(moveBtn.dataset.moveDir);
    if (target < 0 || target >= ep.node_ids.length) return;
    [ep.node_ids[idx], ep.node_ids[target]] = [ep.node_ids[target], ep.node_ids[idx]];
    await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, ep);
    await refresh();
    return;
  }

  const unbindBtn = e.target.closest('[data-unbind-ep]');
  if (unbindBtn) {
    e.stopPropagation();
    const item = status.endpoints.find(x => x.endpoint.id === unbindBtn.dataset.unbindEp);
    if (!item) return;
    const ep = { ...item.endpoint, node_ids: (item.endpoint.node_ids || []).filter(id => id !== unbindBtn.dataset.unbindNode) };
    await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, ep);
    await refresh();
    return;
  }

  const nodeRow = e.target.closest('[data-select-ep]');
  if (nodeRow) {
    try {
      await api('POST', `/api/endpoints/${encodeURIComponent(nodeRow.dataset.selectEp)}/select`, { node_id: nodeRow.dataset.selectNode });
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  }
});

document.getElementById('flowCard').addEventListener('change', async e => {
  const sel = e.target.closest('[data-bind-select]');
  if (!sel || !sel.value) return;
  const item = status.endpoints.find(x => x.endpoint.id === sel.dataset.bindSelect);
  if (!item) return;
  const ep = { ...item.endpoint, node_ids: [...(item.endpoint.node_ids || []), sel.value] };
  await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, ep);
  await refresh();
});

// 代理端口列表交互
document.getElementById('portsList').addEventListener('click', async e => {
  if (e.target.closest('[data-stop-prop]')) return;

  const copyBtn = e.target.closest('[data-copy]');
  if (copyBtn) { copyText(copyBtn.dataset.copy); return; }

  const editBtn = e.target.closest('[data-edit-ep]');
  if (editBtn) {
    const item = status.endpoints.find(x => x.endpoint.id === editBtn.dataset.editEp);
    if (item) showEndpointModal(item.endpoint);
    return;
  }

  const delBtn = e.target.closest('[data-del-ep]');
  if (delBtn) {
    await api('DELETE', `/api/endpoints/${encodeURIComponent(delBtn.dataset.delEp)}`);
    toast('已删除代理端口');
    await refresh();
    return;
  }

  const focusRow = e.target.closest('[data-focus-ep]');
  if (focusRow) {
    focusedEndpointId = focusRow.dataset.focusEp;
    renderPorts();
  }
});

document.getElementById('portsList').addEventListener('change', async e => {
  const tog = e.target.closest('[data-toggle-ep]');
  if (!tog) return;
  const item = status.endpoints.find(x => x.endpoint.id === tog.dataset.toggleEp);
  if (!item) return;
  try {
    await api('PUT', `/api/endpoints/${encodeURIComponent(item.endpoint.id)}`, {
      ...item.endpoint,
      enabled: tog.checked
    });
    await refresh();
  } catch (err) {
    setSwitch(tog, !!item.endpoint.enabled);
    toast(err.message);
  }
});

// 节点列表交互（支持单项点击独立测试：真实延迟 / TCP Ping / 真实速度，或单节点逐项全测）
document.getElementById('nodesList').addEventListener('click', async e => {
  const probeBtn = e.target.closest('[data-probe-node]');
  if (probeBtn) {
    e.stopPropagation();
    const nodeId = probeBtn.dataset.probeNode;
    const mode = probeBtn.dataset.probeMode || 'all';
    const key = `${nodeId}:${mode}`;
    if (activeNodeTests.has(key)) return;

    const nr = (status.nodes || []).find(x => x.node.id === nodeId);
    const nodeName = nr ? nr.node.name : nodeId;
    activeNodeTests.add(key);
    renderNodes();
    try {
      const res = await api('POST', '/api/nodes/probe', { node_id: nodeId, mode });
      const st = res.status || {};
      if (mode === 'real') {
        const part = st.latency_ms > 0 ? `真实延迟 ${st.latency_ms} ms` : `真实延迟失败（${st.last_error || res.error || '不可达'}）`;
        toast(`${nodeName}：${part}`);
      } else if (mode === 'tcp') {
        const part = st.tcp_ping_ms > 0 ? `TCP Ping ${st.tcp_ping_ms} ms` : `TCP Ping 失败（${st.tcp_ping_error || res.error || '不可达'}）`;
        toast(`${nodeName}：${part}`);
      } else if (mode === 'speed') {
        const part = st.speed_mbps > 0 ? `真实速度 ${fmtSpeed(st.speed_mbps)}` : `测速失败（${st.speed_error || res.error || '不可达'}）`;
        toast(`${nodeName}：${part}`);
      } else {
        const parts = [
          st.latency_ms > 0 ? `真实 ${st.latency_ms} ms` : '真实失败',
          st.tcp_ping_ms > 0 ? `TCP ${st.tcp_ping_ms} ms` : 'TCP 失败',
          st.speed_mbps > 0 ? `速度 ${fmtSpeed(st.speed_mbps)}` : (st.speed_error ? '测速失败' : '速度 —')
        ];
        toast(`${nodeName}：${parts.join(' · ')}`);
      }
      await refresh();
    } catch (err) {
      toast(err.message);
    } finally {
      activeNodeTests.delete(key);
      renderNodes();
    }
    return;
  }

  const uriBtn = e.target.closest('[data-uri-node]');
  if (uriBtn) {
    const res = await api('GET', `/api/nodes/${encodeURIComponent(uriBtn.dataset.uriNode)}/uri`);
    copyText(res.uri);
    return;
  }
  const delBtn = e.target.closest('[data-del-node]');
  if (delBtn) {
    await api('DELETE', `/api/nodes/${encodeURIComponent(delBtn.dataset.delNode)}`);
    toast('已删除节点');
    await refresh();
    return;
  }
  const editBtn = e.target.closest('[data-edit-node]');
  if (editBtn) {
    const nr = status.nodes.find(x => x.node.id === editBtn.dataset.editNode);
    if (nr) showNodeModal(nr.node);
  }
});

// 分流设置交互
document.getElementById('routeModeSeg').addEventListener('click', async e => {
  const btn = e.target.closest('.seg-btn');
  if (!btn) return;
  document.querySelectorAll('#routeModeSeg .seg-btn').forEach(b => b.classList.toggle('active', b === btn));
  document.getElementById('routeModeSub').textContent = t('routing.sub.' + btn.dataset.mode);
  document.getElementById('blacklistActionWrap').classList.toggle('hidden', btn.dataset.mode !== 'blacklist');
  await saveRouting();
});

document.getElementById('blacklistActionSeg').addEventListener('click', async e => {
  const btn = e.target.closest('.seg-btn');
  if (!btn) return;
  document.getElementById('blacklistActionSel').value = btn.dataset.bl;
  document.querySelectorAll('#blacklistActionSeg .seg-btn').forEach(b => b.classList.toggle('active', b === btn));
  await saveRouting();
});

['whitelistArea', 'blacklistArea', 'blockArea'].forEach(id => {
  document.getElementById(id).addEventListener('input', () => {
    routingDirty = true;
    updateRuleCounts();
  });
});
document.getElementById('bypassPrivateChk').addEventListener('change', saveRouting);
document.getElementById('saveRoutingBtn').addEventListener('click', saveRouting);

async function saveRouting() {
  const modeBtn = document.querySelector('#routeModeSeg .seg-btn.active');
  const splitLines = id => document.getElementById(id).value.split('\n').map(s => s.trim()).filter(Boolean);
  try {
    await api('PUT', '/api/routing', {
      mode: modeBtn ? modeBtn.dataset.mode : 'bypass_cn',
      bypass_private: document.getElementById('bypassPrivateChk').checked,
      blacklist_action: document.getElementById('blacklistActionSel').value,
      whitelist: splitLines('whitelistArea'),
      blacklist: splitLines('blacklistArea'),
      block: splitLines('blockArea')
    });
    routingDirty = false;
    toast(t('msg.saved'));
    await refresh();
  } catch (err) {
    toast(err.message);
  }
}

// 内核与规则独立自动更新设置
async function saveUpdatesConfig() {
  const next = {
    ...status.update_config,
    core_auto_update: document.getElementById('coreAutoChk').checked,
    core_interval_hours: Number(document.getElementById('coreIntervalNum').value) || 24,
    rules_auto_update: document.getElementById('rulesAutoChk').checked,
    rules_interval_hours: Number(document.getElementById('rulesIntervalNum').value) || 24,
    github_mirror: document.getElementById('uMirror').value.trim()
  };
  await api('PUT', '/api/updates', next);
  sysDirty = false;
  toast(t('msg.saved'));
  await refresh();
}
['coreAutoChk', 'coreIntervalNum', 'rulesAutoChk', 'rulesIntervalNum'].forEach(id => {
  document.getElementById(id).addEventListener('change', () => saveUpdatesConfig().catch(err => toast(err.message)));
});

['hInterval', 'hTimeout', 'hFailThr', 'hRecThr', 'hProbeUrl', 'hAutoRecover', 'aDesktopChk', 'aCriticalChk', 'aWebhook', 'uMirror', 'dnsDirect', 'dnsStrategy', 'dnsCacheCapNum', 'dnsAutoFailoverChk', 'dnsOptimisticChk', 'dnsHijackChk', 'dnsResolveIPChk'].forEach(id => {
  const el = document.getElementById(id);
  if (el) el.addEventListener('input', () => { sysDirty = true; });
});

function buildDNSPayload(overrides = {}) {
  const cur = (status && status.dns) || {};
  const baseList = Array.isArray(cur.remote_dns_list) && cur.remote_dns_list.length
    ? [...cur.remote_dns_list]
    : [cur.remote_dns || DEFAULT_REMOTE_DNS_PRESETS[0]];
  return {
    remote_dns: overrides.remote_dns ?? cur.remote_dns ?? baseList[0],
    remote_dns_list: overrides.remote_dns_list ?? baseList,
    direct_dns: document.getElementById('dnsDirect').value.trim(),
    strategy: document.getElementById('dnsStrategy').value,
    cache_capacity: Number(document.getElementById('dnsCacheCapNum').value) || 8192,
    optimistic_cache: document.getElementById('dnsOptimisticChk').checked,
    auto_failover: document.getElementById('dnsAutoFailoverChk').checked,
    hijack_dns: document.getElementById('dnsHijackChk').checked,
    resolve_for_ip_rules: document.getElementById('dnsResolveIPChk').checked
  };
}

async function saveDNSConfig(overrides = {}, successMsg = t('msg.saved')) {
  await api('PUT', '/api/dns', buildDNSPayload(overrides));
  sysDirty = false;
  toast(successMsg);
  await refresh();
}

document.getElementById('saveDnsBtn').addEventListener('click', async () => {
  try {
    await saveDNSConfig();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('dnsProvidersList').addEventListener('click', async e => {
  const selBtn = e.target.closest('[data-dns-select]');
  if (selBtn) {
    const addr = selBtn.dataset.dnsSelect;
    try {
      await saveDNSConfig({ remote_dns: addr }, `已切换主远端 DNS 至 ${guessDNSProviderName(addr)}`);
    } catch (err) {
      toast(err.message);
    }
    return;
  }
  const rmBtn = e.target.closest('[data-dns-remove]');
  if (rmBtn) {
    const addr = rmBtn.dataset.dnsRemove;
    const cur = (status && status.dns) || {};
    const list = (cur.remote_dns_list || [cur.remote_dns]).filter(x => x && x !== addr);
    if (!list.length) {
      toast('至少保留一个远端加密 DNS 候选地址');
      return;
    }
    const nextActive = cur.remote_dns === addr ? list[0] : cur.remote_dns;
    try {
      await saveDNSConfig({ remote_dns: nextActive, remote_dns_list: list }, `已移除候选 DNS：${guessDNSProviderName(addr)}`);
    } catch (err) {
      toast(err.message);
    }
  }
});

async function addDNSCandidate() {
  const input = document.getElementById('dnsAddInput');
  const raw = input.value.trim();
  if (!raw) return;
  const cur = (status && status.dns) || {};
  const list = Array.isArray(cur.remote_dns_list) && cur.remote_dns_list.length ? [...cur.remote_dns_list] : [cur.remote_dns || DEFAULT_REMOTE_DNS_PRESETS[0]];
  if (!list.includes(raw)) {
    list.push(raw);
  }
  try {
    await saveDNSConfig({ remote_dns_list: list }, `已添加候选加密 DNS：${guessDNSProviderName(raw)}`);
    input.value = '';
  } catch (err) {
    toast(err.message);
  }
}

document.getElementById('dnsAddBtn').addEventListener('click', addDNSCandidate);
document.getElementById('dnsAddInput').addEventListener('keydown', e => {
  if (e.key === 'Enter') {
    e.preventDefault();
    addDNSCandidate();
  }
});

document.getElementById('dnsPresetBtn').addEventListener('click', async () => {
  try {
    await saveDNSConfig({
      remote_dns: DEFAULT_REMOTE_DNS_PRESETS[0],
      remote_dns_list: [...DEFAULT_REMOTE_DNS_PRESETS]
    }, '已恢复 4 家多厂商加密 DNS 默认预设');
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('probeDnsBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '测速中…';
  try {
    const res = await api('POST', '/api/dns/probe', {});
    const healthy = (res.servers || []).filter(s => s.status === 'healthy' && s.latency_ms > 0).sort((a, b) => a.latency_ms - b.latency_ms);
    if (healthy.length) {
      toast(`远端 DNS 测速完成：最快 ${healthy[0].provider}（${healthy[0].latency_ms} ms），${healthy.length}/${(res.servers || []).length} 家可用`);
    } else {
      toast('所有候选远端 DNS 探测均失败，请检查代理节点状态');
    }
    await refresh();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
});

document.getElementById('fastestDnsBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '优选中…';
  try {
    const res = await api('POST', '/api/dns/select-fastest', {});
    const vendor = guessDNSProviderName(res.active);
    toast(res.changed
      ? `已自动切换至最快加密 DNS：${vendor}（${res.latency_ms} ms）`
      : `当前已是解析最快的加密 DNS：${vendor}（${res.latency_ms} ms）`);
    await refresh();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
});

document.getElementById('requestNotifyPermBtn').addEventListener('click', async e => {
  const btn = e.target;
  const st = btn.dataset.permStatus || '';
  btn.disabled = true;
  try {
    let info;
    if (st === 'not_determined' || st === 'denied') {
      info = await api('POST', '/api/alerts/request-permission', {});
    } else {
      info = await api('GET', '/api/alerts/permission');
    }
    renderNotifyPermission(info);
    if (info.message) toast(info.message);
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
  }
});

// 开机自启（系统级自动弹窗授权，无需终端手敲命令）
document.getElementById('daemonInstallServeBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '等待系统授权…';
  try {
    await api('POST', '/api/daemon/install', { mode: 'serve', system: true });
    toast('已开启系统级开机后台自启（重启无需登录即运行）');
    await refreshDaemonStatus();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
});

document.getElementById('daemonInstallAppBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '配置中…';
  try {
    await api('POST', '/api/daemon/install', { mode: 'app', system: false });
    toast('已开启登录后托盘自动启动');
    await refreshDaemonStatus();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
});

document.getElementById('daemonUninstallBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '卸载中…';
  try {
    await api('POST', '/api/daemon/uninstall', {});
    toast('已卸载开机自启服务');
    await refreshDaemonStatus();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
});

document.getElementById('checkAppUpdateBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '检查中…';
  try {
    const res = await api('POST', '/api/updates/app/check', {});
    toast(res.has_update
      ? `发现新版本 HS-PRX v${res.latest_version}（当前 v${res.current_version}），点击「一键升级」即可原地升级`
      : `当前已是最新版 HS-PRX v${res.current_version}`);
    await refresh();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
});

document.getElementById('upgradeAppBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '下载校验中…';
  try {
    const res = await api('POST', '/api/updates/app', {});
    toast(res.message || (res.updated ? `已升级至 v${res.version}` : `当前已是最新版 v${res.version}`));
    if (res.updated && res.restarting) {
      btn.textContent = '重启中…';
      const targetVer = res.version;
      const started = Date.now();
      const poll = async () => {
        if (Date.now() - started > 30000) {
          btn.disabled = false;
          btn.textContent = orig;
          return;
        }
        try {
          const st = await api('GET', '/api/status');
          if (st && st.version === targetVer) {
            window.location.reload();
            return;
          }
        } catch {}
        setTimeout(poll, 1000);
      };
      setTimeout(poll, 1500);
      return;
    }
    await refresh();
  } catch (err) {
    toast(err.message);
  } finally {
    if (btn.textContent !== '重启中…') {
      btn.disabled = false;
      btn.textContent = orig;
    }
  }
});

document.getElementById('updateCoreBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  btn.textContent = t('sys.updating');
  try {
    const res = await api('POST', '/api/updates/core');
    toast(res.updated ? `内核已更新至 sing-box ${res.version}` : `内核已是最新版本（${res.version}）`);
    await refresh();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = t('sys.updateNow');
  }
});

document.getElementById('updateRulesBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  btn.textContent = t('sys.updating');
  try {
    const res = await api('POST', '/api/updates/rules');
    toast(res.updated ? `路由规则集已更新（${(res.changed || []).length} 项变更）` : '路由规则集已是最新版本');
    await refresh();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    btn.textContent = t('sys.updateNow');
  }
});

document.getElementById('restartCoreBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/core/restart');
    toast('代理内核已重启');
    await refresh();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('saveHealthBtn').addEventListener('click', async () => {
  try {
    await api('PUT', '/api/health-config', {
      interval_sec: Number(document.getElementById('hInterval').value),
      timeout_ms: Number(document.getElementById('hTimeout').value),
      fail_threshold: Number(document.getElementById('hFailThr').value),
      recover_threshold: Number(document.getElementById('hRecThr').value),
      probe_url: document.getElementById('hProbeUrl').value.trim(),
      auto_recover: document.getElementById('hAutoRecover').checked
    });
    sysDirty = false;
    toast(t('msg.saved'));
    await refresh();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('saveAlertsBtn').addEventListener('click', async () => {
  try {
    await api('PUT', '/api/alerts', {
      desktop_notify: document.getElementById('aDesktopChk').checked,
      critical_popup: document.getElementById('aCriticalChk').checked,
      webhook_url: document.getElementById('aWebhook').value.trim()
    });
    await saveUpdatesConfig();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('testNotifyBtn').addEventListener('click', async () => {
  await api('POST', '/api/alerts/test', { critical: false });
  toast('已发送测试系统通知');
});
document.getElementById('testCriticalBtn').addEventListener('click', async () => {
  await api('POST', '/api/alerts/test', { critical: true });
  toast('已触发全节点故障强提醒测试弹窗');
});

function connectSSE() {
  if (authGateOpen) return;
  if (sseSource) {
    sseSource.close();
    sseSource = null;
  }
  const q = apiToken ? `stream=1&token=${encodeURIComponent(apiToken)}` : 'stream=1';
  const es = new EventSource(`/api/events?${q}`);
  sseSource = es;
  es.addEventListener('status', ev => {
    try {
      status = JSON.parse(ev.data);
      renderAll();
    } catch {}
  });
  es.addEventListener('alert', ev => {
    try {
      const alert = JSON.parse(ev.data);
      if (alert.message) toast(alert.message);
    } catch {}
  });
  es.onerror = () => {
    es.close();
    if (sseSource === es) sseSource = null;
    if (!authGateOpen) {
      setTimeout(connectSSE, 3000);
    }
  };
}

const initTab = URL_PARAMS.get('tab');
refresh().then(() => {
  if (!IS_POPOVER) {
    if (initTab) switchTab(initTab);
    refreshDaemonStatus();
    refreshNotifyPermission();
  }
  setTimeout(() => document.body.classList.add('ui-ready'), 120);
  connectSSE();
}).catch(err => {
  if (err && err.status !== 401) {
    toast(err.message);
    setTimeout(connectSSE, 2000);
  }
  setTimeout(() => document.body.classList.add('ui-ready'), 120);
});
