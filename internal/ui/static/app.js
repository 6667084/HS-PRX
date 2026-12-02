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
const HAS_NATIVE_BRIDGE = !!(window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.hsprx);
let serverConfirmedDesktop = null;
function isDesktopClient() {
  if (HAS_NATIVE_BRIDGE) return true;
  if (serverConfirmedDesktop !== null) return serverConfirmedDesktop;
  return URL_PARAMS.get('desktop') === '1' && !!URL_PARAMS.get('dk');
}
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
let countryCatalogCache = null;
let isDraggingUI = false;
const activeNodeTests = new Set(); // `${nodeId}:${mode}`
const expandedPopPorts = new Set(); // Menu bar popover: ports are collapsed by default; tracks expanded IDs
const collapsedNodeGroups = new Set(); // Nodes view: groups are expanded by default; tracks collapsed IDs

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
      if (typeof authInfoState.client_is_desktop === 'boolean') {
        serverConfirmedDesktop = authInfoState.client_is_desktop;
        document.body.classList.toggle('is-web-client', !isDesktopClient());
        if (serverConfirmedDesktop && URL_PARAMS.get('dk')) {
          try {
            const clean = new URL(window.location.href);
            clean.searchParams.delete('dk');
            window.history.replaceState({}, '', clean.toString());
          } catch {}
        }
      }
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

// ============================================================
// Offline Vector Country Flags (Guaranteed rendering across CN macOS, Linux & Windows)
// ============================================================
const FLAG_STAR_5 = (cx, cy, r, fill) => {
  const pts = [];
  for (let i = 0; i < 10; i++) {
    const a = (-90 + i * 36) * Math.PI / 180;
    const rad = i % 2 === 0 ? r : r * 0.4;
    pts.push(`${(cx + rad * Math.cos(a)).toFixed(2)},${(cy + rad * Math.sin(a)).toFixed(2)}`);
  }
  return `<polygon points="${pts.join(' ')}" fill="${fill}"/>`;
};

const COUNTRY_FLAG_SVGS = (() => {
  const h2 = (a, b) => `<rect width="24" height="9" fill="${a}"/><rect y="9" width="24" height="9" fill="${b}"/>`;
  const h3 = (a, b, c) => `<rect width="24" height="6" fill="${a}"/><rect y="6" width="24" height="6" fill="${b}"/><rect y="12" width="24" height="6" fill="${c}"/>`;
  const v3 = (a, b, c) => `<rect width="8" height="18" fill="${a}"/><rect x="8" width="8" height="18" fill="${b}"/><rect x="16" width="8" height="18" fill="${c}"/>`;
  const nordic = (bg, outer, inner) =>
    `<rect width="24" height="18" fill="${bg}"/>` +
    `<rect x="6.5" width="4.2" height="18" fill="${outer}"/><rect y="6.9" width="24" height="4.2" fill="${outer}"/>` +
    (inner ? `<rect x="7.5" width="2.2" height="18" fill="${inner}"/><rect y="7.9" width="24" height="2.2" fill="${inner}"/>` : '');
  const miniUnion =
    `<rect width="12" height="9" fill="#012169"/>` +
    `<path d="M0,0 L12,9 M12,0 L0,9" stroke="#fff" stroke-width="1.9"/>` +
    `<path d="M0,0 L12,9 M12,0 L0,9" stroke="#c8102e" stroke-width="0.9"/>` +
    `<path d="M6,0 V9 M0,4.5 H12" stroke="#fff" stroke-width="2.7"/>` +
    `<path d="M6,0 V9 M0,4.5 H12" stroke="#c8102e" stroke-width="1.5"/>`;

  // Exact 12-ray White Sun on Blue Sky for TW (center 6,4.5)
  const twRays = [];
  for (let i = 0; i < 24; i++) {
    const a = (-90 + i * 15) * Math.PI / 180;
    const rad = i % 2 === 0 ? 3.2 : 1.7;
    twRays.push(`${(6 + rad * Math.cos(a)).toFixed(2)},${(4.5 + rad * Math.sin(a)).toFixed(2)}`);
  }
  const twSvg =
    `<rect width="24" height="18" fill="#fe0000"/>` +
    `<rect width="12" height="9" fill="#000095"/>` +
    `<polygon points="${twRays.join(' ')}" fill="#fff"/>` +
    `<circle cx="6" cy="4.5" r="1.92" fill="#000095"/>` +
    `<circle cx="6" cy="4.5" r="1.48" fill="#fff"/>`;

  // Five-petal bauhinia flower for HK (center 12,9)
  let hkPetals = '';
  for (let i = 0; i < 5; i++) {
    const deg = i * 72;
    hkPetals += `<g transform="rotate(${deg} 12 9)"><path d="M12,9 C10.4,6.7 10.6,4.3 12.6,3.4 C14.1,4.5 13.7,7.0 12,9 Z" fill="#fff"/><circle cx="12.2" cy="5.7" r="0.45" fill="#de2910"/></g>`;
  }

  // US stripes + star field
  let usStripes = `<rect width="24" height="18" fill="#fff"/>`;
  for (let i = 0; i < 13; i += 2) {
    usStripes += `<rect y="${(i * 18 / 13).toFixed(2)}" width="24" height="${(18 / 13 + 0.08).toFixed(2)}" fill="#b22234"/>`;
  }
  let usStars = `<rect width="10.5" height="9.7" fill="#3c3b6e"/>`;
  for (let r = 0; r < 5; r++) {
    const cols = r % 2 === 0 ? 4 : 3;
    const y = 1.45 + r * 1.72;
    const xStart = r % 2 === 0 ? 1.45 : 2.6;
    for (let c = 0; c < cols; c++) {
      usStars += `<circle cx="${(xStart + c * 2.52).toFixed(2)}" cy="${y.toFixed(2)}" r="0.52" fill="#fff"/>`;
    }
  }

  return {
    // Popular proxy regions
    TW: twSvg,
    HK: `<rect width="24" height="18" fill="#de2910"/>${hkPetals}`,
    MO: `<rect width="24" height="18" fill="#00785e"/>` +
        `${FLAG_STAR_5(12, 3.8, 1.35, '#ffde00')}${FLAG_STAR_5(9.1, 4.9, 0.85, '#ffde00')}${FLAG_STAR_5(14.9, 4.9, 0.85, '#ffde00')}${FLAG_STAR_5(7.3, 6.8, 0.8, '#ffde00')}${FLAG_STAR_5(16.7, 6.8, 0.8, '#ffde00')}` +
        `<path d="M12,6.4 C10.4,8.2 10.6,10.5 12,11.6 C13.4,10.5 13.6,8.2 12,6.4 Z" fill="#fff"/>` +
        `<path d="M11.4,11.6 C9.0,10.9 7.8,9.4 7.7,8.1 C9.3,8.5 10.6,9.8 11.4,11.6 Z" fill="#fff"/>` +
        `<path d="M12.6,11.6 C15.0,10.9 16.2,9.4 16.3,8.1 C14.7,8.5 13.4,9.8 12.6,11.6 Z" fill="#fff"/>` +
        `<path d="M6.8,12.6 Q12,11.5 17.2,12.6" stroke="#fff" stroke-width="0.8" fill="none"/>` +
        `<path d="M8.4,14.1 H15.6 M10.2,15.4 H13.8" stroke="#fff" stroke-width="0.7" stroke-linecap="round"/>`,
    CN: `<rect width="24" height="18" fill="#de2910"/>` +
        `${FLAG_STAR_5(4.8, 5.1, 2.35, '#ffde00')}` +
        `${FLAG_STAR_5(8.9, 2.5, 0.78, '#ffde00')}${FLAG_STAR_5(10.3, 4.3, 0.78, '#ffde00')}${FLAG_STAR_5(10.2, 6.5, 0.78, '#ffde00')}${FLAG_STAR_5(8.8, 8.2, 0.78, '#ffde00')}`,
    JP: `<rect width="24" height="18" fill="#fff"/><circle cx="12" cy="9" r="5.1" fill="#bc002d"/>`,
    SG: `<rect width="24" height="9" fill="#ef3340"/><rect y="9" width="24" height="9" fill="#fff"/>` +
        `<circle cx="5.4" cy="4.5" r="2.8" fill="#fff"/><circle cx="6.5" cy="4.5" r="2.4" fill="#ef3340"/>` +
        `${FLAG_STAR_5(8.1, 2.8, 0.65, '#fff')}${FLAG_STAR_5(9.5, 4.0, 0.65, '#fff')}${FLAG_STAR_5(8.9, 5.7, 0.65, '#fff')}${FLAG_STAR_5(7.1, 5.7, 0.65, '#fff')}${FLAG_STAR_5(6.6, 4.0, 0.65, '#fff')}`,
    US: usStripes + usStars,
    KR: `<rect width="24" height="18" fill="#fff"/>` +
        `<circle cx="12" cy="9" r="4.1" fill="#cd2e3a"/>` +
        `<path d="M7.9,9 A4.1,4.1 0 0,0 16.1,9 A2.05,2.05 0 0,0 12,9 A2.05,2.05 0 0,1 7.9,9 Z" fill="#0047a0"/>` +
        `<g stroke="#18181b" stroke-width="0.95" stroke-linecap="butt">` +
        `<path d="M3.2,5.3 L5.6,2.8 M4.4,6.4 L6.8,3.9 M5.6,7.5 L8.0,5.0"/>` +
        `<path d="M16.0,5.0 L18.4,7.5 M17.2,3.9 L19.6,6.4 M18.4,2.8 L20.8,5.3"/>` +
        `<path d="M3.2,12.7 L5.6,15.2 M4.4,11.6 L6.8,14.1 M5.6,10.5 L8.0,13.0"/>` +
        `<path d="M16.0,13.0 L18.4,10.5 M17.2,14.1 L19.6,11.6 M18.4,15.2 L20.8,12.7"/>` +
        `</g>`,
    GB: `<rect width="24" height="18" fill="#012169"/>` +
        `<path d="M0,0 L24,18 M24,0 L0,18" stroke="#fff" stroke-width="3.6"/>` +
        `<path d="M0,0 L24,18 M24,0 L0,18" stroke="#c8102e" stroke-width="1.6"/>` +
        `<path d="M12,0 V18 M0,9 H24" stroke="#fff" stroke-width="5.2"/>` +
        `<path d="M12,0 V18 M0,9 H24" stroke="#c8102e" stroke-width="3.0"/>`,
    DE: h3('#18181b', '#dd0000', '#ffce00'),
    NL: h3('#ae1c28', '#fff', '#21468b'),
    FR: v3('#002395', '#fff', '#ed2939'),
    CA: `<rect width="24" height="18" fill="#fff"/><rect width="5.6" height="18" fill="#d80621"/><rect x="18.4" width="5.6" height="18" fill="#d80621"/>` +
        `<path d="M12,3.6 L13.1,6.5 L15.1,5.7 L14.4,8.2 L16.2,8.8 L14.8,10.2 L15.2,11.5 L12.6,11.1 L12.6,14.4 H11.4 V11.1 L8.8,11.5 L9.2,10.2 L7.8,8.8 L9.6,8.2 L8.9,5.7 L10.9,6.5 Z" fill="#d80621"/>`,
    AU: `<rect width="24" height="18" fill="#00008b"/>${miniUnion}` +
        `${FLAG_STAR_5(6, 13.6, 1.85, '#fff')}${FLAG_STAR_5(18, 4.2, 1.05, '#fff')}${FLAG_STAR_5(15.2, 8.2, 1.05, '#fff')}${FLAG_STAR_5(20.6, 7.6, 1.05, '#fff')}${FLAG_STAR_5(18, 13.8, 1.15, '#fff')}${FLAG_STAR_5(19.3, 10.6, 0.72, '#fff')}`,

    // Common global proxy / datacenter regions
    NZ: `<rect width="24" height="18" fill="#00247d"/>${miniUnion}` +
        `${FLAG_STAR_5(18.2, 4.2, 1.2, '#fff')}${FLAG_STAR_5(18.2, 4.2, 0.78, '#cc142b')}` +
        `${FLAG_STAR_5(15.3, 8.2, 1.1, '#fff')}${FLAG_STAR_5(15.3, 8.2, 0.7, '#cc142b')}` +
        `${FLAG_STAR_5(20.8, 7.5, 1.0, '#fff')}${FLAG_STAR_5(20.8, 7.5, 0.65, '#cc142b')}` +
        `${FLAG_STAR_5(18.2, 13.8, 1.3, '#fff')}${FLAG_STAR_5(18.2, 13.8, 0.85, '#cc142b')}`,
    IT: v3('#009246', '#fff', '#ce2b37'),
    BE: v3('#18181b', '#fae042', '#ed2939'),
    IE: v3('#169b62', '#fff', '#ff883e'),
    RO: v3('#002b7f', '#fcd116', '#ce1126'),
    PE: v3('#d91023', '#fff', '#d91023'),
    NG: v3('#008751', '#fff', '#008751'),
    RU: h3('#fff', '#0039a6', '#d52b1e'),
    UA: h2('#005bbb', '#ffd500'),
    PL: h2('#fff', '#dc143c'),
    ID: h2('#ce1126', '#fff'),
    MC: h2('#ce1126', '#fff'),
    AT: h3('#ed2939', '#fff', '#ed2939'),
    LU: h3('#ed2939', '#fff', '#00a1de'),
    HU: h3('#ce2939', '#fff', '#477050'),
    BG: h3('#fff', '#00966e', '#d62612'),
    EE: h3('#0072ce', '#18181b', '#fff'),
    LT: h3('#fdb913', '#006a44', '#c1272d'),
    LV: `<rect width="24" height="18" fill="#9e3039"/><rect y="7.2" width="24" height="3.6" fill="#fff"/>`,
    AM: h3('#d90012', '#0033a0', '#f2a800'),
    CH: `<rect width="24" height="18" fill="#d52b1e"/><rect x="10.2" y="3.8" width="3.6" height="10.4" fill="#fff"/><rect x="6.8" y="7.2" width="10.4" height="3.6" fill="#fff"/>`,
    SE: nordic('#006aa7', '#fecc00', ''),
    FI: nordic('#fff', '#003580', ''),
    DK: nordic('#c8102e', '#fff', ''),
    NO: nordic('#ba0c2f', '#fff', '#00205b'),
    IS: nordic('#02529c', '#fff', '#dc1e35'),
    ES: `<rect width="24" height="18" fill="#aa151b"/><rect y="4.5" width="24" height="9" fill="#f1bf00"/><rect x="5.6" y="7.1" width="2.8" height="3.8" rx="0.6" fill="#aa151b" opacity="0.88"/>`,
    PT: `<rect width="9.6" height="18" fill="#006600"/><rect x="9.6" width="14.4" height="18" fill="#ff0000"/><circle cx="9.6" cy="9" r="3.1" fill="#ffde00"/><rect x="8.1" y="7.4" width="3" height="3.2" rx="0.8" fill="#da291c"/><rect x="8.8" y="8.1" width="1.6" height="1.8" rx="0.4" fill="#fff"/>`,
    VN: `<rect width="24" height="18" fill="#da251d"/>${FLAG_STAR_5(12, 9, 4.4, '#ffde00')}`,
    TH: `<rect width="24" height="18" fill="#a51931"/><rect y="3" width="24" height="12" fill="#f4f5f8"/><rect y="6" width="24" height="6" fill="#2d2a4a"/>`,
    MY: `<rect width="24" height="18" fill="#fff"/>` +
        `<rect y="0" width="24" height="1.5" fill="#cc0001"/><rect y="3" width="24" height="1.5" fill="#cc0001"/><rect y="6" width="24" height="1.5" fill="#cc0001"/><rect y="9" width="24" height="1.5" fill="#cc0001"/><rect y="12" width="24" height="1.5" fill="#cc0001"/><rect y="15" width="24" height="1.5" fill="#cc0001"/>` +
        `<rect width="12" height="10.2" fill="#010066"/><circle cx="5.1" cy="5.1" r="2.8" fill="#fc0"/><circle cx="6.1" cy="5.1" r="2.3" fill="#010066"/>${FLAG_STAR_5(8.5, 5.1, 1.5, '#fc0')}`,
    PH: `<rect width="24" height="9" fill="#0038a8"/><rect y="9" width="24" height="9" fill="#ce1126"/><polygon points="0,0 10.5,9 0,18" fill="#fff"/><circle cx="3.8" cy="9" r="1.8" fill="#fcd116"/>`,
    IN: `${h3('#ff9933', '#fff', '#138808')}<circle cx="12" cy="9" r="2.1" fill="none" stroke="#000080" stroke-width="0.65"/><circle cx="12" cy="9" r="0.6" fill="#000080"/>`,
    TR: `<rect width="24" height="18" fill="#e30a17"/><circle cx="9.6" cy="9" r="4.1" fill="#fff"/><circle cx="10.8" cy="9" r="3.3" fill="#e30a17"/>${FLAG_STAR_5(15.2, 9, 1.7, '#fff')}`,
    BR: `<rect width="24" height="18" fill="#009c3b"/><polygon points="12,2.4 21.4,9 12,15.6 2.6,9" fill="#ffdf00"/><circle cx="12" cy="9" r="3.5" fill="#002776"/><path d="M8.7,8.4 Q12,7.3 15.3,9.7" stroke="#fff" stroke-width="0.85" fill="none"/>`,
    AR: `${h3('#74acdf', '#fff', '#74acdf')}<circle cx="12" cy="9" r="1.8" fill="#f6b40e"/>`,
    MX: `${v3('#006847', '#fff', '#ce1126')}<circle cx="12" cy="9.2" r="1.75" fill="#8c5a2b"/>`,
    CL: `<rect width="24" height="9" fill="#fff"/><rect y="9" width="24" height="9" fill="#d52b1e"/><rect width="9" height="9" fill="#0039a6"/>${FLAG_STAR_5(4.5, 4.5, 2.2, '#fff')}`,
    CO: `<rect width="24" height="9" fill="#fcd116"/><rect y="9" width="24" height="4.5" fill="#003893"/><rect y="13.5" width="24" height="4.5" fill="#ce1126"/>`,
    ZA: `<rect width="24" height="9" fill="#e03c31"/><rect y="9" width="24" height="9" fill="#001489"/>` +
        `<path d="M0,0 L9.8,9 L0,18 M9.2,9 H24" stroke="#fff" stroke-width="4.4" fill="none"/>` +
        `<path d="M0,0 L9.8,9 L0,18 M9.2,9 H24" stroke="#007749" stroke-width="2.7" fill="none"/>` +
        `<polygon points="0,3.2 6.2,9 0,14.8" fill="#ffb81c"/><polygon points="0,4.8 4.4,9 0,13.2" fill="#18181b"/>`,
    IL: `<rect width="24" height="18" fill="#fff"/><rect y="2" width="24" height="2.4" fill="#0038b8"/><rect y="13.6" width="24" height="2.4" fill="#0038b8"/>` +
        `<polygon points="12,5.9 14.7,10.7 9.3,10.7" fill="none" stroke="#0038b8" stroke-width="0.75"/>` +
        `<polygon points="12,12.1 14.7,7.3 9.3,7.3" fill="none" stroke="#0038b8" stroke-width="0.75"/>`,
    AE: `<rect width="24" height="6" fill="#00732f"/><rect y="6" width="24" height="6" fill="#fff"/><rect y="12" width="24" height="6" fill="#18181b"/><rect width="6.2" height="18" fill="#ff0000"/>`,
    SA: `<rect width="24" height="18" fill="#006c35"/><path d="M6.5,7.2 H17.5 M7.8,9.2 H16.2 M6.2,12.2 H17.8" stroke="#fff" stroke-width="1.05" stroke-linecap="round"/>`,
    QA: `<rect width="24" height="18" fill="#8d1b3d"/><polygon points="0,0 7.2,0 9.4,2 7.2,4 9.4,6 7.2,8 9.4,10 7.2,12 9.4,14 7.2,16 9.4,18 0,18" fill="#fff"/>`,
    GR: `<rect width="24" height="18" fill="#0d5eaf"/>` +
        `<rect y="2" width="24" height="2" fill="#fff"/><rect y="6" width="24" height="2" fill="#fff"/><rect y="10" width="24" height="2" fill="#fff"/><rect y="14" width="24" height="2" fill="#fff"/>` +
        `<rect width="10" height="10" fill="#0d5eaf"/><rect x="4" width="2" height="10" fill="#fff"/><rect y="4" width="10" height="2" fill="#fff"/>`,
    CZ: `<rect width="24" height="9" fill="#fff"/><rect y="9" width="24" height="9" fill="#d7141a"/><polygon points="0,0 11,9 0,18" fill="#11457e"/>`,
    SK: `${h3('#fff', '#0b4ea2', '#ee1c25')}<rect x="5.2" y="5.6" width="3.8" height="5.2" rx="1.6" fill="#ee1c25" stroke="#fff" stroke-width="0.5"/>`,
    SI: `${h3('#fff', '#005da4', '#ed1c24')}<rect x="4.6" y="4.2" width="3.4" height="3.8" rx="1.2" fill="#005da4" stroke="#fff" stroke-width="0.45"/>`,
    HR: `${h3('#ff0000', '#fff', '#171796')}<rect x="9.6" y="6.2" width="4.8" height="5.4" rx="1.2" fill="#ff0000" stroke="#fff" stroke-width="0.5"/>`,
    RS: `${h3('#c6363c', '#0c4076', '#fff')}<rect x="6.5" y="6" width="3.2" height="4.8" rx="1" fill="#c6363c" stroke="#f5c542" stroke-width="0.5"/>`,
    PK: `<rect width="24" height="18" fill="#01411c"/><rect width="6.2" height="18" fill="#fff"/><circle cx="15" cy="9" r="3.9" fill="#fff"/><circle cx="16.2" cy="8.1" r="3.4" fill="#01411c"/>${FLAG_STAR_5(17.1, 7.2, 1.35, '#fff')}`,
    BD: `<rect width="24" height="18" fill="#006a4e"/><circle cx="10.8" cy="9" r="4.6" fill="#f42a41"/>`,
    KZ: `<rect width="24" height="18" fill="#00afca"/><circle cx="12.6" cy="8.5" r="2.7" fill="#fec50c"/><rect x="1.8" y="2" width="1.6" height="14" fill="#fec50c" opacity="0.9"/>`,
    EG: `${h3('#ce1126', '#fff', '#18181b')}<circle cx="12" cy="9" r="1.5" fill="#c09300"/>`,
    GE: `<rect width="24" height="18" fill="#fff"/><rect x="10.2" width="3.6" height="18" fill="#ff0000"/><rect y="7.2" width="24" height="3.6" fill="#ff0000"/>` +
        `<rect x="4.1" y="2.8" width="2" height="2" fill="#ff0000"/><rect x="17.9" y="2.8" width="2" height="2" fill="#ff0000"/><rect x="4.1" y="13.2" width="2" height="2" fill="#ff0000"/><rect x="17.9" y="13.2" width="2" height="2" fill="#ff0000"/>`,
    CY: `<rect width="24" height="18" fill="#fff"/><path d="M8,10.5 Q12,6.2 16.5,8.2 Q14.2,11.6 9.5,11.6 Z" fill="#d57800"/><path d="M9.5,13.5 Q12,12.5 14.5,13.5" stroke="#4e5b31" stroke-width="0.9" fill="none"/>`,
    MT: `<rect width="12" height="18" fill="#fff"/><rect x="12" width="12" height="18" fill="#cf142b"/><rect x="2.6" y="2.6" width="2.8" height="2.8" fill="#d4d4d8" stroke="#cf142b" stroke-width="0.4"/>`
  };
})();

const flagEmojiSupportCache = new Map();

function normalizeCountryCodeClient(raw) {
  const c = String(raw || '').trim().toUpperCase();
  const norm = c === 'UK' ? 'GB' : c;
  if (!/^[A-Z]{2}$/.test(norm)) return '';
  if (['XX', 'ZZ', 'T1', 'A1', 'A2', 'O1'].includes(norm)) return '';
  return norm;
}

// Detects whether the host OS/browser renders a given 2-letter flag emoji in color
// (returns false on China mainland macOS for TW, on Windows for all flag emojis, and on fontless Linux).
function canRenderFlagEmoji(code) {
  const cc = normalizeCountryCodeClient(code);
  if (!cc) return false;
  if (flagEmojiSupportCache.has(cc)) return flagEmojiSupportCache.get(cc);
  let supported = false;
  try {
    const emoji = codeToFlagEmoji(cc);
    const canvas = document.createElement('canvas');
    canvas.width = 24;
    canvas.height = 18;
    const ctx = canvas.getContext('2d', { willReadFrequently: true });
    if (ctx && emoji) {
      ctx.clearRect(0, 0, 24, 18);
      ctx.textBaseline = 'middle';
      ctx.textAlign = 'center';
      ctx.font = '14px "Apple Color Emoji", "Segoe UI Emoji", "Noto Color Emoji", sans-serif';
      ctx.fillText(emoji, 12, 10);
      const data = ctx.getImageData(0, 0, 24, 18).data;
      let colored = 0;
      for (let i = 0; i < data.length; i += 4) {
        const a = data[i + 3];
        if (a > 32) {
          const r = data[i], g = data[i + 1], b = data[i + 2];
          if (Math.abs(r - g) > 18 || Math.abs(g - b) > 18 || Math.abs(r - b) > 18) {
            colored++;
          }
        }
      }
      supported = colored >= 12;
    }
  } catch {
    supported = false;
  }
  flagEmojiSupportCache.set(cc, supported);
  return supported;
}

// Returns a plain-text-safe prefix for <option>, tooltip title, and toast messages (never outputs missing boxes).
function countryFlagText(code, flag) {
  const cc = normalizeCountryCodeClient(code);
  const f = flag || (cc ? codeToFlagEmoji(cc) : '');
  if (cc && canRenderFlagEmoji(cc) && f) {
    return f;
  }
  if (cc) {
    return `[${cc}]`;
  }
  return f || '';
}

// Renders the crisp inner graphic for any ISO-2 country code:
// 1) Built-in offline vector SVG flag when available (guaranteed consistent across macOS CN/US, Linux, Windows)
// 2) Native color emoji for rare territories if the host font actually renders it in color
// 3) Clean 4:3 ISO-2 badge fallback so a country icon is NEVER blank or a tofu box.
function renderFlagGraphic(code, flag) {
  const cc = normalizeCountryCodeClient(code);
  if (cc && COUNTRY_FLAG_SVGS[cc]) {
    return `<span class="flag-svg-wrap" aria-hidden="true"><svg class="flag-svg" viewBox="0 0 24 18" preserveAspectRatio="none">${COUNTRY_FLAG_SVGS[cc]}</svg></span>`;
  }
  const emoji = flag || (cc ? codeToFlagEmoji(cc) : '');
  if (cc && emoji && canRenderFlagEmoji(cc)) {
    return esc(emoji);
  }
  if (cc) {
    return `<span class="flag-code-badge" aria-hidden="true">${esc(cc)}</span>`;
  }
  if (emoji) {
    return esc(emoji);
  }
  return '🌐';
}

function countryFlagHtml(code, flag, sizeClass = '', tip = '') {
  const cc = normalizeCountryCodeClient(code);
  const hasGeo = !!(cc || flag);
  const titleAttr = tip ? ` title="${esc(tip)}"` : '';
  if (hasGeo) {
    return `<span class="node-flag ${sizeClass}"${titleAttr}>${renderFlagGraphic(cc, flag)}</span>`;
  }
  return `<span class="node-flag is-unknown ${sizeClass}"${titleAttr}>🌐</span>`;
}

function nodeFlagHtml(h, sizeClass = '', fallbackCode = '') {
  const code = normalizeCountryCodeClient((h && h.country_code) || fallbackCode || '');
  const flag = (h && h.country_flag) || (code ? codeToFlagEmoji(code) : '');
  const name = (h && h.country_name) || '';
  const ip = (h && h.exit_ip) || '';
  const srcLabel = h && h.geo_source === 'manual' ? '手动指定' : (h && h.geo_source === 'server' ? '服务器 IP' : '出口 IP');
  const txtPrefix = countryFlagText(code, flag);
  const tip = (code || flag)
    ? `${txtPrefix ? txtPrefix + ' ' : ''}${name || code}${h && h.geo_source === 'manual' ? ' · 手动指定' : (ip ? ` · ${srcLabel} ${ip}` : '')}`
    : '归属地未识别';
  return countryFlagHtml(code, flag, sizeClass, tip);
}

function fmtNodeTooltip(h) {
  const parts = [];
  const code = normalizeCountryCodeClient(h && h.country_code);
  if (h && (code || h.country_flag)) {
    const srcLabel = h.geo_source === 'manual' ? '手动' : (h.geo_source === 'server' ? '服务器' : '出口');
    const detail = h.geo_source === 'manual' ? ' (手动指定)' : (h.exit_ip ? ` (${srcLabel} ${h.exit_ip})` : '');
    const txtPrefix = countryFlagText(code, h.country_flag);
    parts.push(`${txtPrefix ? txtPrefix + ' ' : ''}${h.country_name || code}${detail}`);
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
function attachVerticalDragSort(container, itemSelector, onReorder, handleSelector = '.drag-handle') {
  if (!container || container.dataset.dragWired === '1') return;
  container.dataset.dragWired = '1';

  let draggingEl = null;
  let targetEl = null;
  let insertAfter = false;
  let pointerId = null;

  const directItems = () => Array.from(container.children).filter(el => el.matches(itemSelector));

  const clearIndicators = () => {
    directItems().forEach(el => {
      el.classList.remove('drop-before', 'drop-after');
    });
  };

  container.addEventListener('pointerdown', e => {
    const handle = e.target.closest(handleSelector);
    if (!handle || e.button !== 0) return;
    const item = handle.closest(itemSelector);
    if (!item || item.parentElement !== container) return;
    if (directItems().length < 2) return;

    e.preventDefault();
    e.stopPropagation();
    isDraggingUI = true;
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
    const items = directItems();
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
    isDraggingUI = false;

    if (ref && ref !== moved && ref.parentElement === container) {
      if (after) {
        ref.after(moved);
      } else {
        ref.before(moved);
      }
      if (onReorder) {
        const ids = directItems().map(el => el.dataset.sortId);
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

function isHostOffline(st) {
  return !!(st && st.host_network && st.host_network.online === false && st.host_network.reason);
}

// ============================================================
// Menu Bar Popover Renderer (Magpie-inspired compact collapsible view)
// ============================================================
function renderPopover() {
  if (!status || !IS_POPOVER) return;

  const hostOffline = isHostOffline(status);
  const hasCrit = !hostOffline && !!(status.critical_down && status.critical_down.length > 0);
  const running = !!status.core.running;
  const nodes = status.nodes || [];
  const eps = status.endpoints || [];
  const healthyNodes = nodes.filter(nr => nr.health.status === 'healthy').length;
  const st = status.stats || {};

  document.getElementById('popCoreDot').className = 'dot ' + (running ? (hostOffline ? 'warn' : (hasCrit ? 'down' : 'ok')) : '');
  document.getElementById('popCoreState').textContent = running
    ? (hostOffline ? (status.host_network.reason === 'system_wake' ? '恢复网络' : '等待网络') : (hasCrit ? '节点故障' : '运行中'))
    : '已停止';

  const offBar = document.getElementById('popOfflineBar');
  if (offBar) {
    if (hostOffline) {
      offBar.classList.remove('hidden');
      document.getElementById('popOfflineText').textContent = status.host_network.message || '当前未连接网络，已暂停节点故障告警';
    } else {
      offBar.classList.add('hidden');
    }
  }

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
      const boundIds = item.effective_node_ids || ep.node_ids || [];

      const activeNr = item.active_node_id ? nodeById[item.active_node_id] : null;
      let summaryHtml = item.group_name
        ? `<span class="muted">分组「${esc(item.group_name)}」暂无节点</span>`
        : `<span class="muted">${esc(t('ports.noNodes'))}</span>`;
      if (item.all_down) {
        summaryHtml = `<span class="danger">${esc(t('ports.allDown'))}</span>`;
      } else if (activeNr) {
        const aMS = activeNr.health.latency_ms || 0;
        const aLat = aMS > 0 ? `${aMS} ms` : (activeNr.health.status === 'down' ? '故障' : '—');
        const aCls = latencyTierClass(aMS, activeNr.health.status === 'down');
        summaryHtml = `
          ${nodeFlagHtml(activeNr.health, 'sm', activeNr.node.country_code)}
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
              ${nodeFlagHtml(nr.health, 'sm', nr.node.country_code)}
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
              <span class="dot ${dCls}"></span>
              <div class="pop-port-info">
                <div class="pop-port-title">
                  <span class="pop-port-name">${esc(ep.name)}</span>
                  <span class="pop-port-addr mono">:${ep.port}</span>
                  ${item.group_name
                    ? `<span class="pop-port-count">分组·${esc(item.group_name)}</span>`
                    : `<span class="pop-port-count mono">${boundIds.length} 节点</span>`}
                </div>
                <div class="pop-port-summary">${summaryHtml}</div>
              </div>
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
function buildAccessibleWebURL(listenAddr) {
  const raw = String(listenAddr || window.location.host || '127.0.0.1:23330').trim();
  const lastColon = raw.lastIndexOf(':');
  if (lastColon <= 0) return `http://${raw}`;
  let host = raw.slice(0, lastColon).replace(/^\[|\]$/g, '');
  const port = raw.slice(lastColon + 1);
  if (!host || host === '0.0.0.0' || host === '::') {
    host = window.location.hostname || '127.0.0.1';
  }
  const formattedHost = host.includes(':') ? `[${host}]` : host;
  return `http://${formattedHost}:${port}`;
}

function renderClientCapabilities() {
  if (!status || IS_POPOVER) return;
  const deskClient = isDesktopClient();
  const caps = status.capabilities || {};
  const canWebDaemon = !!caps.web_daemon_system;
  document.body.classList.toggle('is-web-client', !deskClient);

  const secBar = document.getElementById('desktopDaemonSectionBar');
  const secTitle = document.getElementById('desktopDaemonSectionTitle');
  const grid = document.getElementById('desktopDaemonGrid');
  const deskCard = document.getElementById('desktopSettingsCard');
  const daemonCard = document.getElementById('daemonSettingsCard');
  const daemonAppBtn = document.getElementById('daemonInstallAppBtn');
  const daemonHelpSub = document.getElementById('daemonHelpSub');
  const updatesSecBar = document.getElementById('updatesSectionBar');

  const showDeskCard = deskClient;
  const showDaemonCard = deskClient || canWebDaemon;
  const showTopSection = showDeskCard || showDaemonCard;

  if (secBar) secBar.classList.toggle('hidden', !showTopSection);
  if (grid) {
    grid.classList.toggle('hidden', !showTopSection);
    grid.classList.toggle('single-col', showTopSection && (!showDeskCard || !showDaemonCard));
  }
  if (deskCard) deskCard.classList.toggle('hidden', !showDeskCard);
  if (daemonCard) daemonCard.classList.toggle('hidden', !showDaemonCard);
  if (updatesSecBar) updatesSecBar.classList.toggle('top-gap-lg', showTopSection);

  if (secTitle) {
    secTitle.textContent = showDeskCard ? '窗口、状态栏与开机自启' : '系统开机自启服务';
  }
  if (daemonAppBtn) {
    daemonAppBtn.classList.toggle('hidden', !deskClient);
  }
  if (daemonHelpSub) {
    daemonHelpSub.textContent = deskClient
      ? '点击「开机后台自启」将自动弹出系统授权窗口，同意后自动完成配置'
      : '点击「开机后台自启」将自动配置 systemd 系统服务，服务器重启后自动运行';
  }

  // Hide desktop-only notification & critical popup controls in Web Management UI.
  const permBox = document.getElementById('notifyPermBox');
  const aDesktopRow = document.getElementById('aDesktopRow');
  const aCriticalRow = document.getElementById('aCriticalRow');
  const testCriticalBtn = document.getElementById('testCriticalBtn');
  const alertsTitle = document.getElementById('alertsCardTitle');
  const testNotifyBtn = document.getElementById('testNotifyBtn');

  if (permBox) permBox.classList.toggle('hidden', !deskClient);
  if (aDesktopRow) aDesktopRow.classList.toggle('hidden', !deskClient);
  if (aCriticalRow) aCriticalRow.classList.toggle('hidden', !deskClient);
  if (testCriticalBtn) testCriticalBtn.classList.toggle('hidden', !deskClient);
  if (alertsTitle) {
    alertsTitle.textContent = deskClient ? '系统通知、异常提醒与更新镜像' : '告警回调与更新镜像';
  }
  if (testNotifyBtn) {
    testNotifyBtn.textContent = deskClient ? '测试系统通知' : '测试 Webhook';
  }
}

function renderWebAccessRow() {
  if (!status || IS_POPOVER) return;
  const webEnabled = !!status.web_ui_enabled;
  const deskClient = isDesktopClient();
  const webSwitch = document.getElementById('webUiEnabledSwitch');
  const webStateBadge = document.getElementById('webStateBadge');
  const webBadge = document.getElementById('webListenBadge');
  const webAuthBadge = document.getElementById('webAuthBadge');
  const webSub = document.getElementById('webAccessSub');
  const webCopyBtn = document.getElementById('webCopyUrlBtn');
  const webAuthEditBtn = document.getElementById('webAuthEditBtn');
  const webLogoutBtn = document.getElementById('webLogoutBtn');

  setSwitch(webSwitch, webEnabled);

  if (webStateBadge) {
    if (webEnabled) {
      webStateBadge.textContent = '已开启';
      webStateBadge.className = 'pill-badge ok';
    } else {
      webStateBadge.textContent = status.os === 'darwin' ? '已关闭（macOS 默认）' : '已关闭';
      webStateBadge.className = 'pill-badge';
    }
  }
  if (webBadge) {
    webBadge.textContent = status.api_listen || window.location.host || '127.0.0.1:23330';
    webBadge.classList.toggle('hidden', !webEnabled);
  }
  const hasAnyAuth = !!(status.web_auth_enabled || status.token_protected);
  if (webAuthBadge) {
    if (webEnabled && status.web_auth_enabled) {
      webAuthBadge.textContent = `账号保护 · ${status.web_username || 'admin'}`;
      webAuthBadge.classList.remove('hidden');
    } else if (webEnabled && status.token_protected) {
      webAuthBadge.textContent = '令牌保护';
      webAuthBadge.classList.remove('hidden');
    } else {
      webAuthBadge.classList.add('hidden');
    }
  }
  if (webSub) {
    if (!webEnabled) {
      webSub.textContent = status.os === 'darwin'
        ? 'macOS 默认关闭外部浏览器访问（桌面端客户端与命令行不受影响）；如需在浏览器管理请手动开启'
        : '已关闭外部浏览器访问（仅保留命令行 / API）；打开右侧开关后即可通过浏览器访问';
    } else {
      webSub.textContent = '已允许外部浏览器访问；支持账号密码身份验证并随时修改（无头 Linux 可通过 hs-prx web enable 开启随机端口）';
    }
  }
  if (webCopyBtn) {
    webCopyBtn.classList.toggle('hidden', !webEnabled);
  }
  if (webAuthEditBtn) {
    webAuthEditBtn.textContent = status.web_auth_enabled ? '修改账号密码' : '设置账号密码';
    webAuthEditBtn.classList.toggle('hidden', !webEnabled);
  }
  if (webLogoutBtn) {
    webLogoutBtn.classList.toggle('hidden', !(webEnabled && hasAnyAuth && !deskClient));
  }
}

function renderDesktopChrome() {
  const desk = status.desktop || { popover_mode: true, hide_dock_icon: true, hide_menu_bar_icon: false, hide_status_bar: false };
  const shell = document.getElementById('appShell');
  shell.classList.toggle('hide-status-bar', isDesktopClient() && !!desk.hide_status_bar);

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

  renderClientCapabilities();
  renderDesktopChrome();
  renderWebAccessRow();

  const hostOffline = isHostOffline(status);
  const hasCrit = !hostOffline && !!(status.critical_down && status.critical_down.length > 0);
  const coreDot = document.getElementById('coreDot');
  coreDot.className = 'dot ' + (status.core.running ? (hostOffline ? 'warn' : (hasCrit ? 'down' : 'ok')) : '');
  document.getElementById('coreVer').textContent = status.core.running
    ? (hostOffline ? (status.host_network.reason === 'system_wake' ? '唤醒恢复网络中' : '等待网络连接') : (status.core.version ? `sing-box ${status.core.version}` : t('core.running')))
    : t('core.stopped');
  setSwitch(document.getElementById('corePowerSwitch'), !!status.core.running);
  syncRouteSelectors(status.routing.mode);

  const flowLiveDot = document.getElementById('flowLiveDot');
  flowLiveDot.className = 'dot ' + (status.core.running ? (hostOffline ? 'warn' : (hasCrit ? 'down' : 'ok')) : '');
  document.getElementById('flowLiveSub').textContent = status.core.running
    ? (hostOffline ? '等待本机联网' : t('ports.live'))
    : t('core.stopped');

  const offBar = document.getElementById('offlineBar');
  if (offBar) {
    if (hostOffline) {
      offBar.classList.remove('hidden');
      document.getElementById('offlineText').textContent = status.host_network.message || '当前未连接网络或 Wi-Fi 已断开，已暂停节点故障告警';
    } else {
      offBar.classList.add('hidden');
    }
  }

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
  if (isDraggingUI) return;
  const eps = status.endpoints || [];
  const nodes = status.nodes || [];
  const groups = status.groups || [];
  const nodeById = {};
  nodes.forEach(n => { nodeById[n.node.id] = n; });
  const groupCountById = {};
  nodes.forEach(nr => {
    if (nr.node.group_id) {
      groupCountById[nr.node.group_id] = (groupCountById[nr.node.group_id] || 0) + 1;
    }
  });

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
  const isGroupBound = !!(fep.group_id && focused.group_name);
  const boundIds = focused.effective_node_ids || fep.node_ids || [];
  const unboundNodes = nodes.filter(nr => nr.node.enabled && !boundIds.includes(nr.node.id));

  const targetSelectHtml = `
    <div class="flow-target-wrap">
      <span class="flow-target-lbl">路由目标</span>
      <select class="flow-target-select" data-ep-target-select="${esc(fep.id)}" title="为当前端口指定具体节点队列，或直接指定一个节点分组按组内顺序自动路由">
        <option value="" ${!isGroupBound ? 'selected' : ''}>指定节点（手动队列）</option>
        ${groups.length ? `
          <optgroup label="按分组排序自动路由">
            ${groups.map(g => `<option value="group:${esc(g.id)}" ${fep.group_id === g.id ? 'selected' : ''}>分组：${esc(g.name)}（${groupCountById[g.id] || 0} 节点）</option>`).join('')}
          </optgroup>` : ''}
      </select>
    </div>`;

  const headSummary = isGroupBound
    ? `${fep.listen}:${fep.port} · ${protoLabel(fep.protocol)} · 分组「${focused.group_name}」（${boundIds.length} 节点 · 按组内排序自动路由）`
    : `${fep.listen}:${fep.port} · ${protoLabel(fep.protocol)} · 已绑定 ${boundIds.length} 个节点`;

  document.getElementById('flowHead').innerHTML = `
    <div class="flow-head-title">
      <span>${esc(fep.name)}</span>
      <span class="mono muted small">${esc(headSummary)}</span>
    </div>
    ${targetSelectHtml}`;

  document.getElementById('flowEndpoints').innerHTML = eps.map(item => {
    const ep = item.endpoint;
    const isSel = ep.id === focused.endpoint.id;
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const dCls = !ep.enabled ? '' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn'));
    const tags = [protoLabel(ep.protocol), isLan ? t('ports.lan') : t('ports.local'), ep.auth?.enabled ? t('ports.authOn') : ''].filter(Boolean).join(' · ');
    return `
      <div class="flow-ep-box ${isSel ? 'selected' : ''} ${item.all_down ? 'all-down' : ''}" data-focus-ep="${esc(ep.id)}">
        <span class="dot ${dCls}"></span>
        <div class="flow-ep-body">
          <div class="flow-ep-top">
            <span>${esc(ep.name)}</span>
          </div>
          <div class="flow-ep-addr mono">${esc(ep.listen)}:${ep.port}</div>
          <div class="flow-ep-addr">${esc(tags)}</div>
          ${item.group_name ? `<div class="flow-ep-group-tag">分组 · ${esc(item.group_name)}</div>` : ''}
        </div>
      </div>`;
  }).join('');

  const hubLive = !!(status.core.running && fep.enabled && !focused.all_down && focused.active_node_id);
  const hubPillText = isGroupBound ? `分组 · ${focused.group_name}` : t('ports.inOrder');
  document.getElementById('flowCenter').innerHTML = `
    <div class="flow-hub ${hubLive ? 'is-live' : ''}" id="flowHub">
      <svg viewBox="0 0 24 24" width="22" height="22" fill="none">
        <rect width="24" height="24" rx="6" fill="currentColor"/>
        <path d="M7 8.5h4.2l1.8 3.5-1.8 3.5H7l1.8-3.5L7 8.5Z" fill="var(--mark-fg)"/>
        <circle cx="16.4" cy="12" r="2.2" fill="${focused.all_down ? '#ef4444' : (status.core.running ? '#22c55e' : '#a1a1aa')}"/>
      </svg>
      <div class="flow-hub-title">HS-PRX</div>
      <div class="flow-hub-addr mono">${esc(fep.listen)}:${fep.port}</div>
      <span class="flow-hub-pill">${esc(hubPillText)}</span>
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
    const opsHtml = isGroupBound
      ? `
        ${idx > 0 ? `<button class="chip-op" data-move-group="${esc(fep.group_id)}" data-move-idx="${idx}" data-move-dir="-1" title="上移分组内优先级">↑</button>` : ''}
        ${idx < boundIds.length - 1 ? `<button class="chip-op" data-move-group="${esc(fep.group_id)}" data-move-idx="${idx}" data-move-dir="1" title="下移分组内优先级">↓</button>` : ''}`
      : `
        ${idx > 0 ? `<button class="chip-op" data-move-ep="${esc(fep.id)}" data-move-idx="${idx}" data-move-dir="-1" title="上移优先级">↑</button>` : ''}
        ${idx < boundIds.length - 1 ? `<button class="chip-op" data-move-ep="${esc(fep.id)}" data-move-idx="${idx}" data-move-dir="1" title="下移优先级">↓</button>` : ''}
        <button class="chip-op" data-unbind-ep="${esc(fep.id)}" data-unbind-node="${esc(nid)}" title="解绑该节点">×</button>`;
    return `
      <div class="flow-node-row ${isActive ? 'is-active' : ''} ${isDown ? 'is-down' : ''}" data-select-ep="${esc(fep.id)}" data-select-node="${esc(nid)}" data-flow-node="${esc(nid)}" data-flow-state="${isActive ? 'active' : (isDown ? 'down' : 'idle')}" title="${esc(fmtNodeTooltip(nr.health))}">
        <div class="flow-node-left">
          <span class="${leadDot}"></span>
          <span class="flow-node-rank mono">#${idx + 1}</span>
          ${nodeFlagHtml(nr.health, '', nr.node.country_code)}
          <span class="flow-node-name">${esc(nr.node.name)}</span>
          <span class="flow-node-host mono">${esc(nr.node.server)}:${nr.node.port}</span>
        </div>
        <div class="flow-node-right">
          <span class="flow-node-state mono">${esc(stateText)}</span>
          <span class="node-ops">${opsHtml}</span>
        </div>
      </div>`;
  }).join('');

  let flowNodesFooter = '';
  if (isGroupBound) {
    flowNodesFooter = `
      <div class="flow-group-bar">
        <span class="flow-group-bar-left">跟随分组「<b>${esc(focused.group_name)}</b>」节点排序自动路由与故障转移</span>
        <button type="button" class="ghost-text small" data-jump-group="${esc(fep.group_id)}">管理分组排序 ›</button>
      </div>`;
  } else if (unboundNodes.length > 0) {
    flowNodesFooter = `
      <select class="flow-bind-select" data-bind-select="${esc(fep.id)}">
        <option value="">${esc(t('ports.bindAdd'))}</option>
        ${unboundNodes.map(nr => {
          const ft = countryFlagText(nr.health.country_code || nr.node.country_code, nr.health.country_flag);
          return `<option value="${esc(nr.node.id)}">${esc((ft ? ft + ' ' : '') + nr.node.name)}</option>`;
        }).join('')}
      </select>`;
  }

  const emptyNodesHtml = isGroupBound
    ? `<div class="empty">分组「${esc(focused.group_name)}」内暂无节点，请前往「节点」页将节点拖入该分组</div>`
    : `<div class="empty">${esc(t('ports.noNodes'))}</div>`;

  document.getElementById('flowNodes').innerHTML =
    (nodeRowsHtml || emptyNodesHtml) + flowNodesFooter;

  const activeNr = focused.active_node_id ? nodeById[focused.active_node_id] : null;
  let leadHtml = esc(isGroupBound ? `分组「${focused.group_name}」暂无可用节点` : t('ports.noNodes'));
  if (focused.all_down) {
    leadHtml = esc(`${fep.name} (:${fep.port}) · ${t('ports.allDown')}`);
  } else if (activeNr) {
    const aCC = normalizeCountryCodeClient(activeNr.health.country_code || activeNr.node.country_code);
    const flHtml = (aCC || activeNr.health.country_flag)
      ? countryFlagHtml(aCC, activeNr.health.country_flag, 'sm inline')
      : '';
    const l = activeNr.health.latency_ms > 0 ? `（${activeNr.health.latency_ms} ms）` : '';
    const grpNote = isGroupBound ? `（分组「${focused.group_name}」）` : '';
    leadHtml = `${esc(`${fep.name} (:${fep.port})${grpNote} 当前由 `)}${flHtml}${esc(`${activeNr.node.name}${l} 承载流量`)}`;
  }
  const evs = (status.recent_events || []).slice(0, 3);
  const healthyNodes = nodes.filter(nr => nr.health.status === 'healthy').length;
  const downPorts = eps.filter(e => e.all_down).length;
  const stSummary = status.stats || {};

  document.getElementById('flowFoot').innerHTML = `
    <div class="flow-trace">
      <div class="flow-trace-lead">${leadHtml}</div>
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
    const epNodeCC = activeNrForEp ? normalizeCountryCodeClient(activeNrForEp.health.country_code || activeNrForEp.node.country_code) : '';
    const activeFlagHtml = activeNrForEp && (epNodeCC || activeNrForEp.health.country_flag)
      ? countryFlagHtml(epNodeCC, activeNrForEp.health.country_flag, 'xs inline')
      : '';
    const activeNameHtml = item.active_node_name
      ? `${activeFlagHtml}${esc(item.active_node_name)}`
      : esc(item.all_down ? t('ports.allDown') : (item.group_name ? `分组「${item.group_name}」暂无节点` : t('ports.noNodes')));
    const subPartsHtml = [
      esc(protoLabel(ep.protocol)),
      esc(isLan ? t('ports.lan') : t('ports.local')),
      ep.auth?.enabled ? esc(t('ports.authOn')) : '',
      ep.enabled ? activeNameHtml : esc(t('ports.disabled'))
    ].filter(Boolean).join(' · ');

    return `
      <div class="group-row clickable ${item.all_down ? 'all-down' : ''}" data-focus-ep="${esc(ep.id)}" data-sort-id="${esc(ep.id)}">
        <div class="row-leading">
          ${canSortPorts ? `<span class="drag-handle" data-stop-prop="1" title="上下拖动调整端口顺序">${DRAG_HANDLE_SVG}</span>` : ''}
          <span class="dot ${dCls}"></span>
          <span class="row-icon ${item.all_down ? 'down' : ''}">${protoIcon}</span>
          <div class="row-main">
            <div class="row-title">
              <span class="mono">${esc(ep.listen)}:${ep.port}</span>
              <span>${esc(ep.name)}</span>
              ${item.group_name ? `<span class="pill-badge group-badge">分组 · ${esc(item.group_name)}</span>` : ''}
              ${ep.auth?.enabled ? `<span class="pill-badge ok">${esc(t('ports.authOn'))}</span>` : ''}
              ${item.all_down ? `<span class="pill-badge down">${esc(t('ports.allDown'))}</span>` : ''}
            </div>
            <div class="row-sub">
              <span>${subPartsHtml}</span>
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

function renderNodeRowHtml(nr, eps, prog, rankIdx = -1, allowDrag = true) {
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

  const isManualGeo = h.geo_source === 'manual' || !!n.country_code;
  const geoMeta = h.country_name
    ? `${h.country_name}${isManualGeo ? ' (手动)' : (h.exit_ip ? ` (${h.exit_ip})` : '')}`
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
    .filter(e => !e.endpoint.group_id && (e.endpoint.node_ids || []).includes(n.id))
    .map(e => `<span class="pill-badge mono">:${e.endpoint.port}</span>`)
    .join('');

  const countryCode = normalizeCountryCodeClient(h.country_code || n.country_code);
  const hasFlag = !!(countryCode || h.country_flag);
  const tipPrefix = countryFlagText(countryCode, h.country_flag);
  const flagTip = hasFlag
    ? `${tipPrefix ? tipPrefix + ' ' : ''}${h.country_name || countryCode}${isManualGeo ? ' · 手动指定' : (h.exit_ip ? ` · ${h.geo_source === 'server' ? '服务器 IP' : '出口 IP'} ${h.exit_ip}` : '')}（点击修改国家代码）`
    : '未获取到国家信息 · 点击选择或搜索国家代码';

  return `
    <div class="group-row clickable node-item-row" data-node-id="${esc(n.id)}" data-node-group="${esc(n.group_id || '')}">
      <div class="row-leading">
        ${allowDrag ? `<span class="drag-handle node-drag-handle" title="上下拖动排序，或拖入其他分组">${DRAG_HANDLE_SVG}</span>` : ''}
        <span class="dot ${dotClass(h.status)}"></span>
        ${rankIdx >= 0 ? `<span class="node-rank-tag mono">#${rankIdx + 1}</span>` : ''}
        <button type="button" class="row-flag clickable ${isDown ? 'down' : ''} ${hasFlag ? '' : 'is-unknown'} ${isManualGeo && hasFlag ? 'is-manual' : ''}" data-pick-country="${esc(n.id)}" title="${esc(flagTip)}" aria-label="${esc(flagTip)}">${hasFlag ? renderFlagGraphic(countryCode, h.country_flag) : '🌐'}</button>
        <div class="row-main" data-edit-node="${esc(n.id)}">
          <div class="row-title">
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
}

function attachNodesCrossGroupDrag(rootEl) {
  if (!rootEl || rootEl.dataset.crossDragWired === '1') return;
  rootEl.dataset.crossDragWired = '1';

  let draggingEl = null;
  let origGroup = '';
  let targetList = null;
  let targetRow = null;
  let insertAfter = false;
  let pointerId = null;

  const clearDropState = () => {
    rootEl.querySelectorAll('.node-item-row.drop-before, .node-item-row.drop-after').forEach(el => {
      el.classList.remove('drop-before', 'drop-after');
    });
    rootEl.querySelectorAll('.node-drop-list.is-drop-target').forEach(el => {
      el.classList.remove('is-drop-target');
    });
  };

  rootEl.addEventListener('pointerdown', e => {
    const handle = e.target.closest('.node-drag-handle');
    if (!handle || e.button !== 0) return;
    const row = handle.closest('.node-item-row[data-node-id]');
    if (!row || !rootEl.contains(row)) return;
    const totalRows = rootEl.querySelectorAll('.node-item-row[data-node-id]').length;
    const totalLists = rootEl.querySelectorAll('.node-drop-list[data-drop-group]').length;
    if (totalRows < 2 && totalLists < 2) return;

    e.preventDefault();
    e.stopPropagation();
    isDraggingUI = true;
    draggingEl = row;
    origGroup = row.dataset.nodeGroup || '';
    targetList = null;
    targetRow = null;
    insertAfter = false;
    pointerId = e.pointerId;
    draggingEl.classList.add('is-dragging');
    rootEl.classList.add('is-node-dragging');
    try { handle.setPointerCapture(pointerId); } catch {}
  });

  rootEl.addEventListener('pointermove', e => {
    if (!draggingEl) return;
    e.preventDefault();
    clearDropState();
    targetList = null;
    targetRow = null;

    const y = e.clientY;
    // Gentle edge auto-scroll when dragging across tall group lists.
    if (y < 76) {
      window.scrollBy(0, -12);
    } else if (y > window.innerHeight - 76) {
      window.scrollBy(0, 12);
    }

    // Locate hovered group card / drop list (works even over group headers or empty dropzones).
    const cards = Array.from(rootEl.querySelectorAll('.node-group-card'));
    if (cards.length) {
      for (const card of cards) {
        const r = card.getBoundingClientRect();
        if (r.height === 0) continue;
        if (y >= r.top - 6 && y <= r.bottom + 6) {
          if (card.classList.contains('is-collapsed') && card.dataset.groupId) {
            collapsedNodeGroups.delete(card.dataset.groupId);
            card.classList.remove('is-collapsed');
          }
          targetList = card.querySelector('.node-drop-list[data-drop-group]');
          break;
        }
      }
    }
    if (!targetList) {
      const lists = Array.from(rootEl.querySelectorAll('.node-drop-list[data-drop-group]')).filter(el => el.getBoundingClientRect().height > 0);
      for (const list of lists) {
        const r = list.getBoundingClientRect();
        if (y >= r.top - 10 && y <= r.bottom + 10) {
          targetList = list;
          break;
        }
      }
      if (!targetList && lists.length) {
        if (y < lists[0].getBoundingClientRect().top) {
          targetList = lists[0];
        } else if (y > lists[lists.length - 1].getBoundingClientRect().bottom) {
          targetList = lists[lists.length - 1];
        }
      }
    }
    if (!targetList) return;

    const rows = Array.from(targetList.querySelectorAll('.node-item-row[data-node-id]')).filter(el => el !== draggingEl);
    for (const row of rows) {
      const r = row.getBoundingClientRect();
      if (y >= r.top - 6 && y <= r.bottom + 6) {
        targetRow = row;
        insertAfter = y > r.top + r.height / 2;
        row.classList.add(insertAfter ? 'drop-after' : 'drop-before');
        break;
      }
    }
    if (!targetRow) {
      if (rows.length > 0) {
        const first = rows[0];
        const last = rows[rows.length - 1];
        if (y < first.getBoundingClientRect().top) {
          targetRow = first;
          insertAfter = false;
          first.classList.add('drop-before');
        } else {
          targetRow = last;
          insertAfter = true;
          last.classList.add('drop-after');
        }
      } else {
        targetList.classList.add('is-drop-target');
      }
    }
  });

  const finishDrag = async () => {
    if (!draggingEl) return;
    const moved = draggingEl;
    const prevGroup = origGroup;
    const dropList = targetList;
    const refRow = targetRow;
    const after = insertAfter;

    moved.classList.remove('is-dragging');
    rootEl.classList.remove('is-node-dragging');
    clearDropState();
    draggingEl = null;
    targetList = null;
    targetRow = null;
    pointerId = null;
    isDraggingUI = false;

    if (!dropList) return;
    const nextGroup = dropList.dataset.dropGroup || '';

    if (refRow && refRow !== moved && dropList.contains(refRow)) {
      if (after) {
        refRow.after(moved);
      } else {
        refRow.before(moved);
      }
    } else if (moved.parentElement !== dropList) {
      const emptyEl = dropList.querySelector('.node-group-empty');
      if (emptyEl) emptyEl.remove();
      dropList.appendChild(moved);
    }
    moved.dataset.nodeGroup = nextGroup;

    // Collect canonical node order + group assignments across all drop lists.
    const nextPayload = [];
    rootEl.querySelectorAll('.node-drop-list[data-drop-group]').forEach(listEl => {
      const gid = listEl.dataset.dropGroup || '';
      listEl.querySelectorAll('.node-item-row[data-node-id]').forEach(rowEl => {
        nextPayload.push({ id: rowEl.dataset.nodeId, group_id: gid });
      });
    });

    const curNodes = (status && status.nodes) || [];
    if (nextPayload.length !== curNodes.length) {
      await refresh();
      return;
    }
    const changed = nextPayload.some((item, idx) =>
      item.id !== curNodes[idx].node.id || (item.group_id || '') !== (curNodes[idx].node.group_id || '')
    );
    if (!changed) {
      renderNodes();
      return;
    }

    try {
      await api('POST', '/api/nodes/reorder', { nodes: nextPayload });
      if (nextGroup !== prevGroup) {
        const gObj = ((status && status.groups) || []).find(g => g.id === nextGroup);
        toast(gObj ? `已移入分组「${gObj.name}」并同步路由排序` : '已移回「未分组」');
      } else {
        toast('已更新节点顺序');
      }
      await refresh();
    } catch (err) {
      toast(err.message);
      await refresh();
    }
  };

  rootEl.addEventListener('pointerup', finishDrag);
  rootEl.addEventListener('pointercancel', finishDrag);
}

function renderNodes() {
  if (isDraggingUI) return;
  const wrap = document.getElementById('nodesList');
  const list = status.nodes || [];
  const groups = status.groups || [];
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

  if (!list.length && !groups.length) {
    wrap.innerHTML = `<div class="surface empty">${esc(t('nodes.empty'))}</div>`;
    return;
  }

  // No groups yet: render clean single surface list with node drag-reorder & clickable country icons.
  if (!groups.length) {
    const canDrag = list.length > 1;
    wrap.innerHTML = `
      <div class="surface group-list node-drop-list" data-drop-group="">
        ${list.map(nr => renderNodeRowHtml(nr, eps, prog, -1, canDrag)).join('')}
      </div>`;
    attachNodesCrossGroupDrag(wrap);
    return;
  }

  const groupIdSet = new Set(groups.map(g => g.id));
  const membersByGroup = {};
  groups.forEach(g => { membersByGroup[g.id] = []; });
  const ungrouped = [];
  list.forEach(nr => {
    const gid = nr.node.group_id || '';
    if (gid && groupIdSet.has(gid)) {
      membersByGroup[gid].push(nr);
    } else {
      ungrouped.push(nr);
    }
  });

  const canDragGroups = groups.length > 1;
  const groupsHtml = groups.map(g => {
    const members = membersByGroup[g.id] || [];
    const onlineCnt = members.filter(nr => nr.health.status === 'healthy').length;
    const collapsed = collapsedNodeGroups.has(g.id);
    const boundPortBadges = eps
      .filter(e => e.endpoint.group_id === g.id)
      .map(e => `<span class="pill-badge ok mono" title="端口 ${esc(e.endpoint.name)} 已直接绑定该分组">绑定 :${e.endpoint.port}</span>`)
      .join('');
    const rowsHtml = members.length
      ? members.map((nr, idx) => renderNodeRowHtml(nr, eps, prog, idx, true)).join('')
      : `<div class="node-group-empty">暂无节点，可将节点拖动到此处，或点击右侧「编辑分组」归类节点</div>`;
    return `
      <div class="surface node-group-card ${collapsed ? 'is-collapsed' : ''}" data-group-id="${esc(g.id)}" data-sort-id="${esc(g.id)}">
        <div class="node-group-head">
          <div class="node-group-head-left">
            ${canDragGroups ? `<span class="drag-handle group-drag-handle" title="上下拖动调整分组顺序">${DRAG_HANDLE_SVG}</span>` : ''}
            <button type="button" class="node-group-toggle" data-toggle-group="${esc(g.id)}" aria-expanded="${collapsed ? 'false' : 'true'}">
              <span class="node-group-chev">${CHEVRON_SVG}</span>
              <span class="node-group-name">${esc(g.name)}</span>
            </button>
            <span class="pill-badge mono">${members.length} 节点</span>
            ${members.length > 0 ? `<span class="pill-badge ${onlineCnt > 0 ? 'ok' : ''} mono">${onlineCnt}/${members.length} 在线</span>` : ''}
            ${boundPortBadges}
          </div>
          <div class="node-group-head-right">
            <button type="button" class="ghost-text small" data-edit-group="${esc(g.id)}">编辑分组</button>
            <button type="button" class="ghost-text small danger" data-del-group="${esc(g.id)}">删除</button>
          </div>
        </div>
        <div class="node-group-body">
          <div class="node-group-body-inner">
            <div class="group-list node-drop-list" data-drop-group="${esc(g.id)}">${rowsHtml}</div>
          </div>
        </div>
      </div>`;
  }).join('');

  const ungroupedCollapsed = collapsedNodeGroups.has('__ungrouped__');
  const ungroupedHtml = `
    <div class="surface node-group-card is-ungrouped ${ungrouped.length === 0 ? 'is-ungrouped-hidden' : ''} ${ungroupedCollapsed ? 'is-collapsed' : ''}" data-group-id="">
      <div class="node-group-head">
        <div class="node-group-head-left">
          <button type="button" class="node-group-toggle" data-toggle-group="__ungrouped__" aria-expanded="${ungroupedCollapsed ? 'false' : 'true'}">
            <span class="node-group-chev">${CHEVRON_SVG}</span>
            <span class="node-group-name">未分组</span>
          </button>
          <span class="pill-badge mono">${ungrouped.length} 节点</span>
          <span class="small muted">拖动节点 ⋮⋮ 可归入上方分组或调整顺序</span>
        </div>
      </div>
      <div class="node-group-body">
        <div class="node-group-body-inner">
          <div class="group-list node-drop-list" data-drop-group="">
            ${ungrouped.length
              ? ungrouped.map(nr => renderNodeRowHtml(nr, eps, prog, -1, true)).join('')
              : `<div class="node-group-empty">拖动节点到此处移出分组</div>`}
          </div>
        </div>
      </div>
    </div>`;

  wrap.innerHTML = `<div class="node-groups-sortable" id="nodeGroupsSortable">${groupsHtml}</div>${ungroupedHtml}`;

  const groupsSortEl = document.getElementById('nodeGroupsSortable');
  if (groupsSortEl) {
    attachVerticalDragSort(groupsSortEl, '.node-group-card[data-sort-id]', async orderedGroupIds => {
      try {
        await api('POST', '/api/groups/reorder', { group_ids: orderedGroupIds });
        toast('已更新分组顺序');
        await refresh();
      } catch (err) {
        toast(err.message);
        await refresh();
      }
    }, '.group-drag-handle');
  }

  attachNodesCrossGroupDrag(wrap);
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

  // Node usage ranking (prefixed with offline vector country flags)
  const flagInfoByNodeId = {};
  ((status && status.nodes) || []).forEach(nr => {
    const cc = normalizeCountryCodeClient((nr.health && nr.health.country_code) || (nr.node && nr.node.country_code));
    const fl = (nr.health && nr.health.country_flag) || '';
    if (cc || fl) {
      flagInfoByNodeId[nr.node.id] = { code: cc, flag: fl };
    }
  });
  const nodeList = Array.isArray(r.nodes) ? r.nodes : [];
  const nodeMax = nodeList.length ? Math.max(nodeList[0].total_bytes, 1) : 1;
  document.getElementById('statsNodeRank').innerHTML = nodeList.length
    ? nodeList.slice(0, 8).map(n => {
        const pct = Math.max(3, Math.round((n.total_bytes / nodeMax) * 100));
        const fi = flagInfoByNodeId[n.node_id];
        const flHtml = fi ? countryFlagHtml(fi.code, fi.flag, 'sm inline') : '';
        return `
          <div class="rank-item">
            <div class="rank-top">
              <span class="rank-name">${flHtml}${esc(n.node_name || n.node_id)}</span>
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

const COUNTRY_SEARCH_ALIASES = {
  uk: 'GB',
  england: 'GB',
  britain: 'GB',
  usa: 'US',
  america: 'US',
  hongkong: 'HK',
  taiwan: 'TW',
  tw: 'TW',
  taipei: 'TW',
  singapore: 'SG',
  japan: 'JP',
  korea: 'KR',
  china: 'CN',
  germany: 'DE',
  france: 'FR',
  holland: 'NL',
  netherlands: 'NL',
  canada: 'CA',
  australia: 'AU',
  russia: 'RU'
};

const FALLBACK_COUNTRIES = [
  { code: 'HK', name_zh: '中国香港', name_en: 'Hong Kong', flag: '🇭🇰', popular: true },
  { code: 'JP', name_zh: '日本', name_en: 'Japan', flag: '🇯🇵', popular: true },
  { code: 'SG', name_zh: '新加坡', name_en: 'Singapore', flag: '🇸🇬', popular: true },
  { code: 'US', name_zh: '美国', name_en: 'United States', flag: '🇺🇸', popular: true },
  { code: 'TW', name_zh: '中国台湾', name_en: 'Taiwan', flag: '🇹🇼', popular: true },
  { code: 'KR', name_zh: '韩国', name_en: 'South Korea', flag: '🇰🇷', popular: true },
  { code: 'GB', name_zh: '英国', name_en: 'United Kingdom', flag: '🇬🇧', popular: true },
  { code: 'DE', name_zh: '德国', name_en: 'Germany', flag: '🇩🇪', popular: true },
  { code: 'NL', name_zh: '荷兰', name_en: 'Netherlands', flag: '🇳🇱', popular: true },
  { code: 'FR', name_zh: '法国', name_en: 'France', flag: '🇫🇷', popular: true },
  { code: 'CA', name_zh: '加拿大', name_en: 'Canada', flag: '🇨🇦', popular: true },
  { code: 'AU', name_zh: '澳大利亚', name_en: 'Australia', flag: '🇦🇺', popular: true },
  { code: 'MO', name_zh: '中国澳门', name_en: 'Macau', flag: '🇲🇴', popular: true },
  { code: 'CN', name_zh: '中国大陆', name_en: 'China', flag: '🇨🇳', popular: true }
];

function codeToFlagEmoji(raw) {
  const c = String(raw || '').trim().toUpperCase();
  const norm = c === 'UK' ? 'GB' : c;
  if (!/^[A-Z]{2}$/.test(norm)) return '';
  if (['XX', 'ZZ', 'T1', 'A1', 'A2', 'O1'].includes(norm)) return '';
  return String.fromCodePoint(0x1F1E6 + (norm.charCodeAt(0) - 65), 0x1F1E6 + (norm.charCodeAt(1) - 65));
}

async function loadCountryCatalog() {
  if (Array.isArray(countryCatalogCache) && countryCatalogCache.length) {
    return countryCatalogCache;
  }
  try {
    const list = await api('GET', '/api/geo/countries');
    if (Array.isArray(list) && list.length) {
      countryCatalogCache = list;
      return list;
    }
  } catch {}
  return FALLBACK_COUNTRIES;
}

async function showCountryPickerModal(nodeId) {
  const nr = ((status && status.nodes) || []).find(x => x.node.id === nodeId);
  if (!nr) return;
  const catalog = await loadCountryCatalog();
  const n = nr.node;
  const h = nr.health || {};
  const curCode = (n.country_code || h.country_code || '').toUpperCase();
  const isManual = !!n.country_code;

  const curFlagHtml = curCode ? countryFlagHtml(curCode, h.country_flag || codeToFlagEmoji(curCode), 'sm inline') : '';
  const statusLineHtml = isManual
    ? `<span>当前手动指定：<b>${curFlagHtml}${esc(h.country_name || curCode)} (${esc(curCode)})</b></span>
       <button type="button" class="btn sm" id="countryResetAutoBtn">恢复自动识别</button>`
    : (curCode
      ? `<span>当前自动识别：<b>${curFlagHtml}${esc(h.country_name || curCode)} (${esc(curCode)})</b> · 点击下方可手动覆盖</span>`
      : `<span>当前未获取到国家信息，请选择或搜索 2 位 ISO 国家代码（如 US、HK、JP、TW）</span>`);

  openModal(`选择国家 / 地区 · ${n.name}`, `
    <div class="country-picker-top">
      <input type="text" id="countrySearchInput" class="country-search-input" placeholder="搜索国家代码、中文或英文（如 US、美国、香港、台湾、Japan、SG）…" autocomplete="off" />
      <div class="country-picker-status">${statusLineHtml}</div>
    </div>
    <div class="country-picker-list" id="countryPickerList"></div>
    <div class="modal-foot">
      <button type="button" class="btn sm" onclick="closeModal()">关闭</button>
    </div>`);

  const searchInput = document.getElementById('countrySearchInput');
  const listEl = document.getElementById('countryPickerList');

  const applyCountry = async code => {
    try {
      const res = await api('PUT', `/api/nodes/${encodeURIComponent(nodeId)}/country`, { country_code: code });
      closeModal();
      if (code) {
        const ft = countryFlagText(res.country_code, res.country_flag);
        toast(`已将「${n.name}」设为 ${ft ? ft + ' ' : ''}${res.country_name || res.country_code} (${res.country_code})`);
      } else {
        toast(`「${n.name}」已恢复自动识别国家信息`);
      }
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  };

  const resetBtn = document.getElementById('countryResetAutoBtn');
  if (resetBtn) {
    resetBtn.addEventListener('click', () => applyCountry(''));
  }

  const renderItem = c => `
    <button type="button" class="country-item ${curCode === c.code ? 'is-selected' : ''}" data-choose-country="${esc(c.code)}">
      <div class="country-item-left">
        <span class="country-item-flag">${renderFlagGraphic(c.code, c.flag)}</span>
        <div class="country-item-names">
          <span class="country-item-zh">${esc(c.name_zh)}</span>
          <span class="country-item-en">${esc(c.name_en)}</span>
        </div>
      </div>
      <span class="country-item-code mono">${esc(c.code)}</span>
    </button>`;

  let lastFiltered = [];
  const renderList = query => {
    const raw = String(query || '').trim();
    const low = raw.toLowerCase();
    if (!low) {
      const popular = catalog.filter(c => c.popular);
      const others = catalog.filter(c => !c.popular);
      lastFiltered = [...popular, ...others];
      listEl.innerHTML = `
        <div class="country-section-label">常用地区</div>
        <div class="country-grid">${popular.map(renderItem).join('')}</div>
        ${others.length ? `
          <div class="country-section-label">全部国家 / 地区（A–Z）</div>
          <div class="country-grid">${others.map(renderItem).join('')}</div>` : ''}`;
      return;
    }

    const aliasCode = COUNTRY_SEARCH_ALIASES[low.replace(/\s+/g, '')] || '';
    const upper = raw.toUpperCase();
    const normUpper = upper === 'UK' ? 'GB' : upper;

    const scored = [];
    for (const c of catalog) {
      let score = 0;
      if (c.code === normUpper || (aliasCode && c.code === aliasCode)) {
        score = 100;
      } else if (c.code.startsWith(normUpper)) {
        score = 80;
      } else if (c.name_zh.toLowerCase().includes(low)) {
        score = c.name_zh.toLowerCase().startsWith(low) ? 75 : 65;
      } else if (c.name_en.toLowerCase().includes(low)) {
        score = c.name_en.toLowerCase().startsWith(low) ? 70 : 55;
      }
      if (score > 0) {
        scored.push({ c, score });
      }
    }
    scored.sort((a, b) => b.score - a.score || (b.c.popular ? 1 : 0) - (a.c.popular ? 1 : 0) || a.c.code.localeCompare(b.c.code));
    lastFiltered = scored.map(x => x.c);

    // Allow direct custom valid 2-letter ISO code if not already present.
    const customFlag = codeToFlagEmoji(normUpper);
    if (customFlag && !lastFiltered.some(c => c.code === normUpper)) {
      lastFiltered.unshift({ code: normUpper, name_zh: `使用国家代码 ${normUpper}`, name_en: 'ISO 3166-1 alpha-2', flag: customFlag });
    }

    if (!lastFiltered.length) {
      listEl.innerHTML = `<div class="empty" style="padding:20px;">未找到匹配「${esc(raw)}」的国家或地区，请尝试 2 位 ISO 国家代码（如 US、HK、JP、SG）</div>`;
      return;
    }
    listEl.innerHTML = `
      <div class="country-section-label">匹配结果（${lastFiltered.length}）</div>
      <div class="country-grid">${lastFiltered.map(renderItem).join('')}</div>`;
  };

  renderList('');
  searchInput.addEventListener('input', () => renderList(searchInput.value));
  searchInput.addEventListener('keydown', e => {
    if (e.key === 'Enter' && lastFiltered.length > 0) {
      e.preventDefault();
      applyCountry(lastFiltered[0].code);
    }
  });
  listEl.addEventListener('click', e => {
    const btn = e.target.closest('[data-choose-country]');
    if (!btn) return;
    applyCountry(btn.dataset.chooseCountry);
  });
  setTimeout(() => searchInput.focus(), 40);
}

function showGroupModal(group) {
  const isEdit = !!group;
  const nodes = status.nodes || [];
  const groups = status.groups || [];
  const groupNameById = {};
  groups.forEach(g => { groupNameById[g.id] = g.name; });

  const curMembers = isEdit ? nodes.filter(nr => nr.node.group_id === group.id) : [];
  const curMemberSet = new Set(curMembers.map(nr => nr.node.id));
  const orderedNodes = [
    ...curMembers,
    ...nodes.filter(nr => !curMemberSet.has(nr.node.id))
  ];

  // Build quick-select country chips for effortless grouping (e.g. one-click select all 🇺🇸 US nodes).
  const byCountry = {};
  nodes.forEach(nr => {
    const cc = (nr.node.country_code || nr.health.country_code || '').toUpperCase();
    if (!cc) return;
    if (!byCountry[cc]) {
      byCountry[cc] = {
        code: cc,
        flag: nr.health.country_flag || codeToFlagEmoji(cc),
        name: nr.health.country_name || cc,
        ids: []
      };
    }
    byCountry[cc].ids.push(nr.node.id);
  });
  const countryBuckets = Object.values(byCountry).sort((a, b) => b.ids.length - a.ids.length);

  const quickChipsHtml = countryBuckets.length ? `
    <div class="quick-flag-chips" id="grpQuickChips">
      <span class="small muted">按国家快选：</span>
      ${countryBuckets.map(b => `<button type="button" class="quick-flag-chip" data-quick-cc="${esc(b.code)}" title="勾选全部 ${esc(b.name)} 节点">${countryFlagHtml(b.code, b.flag, 'sm')} ${esc(b.code)} (${b.ids.length})</button>`).join('')}
    </div>` : '';

  const nodeSortableRows = orderedNodes.map(nr => {
    const chk = curMemberSet.has(nr.node.id);
    const otherGrp = nr.node.group_id && (!isEdit || nr.node.group_id !== group.id) ? groupNameById[nr.node.group_id] : '';
    const cc = (nr.node.country_code || nr.health.country_code || '').toUpperCase();
    return `
      <div class="sortable-item ${chk ? '' : 'is-unchecked'}" data-sort-id="${esc(nr.node.id)}" data-node-cc="${esc(cc)}">
        <div class="sortable-item-left">
          <span class="drag-handle" title="上下拖动调整分组内节点顺序">${DRAG_HANDLE_SVG}</span>
          <span class="rank-badge mono" data-rank-badge>—</span>
          ${nodeFlagHtml(nr.health, 'sm', nr.node.country_code)}
          <div class="sortable-item-meta">
            <span class="sortable-item-name">${esc(nr.node.name)}</span>
            ${otherGrp ? `<span class="pill-badge small">原属：${esc(otherGrp)}</span>` : `<span class="sortable-item-sub mono">${esc(nr.node.server)}:${nr.node.port}</span>`}
          </div>
        </div>
        <div class="sortable-item-right">
          <div class="order-btns">
            <button type="button" class="order-mini-btn" data-move-item="up" title="上移">↑</button>
            <button type="button" class="order-mini-btn" data-move-item="down" title="下移">↓</button>
          </div>
          <label class="switch ${chk ? 'is-on' : ''}">
            <input type="checkbox" name="grp_node_ids" value="${esc(nr.node.id)}" ${chk ? 'checked' : ''} />
            <span class="switch-track"></span>
          </label>
        </div>
      </div>`;
  }).join('');

  openModal(isEdit ? `编辑分组 · ${group.name}` : '新建节点分组', `
    <form id="groupForm" class="stack-sm">
      <label class="field">
        <span>分组名称</span>
        <input type="text" name="name" id="groupNameInput" value="${esc(isEdit ? group.name : '')}" placeholder="例如：US、日本、香港主力" required />
      </label>
      ${nodes.length ? `
      <div class="field">
        <div class="modal-section-head">
          <span>归入该分组的节点（按优先顺序路由）</span>
          <span class="modal-section-tip">上下拖动 ⋮⋮ 调整组内排序</span>
        </div>
        ${quickChipsHtml}
        <div class="sortable-list" id="groupNodesSortable">${nodeSortableRows}</div>
      </div>` : `<div class="small muted">创建分组后，可在节点页直接将节点拖动到该分组中。</div>`}
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="submit" class="btn sm primary">${isEdit ? '保存分组' : '创建分组'}</button>
      </div>
    </form>`);

  const sortEl = document.getElementById('groupNodesSortable');
  const syncBadges = () => {
    if (!sortEl) return;
    let rank = 0;
    const rows = Array.from(sortEl.querySelectorAll('.sortable-item'));
    rows.forEach((row, idx) => {
      const inp = row.querySelector('input[name="grp_node_ids"]');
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
  if (sortEl) {
    syncBadges();
    attachVerticalDragSort(sortEl, '.sortable-item', syncBadges);
    sortEl.addEventListener('change', syncBadges);
    sortEl.addEventListener('click', e => {
      const mv = e.target.closest('[data-move-item]');
      if (!mv) return;
      const item = mv.closest('.sortable-item');
      if (!item) return;
      if (mv.dataset.moveItem === 'up' && item.previousElementSibling) {
        item.previousElementSibling.before(item);
      } else if (mv.dataset.moveItem === 'down' && item.nextElementSibling) {
        item.nextElementSibling.after(item);
      }
      syncBadges();
    });
  }

  const chipsEl = document.getElementById('grpQuickChips');
  if (chipsEl && sortEl) {
    chipsEl.addEventListener('click', e => {
      const btn = e.target.closest('[data-quick-cc]');
      if (!btn) return;
      const cc = btn.dataset.quickCc;
      const nameInp = document.getElementById('groupNameInput');
      if (nameInp && !nameInp.value.trim()) {
        nameInp.value = cc;
      }
      const matchedRows = Array.from(sortEl.querySelectorAll(`.sortable-item[data-node-cc="${CSS.escape(cc)}"]`));
      const allChecked = matchedRows.every(r => r.querySelector('input[name="grp_node_ids"]')?.checked);
      matchedRows.forEach(r => {
        const inp = r.querySelector('input[name="grp_node_ids"]');
        if (inp) setSwitch(inp, !allChecked);
      });
      syncBadges();
    });
  }

  document.getElementById('groupForm').addEventListener('submit', async e => {
    e.preventDefault();
    const name = (document.getElementById('groupNameInput')?.value || '').trim();
    if (!name) {
      toast('分组名称不能为空');
      return;
    }
    const ordered = [];
    if (sortEl) {
      sortEl.querySelectorAll('.sortable-item').forEach(row => {
        const inp = row.querySelector('input[name="grp_node_ids"]');
        if (inp && inp.checked) ordered.push(inp.value);
      });
    }
    try {
      if (isEdit) {
        await api('PUT', `/api/groups/${encodeURIComponent(group.id)}`, { name, node_ids: ordered });
        toast(`已保存分组「${name}」`);
      } else {
        await api('POST', '/api/groups', { name, node_ids: ordered });
        toast(`已创建分组「${name}」`);
      }
      closeModal();
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  });
  setTimeout(() => document.getElementById('groupNameInput')?.focus(), 40);
}

function confirmDeleteGroup(groupId) {
  const g = ((status && status.groups) || []).find(x => x.id === groupId);
  if (!g) return;
  openModal(`删除分组 · ${g.name}`, `
    <div class="stack-sm">
      <div class="small muted">确认删除分组「<b>${esc(g.name)}</b>」？组内节点不会被删除，将自动移回「未分组」；已直接绑定该分组的代理端口将自动转为绑定这些节点，不会中断当前连接。</div>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="button" class="btn sm danger-outline" id="confirmDelGroupBtn">确认删除</button>
      </div>
    </div>`);
  document.getElementById('confirmDelGroupBtn').addEventListener('click', async () => {
    try {
      await api('DELETE', `/api/groups/${encodeURIComponent(groupId)}`);
      closeModal();
      toast(`已删除分组「${g.name}」`);
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  });
}

function jumpToGroup(groupId) {
  collapsedNodeGroups.delete(groupId);
  switchTab('nodes');
  requestAnimationFrame(() => {
    const card = document.querySelector(`.node-group-card[data-group-id="${CSS.escape(groupId)}"]`);
    if (card) {
      card.scrollIntoView({ behavior: 'smooth', block: 'center' });
      card.classList.add('is-highlighted');
      setTimeout(() => card.classList.remove('is-highlighted'), 1400);
    }
  });
}

function showEndpointModal(ep) {
  const isEdit = !!ep;
  const data = ep || {
    name: '',
    protocol: 'mixed',
    listen: '127.0.0.1',
    port: 23334,
    auth: { enabled: false, username: '', password: '' },
    group_id: '',
    node_ids: [],
    enabled: true
  };
  const nodes = status.nodes || [];
  const groups = status.groups || [];
  const nodeById = {};
  nodes.forEach(nr => { nodeById[nr.node.id] = nr; });

  const initialBindMode = data.group_id ? 'group' : 'nodes';
  const initialSelectedGroup = data.group_id || (groups[0] ? groups[0].id : '');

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
          ${nodeFlagHtml(nr.health, 'sm', nr.node.country_code)}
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

  const groupOptionsHtml = groups.length ? groups.map(g => {
    const members = nodes.filter(nr => nr.node.group_id === g.id);
    const isSel = initialSelectedGroup === g.id;
    const previewHtml = members.length
      ? members.slice(0, 6).map((nr, i) => {
          const mcc = normalizeCountryCodeClient(nr.health.country_code || nr.node.country_code);
          const mf = (mcc || nr.health.country_flag) ? countryFlagHtml(mcc, nr.health.country_flag, 'xs') : '';
          return `<span class="ep-group-node-chip"><span class="mono">#${i + 1}</span>${mf} ${esc(nr.node.name)}</span>`;
        }).join('') + (members.length > 6 ? `<span class="small muted">+${members.length - 6}</span>` : '')
      : `<span class="small muted">分组内暂无节点</span>`;
    return `
      <label class="ep-group-option ${isSel ? 'is-selected' : ''}" data-ep-group-opt="${esc(g.id)}">
        <div class="ep-group-option-head">
          <span class="ep-group-option-title">
            <input type="radio" name="group_id" value="${esc(g.id)}" ${isSel ? 'checked' : ''} />
            <span>${esc(g.name)}</span>
          </span>
          <span class="pill-badge mono">${members.length} 节点</span>
        </div>
        <div class="ep-group-preview">${previewHtml}</div>
      </label>`;
  }).join('') : `<div class="empty" style="padding:16px;">暂无节点分组，请先前往「节点」页点击「+ 新建分组」</div>`;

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

      <div class="field">
        <div class="modal-section-head">
          <span>代理路由方式</span>
          <div class="seg" id="epBindModeSeg">
            <button type="button" class="seg-btn ${initialBindMode === 'nodes' ? 'active' : ''}" data-bind-mode="nodes">指定节点</button>
            <button type="button" class="seg-btn ${initialBindMode === 'group' ? 'active' : ''}" data-bind-mode="group">指定分组</button>
          </div>
        </div>
        <div id="epBindNodesPane" class="${initialBindMode === 'nodes' ? '' : 'hidden'}">
          ${nodes.length ? `
            <div class="modal-section-head" style="margin-top:4px;">
              <span class="modal-section-tip">按优先级顺序自动故障转移</span>
              <span class="modal-section-tip">上下拖动 ⋮⋮ 调整节点顺序</span>
            </div>
            <div class="sortable-list" id="epNodesSortable">${nodeSortableRows}</div>` : `<div class="empty" style="padding:14px;">暂无节点</div>`}
        </div>
        <div id="epBindGroupPane" class="${initialBindMode === 'group' ? '' : 'hidden'}">
          <div class="modal-section-tip" style="margin:2px 0 6px;">指定分组后，端口将始终跟随该分组内的节点排序自动路由与故障转移</div>
          <div class="ep-group-picker" id="epGroupPicker">${groupOptionsHtml}</div>
        </div>
      </div>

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

  let bindMode = initialBindMode;
  const bindSegEl = document.getElementById('epBindModeSeg');
  const bindNodesPane = document.getElementById('epBindNodesPane');
  const bindGroupPane = document.getElementById('epBindGroupPane');
  if (bindSegEl) {
    bindSegEl.addEventListener('click', e => {
      const btn = e.target.closest('[data-bind-mode]');
      if (!btn) return;
      bindMode = btn.dataset.bindMode;
      bindSegEl.querySelectorAll('.seg-btn').forEach(b => b.classList.toggle('active', b === btn));
      bindNodesPane.classList.toggle('hidden', bindMode !== 'nodes');
      bindGroupPane.classList.toggle('hidden', bindMode !== 'group');
    });
  }
  const groupPickerEl = document.getElementById('epGroupPicker');
  if (groupPickerEl) {
    groupPickerEl.addEventListener('change', () => {
      groupPickerEl.querySelectorAll('.ep-group-option').forEach(opt => {
        const r = opt.querySelector('input[type="radio"]');
        opt.classList.toggle('is-selected', !!(r && r.checked));
      });
    });
  }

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

    let chosenGroupID = '';
    const ordered = [];
    if (bindMode === 'group') {
      chosenGroupID = String(fd.get('group_id') || '').trim();
      if (!chosenGroupID) {
        toast('请先选择一个节点分组，或切换回「指定节点」模式');
        return;
      }
    } else if (nodesSortEl) {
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
      group_id: chosenGroupID,
      node_ids: chosenGroupID ? [] : ordered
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
    group_id: '',
    country_code: '',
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
  const groups = status.groups || [];

  openModal(isEdit ? t('modal.editNode') : t('modal.addNode'), `
    <form id="nodeForm" class="stack-sm">
      <div class="form-grid">
        <label><span>${esc(t('form.name'))}</span><input type="text" name="name" value="${esc(data.name)}" placeholder="例如：香港-01" /></label>
        <label><span>${esc(t('form.server'))}</span><input type="text" name="server" class="mono" value="${esc(data.server)}" required /></label>
        <label><span>${esc(t('form.port'))}</span><input type="number" name="port" min="1" max="65535" class="mono" value="${data.port}" required /></label>
        <label><span>${esc(isEdit ? t('form.passwordKeep') : t('form.password'))}</span><input type="password" name="password" ${isEdit ? '' : 'required'} /></label>
        <label><span>${esc(t('form.sni'))}</span><input type="text" name="sni" class="mono" value="${esc(data.sni || '')}" /></label>
        <label><span>${esc(t('form.fp'))}</span><input type="text" name="fingerprint" class="mono" value="${esc(data.fingerprint || '')}" placeholder="chrome" /></label>
        <label><span>所属分组</span>
          <select name="group_id">
            <option value="" ${!data.group_id ? 'selected' : ''}>未分组</option>
            ${groups.map(g => `<option value="${esc(g.id)}" ${data.group_id === g.id ? 'selected' : ''}>${esc(g.name)}</option>`).join('')}
          </select>
        </label>
        <label><span>国家代码（留空自动识别）</span><input type="text" name="country_code" class="mono" maxlength="2" value="${esc(data.country_code || '')}" placeholder="如 US / HK / JP" /></label>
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
      group_id: (fd.get('group_id') || '').trim(),
      country_code: (fd.get('country_code') || '').trim().toUpperCase(),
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
  const groups = status.groups || [];
  openModal(t('modal.importNode'), `
    <form id="importForm" class="stack-sm">
      <label class="field">
        <span>${esc(t('form.importInput'))}</span>
        <textarea name="input" class="code-area" style="min-height:150px;" required placeholder="anytls://密码@服务器:443/?sni=域名#香港-01"></textarea>
      </label>
      ${groups.length ? `
        <label class="field"><span>导入后归入分组（可选）</span>
          <select name="group_id">
            <option value="">暂不分组</option>
            ${groups.map(g => `<option value="${esc(g.id)}">${esc(g.name)}</option>`).join('')}
          </select>
        </label>` : ''}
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
        group_id: fd.get('group_id') || '',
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
    if (isHostOffline(status)) {
      toast(status.host_network.message || '当前本机未连接网络，恢复联网后将自动重测');
    } else {
      const list = (status && status.nodes) || [];
      const okCount = list.filter(x => x.health.status === 'healthy').length;
      toast(`已刷新：${okCount}/${list.length} 个节点在线`);
    }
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
      await fetchAuthInfo();
      status = await api('GET', '/api/status');
      renderAll();
      if (!IS_POPOVER) {
        if (initTab) switchTab(initTab);
        if (isDesktopClient() || (status && status.capabilities && status.capabilities.web_daemon_system)) {
          refreshDaemonStatus();
        }
        if (isDesktopClient()) {
          refreshNotifyPermission();
        }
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

const webCopyUrlBtn = document.getElementById('webCopyUrlBtn');
if (webCopyUrlBtn) {
  webCopyUrlBtn.addEventListener('click', () => {
    if (!status) return;
    copyText(buildAccessibleWebURL(status.api_listen));
  });
}

const webUiEnabledSwitch = document.getElementById('webUiEnabledSwitch');
if (webUiEnabledSwitch) {
  webUiEnabledSwitch.addEventListener('change', async e => {
    if (!status) return;
    const wantOn = e.target.checked;
    const applyToggle = async enabled => {
      try {
        await api('PUT', '/api/web', { enabled });
        if (!enabled && !isDesktopClient()) {
          if (sseSource) {
            sseSource.close();
            sseSource = null;
          }
          toast('已关闭外部 Web 管理界面，当前页面即将失效');
          setTimeout(() => window.location.reload(), 650);
          return;
        }
        toast(enabled
          ? '已开启 Web 管理界面（可通过浏览器访问）'
          : '已关闭 Web 管理界面（桌面客户端与命令行不受影响）');
        await refresh();
      } catch (err) {
        setSwitch(webUiEnabledSwitch, !!status.web_ui_enabled);
        toast(err.message);
      }
    };

    if (!wantOn && !isDesktopClient()) {
      setSwitch(webUiEnabledSwitch, true);
      openModal('确认关闭 Web 管理界面', `
        <div class="stack">
          <div class="small muted" style="line-height:1.6;">
            关闭后，外部浏览器将立即无法访问管理页面。如需重新开启，请在桌面客户端「设置」中打开开关，或在本机终端执行 <code class="mono">hs-prx web on</code>。
          </div>
          <div class="form-footer">
            <button type="button" class="btn" id="cancelWebOffBtn">取消</button>
            <button type="button" class="btn danger-outline" id="confirmWebOffBtn">确认关闭</button>
          </div>
        </div>
      `);
      document.getElementById('cancelWebOffBtn').addEventListener('click', closeModal);
      document.getElementById('confirmWebOffBtn').addEventListener('click', async () => {
        closeModal();
        await applyToggle(false);
      });
      return;
    }

    await applyToggle(wantOn);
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
document.getElementById('addGroupBtn').addEventListener('click', () => showGroupModal(null));
document.getElementById('addGroupFootBtn').addEventListener('click', () => showGroupModal(null));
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
    if (isHostOffline(status)) {
      toast(status.host_network.message || '当前本机未连接网络，恢复联网后将自动重测');
    } else {
      const list = (status && status.nodes) || [];
      const okCount = list.filter(x => x.health.status === 'healthy').length;
      toast(`真实延迟检测完成：${okCount}/${list.length} 个节点在线`);
    }
  } catch (err) {
    toast(err.message);
  } finally {
    if (btnEl) btnEl.classList.remove('is-spinning');
  }
}

document.getElementById('topProbeBtn').addEventListener('click', e => probeRealAllAction(e.currentTarget));
document.getElementById('portsProbeBtn').addEventListener('click', () => probeRealAllAction(null));
document.getElementById('criticalProbeBtn').addEventListener('click', () => probeRealAllAction(null));
document.getElementById('offlineProbeBtn')?.addEventListener('click', () => probeRealAllAction(null));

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
  const jumpBtn = e.target.closest('[data-jump-group]');
  if (jumpBtn) {
    e.stopPropagation();
    jumpToGroup(jumpBtn.dataset.jumpGroup);
    return;
  }

  const focusEp = e.target.closest('[data-focus-ep]');
  if (focusEp) {
    focusedEndpointId = focusEp.dataset.focusEp;
    renderPorts();
    return;
  }

  const moveGrpBtn = e.target.closest('[data-move-group]');
  if (moveGrpBtn) {
    e.stopPropagation();
    const gid = moveGrpBtn.dataset.moveGroup;
    const members = (status.nodes || []).filter(nr => nr.node.group_id === gid).map(nr => nr.node.id);
    const idx = Number(moveGrpBtn.dataset.moveIdx);
    const target = idx + Number(moveGrpBtn.dataset.moveDir);
    if (target < 0 || target >= members.length) return;
    [members[idx], members[target]] = [members[target], members[idx]];
    try {
      await api('PUT', `/api/groups/${encodeURIComponent(gid)}`, { node_ids: members });
      toast('已调整分组内节点排序');
      await refresh();
    } catch (err) {
      toast(err.message);
    }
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
  const targetSel = e.target.closest('[data-ep-target-select]');
  if (targetSel) {
    const item = status.endpoints.find(x => x.endpoint.id === targetSel.dataset.epTargetSelect);
    if (!item) return;
    const val = targetSel.value || '';
    const ep = { ...item.endpoint };
    if (val.startsWith('group:')) {
      ep.group_id = val.slice('group:'.length);
      ep.node_ids = [];
    } else {
      ep.group_id = '';
      ep.node_ids = [...(item.effective_node_ids || item.endpoint.node_ids || [])];
    }
    try {
      await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, ep);
      if (ep.group_id) {
        const gObj = (status.groups || []).find(g => g.id === ep.group_id);
        toast(`端口「${ep.name}」已绑定分组「${gObj ? gObj.name : ep.group_id}」，将按组内排序自动路由`);
      } else {
        toast(`端口「${ep.name}」已切换为指定节点模式`);
      }
      await refresh();
    } catch (err) {
      toast(err.message);
      await refresh();
    }
    return;
  }

  const sel = e.target.closest('[data-bind-select]');
  if (!sel || !sel.value) return;
  const item = status.endpoints.find(x => x.endpoint.id === sel.dataset.bindSelect);
  if (!item) return;
  const ep = { ...item.endpoint, group_id: '', node_ids: [...(item.endpoint.node_ids || []), sel.value] };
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

// 节点列表交互（支持国旗点击选国家、分组折叠/编辑/删除、单项/逐项测速与节点管理）
document.getElementById('nodesList').addEventListener('click', async e => {
  const pickBtn = e.target.closest('[data-pick-country]');
  if (pickBtn) {
    e.stopPropagation();
    showCountryPickerModal(pickBtn.dataset.pickCountry);
    return;
  }

  const togGrpBtn = e.target.closest('[data-toggle-group]');
  if (togGrpBtn) {
    const key = togGrpBtn.dataset.toggleGroup;
    const card = togGrpBtn.closest('.node-group-card');
    if (collapsedNodeGroups.has(key)) {
      collapsedNodeGroups.delete(key);
      if (card) card.classList.remove('is-collapsed');
      togGrpBtn.setAttribute('aria-expanded', 'true');
    } else {
      collapsedNodeGroups.add(key);
      if (card) card.classList.add('is-collapsed');
      togGrpBtn.setAttribute('aria-expanded', 'false');
    }
    return;
  }

  const editGrpBtn = e.target.closest('[data-edit-group]');
  if (editGrpBtn) {
    const g = (status.groups || []).find(x => x.id === editGrpBtn.dataset.editGroup);
    if (g) showGroupModal(g);
    return;
  }

  const delGrpBtn = e.target.closest('[data-del-group]');
  if (delGrpBtn) {
    confirmDeleteGroup(delGrpBtn.dataset.delGroup);
    return;
  }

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

// 开机自启（桌面端自动弹窗授权，Linux root 环境下 Web 端可直接配置 systemd）
document.getElementById('daemonInstallServeBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = isDesktopClient() ? '等待系统授权…' : '配置中…';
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
  if (!isDesktopClient()) {
    const wh = (document.getElementById('aWebhook')?.value || '').trim();
    const savedWh = (status?.alert_config?.webhook_url || '').trim();
    if (!wh && !savedWh) {
      toast('请先填写告警回调地址（Webhook）并点击保存');
      return;
    }
    if (wh && wh !== savedWh) {
      toast('检测到 Webhook 地址有未保存的修改，请先点击右上角「保存」');
      return;
    }
  }
  try {
    await api('POST', '/api/alerts/test', { critical: false });
    toast(isDesktopClient() ? '已发送测试系统通知' : '已发送测试告警至 Webhook 回调地址');
  } catch (err) {
    toast(err.message);
  }
});
document.getElementById('testCriticalBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/alerts/test', { critical: true });
    toast('已触发全节点故障强提醒测试弹窗');
  } catch (err) {
    toast(err.message);
  }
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
fetchAuthInfo().then(() => refresh()).then(() => {
  if (!IS_POPOVER) {
    if (initTab) switchTab(initTab);
    if (isDesktopClient() || (status && status.capabilities && status.capabilities.web_daemon_system)) {
      refreshDaemonStatus();
    }
    if (isDesktopClient()) {
      refreshNotifyPermission();
    }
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
