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
  'nodes.copyUri': '分享',
  'nodes.share': '分享',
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
const HAS_WEBVIEW2_BRIDGE = !!(window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function');
const HAS_NATIVE_BRIDGE = !!(window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.hsprx) || HAS_WEBVIEW2_BRIDGE;
let serverConfirmedDesktop = null;
function isDesktopClient() {
  if (HAS_NATIVE_BRIDGE) return true;
  if (serverConfirmedDesktop !== null) return serverConfirmedDesktop;
  return URL_PARAMS.get('desktop') === '1' && !!URL_PARAMS.get('dk');
}
let apiToken = (() => {
  if (HAS_WEBVIEW2_BRIDGE) return '';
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
const routingDirtyAreas = new Set();
let routingBaseRev = 0;
let routingEditSeq = 0;
let routingInFlight = 0;
let desktopInFlight = 0;
let lastKnownConfigRev = 0;
let statusFetchSeq = 0;
let modalSessionSeq = 0;
const dirtyTabs = new Set(['ports', 'nodes', 'stats', 'routing', 'system']);
// Settings inputs with unsaved edits. Tracked per field so saving one card (e.g. DNS) never
// overwrites another card's draft (e.g. health-check interval) on the next status push.
// Each edit gets a sequence number, so a save only clears the edits it actually submitted: typing
// on while the request is in flight keeps the newer draft.
const sysDirtyIds = new Map();
const sysFieldBaseRev = new Map();
const inFlightSysFields = new Map();
let sysEditSeq = 0;
const SYS_FIELDS_UPDATES_MANUAL = ['uMirror'];
const SYS_FIELDS_UPDATES = ['uMirror', 'coreAutoChk', 'coreIntervalNum', 'rulesAutoChk', 'rulesIntervalNum'];
const SYS_FIELDS_HEALTH_MANUAL = ['hInterval', 'hTimeout', 'hFailThr', 'hRecThr', 'hProbeUrl'];
const SYS_FIELDS_HEALTH = ['hInterval', 'hTimeout', 'hFailThr', 'hRecThr', 'hProbeUrl', 'hAutoRecover'];
const NOTIFY_EVENT_FIELDS = [
  { id: 'aEvFastestChk', key: 'fastest_switch' },
  { id: 'aEvFailoverChk', key: 'failover' },
  { id: 'aEvRecoveredChk', key: 'recovered' },
  { id: 'aEvAllDownChk', key: 'all_down' },
  { id: 'aEvDnsChk', key: 'dns_switch' },
  { id: 'aEvUpdatesChk', key: 'updates' },
  { id: 'aEvSystemChk', key: 'system' }
];
const SYS_FIELDS_ALERTS_MANUAL = ['aWebhook'];
const SYS_FIELDS_ALERTS = ['aDesktopChk', 'aCriticalChk', 'aWebhook', ...NOTIFY_EVENT_FIELDS.map(f => f.id)];
const SYS_FIELDS_DNS_MANUAL = ['dnsStrategy', 'dnsCacheCapNum'];
const SYS_FIELDS_DNS = ['dnsStrategy', 'dnsCacheCapNum', 'dnsAutoFailoverChk', 'dnsOptimisticChk', 'dnsHijackChk', 'dnsResolveIPChk'];
function currentConfigRev() {
  return Number((status && status.config_revision) || lastKnownConfigRev || 0);
}
function ifMatchHeaders(baseRev) {
  const rev = Number(baseRev) || 0;
  return rev > 0 ? { 'If-Match': `"${rev}"` } : null;
}
function baseRevForSysFields(ids) {
  let base = 0;
  ids.forEach(id => {
    const r = Number(sysFieldBaseRev.get(id)) || 0;
    if (r > 0 && (base === 0 || r < base)) base = r;
  });
  return base || currentConfigRev();
}
function markSysDirty(id) {
  if (!sysFieldBaseRev.has(id)) {
    const rev = currentConfigRev();
    if (rev > 0) sysFieldBaseRev.set(id, rev);
  }
  sysDirtyIds.set(id, ++sysEditSeq);
  updateDirtyBadges();
}
function isSysFieldProtected(id) {
  return sysDirtyIds.has(id) || (inFlightSysFields.get(id) || 0) > 0;
}
function beginSysInFlight(ids) {
  ids.forEach(id => inFlightSysFields.set(id, (inFlightSysFields.get(id) || 0) + 1));
}
function endSysInFlight(ids) {
  ids.forEach(id => {
    const next = (inFlightSysFields.get(id) || 0) - 1;
    if (next <= 0) inFlightSysFields.delete(id);
    else inFlightSysFields.set(id, next);
  });
}
// Take right before building a save request; pass to clearSysDirty after it succeeds.
function sysDirtySnapshot(ids) {
  const snap = new Map();
  ids.forEach(id => snap.set(id, sysDirtyIds.get(id)));
  return snap;
}
function clearSysDirty(ids, snap) {
  ids.forEach(id => {
    if (!snap || sysDirtyIds.get(id) === snap.get(id)) {
      sysDirtyIds.delete(id);
      sysFieldBaseRev.delete(id);
    }
  });
  updateDirtyBadges();
}
function updateDirtyBadges() {
  const toggleBadge = (badgeId, dirty) => {
    const el = document.getElementById(badgeId);
    if (el) el.classList.toggle('hidden', !dirty);
  };
  toggleBadge('routingDirtyBadge', routingDirty || routingDirtyAreas.size > 0);
  toggleBadge('healthDirtyBadge', SYS_FIELDS_HEALTH_MANUAL.some(id => sysDirtyIds.has(id)));
  toggleBadge('updatesDirtyBadge', SYS_FIELDS_UPDATES_MANUAL.some(id => sysDirtyIds.has(id)));
  toggleBadge('alertsDirtyBadge', SYS_FIELDS_ALERTS_MANUAL.some(id => sysDirtyIds.has(id)));
  toggleBadge('dnsDirtyBadge', SYS_FIELDS_DNS_MANUAL.some(id => sysDirtyIds.has(id)));
}
function recordConfigRevision(rev) {
  const n = Number(rev) || 0;
  if (n > lastKnownConfigRev) {
    lastKnownConfigRev = n;
  }
}
let toastTimer = null;
let lastStatsFetchAt = 0;
let statsFetchPending = false;
let lastFlowSig = '';
let lastPopFlowSig = '';
let sseSource = null;
let authGateOpen = false;
let apiWasAuthed = false;
let appUpdateInfo = { mode: 'self', hint: '', fetched: false };
let countryCatalogCache = null;
let isDraggingUI = false;
let suppressNextClickUntil = 0;
const activeNodeTests = new Set(); // `${nodeId}:${mode}`
const expandedPopPorts = new Set(); // Menu bar popover: ports are collapsed by default; tracks expanded IDs
const expandedFlowGroups = new Set(); // Status topology: group rows are collapsed by default; tracks expanded keys
const collapsedFlowGroups = new Set(); // Status topology: auto-expanded (in-use) groups the user collapsed by hand
const flowGroupKeyGid = new Map(); // expand / collapse key → group ID (IDs may contain ':', so keys are not parsed)
const overviewGroupTargetEp = {}; // Multi-port shared group: chosen endpoint ID for manual node switching
const COLLAPSED_NODE_GROUPS_KEY = 'hs-prx-collapsed-node-groups';
const collapsedNodeGroups = new Set((() => {
  try {
    const raw = localStorage.getItem(COLLAPSED_NODE_GROUPS_KEY);
    const parsed = raw ? JSON.parse(raw) : [];
    return Array.isArray(parsed) ? parsed.filter(x => typeof x === 'string' && x) : [];
  } catch {
    return [];
  }
})());
function saveCollapsedNodeGroups() {
  try {
    localStorage.setItem(COLLAPSED_NODE_GROUPS_KEY, JSON.stringify(Array.from(collapsedNodeGroups)));
  } catch {}
}
function syncNodesToggleAllBtn() {
  const btn = document.getElementById('nodesToggleAllGroupsBtn');
  if (!btn) return;
  const groups = (status && Array.isArray(status.groups)) ? status.groups : [];
  if (!groups.length) {
    btn.classList.add('hidden');
    return;
  }
  btn.classList.remove('hidden');
  const allExpanded = groups.every(g => !collapsedNodeGroups.has(g.id));
  btn.setAttribute('aria-expanded', String(allExpanded));
  btn.textContent = allExpanded ? '全部折叠' : '全部展开';
  btn.title = allExpanded ? '一键折叠全部节点分组' : '一键展开全部节点分组';
}
let nodesSelectMode = false;
const selectedNodeIds = new Set();
let lastSelectedNodeId = '';
let portsSelectMode = false;
const selectedPortIds = new Set();
let lastSelectedPortId = '';

function postNative(payload) {
  try {
    if (window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.hsprx) {
      window.webkit.messageHandlers.hsprx.postMessage(payload);
      return true;
    }
    if (window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function') {
      window.chrome.webview.postMessage(payload);
      return true;
    }
  } catch {}
  return false;
}

const pendingNativeSaves = new Map();
let nativeSaveSeq = 0;

window.hsprxOnNativeFileSaved = function(reqID, saveStatus, detail) {
  const resolver = pendingNativeSaves.get(reqID);
  if (resolver) {
    pendingNativeSaves.delete(reqID);
    resolver({ status: saveStatus || 'error', detail: detail || '' });
  }
};

function formatExportTimestamp() {
  const d = new Date();
  const p = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}${p(d.getSeconds())}`;
}

async function saveTextFile(filename, content, mime = 'application/json;charset=utf-8') {
  const text = String(content ?? '');
  if (HAS_NATIVE_BRIDGE) {
    const reqID = `save_${Date.now()}_${++nativeSaveSeq}`;
    return new Promise(resolve => {
      pendingNativeSaves.set(reqID, resolve);
      const sent = postNative({ action: 'saveFile', requestId: reqID, filename, content: text });
      if (!sent) {
        pendingNativeSaves.delete(reqID);
        resolve({ status: 'error', detail: '原生保存面板不可用' });
      }
    });
  }
  try {
    const blob = new Blob([text], { type: mime });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    setTimeout(() => URL.revokeObjectURL(url), 1500);
    return { status: 'ok', detail: filename };
  } catch (err) {
    return { status: 'error', detail: (err && err.message) || '浏览器导出文件失败' };
  }
}

function currentDeployEnv() {
  if (status && status.deployment_env) return status.deployment_env;
  if (authInfoState && authInfoState.deployment_env) return authInfoState.deployment_env;
  return '';
}

function isWebGuideDeployEnv() {
  if (status && status.capabilities && typeof status.capabilities.web_update_hint === 'boolean') {
    return status.capabilities.web_update_hint;
  }
  const env = currentDeployEnv();
  return env === 'docker' || env === 'linux_headless' || env === 'macos_headless' || env === 'other';
}

function openUpdateGuidePage() {
  const url = '/update-guide';
  const win = window.open(url, '_blank', 'noopener');
  if (!win) {
    window.location.href = url;
  }
}

function openAppUpdateTarget() {
  // Desktop software (macOS HS-PRX.app / Linux hs-prx-desktop) ALWAYS jumps directly
  // inside the software to "Settings -> HS-PRX Application" instead of opening a web page.
  if (isDesktopClient()) {
    if (IS_POPOVER) {
      openStandaloneWindow('system', 'app-update');
    } else {
      switchTab('system', 'app-update');
    }
    return;
  }
  // Docker / headless server deployments open the environment-tailored web update prompt page.
  if (isWebGuideDeployEnv()) {
    openUpdateGuidePage();
    return;
  }
  if (IS_POPOVER) {
    openStandaloneWindow('system', 'app-update');
  } else {
    switchTab('system', 'app-update');
  }
}

function openStandaloneWindow(tab = '', focus = '') {
  if (postNative({ action: 'openWindow', tab, focus })) {
    return;
  }
  if (!IS_POPOVER) {
    if (tab) switchTab(tab, focus);
    return;
  }
  const u = new URL(window.location.href);
  u.searchParams.delete('view');
  if (tab) {
    u.searchParams.set('tab', tab);
  } else {
    u.searchParams.delete('tab');
  }
  if (focus) {
    u.searchParams.set('focus', focus);
  } else {
    u.searchParams.delete('focus');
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
  } else {
    lastPopFlowSig = '';
    drawPopFlowLines(true);
    requestAnimationFrame(() => drawPopFlowLines(true));
  }
}

function initTheme() {
  const qp = URL_PARAMS.get('theme');
  if (qp === 'dark' || qp === 'light') {
    applyThemeLocal(qp, false, false);
    return;
  }
  let saved = null;
  try {
    saved = localStorage.getItem('hs-prx-theme');
  } catch {}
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

let toastExitTimer = null;
let modalCloseTimer = null;

function prefersReducedMotion() {
  return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
}

function toast(msg) {
  const el = document.getElementById('toast');
  if (!el) return;
  clearTimeout(toastTimer);
  clearTimeout(toastExitTimer);
  el.removeAttribute('data-closing');
  el.textContent = msg;
  el.classList.remove('hidden');
  if (!prefersReducedMotion()) {
    void el.offsetWidth;
  }
  toastTimer = setTimeout(() => {
    if (prefersReducedMotion()) {
      el.classList.add('hidden');
      return;
    }
    el.setAttribute('data-closing', '1');
    toastExitTimer = setTimeout(() => {
      el.classList.add('hidden');
      el.removeAttribute('data-closing');
    }, 170);
  }, 3200);
}

let authInfoState = { web_auth_enabled: true, token_protected: false, username: '' };
let authLoginMode = 'password'; // 'password' | 'token'

function renderAuthGateMode() {
  const userPassBox = document.getElementById('authUserPassFields');
  const tokBox = document.getElementById('authTokenField');
  const subEl = document.getElementById('authGateSub');
  const swBtn = document.getElementById('authModeSwitchBtn');
  if (!userPassBox || !tokBox) return;

  // Signed-out /api/auth/info deliberately omits which methods are enabled; then offer both.
  const modeKnown = typeof authInfoState.web_auth_enabled === 'boolean' || typeof authInfoState.token_protected === 'boolean';
  const hasPass = !!authInfoState.web_auth_enabled;
  const hasTok = !!authInfoState.token_protected;
  if (modeKnown && !hasPass && hasTok) {
    authLoginMode = 'token';
  } else if (modeKnown && hasPass && !hasTok) {
    authLoginMode = 'password';
  }

  const useToken = authLoginMode === 'token';
  userPassBox.classList.toggle('hidden', useToken);
  tokBox.classList.toggle('hidden', !useToken);
  if (subEl) {
    subEl.textContent = useToken ? '请输入管理访问令牌完成身份验证' : '请输入管理账号与密码完成身份验证';
  }
  if (swBtn) {
    const canSwitch = !modeKnown || (hasPass && hasTok);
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
  if (sseSource) {
    sseSource.close();
    sseSource = null;
  }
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

async function api(method, path, body, { timeoutMs = 0, headers = null } = {}) {
  const opts = { method, headers: headers ? { ...headers } : {}, credentials: 'same-origin' };
  let abortTimer = null;
  if (timeoutMs > 0 && typeof AbortController !== 'undefined') {
    const ctrl = new AbortController();
    opts.signal = ctrl.signal;
    abortTimer = setTimeout(() => ctrl.abort(), timeoutMs);
  }
  if (apiToken) {
    opts.headers['Authorization'] = `Bearer ${apiToken}`;
  }
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let resp;
  let text;
  try {
    resp = await fetch(path, opts);
    text = await resp.text();
  } catch (err) {
    if (err && err.name === 'AbortError') {
      const te = new Error('请求超时，请检查网络连接或代理状态');
      te.timeout = true;
      throw te;
    }
    throw err;
  } finally {
    clearTimeout(abortTimer);
  }
  let data = {};
  let parseFailed = false;
  if (text && text.trim()) {
    try {
      data = JSON.parse(text);
    } catch {
      parseFailed = true;
    }
  }
  if (resp.status === 401) {
    if (apiWasAuthed && !authGateOpen && !isDesktopClient()) {
      // Session expired: reload so the server serves the neutral sign-in page.
      window.location.reload();
    } else {
      showAuthGate('');
    }
    const err = new Error('需要登录身份验证');
    err.status = 401;
    throw err;
  }
  if (resp.ok) {
    apiWasAuthed = true;
    const hdrRev = Number(resp.headers.get('X-Config-Revision')) || 0;
    if (hdrRev > 0 && method !== 'GET') {
      recordConfigRevision(hdrRev);
    }
    if (parseFailed) {
      const err = new Error('服务端返回了无法解析的响应内容');
      err.status = resp.status;
      throw err;
    }
  }
  if (!resp.ok) {
    if (resp.status === 409) {
      const curRev = Number(data && data.current_revision) || 0;
      if (curRev > 0) lastKnownConfigRev = curRev;
      const err = new Error('配置已被其他窗口或命令行修改，已保留当前草稿，请刷新核对后再保存');
      err.status = 409;
      err.conflict = true;
      throw err;
    }
    const err = new Error((data && data.error) || `请求失败（HTTP ${resp.status}）`);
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
  if (h.latency_ms > 0) {
    const jit = h.latency_jitter_ms > 0 ? `（抖动 ±${h.latency_jitter_ms}ms）` : '';
    parts.push(`真实延迟：${h.latency_ms} ms${jit}`);
  }
  else if (h.last_error) parts.push(`真实延迟：失败（${h.last_error}）`);
  if (h.tcp_ping_ms > 0) parts.push(`TCP Ping：${h.tcp_ping_ms} ms`);
  else if (h.tcp_ping_error) parts.push(`TCP Ping：失败（${h.tcp_ping_error}）`);
  if (h.speed_mbps > 0) parts.push(`真实速度：${fmtSpeed(h.speed_mbps)}`);
  else if (h.speed_error) parts.push(`真实速度：失败（${h.speed_error}）`);
  return parts.join(' · ') || '点击切换为当前出口节点';
}

const DRAG_HANDLE_SVG = `<svg viewBox="0 0 12 16" width="11" height="14" fill="currentColor" aria-hidden="true"><circle cx="3.5" cy="3.5" r="1.25"/><circle cx="8.5" cy="3.5" r="1.25"/><circle cx="3.5" cy="8" r="1.25"/><circle cx="8.5" cy="8" r="1.25"/><circle cx="3.5" cy="12.5" r="1.25"/><circle cx="8.5" cy="12.5" r="1.25"/></svg>`;
const CHEVRON_SVG = `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m4 6 4 4 4-4"/></svg>`;

const DRAG_INTERACTIVE_SELECTOR = 'button, a, input, select, textarea, label, .switch, .copy-pill, .lat-pill, .row-flag, [data-stop-prop]';

// Pointer-event vertical drag-and-drop sorter (WKWebView / Safari / Chrome / Firefox safe).
// Supports immediate drag via handleSelector AND optional long-press drag + multi-select batch drag.
function attachVerticalDragSort(container, itemSelector, onReorder, handleSelector = '.drag-handle', options = {}) {
  if (!container || container.dataset.dragWired === '1') return;
  container.dataset.dragWired = '1';

  const longPressMs = Number(options.longPressMs) || 0;
  const longPressSelector = options.longPressSelector || itemSelector;
  const getBatchIds = typeof options.getBatchIds === 'function' ? options.getBatchIds : null;

  let draggingEl = null;
  let batchEls = [];
  let batchSet = new Set();
  let targetEl = null;
  let insertAfter = false;
  let pointerId = null;
  let dragMeta = null;
  let lpTimer = null;
  let lpOrigin = null;

  const directItems = () => Array.from(container.children).filter(el => el.matches(itemSelector));

  const clearIndicators = () => {
    directItems().forEach(el => {
      el.classList.remove('drop-before', 'drop-after');
    });
  };

  const cancelLongPress = () => {
    if (lpTimer) {
      clearTimeout(lpTimer);
      lpTimer = null;
    }
    lpOrigin = null;
  };

  const detachWindowListeners = () => {
    window.removeEventListener('pointermove', onWindowMove, { passive: false });
    window.removeEventListener('pointerup', onWindowUp);
    window.removeEventListener('pointercancel', onWindowCancel);
    window.removeEventListener('keydown', onWindowKeyDown);
  };

  const cleanupDragVisuals = () => {
    const moved = draggingEl;
    const movedList = batchEls.length ? [...batchEls] : (moved ? [moved] : []);
    document.body.classList.remove('is-drag-sorting');
    if (moved) {
      moved.classList.remove('is-dragging');
      delete moved.dataset.dragBadge;
    }
    movedList.forEach(el => el.classList.remove('is-dragging-batch'));
    clearIndicators();

    draggingEl = null;
    batchEls = [];
    batchSet = new Set();
    targetEl = null;
    pointerId = null;
    dragMeta = null;
    isDraggingUI = false;
  };

  const onWindowCancel = () => {
    cancelLongPress();
    detachWindowListeners();
    if (!draggingEl) return;
    cleanupDragVisuals();
  };

  const onWindowKeyDown = e => {
    if (e.key === 'Escape' && (draggingEl || lpOrigin)) {
      e.preventDefault();
      onWindowCancel();
    }
  };

  const beginDrag = (item, pid) => {
    cancelLongPress();
    // A status push can re-render the list during the long-press wait; never drag a detached row.
    if (!item || !item.isConnected || !container.contains(item)) {
      detachWindowListeners();
      return;
    }
    const items = directItems();
    if (items.length < 2) return;

    isDraggingUI = true;
    draggingEl = item;
    targetEl = null;
    insertAfter = false;
    pointerId = pid;
    dragMeta = {
      baseRev: typeof currentConfigRev === 'function' ? currentConfigRev() : 0,
      origIds: items.map(el => el.dataset.sortId)
    };

    batchEls = [item];
    batchSet = new Set([item]);
    if (getBatchIds) {
      const selIds = getBatchIds();
      if (selIds && selIds.size > 1 && selIds.has(item.dataset.sortId)) {
        const picked = items.filter(el => selIds.has(el.dataset.sortId));
        if (picked.length > 1) {
          batchEls = picked;
          batchSet = new Set(picked);
        }
      }
    }

    document.body.classList.add('is-drag-sorting');
    try { window.getSelection && window.getSelection().removeAllRanges(); } catch {}
    draggingEl.classList.add('is-dragging');
    if (batchEls.length > 1) {
      draggingEl.dataset.dragBadge = String(batchEls.length);
      batchEls.forEach(el => {
        if (el !== draggingEl) el.classList.add('is-dragging-batch');
      });
    }
  };

  const onWindowMove = e => {
    if (lpOrigin && !draggingEl) {
      if (Math.hypot(e.clientX - lpOrigin.x, e.clientY - lpOrigin.y) > 6) {
        cancelLongPress();
        detachWindowListeners();
      }
      return;
    }
    if (!draggingEl) return;
    e.preventDefault();
    clearIndicators();
    targetEl = null;

    const y = e.clientY;
    if (y < 72) window.scrollBy(0, -10);
    else if (y > window.innerHeight - 72) window.scrollBy(0, 10);

    const items = directItems().filter(el => !batchSet.has(el));
    for (const item of items) {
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
      if (y < first.getBoundingClientRect().top) {
        targetEl = first;
        insertAfter = false;
        first.classList.add('drop-before');
      } else if (y > last.getBoundingClientRect().bottom) {
        targetEl = last;
        insertAfter = true;
        last.classList.add('drop-after');
      }
    }
  };

  const onWindowUp = () => {
    cancelLongPress();
    detachWindowListeners();
    if (!draggingEl) return;

    const moved = draggingEl;
    const movedList = batchEls.length ? [...batchEls] : [moved];
    const ref = targetEl;
    const after = insertAfter;
    const meta = dragMeta;

    cleanupDragVisuals();
    suppressNextClickUntil = Date.now() + 380;

    if (ref && !movedList.includes(ref) && ref.parentElement === container) {
      const canMoveBefore = typeof container.moveBefore === 'function';
      const insertBeforeNode = (el, beforeNode) => {
        if (canMoveBefore) {
          try {
            container.moveBefore(el, beforeNode);
            return;
          } catch {}
        }
        container.insertBefore(el, beforeNode);
      };
      if (after) {
        const beforeNode = ref.nextSibling;
        movedList.forEach(el => insertBeforeNode(el, beforeNode));
      } else {
        movedList.forEach(el => insertBeforeNode(el, ref));
      }
      if (onReorder) {
        const ids = directItems().map(el => el.dataset.sortId);
        onReorder(ids, meta);
      }
    }
  };

  container.addEventListener('pointerdown', e => {
    if (e.button !== 0) return;
    if (directItems().length < 2) return;

    const handle = e.target.closest(handleSelector);
    if (handle && container.contains(handle)) {
      const item = handle.closest(itemSelector);
      if (!item || item.parentElement !== container) return;
      e.preventDefault();
      e.stopPropagation();
      beginDrag(item, e.pointerId);
      window.addEventListener('pointermove', onWindowMove, { passive: false });
      window.addEventListener('pointerup', onWindowUp);
      window.addEventListener('pointercancel', onWindowCancel);
      window.addEventListener('keydown', onWindowKeyDown);
      return;
    }

    if (longPressMs > 0) {
      if (e.target.closest(DRAG_INTERACTIVE_SELECTOR)) return;
      const trigger = e.target.closest(longPressSelector);
      if (!trigger || !container.contains(trigger)) return;
      const item = trigger.matches(itemSelector) ? trigger : trigger.closest(itemSelector);
      if (!item || item.parentElement !== container) return;

      cancelLongPress();
      lpOrigin = { x: e.clientX, y: e.clientY, item, pid: e.pointerId };
      window.addEventListener('pointermove', onWindowMove, { passive: false });
      window.addEventListener('pointerup', onWindowUp);
      window.addEventListener('pointercancel', onWindowCancel);
      window.addEventListener('keydown', onWindowKeyDown);
      lpTimer = setTimeout(() => {
        if (!lpOrigin) return;
        const { item: targetItem, pid } = lpOrigin;
        beginDrag(targetItem, pid);
      }, longPressMs);
    }
  });
}

function routingModeSubText(mode, finalAction, blAction) {
  const isDirect = (finalAction || 'proxy') === 'direct';
  if (mode === 'bypass_cn') {
    return isDirect
      ? '已知海外域名 → 代理 · 中国大陆、局域网及未收录流量 → 本地直连'
      : '中国大陆 / 局域网 → 直连 · 其他流量 → 代理';
  }
  if (mode === 'whitelist') {
    return isDirect
      ? '白名单与局域网 → 直连 · 其他未拦截流量 → 本地直连（全局直连）'
      : '白名单 / 局域网 → 直连 · 其他流量 → 代理';
  }
  if (mode === 'blacklist') {
    if ((blAction || 'proxy') === 'block') {
      return isDirect
        ? '黑名单 → 拦截 · 其他流量 → 本地直连'
        : '黑名单 → 拦截 · 其他流量 → 代理';
    }
    return isDirect
      ? '仅黑名单命中 → 代理 · 其他所有流量 → 本地直连（按需精准代理）'
      : '黑名单 / 其他流量 → 代理（白名单与局域网直连）';
  }
  return t('routing.sub.' + mode);
}

function finalActionSubText(finalAction) {
  return (finalAction || 'proxy') === 'direct'
    ? '未命中任何规则的流量直接由本机直连发出（兼容传统代理「默认直连 / 按需代理」习惯；未绑定节点的端口仍保持拒绝）'
    : '未命中任何直连或拦截规则的流量默认经代理节点转发（主流「绕过大陆 / 未知流量走代理」模式）';
}

async function patchRouting(partial, successMsg = t('msg.saved')) {
  routingInFlight++;
  let released = false;
  const release = () => {
    if (!released) {
      released = true;
      routingInFlight = Math.max(0, routingInFlight - 1);
    }
  };
  try {
    const saved = await api('PATCH', '/api/routing', partial);
    if (status && saved && typeof saved === 'object') {
      status.routing = saved;
    }
    release();
    toast(successMsg);
    await refresh();
  } catch (err) {
    release();
    toast(err.message);
    if (status && status.routing) {
      syncRouteSelectors(status.routing.mode, status.routing.final_action);
      if (activeTab === 'routing') renderRouting();
    }
  } finally {
    release();
  }
}

async function selectRoutingMode(mode) {
  if (!status || !mode || status.routing.mode === mode) return;
  syncRouteSelectors(mode, status.routing.final_action);
  // Surgical PATCH: only updates mode, never overwrites unsaved rule drafts or sibling switches.
  await patchRouting({ mode }, `已切换至「${t('routing.' + mode)}」模式`);
}

function syncRouteSelectors(mode, finalAction) {
  ['#popRouteSeg .route-seg-btn', '#routeQuickSeg .route-seg-btn'].forEach(sel => {
    document.querySelectorAll(sel).forEach(btn => {
      const on = btn.dataset.mode === mode;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-checked', on ? 'true' : 'false');
    });
  });
  const fa = finalAction || (status && status.routing && status.routing.final_action) || 'proxy';
  const isDirect = fa === 'direct';
  const statusPill = document.getElementById('statusFinalDirectPill');
  if (statusPill) statusPill.classList.toggle('hidden', !isDirect);
  const popPill = document.getElementById('popFinalDirectPill');
  if (popPill) popPill.classList.toggle('hidden', !isDirect);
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

const TAB_ORDER = ['ports', 'nodes', 'stats', 'routing', 'system'];
let appFocusHighlightTimer = null;

function focusTargetSection(focus) {
  if (!focus || IS_POPOVER) return;
  let row = null;
  if (focus === 'app-update') {
    row = document.getElementById('appUpdateRow') || document.getElementById('updatesSectionBar');
  } else if (focus === 'dns-split') {
    row = document.getElementById('dnsSplitRow');
  } else if (focus === 'dns') {
    row = document.getElementById('dnsMainCard');
    if (row && row.tagName === 'DETAILS') row.open = true;
  } else if (focus === 'dns-direct') {
    const mainFold = document.getElementById('dnsMainCard');
    const advFold = document.getElementById('dnsAdvancedFold');
    if (mainFold && mainFold.tagName === 'DETAILS') mainFold.open = true;
    if (advFold && advFold.tagName === 'DETAILS') advFold.open = true;
    row = document.getElementById('dnsDirectList') || advFold;
  } else if (focus === 'dns-cache') {
    row = document.getElementById('dnsCacheCard');
    if (row && row.tagName === 'DETAILS') row.open = true;
  } else if (focus === 'dns-hosts') {
    row = document.getElementById('dnsHostsCard');
    if (row && row.tagName === 'DETAILS') row.open = true;
  }
  if (!row) return;
  requestAnimationFrame(() => {
    setTimeout(() => {
      try {
        row.scrollIntoView({ behavior: prefersReducedMotion() ? 'auto' : 'smooth', block: 'center' });
      } catch {
        row.scrollIntoView();
      }
      row.classList.remove('focus-highlight');
      void row.offsetWidth;
      row.classList.add('focus-highlight');
      clearTimeout(appFocusHighlightTimer);
      appFocusHighlightTimer = setTimeout(() => row.classList.remove('focus-highlight'), 2400);
    }, 45);
  });
}

function switchTab(tab, focus = '') {
  if (IS_POPOVER) {
    openStandaloneWindow(tab, focus);
    return;
  }
  const targetTab = tab || (focus === 'app-update' ? 'system' : '');
  const btn = document.querySelector(`#navTabs .tab[data-tab="${targetTab}"]`);
  if (!btn) return;
  const prevTab = activeTab;
  const changed = prevTab !== targetTab;
  if (changed) {
    closeNodeSwitchMenu();
    if (portsSelectMode) {
      portsSelectMode = false;
      selectedPortIds.clear();
      lastSelectedPortId = '';
    }
    if (nodesSelectMode) {
      nodesSelectMode = false;
      selectedNodeIds.clear();
      lastSelectedNodeId = '';
    }
  }
  const prevIdx = TAB_ORDER.indexOf(prevTab);
  const nextIdx = TAB_ORDER.indexOf(targetTab);
  const enterCls = nextIdx >= prevIdx ? 'view-enter-right' : 'view-enter-left';
  activeTab = targetTab;
  document.querySelectorAll('#navTabs .tab').forEach(b => b.classList.toggle('active', b === btn));
  document.querySelectorAll('.view').forEach(v => {
    const isTarget = v.id === 'view-' + activeTab;
    v.classList.toggle('active', isTarget);
    v.classList.remove('view-enter', 'view-enter-right', 'view-enter-left');
    if (isTarget && changed && document.body.classList.contains('ui-ready') && !prefersReducedMotion()) {
      void v.offsetWidth;
      v.classList.add(enterCls);
    }
  });
  if (status && dirtyTabs.has(activeTab)) {
    renderActiveTab();
  }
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
  if (focus) {
    focusTargetSection(focus);
  }
}

let popEnterTimer = null;
function triggerPopoverEntrance() {
  if (!IS_POPOVER || prefersReducedMotion()) return;
  const shell = document.getElementById('popoverShell');
  if (!shell) return;
  clearTimeout(popEnterTimer);
  shell.classList.remove('pop-entering');
  void shell.offsetWidth;
  shell.classList.add('pop-entering');
  popEnterTimer = setTimeout(() => shell.classList.remove('pop-entering'), 420);
}

window.hsprxNavigateTab = switchTab;
window.hsprxApplyTheme = mode => applyThemeLocal(mode, false);
window.hsprxOnPopoverShow = () => {
  triggerPopoverEntrance();
  refresh().then(() => {
    lastPopFlowSig = '';
    drawPopFlowLines(true);
    schedulePopoverResize();
    requestAnimationFrame(() => {
      drawPopFlowLines(true);
      schedulePopoverResize();
    });
  }).catch(() => {});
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

const FLOW_PALETTE_LIGHT = ['#16a34a', '#0284c7', '#7c3aed', '#d97706', '#e11d48'];
const FLOW_PALETTE_DARK = ['#22c55e', '#38bdf8', '#a78bfa', '#fbbf24', '#fb7185'];
const GROUP_ICON_SVG = `<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.2 4.5a1.3 1.3 0 0 1 1.3-1.3h2.6l1.2 1.3h5.2a1.3 1.3 0 0 1 1.3 1.3v5.7a1.3 1.3 0 0 1-1.3 1.3h-9a1.3 1.3 0 0 1-1.3-1.3V4.5Z"/></svg>`;

function fmtRelativeTime(iso) {
  const ts = Date.parse(iso || '');
  if (!Number.isFinite(ts) || ts <= 0) return '';
  const sec = Math.max(0, (Date.now() - ts) / 1000);
  if (sec < 60) return '刚刚';
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`;
  if (sec < 86400) return `${Math.floor(sec / 3600)} 小时前`;
  return fmtDateTime(iso);
}

// Decide which port → exit paths the status views should show:
//  - 'live':   paths carrying traffic right now (drawn animated);
//  - 'recent': nothing flowing — the most recently used paths (stats.recent_routes), drawn static;
//  - 'none':   no traffic and no usage record yet.
// Each route: { key, epId, nodeId, isDirect, bps, at }.
function computeFlowFocus(st, eps, nodeById, running) {
  // IDs come from config / persisted stats; never let them resolve to Object.prototype members.
  const epById = Object.create(null);
  eps.forEach(item => { epById[item.endpoint.id] = item; });
  const hasNode = nid => !!nid && Object.prototype.hasOwnProperty.call(nodeById, nid);
  const routes = [];
  const seen = new Set();
  const push = (epId, nodeId, isDirect, bps, at) => {
    const nid = isDirect ? '' : (nodeId || '');
    if (!isDirect && !hasNode(nid)) return;
    // Unambiguous even when IDs contain '|' or a node is literally called "__direct__".
    const key = JSON.stringify([epId, isDirect ? 'direct' : 'node', nid]);
    if (seen.has(key)) return;
    seen.add(key);
    routes.push({ key, epId, nodeId: nid, isDirect: !!isDirect, bps: Number(bps) || 0, at: at || '' });
  };
  const flowBps = f => (f ? (Number(f.down_bps) || 0) + (Number(f.up_bps) || 0) : 0);

  if (running) {
    // Ports whose live traffic already has a known route. If that route was dropped (e.g. its
    // node was just deleted), the port must not be re-attributed to whatever exit it uses now.
    const epsWithRoutes = new Set();
    (st.live_routes || []).forEach(r => {
      const item = epById[r.endpoint_id];
      if (r.flowing) epsWithRoutes.add(r.endpoint_id);
      if (!r.flowing || !item || !item.endpoint.enabled) return;
      // A port whose nodes all just went down keeps its last proxy route for the 3 s hold
      // window at zero speed; that is not "in use" any more.
      if (!r.is_direct && item.all_down && flowBps(r) === 0) return;
      push(r.endpoint_id, r.node_id, !!r.is_direct, flowBps(r), r.last_active_at);
    });
    // A port reported as flowing without a resolvable route falls back to its current exit.
    (st.live_endpoints || []).forEach(ef => {
      const item = epById[ef.endpoint_id];
      if (!ef.flowing || !item || !item.endpoint.enabled || item.all_down) return;
      if (epsWithRoutes.has(ef.endpoint_id)) return;
      if (ef.direct_active) {
        push(ef.endpoint_id, '', true, flowBps(ef), ef.last_active_at);
        return;
      }
      const nid = (ef.active_nodes || []).find(hasNode) || item.active_node_id || '';
      push(ef.endpoint_id, nid, false, flowBps(ef), ef.last_active_at);
    });
  }
  if (routes.length) return { mode: 'live', routes, lastAt: '' };

  (st.recent_routes || []).forEach(r => {
    const item = epById[r.endpoint_id];
    if (!item || !item.endpoint.enabled) return;
    push(r.endpoint_id, r.node_id, !!r.is_direct, 0, r.last_active_at);
  });
  if (routes.length) {
    let lastAt = '';
    let lastTs = 0;
    routes.forEach(r => {
      const ts = Date.parse(r.at || '');
      if (Number.isFinite(ts) && ts > lastTs) {
        lastTs = ts;
        lastAt = r.at;
      }
    });
    return { mode: 'recent', routes, lastAt };
  }
  return { mode: 'none', routes: [], lastAt: '' };
}

function renderPopoverFlowCard(eps, nodes, nodeById, running, st) {
  const card = document.getElementById('popFlowCard');
  const stage = document.getElementById('popFlowStage');
  const leftEl = document.getElementById('popFlowLeft');
  const midEl = document.getElementById('popFlowMid');
  const rightEl = document.getElementById('popFlowRight');
  const dotEl = document.getElementById('popFlowDot');
  const sumEl = document.getElementById('popFlowSummary');
  if (!card || !stage || !leftEl || !midEl || !rightEl) return;

  const epById = Object.create(null);
  const epColorById = Object.create(null);
  const epOrder = Object.create(null);
  eps.forEach((item, idx) => {
    epById[item.endpoint.id] = item;
    epColorById[item.endpoint.id] = flowAccentColor(idx);
    epOrder[item.endpoint.id] = idx;
  });
  const nodeOrder = Object.create(null);
  nodes.forEach((nr, idx) => { nodeOrder[nr.node.id] = idx; });

  const liveEpById = Object.create(null);
  (st.live_endpoints || []).forEach(e => { liveEpById[e.endpoint_id] = e; });
  const liveNodeById = Object.create(null);
  (st.live_nodes || []).forEach(n => { liveNodeById[n.node_id] = n; });

  const focus = computeFlowFocus(st, eps, nodeById, running);
  const isLive = focus.mode === 'live';
  const isRecent = focus.mode === 'recent';
  const recentAgo = isRecent ? fmtRelativeTime(focus.lastAt) : '';
  const enabledEps = eps.filter(e => e.endpoint.enabled);
  const baseEps = enabledEps.length ? enabledEps : eps;
  const anyDown = baseEps.some(e => e.all_down);

  if (dotEl && sumEl) {
    const todayTotal = Number(st.today_total) || 0;
    const todayUp = Number(st.today_upload) || 0;
    const todayDown = Number(st.today_download) || 0;
    const allTotal = Number(st.total_bytes) || 0;
    const liveDown = Number(st.down_bps) || 0;
    const liveUp = Number(st.up_bps) || 0;
    const conns = Number(st.active_connections) || 0;
    const todayTxt = fmtBytes(todayTotal);
    const hasLiveRate = running && (isLive || liveDown > 0 || liveUp > 0);
    const summaryWrap = sumEl.parentElement;
    if (summaryWrap) {
      summaryWrap.title =
        `今日流量：${todayTxt}（↑ ${fmtBytes(todayUp)} / ↓ ${fmtBytes(todayDown)}）\n` +
        `累计总流量：${fmtBytes(allTotal)}\n` +
        `实时速率：↓ ${fmtRate(liveDown)} / ↑ ${fmtRate(liveUp)} · 活跃连接：${conns}` +
        (isRecent && focus.lastAt ? `\n最近使用：${fmtDateTime(focus.lastAt)}` : '');
    }

    if (!running) {
      dotEl.className = 'dot';
      sumEl.innerHTML = `<strong>已停止</strong> · 今日 <span class="mono">${esc(todayTxt)}</span>` +
        (isRecent && recentAgo ? ` · <span class="muted">最近使用 ${esc(recentAgo)}</span>` : '');
    } else if (hasLiveRate) {
      dotEl.className = 'dot ok pulse-ok';
      sumEl.innerHTML = `今日 <strong class="mono">${esc(todayTxt)}</strong> · <span class="pop-flow-rates mono">↓ ${esc(fmtRate(liveDown))} ↑ ${esc(fmtRate(liveUp))}</span>`;
    } else if (anyDown) {
      dotEl.className = 'dot down';
      sumEl.innerHTML = `<strong>节点故障</strong> · 今日 <span class="mono">${esc(todayTxt)}</span>`;
    } else if (isRecent && recentAgo) {
      dotEl.className = 'dot ok';
      sumEl.innerHTML = `今日 <strong class="mono">${esc(todayTxt)}</strong> · <span class="muted">最近使用 ${esc(recentAgo)}</span>`;
    } else {
      dotEl.className = 'dot ok';
      sumEl.innerHTML = `今日 <strong class="mono">${esc(todayTxt)}</strong> · <span class="pop-flow-rates mono">↓ 0 B/s</span>`;
    }
  }

  const showEmpty = msg => {
    stage.classList.add('is-empty');
    leftEl.innerHTML = '';
    midEl.innerHTML = '';
    rightEl.innerHTML = `<div class="pop-flow-empty">${esc(msg)}</div>`;
    const svg = document.getElementById('popFlowSvg');
    if (svg) svg.innerHTML = '';
    lastPopFlowSig = '';
  };
  if (!baseEps.length) {
    showEmpty('暂无代理端口，点击右上角打开主界面添加');
    return;
  }
  if (focus.mode === 'none') {
    showEmpty(running
      ? '暂无使用记录：代理产生流量后，这里只显示正在使用的端口和线路'
      : '内核已停止，暂无使用记录');
    return;
  }
  stage.classList.remove('is-empty');

  const MAX_PILLS = 4;
  const stateAttr = isLive ? 'flowing' : 'recent';

  // Left: only the ports on the shown paths. Live: busiest first; recent: configured order.
  const epBpsInFocus = Object.create(null);
  focus.routes.forEach(r => { epBpsInFocus[r.epId] = (epBpsInFocus[r.epId] || 0) + r.bps; });
  const focusEpIds = Object.keys(epBpsInFocus).sort((a, b) => {
    if (isLive) {
      const ba = Math.max(epBpsInFocus[a], (Number(liveEpById[a]?.down_bps) || 0) + (Number(liveEpById[a]?.up_bps) || 0));
      const bb = Math.max(epBpsInFocus[b], (Number(liveEpById[b]?.down_bps) || 0) + (Number(liveEpById[b]?.up_bps) || 0));
      if (ba !== bb) return bb - ba;
    }
    return epOrder[a] - epOrder[b];
  });
  const visibleEpIds = focusEpIds.slice(0, MAX_PILLS);
  const hiddenEpCount = focusEpIds.length - visibleEpIds.length;

  let leftHtml = visibleEpIds.map(epId => {
    const item = epById[epId];
    const ep = item.endpoint;
    const epFlow = liveEpById[ep.id];
    const col = epColorById[ep.id];
    const bps = isLive
      ? Math.max(epBpsInFocus[ep.id] || 0, epFlow ? (Number(epFlow.down_bps) || 0) + (Number(epFlow.up_bps) || 0) : 0)
      : 0;
    const dCls = item.all_down ? 'down' : (isLive ? 'ok pulse-ok' : 'ok');
    const tip = isLive
      ? `${ep.name} (:${ep.port}) · ${fmtLiveFlowBadge(epFlow || { flowing: true, down_bps: bps })}（点击查看下方端口）`
      : `${ep.name} (:${ep.port}) · 最近使用${recentAgo ? ` ${recentAgo}` : ''}（点击查看下方端口）`;
    return `
      <button type="button"
              class="pop-flow-pill ${isLive ? 'is-flowing' : 'is-recent'} ${item.all_down ? 'is-down' : ''}"
              style="--pill-col:${col}"
              data-pop-flow-ep="${esc(ep.id)}"
              data-ep-state="${stateAttr}"
              data-ep-bps="${bps}"
              data-ep-color="${col}"
              data-ep-down="${item.all_down ? '1' : '0'}"
              title="${esc(tip)}">
        <span class="dot ${dCls}"></span>
        <span class="pop-flow-pill-label">${esc(ep.name)}</span>
        <span class="pop-flow-pill-sub mono">:${ep.port}</span>
      </button>`;
  }).join('');
  if (hiddenEpCount > 0) {
    leftHtml += `
      <button type="button" class="pop-flow-pill is-more" data-pop-flow-open="1" title="打开主界面查看全部 ${focusEpIds.length} 个${isLive ? '正在使用' : '最近使用'}的端口">
        <span class="pop-flow-pill-label">+${hiddenEpCount} 端口</span>
      </button>`;
  }
  leftEl.innerHTML = leftHtml;

  midEl.innerHTML = `
    <div class="pop-flow-hub ${isLive ? 'is-live' : ''}" id="popFlowHub" title="HS-PRX 路由引擎">
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" aria-hidden="true">
        <rect width="24" height="24" rx="6" fill="currentColor"/>
        <path d="M7 8.5h4.2l1.8 3.5-1.8 3.5H7l1.8-3.5L7 8.5Z" fill="var(--mark-fg)"/>
        <circle cx="16.4" cy="12" r="2.2" fill="${anyDown ? '#ef4444' : (running ? '#22c55e' : '#a1a1aa')}"/>
      </svg>
    </div>`;

  // Right: the exits actually used — group-bound ports resolve to the concrete node inside the group.
  const targetMap = new Map();
  focus.routes.forEach(r => {
    const key = r.isDirect ? 'direct' : `node:${r.nodeId}`;
    let tObj = targetMap.get(key);
    if (!tObj) {
      tObj = {
        key,
        kind: r.isDirect ? 'direct' : 'node',
        nodeId: r.nodeId,
        nr: r.isDirect ? null : nodeById[r.nodeId],
        bps: 0,
        colors: [],
        groupName: '',
        epNames: [],
        epRank: Infinity
      };
      targetMap.set(key, tObj);
    }
    const item = epById[r.epId];
    tObj.bps += r.bps;
    const col = epColorById[r.epId];
    if (col && !tObj.colors.includes(col)) tObj.colors.push(col);
    if (item && !tObj.epNames.includes(item.endpoint.name)) tObj.epNames.push(item.endpoint.name);
    const rank = focusEpIds.indexOf(r.epId);
    if (rank >= 0 && rank < tObj.epRank) tObj.epRank = rank;
    if (!tObj.groupName && tObj.nr && item && item.endpoint.group_id && item.group_name && tObj.nr.node.group_id === item.endpoint.group_id) {
      tObj.groupName = item.group_name;
    }
  });
  targetMap.forEach(tObj => {
    if (isLive && tObj.kind === 'node') {
      const nf = liveNodeById[tObj.nodeId];
      if (nf) tObj.bps = Math.max(tObj.bps, (Number(nf.down_bps) || 0) + (Number(nf.up_bps) || 0));
    }
  });
  // Keep exits in the same vertical order as their source ports so the lines don't cross.
  const allTargets = Array.from(targetMap.values()).sort((a, b) => {
    if (a.epRank !== b.epRank) return a.epRank - b.epRank;
    if (isLive && a.bps !== b.bps) return b.bps - a.bps;
    if (a.kind !== b.kind) return a.kind === 'direct' ? 1 : -1;
    return (nodeOrder[a.nodeId] ?? 0) - (nodeOrder[b.nodeId] ?? 0);
  });
  const visibleTargets = allTargets.slice(0, MAX_PILLS);
  const hiddenTargetCount = allTargets.length - visibleTargets.length;

  let rightHtml = visibleTargets.map(tObj => {
    const primaryCol = tObj.colors[0] || flowAccentColor(0);
    const down = tObj.kind === 'node' && tObj.nr.health.status === 'down';
    const via = tObj.epNames.length ? `端口 ${tObj.epNames.join('、')} → ` : '';
    const when = isLive ? '正在使用' : `最近使用${recentAgo ? ` ${recentAgo}` : ''}`;
    let iconHtml = '';
    let label = '';
    let subHtml = '';
    let tip = '';
    if (tObj.kind === 'direct') {
      iconHtml = `<span class="pop-flow-pill-icon">🌐</span>`;
      label = '直连';
      if (isLive && tObj.bps > 0) subHtml = `<span class="pop-flow-pill-sub mono">${esc(fmtRate(tObj.bps))}</span>`;
      tip = `${via}直连出口（命中分流规则，DIRECT）· ${when}`;
    } else {
      const nr = tObj.nr;
      // The flag doubles as the status icon; the group (if any) is named in the tooltip.
      iconHtml = nodeFlagHtml(nr.health, 'xs', nr.node.country_code);
      label = nr.node.name;
      const ms = nr.health.latency_ms || 0;
      if (isLive && tObj.bps > 0) {
        subHtml = `<span class="pop-flow-pill-sub mono">${esc(fmtRate(tObj.bps))}</span>`;
      } else if (ms > 0) {
        subHtml = `<span class="pop-flow-pill-sub mono">${ms}ms</span>`;
      }
      const grpTxt = tObj.groupName ? `分组「${tObj.groupName}」中的节点 ` : '';
      tip = `${via}${grpTxt}${nr.node.name} · ${when}\n${fmtNodeTooltip(nr.health)}`;
    }
    return `
      <button type="button"
              class="pop-flow-pill ${isLive ? 'is-flowing' : 'is-recent'} ${down ? 'is-down' : ''}"
              style="--pill-col:${primaryCol}"
              data-pop-target="${esc(tObj.key)}"
              data-pop-flow-open="1"
              data-target-state="${stateAttr}"
              data-target-bps="${tObj.bps || 0}"
              data-target-colors="${esc(tObj.colors.join(','))}"
              title="${esc(tip)}">
        ${iconHtml}
        <span class="pop-flow-pill-label">${esc(label)}</span>
        ${subHtml}
      </button>`;
  }).join('');
  if (hiddenTargetCount > 0) {
    rightHtml += `
      <button type="button" class="pop-flow-pill is-more" data-pop-flow-open="1" title="打开主界面查看全部出口">
        <span class="pop-flow-pill-label">+${hiddenTargetCount} 出口</span>
      </button>`;
  }
  rightEl.innerHTML = rightHtml;

  drawPopFlowLines(false);
  requestAnimationFrame(() => drawPopFlowLines(false));
}

function drawPopFlowLines(force = false) {
  if (!IS_POPOVER) return;
  const stage = document.getElementById('popFlowStage');
  const svg = document.getElementById('popFlowSvg');
  const hub = document.getElementById('popFlowHub');
  if (!stage || !svg || !hub || stage.offsetParent === null) return;

  const sRect = stage.getBoundingClientRect();
  if (sRect.width === 0 || sRect.height === 0) return;

  const st = (status && status.stats) || {};
  const liveBps = (st.down_bps || 0) + (st.up_bps || 0);
  const globalTier = flowSpeedTier(liveBps);
  const dashDur = globalTier === 3 ? '0.78s' : (globalTier === 2 ? '1.1s' : (globalTier === 1 ? '1.45s' : '1.85s'));
  svg.style.setProperty('--flow-dur', dashDur);

  const running = !!(status && status.core && status.core.running);
  const hRect = hub.getBoundingClientRect();
  const hubL = { x: hRect.left - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };
  const hubR = { x: hRect.right - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };

  const leftPills = Array.from(stage.querySelectorAll('.pop-flow-left .pop-flow-pill[data-pop-flow-ep]'));
  const rightPills = Array.from(stage.querySelectorAll('.pop-flow-right .pop-flow-pill[data-pop-target]'));

  const reducedMotion = prefersReducedMotion();
  const sigParts = [
    Math.round(sRect.width), Math.round(sRect.height),
    Math.round(hubL.x), Math.round(hubL.y), Math.round(hubR.x),
    running ? 1 : 0,
    isDarkMode() ? 'd' : 'l',
    reducedMotion ? 'rm' : 'm',
    ...leftPills.map(el => {
      const r = el.getBoundingClientRect();
      return `l:${el.dataset.popFlowEp}:${Math.round(r.top - sRect.top)}:${Math.round(r.right - sRect.left)}:${el.dataset.epState || ''}:${flowSpeedTier(el.dataset.epBps)}:${el.dataset.epColor || ''}:${el.dataset.epDown || 0}`;
    }),
    ...rightPills.map(el => {
      const r = el.getBoundingClientRect();
      return `r:${el.dataset.popTarget}:${Math.round(r.top - sRect.top)}:${Math.round(r.left - sRect.left)}:${el.dataset.targetState || ''}:${flowSpeedTier(el.dataset.targetBps)}:${el.dataset.targetColors || ''}`;
    })
  ];
  const sig = sigParts.join('|');
  if (!force && sig === lastPopFlowSig && svg.childNodes.length > 0) {
    return;
  }
  lastPopFlowSig = sig;

  const cs = getComputedStyle(document.documentElement);
  const cIdle = cs.getPropertyValue('--line-idle').trim() || '#d4d4d8';
  const cDown = cs.getPropertyValue('--line-down').trim() || '#ef4444';
  const cOk = cs.getPropertyValue('--ok').trim() || '#16a34a';

  const els = [];
  const curveD = (x1, y1, x2, y2) => {
    const dx = Math.abs(x2 - x1) * 0.55;
    return `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${(x1 + dx).toFixed(1)} ${y1.toFixed(1)}, ${(x2 - dx).toFixed(1)} ${y2.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`;
  };
  const tierParams = tier => {
    if (tier >= 3) return { count: 2, dur: 1.0 };
    if (tier === 2) return { count: 2, dur: 1.38 };
    if (tier === 1) return { count: 1, dur: 1.7 };
    return { count: 1, dur: 2.0 };
  };
  const packets = (pathD, colors, count, durSec) => {
    if (reducedMotion) return '';
    const palette = Array.isArray(colors) && colors.length ? colors : [cOk];
    const total = Math.max(count, Math.min(palette.length, 2));
    let out = '';
    for (let i = 0; i < total; i++) {
      const col = palette[i % palette.length];
      const begin = (-(durSec / total) * i).toFixed(2);
      out += `
        <circle r="2.4" fill="${col}" opacity="0.96">
          <animateMotion dur="${durSec.toFixed(2)}s" begin="${begin}s" repeatCount="indefinite" path="${pathD}" />
        </circle>
        <circle r="4.8" fill="${col}" opacity="0.22">
          <animateMotion dur="${durSec.toFixed(2)}s" begin="${begin}s" repeatCount="indefinite" path="${pathD}" />
        </circle>`;
    }
    return out;
  };
  // Most recently used path: same colours as the live path but static (no dashes, no packets).
  const recentLine = (d, col, x, y) => {
    els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="1.5" opacity="0.55" stroke-linecap="round"/>`);
    els.push(`<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="1.9" fill="${col}" opacity="0.7"/>`);
  };

  leftPills.forEach(el => {
    const r = el.getBoundingClientRect();
    const x1 = r.right - sRect.left;
    const y1 = r.top - sRect.top + r.height / 2;
    const state = el.dataset.epState;
    const down = el.dataset.epDown === '1';
    const col = el.dataset.epColor || cOk;
    const tier = flowSpeedTier(el.dataset.epBps);
    const d = curveD(x1, y1, hubL.x, hubL.y);
    // A port whose proxy nodes are all down can still be carrying live direct traffic.
    if (running && state === 'flowing') {
      const p = tierParams(tier);
      els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="3.6" class="flow-line-glow" stroke-linecap="round"/>`);
      if (reducedMotion) {
        els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="1.6" stroke-linecap="round"/>`);
      } else {
        els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="1.6" stroke-dasharray="4 3.5" class="flow-line-moving-in" stroke-linecap="round"/>`);
        els.push(packets(d, [col], p.count, p.dur * 0.92));
      }
      els.push(`<circle cx="${x1.toFixed(1)}" cy="${y1.toFixed(1)}" r="2.1" fill="${col}"/>`);
    } else if (down) {
      els.push(`<path d="${d}" fill="none" stroke="${cDown}" stroke-width="1.2" stroke-dasharray="2.5 3.5" stroke-linecap="round"/>`);
    } else if (state === 'recent' || state === 'flowing') {
      recentLine(d, col, x1, y1);
    } else {
      els.push(`<path d="${d}" fill="none" stroke="${cIdle}" stroke-width="1.1" opacity="0.88" stroke-linecap="round"/>`);
    }
  });

  rightPills.forEach(el => {
    const r = el.getBoundingClientRect();
    const x2 = r.left - sRect.left;
    const y2 = r.top - sRect.top + r.height / 2;
    const state = el.dataset.targetState;
    const cols = (el.dataset.targetColors || '').split(',').map(s => s.trim()).filter(Boolean);
    const primaryCol = cols[0] || cOk;
    const tier = flowSpeedTier(el.dataset.targetBps);
    const d = curveD(hubR.x, hubR.y, x2, y2);
    if (running && state === 'flowing') {
      const p = tierParams(tier);
      els.push(`<path d="${d}" fill="none" stroke="${primaryCol}" stroke-width="3.8" class="flow-line-glow" stroke-linecap="round"/>`);
      if (reducedMotion) {
        els.push(`<path d="${d}" fill="none" stroke="${primaryCol}" stroke-width="1.65" stroke-linecap="round"/>`);
      } else {
        els.push(`<path d="${d}" fill="none" stroke="${primaryCol}" stroke-width="1.65" stroke-dasharray="4.5 3.5" class="flow-line-moving-out" stroke-linecap="round"/>`);
        els.push(packets(d, cols.length ? cols : [primaryCol], p.count, p.dur));
      }
      els.push(`<circle cx="${x2.toFixed(1)}" cy="${y2.toFixed(1)}" r="2.1" fill="${primaryCol}"/>`);
    } else if (state === 'recent' || state === 'flowing') {
      recentLine(d, primaryCol, x2, y2);
    } else if (state === 'down') {
      els.push(`<path d="${d}" fill="none" stroke="${cDown}" stroke-width="1.15" stroke-dasharray="2.5 3.5" stroke-linecap="round"/>`);
    } else {
      els.push(`<path d="${d}" fill="none" stroke="${cIdle}" stroke-width="1.1" opacity="0.82" stroke-linecap="round"/>`);
    }
  });

  svg.setAttribute('viewBox', `0 0 ${sRect.width} ${sRect.height}`);
  svg.innerHTML = els.join('');
}

// ============================================================
// Menu Bar Popover Renderer (Magpie-inspired compact collapsible view)
// ============================================================
const DEFAULT_POPOVER_ORDER = ['control', 'flow', 'usage', 'ports'];
let popOrganizeMode = false;

function normalizePopoverPrefs(desk) {
  const d = desk || {};
  const showSwitch = d.popover_show_switch !== false;
  const showRouting = d.popover_show_routing !== false;
  const rawDays = Number(d.popover_usage_days);
  const usageDays = (rawDays === 7 || rawDays === 14 || rawDays === 30) ? rawDays : 14;
  const order = [];
  const seen = new Set();
  (Array.isArray(d.popover_order) ? d.popover_order : []).forEach(id => {
    if (DEFAULT_POPOVER_ORDER.includes(id) && !seen.has(id)) {
      seen.add(id);
      order.push(id);
    }
  });
  DEFAULT_POPOVER_ORDER.forEach(id => {
    if (!seen.has(id)) order.push(id);
  });
  const hiddenSet = new Set(
    (Array.isArray(d.popover_hidden) ? d.popover_hidden : []).filter(id => DEFAULT_POPOVER_ORDER.includes(id))
  );
  return { showSwitch, showRouting, usageDays, order, hiddenSet };
}

let lastSentPopoverHeight = 0;
let popoverResizeRaf = 0;

function measureDesiredPopoverHeight() {
  const shell = document.getElementById('popoverShell');
  const body = document.getElementById('popBody');
  const inner = document.getElementById('popBodyInner');
  if (!shell || !body || !inner) return 0;
  const header = shell.querySelector('.pop-header');
  const footer = shell.querySelector('.pop-footer');
  const cs = getComputedStyle(body);
  const padY = (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0);
  const h = Math.ceil((header ? header.offsetHeight : 0) + inner.offsetHeight + padY + (footer ? footer.offsetHeight : 0) + 2);
  return Math.max(180, Math.min(620, h));
}

function schedulePopoverResize() {
  if (!IS_POPOVER) return;
  if (popoverResizeRaf) cancelAnimationFrame(popoverResizeRaf);
  popoverResizeRaf = requestAnimationFrame(() => {
    popoverResizeRaf = 0;
    const h = measureDesiredPopoverHeight();
    if (!h) return;
    if (Math.abs(h - lastSentPopoverHeight) >= 2) {
      lastSentPopoverHeight = h;
      postNative({ action: 'resizePopover', height: h });
    }
  });
}

function applyPopoverLayout(prefs) {
  const shell = document.getElementById('popoverShell');
  const blocksEl = document.getElementById('popBlocks');
  if (!blocksEl) return;
  if (shell) shell.classList.toggle('is-organizing', popOrganizeMode);

  const orgBtn = document.getElementById('popOrganizeBtn');
  const resetBtn = document.getElementById('popOrganizeResetBtn');
  if (orgBtn) orgBtn.textContent = popOrganizeMode ? '完成' : '整理';
  if (resetBtn) resetBtn.classList.toggle('hidden', !popOrganizeMode);

  // Reorder DOM nodes only when not actively dragging and order differs
  if (!isDraggingUI) {
    const curOrder = Array.from(blocksEl.children).map(el => el.dataset.popBlock);
    const sameOrder = curOrder.length === prefs.order.length && curOrder.every((id, idx) => id === prefs.order[idx]);
    if (!sameOrder) {
      prefs.order.forEach(id => {
        const blk = blocksEl.querySelector(`.pop-block[data-pop-block="${id}"]`);
        if (blk) blocksEl.appendChild(blk);
      });
    }
  }

  // Control card inner rows (switch + routing)
  const svcRow = document.getElementById('popServiceRow');
  const routeRow = document.getElementById('popRouteRow');
  const ctrlCard = document.getElementById('popControlCard');
  if (svcRow) svcRow.classList.toggle('hidden', !prefs.showSwitch);
  if (routeRow) routeRow.classList.toggle('hidden', !prefs.showRouting);
  if (ctrlCard) {
    ctrlCard.classList.toggle('is-single-row', prefs.showSwitch !== prefs.showRouting);
    ctrlCard.classList.toggle('hidden', !prefs.showSwitch && !prefs.showRouting);
  }
  const orgSw = document.getElementById('popOrgSwitchChk');
  const orgRt = document.getElementById('popOrgRoutingChk');
  if (orgSw) orgSw.checked = prefs.showSwitch;
  if (orgRt) orgRt.checked = prefs.showRouting;

  DEFAULT_POPOVER_ORDER.forEach(id => {
    const blk = blocksEl.querySelector(`.pop-block[data-pop-block="${id}"]`);
    if (!blk) return;
    const isHidden = prefs.hiddenSet.has(id) || (id === 'control' && !prefs.showSwitch && !prefs.showRouting);
    blk.classList.toggle('is-pop-hidden', isHidden);
    blk.classList.toggle('hidden', !popOrganizeMode && isHidden);
    const visChk = blk.querySelector(`input[data-pop-vis="${id}"]`);
    if (visChk) setSwitch(visChk, !prefs.hiddenSet.has(id));
  });

  schedulePopoverResize();
}

function renderPopover() {
  if (!status || !IS_POPOVER) return;

  const hostOffline = isHostOffline(status);
  const hasCrit = !hostOffline && !!(status.critical_down && status.critical_down.length > 0);
  const running = !!status.core.running;
  const nodes = status.nodes || [];
  const eps = status.endpoints || [];
  const healthyNodes = nodes.filter(nr => nr.health.status === 'healthy').length;
  const st = status.stats || {};
  const prefs = normalizePopoverPrefs(status.desktop);

  applyPopoverLayout(prefs);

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
  syncRouteSelectors(status.routing.mode, status.routing.final_action);

  // Mini 7 / 14 / 30-day heatmap
  const rangeDays = prefs.usageDays;
  const heatTitleEl = document.getElementById('popHeatTitle');
  if (heatTitleEl) {
    heatTitleEl.textContent = rangeDays === 30 ? '近 1 个月用量' : `近 ${rangeDays} 天用量`;
  }
  document.querySelectorAll('#popUsageRangePills [data-pop-days]').forEach(btn => {
    const active = Number(btn.dataset.popDays) === rangeDays;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-checked', active ? 'true' : 'false');
  });
  const miniAll = Array.isArray(st.recent_heatmap) ? st.recent_heatmap : [];
  const mini = miniAll.length > rangeDays ? miniAll.slice(miniAll.length - rangeDays) : miniAll;
  const days = st.active_days || 0;
  const streak = st.current_streak_days || 0;
  document.getElementById('popHeatMeta').textContent = days > 0 ? `活跃 ${days} 天 · 连续 ${streak} 天` : '按日汇总流量';
  const heatEl = document.getElementById('popMiniHeat');
  heatEl.classList.toggle('is-7d', rangeDays === 7);
  heatEl.classList.toggle('is-14d', rangeDays === 14);
  heatEl.classList.toggle('is-30d', rangeDays === 30);
  if (mini.length) {
    const padCount = Math.max(0, rangeDays - mini.length);
    const padHtml = padCount > 0 ? Array.from({ length: padCount }, () => `<div class="pop-mini-cell lvl-0"></div>`).join('') : '';
    heatEl.innerHTML = padHtml + mini.map(c => {
      const tip = `${c.date}：${fmtBytes(c.total_bytes)}（↑ ${fmtBytes(c.upload_bytes)} / ↓ ${fmtBytes(c.download_bytes)}）`;
      return `<div class="pop-mini-cell lvl-${c.level || 0}" title="${esc(tip)}"></div>`;
    }).join('');
  } else {
    heatEl.innerHTML = Array.from({ length: rangeDays }, () => `<div class="pop-mini-cell lvl-0"></div>`).join('');
  }

  // Ports & bound nodes (collapsed by default; click port header to expand/collapse; ONLY real latency shown)
  const nodeById = Object.create(null);
  nodes.forEach(n => { nodeById[n.node.id] = n; });

  renderPopoverFlowCard(eps, nodes, nodeById, running, st);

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
      const dCls = !ep.enabled ? '' : (item.listen_unavailable ? 'warn' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn')));
      const boundIds = item.effective_node_ids || ep.node_ids || [];

      const activeNr = item.active_node_id ? nodeById[item.active_node_id] : null;
      let summaryHtml = item.group_name
        ? `<span class="muted">分组「${esc(item.group_name)}」暂无节点</span>`
        : `<span class="muted">${esc(t('ports.noNodes'))}</span>`;
      if (ep.enabled && item.listen_unavailable) {
        summaryHtml = `<span class="warn-text" title="监听地址尚未出现在本机网卡上（例如 Docker 网桥还没创建），地址出现后会自动开始监听">等待监听地址就绪</span>`;
      } else if (item.all_down) {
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
    updPill.title = isDesktopClient()
      ? `点击直接跳转到「设置 → HS-PRX 应用程序」一键升级至 v${us.app_latest}`
      : (isWebGuideDeployEnv()
          ? `点击打开当前部署环境（${status.deployment_label || '无头/容器'}）的升级提示网页`
          : `点击前往「设置 → HS-PRX 应用程序」升级至 v${us.app_latest}`);
    updPill.classList.remove('hidden');
  } else {
    updPill.classList.add('hidden');
  }
  schedulePopoverResize();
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
    host = (window.location.hostname || '127.0.0.1').replace(/^\[|\]$/g, '');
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

  const deskCard = document.getElementById('desktopSettingsCard');
  const daemonCard = document.getElementById('daemonSettingsCard');
  const daemonAppBtn = document.getElementById('daemonInstallAppBtn');
  const daemonHelpSub = document.getElementById('daemonHelpSub');

  const showDeskCard = deskClient;
  const showDaemonCard = deskClient || canWebDaemon;

  if (deskCard) {
    deskCard.classList.toggle('hidden', !showDeskCard);
    const hasPopoverUI = status.os === 'darwin' || status.os === 'windows';
    deskCard.querySelectorAll('[data-macos-popover-opt="1"]').forEach(row => {
      row.classList.toggle('hidden', !hasPopoverUI);
    });
    if (status.os === 'windows') {
      const popRow = document.getElementById('deskPopoverChk')?.closest('.group-row');
      if (popRow) {
        const t = popRow.querySelector('.row-title');
        const s = popRow.querySelector('.row-sub');
        if (t) t.textContent = '吸附任务栏状态卡';
        if (s) s.textContent = '左键点击系统托盘图标弹出精简状态卡';
      }
      const dockRow = document.getElementById('deskHideDockChk')?.closest('.group-row');
      if (dockRow) dockRow.classList.add('hidden');
      const mbRow = document.getElementById('deskHideMenuBarChk')?.closest('.group-row');
      if (mbRow) {
        const t = mbRow.querySelector('.row-title');
        const s = mbRow.querySelector('.row-sub');
        if (t) t.textContent = '隐藏系统托盘图标';
        if (s) s.textContent = '开启后将始终展示独立主窗口，防止无法唤起';
      }
    }
  }
  if (daemonCard) daemonCard.classList.toggle('hidden', !showDaemonCard);

  if (daemonAppBtn) {
    daemonAppBtn.classList.toggle('hidden', !deskClient);
  }
  if (daemonHelpSub) {
    if (status.os === 'windows') {
      daemonHelpSub.textContent = deskClient
        ? '「登录后托盘自启」免管理员权限（HKCU Run）；「Windows 系统服务」开机免登录后台运行，使用独立 %ProgramData%\\HS-PRX 配置目录'
        : 'Windows 系统服务由管理员通过 hs-prx --scope system daemon install --system 管理';
    } else {
      daemonHelpSub.textContent = deskClient
        ? '「开机后台自启」与「登录后托盘自启」可安全同时开启：后台服务免登录运行，托盘进程自动附着且全局仅保留一个状态栏图标'
        : '点击「开机后台自启」将自动配置 systemd 系统服务，服务器重启后自动运行';
    }
  }
  const winMigBtn = document.getElementById('winMigrateSvcBtn');
  const winSvcRow = document.getElementById('winSvcAttachedRow');
  const isWin = status.os === 'windows';
  const isWinSvc = currentDeployEnv() === 'windows_service';
  if (winMigBtn) {
    winMigBtn.classList.toggle('hidden', !(isWin && deskClient && !isWinSvc));
  }
  if (winSvcRow) {
    winSvcRow.classList.toggle('hidden', !(isWin && isWinSvc));
  }

  // Hide desktop-only notification, category switches & critical popup controls in Web Management UI.
  const permBox = document.getElementById('notifyPermBox');
  const aDesktopRow = document.getElementById('aDesktopRow');
  const aCriticalRow = document.getElementById('aCriticalRow');
  const notifyEventsFold = document.getElementById('notifyEventsFold');
  const testCriticalBtn = document.getElementById('testCriticalBtn');
  const alertsTitle = document.getElementById('alertsCardTitle');
  const testNotifyBtn = document.getElementById('testNotifyBtn');

  if (permBox) permBox.classList.toggle('hidden', !deskClient);
  if (aDesktopRow) aDesktopRow.classList.toggle('hidden', !deskClient);
  if (aCriticalRow) aCriticalRow.classList.toggle('hidden', !deskClient);
  if (notifyEventsFold) notifyEventsFold.classList.toggle('hidden', !deskClient);
  if (testCriticalBtn) testCriticalBtn.classList.toggle('hidden', !deskClient);
  if (alertsTitle) {
    alertsTitle.textContent = deskClient ? '系统通知与异常提醒' : '告警回调（Webhook）';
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
      webStateBadge.textContent = status.os === 'darwin'
        ? '已关闭（macOS 默认）'
        : (status.os === 'windows' ? '已关闭（Windows 默认）' : '已关闭');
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
  const deployEnv = currentDeployEnv();
  if (webSub) {
    if (!webEnabled) {
      if (deployEnv === 'docker') {
        webSub.textContent = '容器环境已关闭外部浏览器访问；如需开启可在宿主机执行 docker exec -it <容器名> hs-prx web enable 或打开右侧开关';
      } else if (deployEnv === 'macos_desktop') {
        webSub.textContent = 'macOS 桌面版默认关闭外部浏览器访问（HS-PRX.app 桌面客户端与命令行不受影响）；如需在浏览器管理请手动开启';
      } else if (deployEnv === 'macos_headless') {
        webSub.textContent = 'macOS 默认关闭外部浏览器访问（命令行不受影响）；打开右侧开关或在终端执行 hs-prx web on 即可访问';
      } else if (deployEnv === 'windows_desktop') {
        webSub.textContent = 'Windows 默认关闭外部浏览器访问并启用强制本地认证；如需在浏览器管理请先设置账号密码再手动开启';
      } else if (deployEnv === 'windows_service' || deployEnv === 'windows_headless') {
        webSub.textContent = 'Windows 默认关闭外部浏览器访问；如需开启请在终端执行 hs-prx web enable 设置凭据后开启';
      } else if (deployEnv === 'linux_desktop') {
        webSub.textContent = '已关闭外部浏览器访问（Linux 桌面端与命令行不受影响）；打开右侧开关或执行 hs-prx web on 后可通过浏览器访问';
      } else {
        webSub.textContent = '已关闭外部浏览器访问（仅保留命令行 / API）；打开右侧开关或执行 hs-prx web enable 后即可通过浏览器访问';
      }
    } else {
      if (deployEnv === 'docker') {
        webSub.textContent = '容器环境已允许浏览器访问；支持账号密码身份验证并随时修改（请确认容器已通过 -p 映射管理端口）';
      } else if (deployEnv === 'linux_headless') {
        webSub.textContent = '无头服务器已开启 Web 管理；支持账号密码身份验证并随时修改（可通过 hs-prx web enable 配置随机端口与凭据）';
      } else {
        webSub.textContent = '已允许外部浏览器访问；支持账号密码身份验证并随时修改（无头 Linux 可通过 hs-prx web enable 开启随机端口）';
      }
    }
  }
  if (webCopyBtn) {
    webCopyBtn.classList.toggle('hidden', !webEnabled);
  }
  if (webAuthEditBtn) {
    webAuthEditBtn.textContent = status.web_auth_enabled ? '修改账号 / 密码' : '设置账号 / 密码';
    webAuthEditBtn.classList.remove('hidden');
  }
  if (webLogoutBtn) {
    webLogoutBtn.classList.toggle('hidden', !(webEnabled && hasAnyAuth && !deskClient));
  }
}

function renderDesktopChrome() {
  const desk = status.desktop || { popover_mode: true, hide_dock_icon: true, hide_menu_bar_icon: false, hide_status_bar: false };
  const prefs = normalizePopoverPrefs(desk);
  const shell = document.getElementById('appShell');
  shell.classList.toggle('hide-status-bar', isDesktopClient() && !!desk.hide_status_bar);
  if (desktopInFlight > 0) return;

  setSwitch(document.getElementById('deskPopoverChk'), !!desk.popover_mode);
  setSwitch(document.getElementById('deskHideDockChk'), !!desk.hide_dock_icon);
  setSwitch(document.getElementById('deskHideMenuBarChk'), !!desk.hide_menu_bar_icon);
  setSwitch(document.getElementById('deskHideStatusBarChk'), !!desk.hide_status_bar);
  setSwitch(document.getElementById('deskPopShowSwitchChk'), prefs.showSwitch);
  setSwitch(document.getElementById('deskPopShowRoutingChk'), prefs.showRouting);
  document.querySelectorAll('#deskPopUsageDaysSeg [data-desk-days]').forEach(btn => {
    btn.classList.toggle('active', Number(btn.dataset.deskDays) === prefs.usageDays);
  });
  const popSum = document.getElementById('deskPopSummaryBadge');
  if (popSum) {
    const parts = [];
    if (prefs.showSwitch) parts.push('开关');
    if (prefs.showRouting) parts.push('分流');
    parts.push(prefs.usageDays === 30 ? '1月' : `${prefs.usageDays}天`);
    popSum.textContent = parts.join(' · ');
  }

  document.getElementById('deskPopoverChk').disabled = !!desk.hide_menu_bar_icon;
  document.getElementById('deskHideDockChk').disabled = !!desk.hide_menu_bar_icon;
}

function applyIncomingStatus(next, { allowRevReset = false } = {}) {
  if (!next || typeof next !== 'object') return false;
  const rev = Number(next.config_revision) || 0;
  // Drop stale snapshots from BOTH delayed GETs and delayed SSE frames (backend revisions are monotonic across restarts).
  if (!allowRevReset && rev > 0 && lastKnownConfigRev > 0 && rev < lastKnownConfigRev) {
    return false;
  }
  if (rev > 0) {
    lastKnownConfigRev = rev;
  }
  status = next;
  renderAll();
  return true;
}

function renderLiveTrafficStrip() {
  if (!status || IS_POPOVER) return;
  const hostOffline = isHostOffline(status);
  const hasCrit = !hostOffline && !!(status.critical_down && status.critical_down.length > 0);
  const stLive = status.stats || {};
  const liveFlowingEpCount = (stLive.live_endpoints || []).filter(e => e.flowing).length;
  const flowLiveDot = document.getElementById('flowLiveDot');
  if (flowLiveDot) {
    flowLiveDot.className = 'dot ' + (status.core.running
      ? (hostOffline ? 'warn' : (hasCrit ? 'down' : (liveFlowingEpCount > 0 ? 'ok pulse-ok' : 'ok')))
      : '');
  }
  const flowLiveSub = document.getElementById('flowLiveSub');
  if (flowLiveSub) {
    flowLiveSub.textContent = status.core.running
      ? (hostOffline
          ? '等待本机联网'
          : (liveFlowingEpCount > 0
              ? `实时传输中 · ↓ ${fmtRate(stLive.down_bps || 0)} · ↑ ${fmtRate(stLive.up_bps || 0)}`
              : '实时监测 · 空闲待命'))
      : t('core.stopped');
  }
}

function renderActiveTab() {
  if (!status || IS_POPOVER) return;
  dirtyTabs.delete(activeTab);
  if (activeTab === 'ports') {
    renderPorts();
  } else if (activeTab === 'nodes') {
    renderNodes();
  } else if (activeTab === 'routing') {
    renderRouting();
  } else if (activeTab === 'system') {
    renderSystem();
    renderAppUpdateCard();
    renderDNSProviders();
    renderDirectDNSProviders();
    renderDNSCache();
    renderDNSHosts();
    if (status.notification_permission) renderNotifyPermission(status.notification_permission);
    renderEvents();
  } else if (activeTab === 'stats') {
    refreshStats(false);
  }
}

function renderTrafficOnly() {
  if (!status) return;
  if (IS_POPOVER) {
    renderPopover();
    return;
  }
  renderLiveTrafficStrip();
  if (activeTab === 'ports') {
    renderPorts();
  } else if (activeTab === 'stats') {
    refreshStats(false);
  } else {
    dirtyTabs.add('ports');
  }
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
  if (routingInFlight === 0) {
    syncRouteSelectors(status.routing.mode, status.routing.final_action);
  }

  renderLiveTrafficStrip();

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
  const topUpdPill = document.getElementById('topUpdatePill');
  if (topUpdPill) {
    if (us.app_has_update && us.app_latest) {
      topUpdPill.textContent = `新版 v${us.app_latest}`;
      topUpdPill.title = isDesktopClient()
        ? `点击直接跳转到「设置 → HS-PRX 应用程序」一键升级至 v${us.app_latest}`
        : (isWebGuideDeployEnv()
            ? `点击打开当前环境（${status.deployment_label || '容器/无头版'}）的网页升级指引`
            : `点击跳转到「设置 → HS-PRX 应用程序」升级至 v${us.app_latest}`);
      topUpdPill.classList.remove('hidden');
    } else {
      topUpdPill.classList.add('hidden');
    }
  }

  // Lazy per-tab rendering: mark all tabs stale and render only the currently visible tab.
  dirtyTabs.add('ports');
  dirtyTabs.add('nodes');
  dirtyTabs.add('routing');
  dirtyTabs.add('system');
  dirtyTabs.add('stats');
  renderActiveTab();
}

function flowAccentColor(idx) {
  const pal = isDarkMode() ? FLOW_PALETTE_DARK : FLOW_PALETTE_LIGHT;
  return pal[Math.abs(Number(idx) || 0) % pal.length];
}

function flowSpeedTier(bps) {
  const v = Number(bps) || 0;
  if (v >= 1024 * 1024) return 3;
  if (v >= 64 * 1024) return 2;
  if (v > 0) return 1;
  return 0;
}

function fmtLiveFlowBadge(flowObj) {
  if (!flowObj || !flowObj.flowing) return '';
  const dn = Number(flowObj.down_bps) || 0;
  const up = Number(flowObj.up_bps) || 0;
  if (dn > 0) return `↓ ${fmtRate(dn)}`;
  if (up > 0) return `↑ ${fmtRate(up)}`;
  const conns = Number(flowObj.active_connections) || 0;
  return conns > 0 ? `${conns} 连接` : '传输中';
}

function renderPorts() {
  if (isDraggingUI) return;
  const eps = status.endpoints || [];
  const nodes = status.nodes || [];
  const groups = status.groups || [];
  const nodeById = Object.create(null);
  nodes.forEach(n => { nodeById[n.node.id] = n; });
  const epById = Object.create(null);
  const epColorById = Object.create(null);
  eps.forEach((item, idx) => {
    epById[item.endpoint.id] = item;
    epColorById[item.endpoint.id] = flowAccentColor(idx);
  });
  const groupCountById = Object.create(null);
  nodes.forEach(nr => {
    if (nr.node.group_id) {
      groupCountById[nr.node.group_id] = (groupCountById[nr.node.group_id] || 0) + 1;
    }
  });

  if (!eps.length) {
    document.getElementById('flowCard').classList.add('hidden');
    document.getElementById('portsList').innerHTML = `<div class="empty">${esc(t('ports.empty'))}</div>`;
    portsSelectMode = false;
    selectedPortIds.clear();
    syncPortsBatchUI();
    return;
  }
  document.getElementById('flowCard').classList.remove('hidden');

  if (focusedEndpointId && !epById[focusedEndpointId]) {
    focusedEndpointId = '';
  }
  const isOverviewMode = !focusedEndpointId && eps.length > 1;
  const focused = focusedEndpointId ? epById[focusedEndpointId] : (eps.length === 1 ? eps[0] : null);
  const fep = focused ? focused.endpoint : null;
  const isGroupBound = !!(focused && fep.group_id && focused.group_name);
  const boundIds = focused ? (focused.effective_node_ids || fep.node_ids || []) : [];
  const unboundNodes = focused ? nodes.filter(nr => nr.node.enabled && !boundIds.includes(nr.node.id)) : [];

  const running = !!(status.core && status.core.running);
  const stSummary = status.stats || {};
  const liveEpById = Object.create(null);
  (stSummary.live_endpoints || []).forEach(e => { liveEpById[e.endpoint_id] = e; });
  const liveNodeById = Object.create(null);
  (stSummary.live_nodes || []).forEach(n => { liveNodeById[n.node_id] = n; });
  const liveRoutes = stSummary.live_routes || [];

  // Paths to highlight: in use right now ('live'), else the most recently used ('recent').
  // Every "flowing" decision below derives from these filtered routes (disabled ports, deleted
  // nodes and zero-speed routes of failed ports are already excluded).
  const flowFocus = computeFlowFocus(stSummary, eps, nodeById, running);
  const focusLive = running && flowFocus.mode === 'live';
  const focusUsedState = flowFocus.mode === 'live' ? 'flowing' : (flowFocus.mode === 'recent' ? 'recent' : '');
  const focusRecentAgo = flowFocus.mode === 'recent' ? fmtRelativeTime(flowFocus.lastAt) : '';
  const focusEpIds = new Set(flowFocus.routes.map(r => r.epId));
  const focusNodeColors = Object.create(null);
  const focusNodeIdsByEp = Object.create(null);
  const focusGroupIds = new Set();
  flowFocus.routes.forEach(r => {
    if (r.isDirect) return;
    const col = epColorById[r.epId];
    if (!focusNodeColors[r.nodeId]) focusNodeColors[r.nodeId] = [];
    if (col && !focusNodeColors[r.nodeId].includes(col)) focusNodeColors[r.nodeId].push(col);
    if (!focusNodeIdsByEp[r.epId]) focusNodeIdsByEp[r.epId] = new Set();
    focusNodeIdsByEp[r.epId].add(r.nodeId);
    const gid = nodeById[r.nodeId].node.group_id;
    if (gid) focusGroupIds.add(gid);
  });
  const focusNodeIdsInGroup = gid => new Set(flowFocus.routes
    .filter(r => !r.isDirect && nodeById[r.nodeId].node.group_id === gid)
    .map(r => r.nodeId));

  const isEndpointFlowing = item => !!(focusLive && focusEpIds.has(item.endpoint.id));
  const flowingEps = eps.filter(isEndpointFlowing);
  const flowingDirectRoutes = focusLive
    ? liveRoutes.filter(r => r.flowing && r.is_direct && epById[r.endpoint_id] && focusEpIds.has(r.endpoint_id))
    : [];
  const focusSourceEpsForNode = nid => {
    const seen = new Set();
    const out = [];
    flowFocus.routes.forEach(r => {
      if (!r.isDirect && r.nodeId === nid && epById[r.epId] && !seen.has(r.epId)) {
        seen.add(r.epId);
        out.push(epById[r.epId]);
      }
    });
    return out;
  };
  // Multi-port overview only lists the used / recently used paths; with no usage record yet it
  // keeps the full idle overview so a fresh setup is still visible.
  const overviewFiltered = isOverviewMode && flowFocus.mode !== 'none';

  // Ports whose live traffic currently leaves through this node.
  const flowingSourceEpsForNode = nid => (focusLive ? focusSourceEpsForNode(nid) : []);

  const standbySourceEpsForNode = nid =>
    eps.filter(item => item.endpoint.enabled && !item.all_down && item.active_node_id === nid);

  const renderPortTagsHtml = (nid, includeStandby) => {
    const liveSrc = flowingSourceEpsForNode(nid);
    const liveIds = new Set(liveSrc.map(x => x.endpoint.id));
    const chips = liveSrc.map(item => {
      const col = epColorById[item.endpoint.id];
      return `<span class="flow-port-tag is-live mono" style="--tag-col:${col}" data-focus-ep="${esc(item.endpoint.id)}" title="${esc(item.endpoint.name)} (:${item.endpoint.port}) 实时流量正经由此节点发出">
        <i class="flow-port-dot"></i>:${item.endpoint.port}
      </span>`;
    });
    if (includeStandby) {
      standbySourceEpsForNode(nid).forEach(item => {
        if (liveIds.has(item.endpoint.id)) return;
        chips.push(`<span class="flow-port-tag mono" data-focus-ep="${esc(item.endpoint.id)}" title="端口 ${esc(item.endpoint.name)} (:${item.endpoint.port}) 当前默认出口">:${item.endpoint.port}</span>`);
      });
    }
    return chips.length ? `<span class="flow-port-tags">${chips.join('')}</span>` : '';
  };

  if (isOverviewMode) {
    const hiddenCount = eps.length - focusEpIds.size;
    const hiddenNote = hiddenCount > 0 ? ` · 其余 ${hiddenCount} 个端口未使用，可在下方端口列表点击查看` : '';
    let headSummary;
    if (flowFocus.mode === 'live') {
      headSummary = `${focusEpIds.size} 个端口实时传输中 · ↓ ${fmtRate(stSummary.down_bps || 0)} · ↑ ${fmtRate(stSummary.up_bps || 0)}${hiddenNote}`;
    } else if (flowFocus.mode === 'recent') {
      headSummary = `当前无代理流量 · 显示最近使用的线路${focusRecentAgo ? `（${focusRecentAgo}）` : ''}${hiddenNote}`;
    } else {
      headSummary = `共 ${eps.length} 个监听端口 · 任意端口有流量时将自动点亮对应端口与出口节点（点击端口可管理队列）`;
    }
    document.getElementById('flowHead').innerHTML = `
      <div class="flow-head-title">
        <span>实时流量拓扑</span>
        <span class="mono muted small">${esc(headSummary)}</span>
      </div>`;
  } else {
    const strategyText = focused.group_strategy === 'fastest' ? '自动切换最快节点' : '按组内顺序故障转移';
    const targetSelectHtml = `
      <div class="flow-head-actions">
        ${eps.length > 1 ? `<button type="button" class="flow-overview-btn" data-clear-focus-ep="1" title="返回查看全部端口实时流量拓扑">← 全部端口实时</button>` : ''}
        <div class="flow-target-wrap">
          <span class="flow-target-lbl">绑定分组</span>
          <select class="flow-target-select" data-ep-target-select="${esc(fep.id)}" title="为当前端口选择节点分组，失败时自动回落至组内其他可用节点">
            ${groups.map(g => `<option value="group:${esc(g.id)}" ${fep.group_id === g.id ? 'selected' : ''}>${esc(g.name)}（${groupCountById[g.id] || 0} 节点${g.strategy === 'fastest' ? ' · 自动最快' : ''}）</option>`).join('')}
          </select>
        </div>
      </div>`;

    const headSummary = `${fep.listen}:${fep.port} · ${protoLabel(fep.protocol)} · 分组「${focused.group_name || '默认分组'}」（${boundIds.length} 节点 · ${strategyText}）`;

    document.getElementById('flowHead').innerHTML = `
      <div class="flow-head-title">
        <span>${esc(fep.name)}</span>
        <span class="mono muted small">${esc(headSummary)}</span>
      </div>
      ${targetSelectHtml}`;
  }

  const shownEps = overviewFiltered ? eps.filter(item => focusEpIds.has(item.endpoint.id)) : eps;
  document.getElementById('flowEndpoints').innerHTML = shownEps.map(item => {
    const ep = item.endpoint;
    const isSel = !isOverviewMode && focused && ep.id === focused.endpoint.id;
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const epFlow = liveEpById[ep.id];
    const inFocus = focusEpIds.has(ep.id);
    const isFlowing = isEndpointFlowing(item) || (running && inFocus && focusUsedState === 'flowing');
    const isRecent = !isFlowing && inFocus && focusUsedState === 'recent';
    const epCol = epColorById[ep.id];
    const epBps = epFlow ? ((Number(epFlow.down_bps) || 0) + (Number(epFlow.up_bps) || 0)) : 0;
    const dCls = !ep.enabled ? '' : (item.listen_unavailable ? 'warn' : (item.all_down ? 'down' : (isFlowing ? 'ok pulse-ok' : (item.active_node_id ? 'ok' : 'warn'))));
    const tags = [protoLabel(ep.protocol), isLan ? t('ports.lan') : t('ports.local'), ep.auth?.enabled ? t('ports.authOn') : '', ep.enabled && item.listen_unavailable ? '等待监听' : ''].filter(Boolean).join(' · ');

    let liveBadgeHtml = '';
    if (isFlowing) {
      liveBadgeHtml = `<span class="flow-ep-live-badge mono">${esc(fmtLiveFlowBadge(epFlow || { flowing: true }))}</span>`;
    } else if (isRecent) {
      liveBadgeHtml = `<span class="flow-ep-live-badge is-recent"${focusRecentAgo ? ` title="${esc(`最近使用：${focusRecentAgo}`)}"` : ''}>最近使用</span>`;
    }

    return `
      <div class="flow-ep-box ${isSel ? 'selected' : ''} ${isFlowing ? 'is-flowing' : ''} ${isRecent ? 'is-recent' : ''} ${item.all_down ? 'all-down' : ''}"
           style="--ep-flow-col:${epCol}"
           data-focus-ep="${esc(ep.id)}"
           data-ep-flowing="${isFlowing ? '1' : '0'}"
           data-ep-recent="${isRecent ? '1' : '0'}"
           data-ep-bps="${epBps}"
           data-ep-color="${epCol}"
           title="${esc(isSel && eps.length > 1 ? '再次点击返回全部端口实时视图' : '点击管理该端口的故障转移队列')}">
        <span class="dot ${dCls}"></span>
        <div class="flow-ep-body">
          <div class="flow-ep-top">
            <span>${esc(ep.name)}</span>
            ${liveBadgeHtml}
          </div>
          <div class="flow-ep-addr mono">${esc(ep.listen)}:${ep.port}</div>
          <div class="flow-ep-addr">${esc(tags)}</div>
        </div>
      </div>`;
  }).join('');

  const anyFlowing = running && (flowingEps.length > 0 || flowFocus.mode === 'live');
  const anyDown = eps.some(e => e.all_down);
  const liveEpCount = Math.max(flowingEps.length, flowFocus.mode === 'live' ? focusEpIds.size : 0);
  const firstLiveEp = flowingEps[0] || (flowFocus.mode === 'live' ? epById[flowFocus.routes[0].epId] : null);
  const hubAddrText = anyFlowing
    ? `↓ ${fmtRate(stSummary.down_bps || 0)} · ↑ ${fmtRate(stSummary.up_bps || 0)}`
    : (flowFocus.mode === 'recent' && focusRecentAgo
        ? focusRecentAgo
        : (focused ? `${fep.listen}:${fep.port}` : `${eps.filter(e => e.endpoint.enabled).length} 监听端口`));
  const hubPillText = !running
    ? t('core.stopped')
    : (anyFlowing
        ? (liveEpCount > 1 || !firstLiveEp ? `${liveEpCount} 端口传输中` : `${firstLiveEp.endpoint.name} 传输中`)
        : (flowFocus.mode === 'recent'
            ? '最近使用'
            : (focused && isGroupBound ? `分组 · ${focused.group_name}` : '空闲待命')));

  document.getElementById('flowCenter').innerHTML = `
    <div class="flow-hub ${anyFlowing ? 'is-live' : ''}" id="flowHub">
      <svg viewBox="0 0 24 24" width="22" height="22" fill="none">
        <rect width="24" height="24" rx="6" fill="currentColor"/>
        <path d="M7 8.5h4.2l1.8 3.5-1.8 3.5H7l1.8-3.5L7 8.5Z" fill="var(--mark-fg)"/>
        <circle cx="16.4" cy="12" r="2.2" fill="${anyDown ? '#ef4444' : (running ? '#22c55e' : '#a1a1aa')}"/>
      </svg>
      <div class="flow-hub-title">HS-PRX</div>
      <div class="flow-hub-addr mono">${esc(hubAddrText)}</div>
      <span class="flow-hub-pill">${esc(hubPillText)}</span>
    </div>`;

  const renderLiveDirectRowHtml = () => {
    if (!flowingDirectRoutes.length) return '';
    let up = 0;
    let dn = 0;
    let conns = 0;
    const cols = [];
    const seenEp = new Set();
    const tags = [];
    flowingDirectRoutes.forEach(r => {
      up += Number(r.up_bps) || 0;
      dn += Number(r.down_bps) || 0;
      conns += Number(r.active_connections) || 0;
      const item = epById[r.endpoint_id];
      if (item && !seenEp.has(r.endpoint_id)) {
        seenEp.add(r.endpoint_id);
        const col = epColorById[r.endpoint_id];
        cols.push(col);
        tags.push(`<span class="flow-port-tag is-live mono" style="--tag-col:${col}" data-focus-ep="${esc(item.endpoint.id)}"><i class="flow-port-dot"></i>:${item.endpoint.port}</span>`);
      }
    });
    const bps = up + dn;
    const primaryCol = cols[0] || flowAccentColor(0);
    const rateTxt = fmtLiveFlowBadge({ flowing: true, down_bps: dn, up_bps: up, active_connections: conns });
    return `
      <div class="flow-node-row flow-target-row is-flowing is-direct-row"
           style="--node-flow-col:${primaryCol}"
           data-flow-anchor="1"
           data-flow-node="__direct__"
           data-flow-state="flowing"
           data-node-flowing="1"
           data-node-bps="${bps}"
           data-node-colors="${esc(cols.join(','))}"
           title="命中中国大陆 / 局域网 / 白名单分流规则，直接由本机网络发出">
        <div class="flow-node-left">
          <span class="dot ok pulse-ok"></span>
          <span class="node-flag">🌐</span>
          <span class="flow-node-name">直连出口（DIRECT）</span>
          <span class="flow-port-tags">${tags.join('')}</span>
        </div>
        <div class="flow-node-right">
          <span class="flow-node-state mono">${esc(rateTxt)}</span>
        </div>
      </div>`;
  };

  // Port chips for a used / recently used exit: only the ports on the highlighted paths.
  const renderFocusPortTagsHtml = (nid, live) => {
    const chips = focusSourceEpsForNode(nid).map(item => {
      const col = epColorById[item.endpoint.id];
      return live
        ? `<span class="flow-port-tag is-live mono" style="--tag-col:${col}" data-focus-ep="${esc(item.endpoint.id)}" title="${esc(item.endpoint.name)} (:${item.endpoint.port}) 实时流量正经由此节点发出"><i class="flow-port-dot"></i>:${item.endpoint.port}</span>`
        : `<span class="flow-port-tag mono" style="--tag-col:${col}" data-focus-ep="${esc(item.endpoint.id)}" title="${esc(item.endpoint.name)} (:${item.endpoint.port}) 最近经由此节点发出">:${item.endpoint.port}</span>`;
    });
    return chips.length ? `<span class="flow-port-tags">${chips.join('')}</span>` : '';
  };

  // Static direct-exit row for the most recently used paths (optionally only for some ports).
  const renderRecentDirectRowHtml = onlyEpIds => {
    if (flowFocus.mode !== 'recent') return '';
    const directEps = [];
    flowFocus.routes.forEach(r => {
      if (!r.isDirect || !epById[r.epId] || (onlyEpIds && !onlyEpIds.has(r.epId))) return;
      if (!directEps.includes(epById[r.epId])) directEps.push(epById[r.epId]);
    });
    if (!directEps.length) return '';
    const cols = directEps.map(item => epColorById[item.endpoint.id]);
    const tags = directEps.map(item => `<span class="flow-port-tag mono" style="--tag-col:${epColorById[item.endpoint.id]}" data-focus-ep="${esc(item.endpoint.id)}">:${item.endpoint.port}</span>`);
    return `
      <div class="flow-node-row flow-target-row is-recent is-direct-row"
           style="--node-flow-col:${cols[0] || flowAccentColor(0)}"
           data-flow-anchor="1"
           data-flow-node="__direct__"
           data-flow-state="recent"
           data-node-flowing="0"
           data-node-bps="0"
           data-node-colors="${esc(cols.join(','))}"
           title="命中中国大陆 / 局域网 / 白名单分流规则，直接由本机网络发出">
        <div class="flow-node-left">
          <span class="dot ok"></span>
          <span class="node-flag">🌐</span>
          <span class="flow-node-name">直连出口（DIRECT）</span>
          <span class="flow-port-tags">${tags.join('')}</span>
        </div>
        <div class="flow-node-right">
          <span class="flow-node-state mono">${esc(['最近使用', focusRecentAgo].filter(Boolean).join(' · '))}</span>
        </div>
      </div>`;
  };

  const renderOverviewNodeRowHtml = (nid, compactOther = false, used = '') => {
    const nr = nodeById[nid];
    if (!nr) return '';
    const nFlow = liveNodeById[nid];
    const liveSrc = flowingSourceEpsForNode(nid);
    const isFlowing = !!(running && (liveSrc.length > 0 || used === 'flowing'));
    const isRecent = !isFlowing && used === 'recent';
    const standbySrc = standbySourceEpsForNode(nid);
    const isServing = standbySrc.length > 0;
    const isDown = nr.health.status === 'down';
    const nBps = nFlow ? ((Number(nFlow.down_bps) || 0) + (Number(nFlow.up_bps) || 0)) : 0;
    let cols = liveSrc.map(x => epColorById[x.endpoint.id]);
    if (!cols.length && (isFlowing || isRecent)) cols = focusNodeColors[nid] || [];
    const primaryCol = cols[0] || flowAccentColor(0);
    const realMS = nr.health.latency_ms || 0;
    const realStr = realMS > 0 ? `${realMS} ms` : '';

    let stateText = t('ports.standby');
    if (isFlowing) {
      const rateBadge = fmtLiveFlowBadge(nFlow || { flowing: true });
      stateText = realStr ? `${rateBadge} · ${realStr}` : rateBadge;
    } else if (isRecent) {
      stateText = ['最近使用', focusRecentAgo, realStr].filter(Boolean).join(' · ');
    } else if (isServing) {
      stateText = realStr ? `${t('ports.serving')} · ${realStr}` : t('ports.serving');
    } else if (isDown) {
      stateText = nr.health.last_error ? `${t('ports.down')} · ${nr.health.last_error}` : t('ports.down');
    } else if (realStr) {
      stateText = `${t('ports.standby')} · ${realStr}`;
    }

    const leadDot = isFlowing
      ? 'dot ok pulse-ok'
      : (isRecent ? 'dot ok' : (isServing ? (running ? 'dot ok' : 'dot ink') : (isDown ? 'dot down' : 'dot ring')));
    const focusTargetEp = (liveSrc[0] || focusSourceEpsForNode(nid)[0] || standbySrc[0] || eps.find(e => (e.effective_node_ids || e.endpoint.node_ids || []).includes(nid)));
    const flowStateAttr = isFlowing ? 'flowing' : (isRecent ? 'recent' : (isServing ? 'active' : (isDown ? 'down' : 'idle')));
    const portTagsHtml = used ? renderFocusPortTagsHtml(nid, isFlowing) : renderPortTagsHtml(nid, !compactOther);

    return `
      <div class="flow-node-row flow-target-row ${isFlowing ? 'is-flowing' : ''} ${isRecent ? 'is-recent' : ''} ${isServing && !isRecent ? 'is-active' : ''} ${isDown ? 'is-down' : ''}"
           style="--node-flow-col:${primaryCol}"
           ${focusTargetEp ? `data-overview-focus-ep="${esc(focusTargetEp.endpoint.id)}"` : ''}
           data-flow-anchor="1"
           data-flow-node="${esc(nid)}"
           data-flow-state="${flowStateAttr}"
           data-node-flowing="${isFlowing ? '1' : '0'}"
           data-node-bps="${nBps}"
           data-node-colors="${esc(cols.join(','))}"
           title="${esc(fmtNodeTooltip(nr.health))}">
        <div class="flow-node-left">
          <span class="${leadDot}"></span>
          ${nodeFlagHtml(nr.health, '', nr.node.country_code)}
          <span class="flow-node-name">${esc(nr.node.name)}</span>
          ${portTagsHtml}
          <span class="flow-node-host mono">${esc(nr.node.server)}:${nr.node.port}</span>
        </div>
        <div class="flow-node-right">
          <span class="flow-node-state mono">${esc(stateText)}</span>
        </div>
      </div>`;
  };

  // opts.used: 'flowing' | 'recent' marks the node on a highlighted path;
  // opts.anchorUsedOnly: draw a line only to used / flowing rows (other queue rows stay unlinked).
  const renderQueueNodeRowHtml = (nid, idx, totalLen, targetItem, isGrpQueue, opts = {}) => {
    const nr = nodeById[nid];
    if (!nr) return '';
    const used = opts.used || '';
    const tep = targetItem.endpoint;
    const isActive = targetItem.active_node_id === nid && !targetItem.all_down;
    const isDown = nr.health.status === 'down';
    const nFlow = liveNodeById[nid];
    const liveSrc = flowingSourceEpsForNode(nid);
    const isFlowing = !!(running && (liveSrc.length > 0 || used === 'flowing'));
    const isRecent = !isFlowing && used === 'recent';
    const nBps = nFlow ? ((Number(nFlow.down_bps) || 0) + (Number(nFlow.up_bps) || 0)) : 0;
    let cols = liveSrc.map(x => epColorById[x.endpoint.id]);
    if (!cols.length && (isFlowing || isRecent)) cols = focusNodeColors[nid] || [epColorById[tep.id]];
    const primaryCol = cols[0] || epColorById[tep.id] || flowAccentColor(0);
    const hasAnchor = !opts.anchorUsedOnly || isFlowing || isRecent;

    const realMS = nr.health.latency_ms || 0;
    const realStr = realMS > 0 ? `${realMS} ms` : '';
    let stateText = t('ports.standby');
    if (isFlowing) {
      const rateBadge = fmtLiveFlowBadge(nFlow || { flowing: true });
      stateText = realStr ? `${rateBadge} · ${realStr}` : rateBadge;
    } else if (isRecent) {
      stateText = ['最近使用', focusRecentAgo, realStr].filter(Boolean).join(' · ');
    } else if (isActive) {
      stateText = realStr ? `${t('ports.serving')} · ${realStr}` : t('ports.serving');
    } else if (isDown) {
      stateText = nr.health.last_error ? `${t('ports.down')} · ${nr.health.last_error}` : t('ports.down');
    } else if (realStr) {
      stateText = `${t('ports.standby')} · ${realStr}`;
    }
    const leadDot = isFlowing
      ? 'dot ok pulse-ok'
      : (isRecent ? 'dot ok' : (isActive ? (running ? 'dot ok' : 'dot ink') : (isDown ? 'dot down' : 'dot ring')));
    const opsHtml = isGrpQueue
      ? `
        ${idx > 0 ? `<button class="chip-op" data-move-group="${esc(tep.group_id)}" data-move-idx="${idx}" data-move-dir="-1" title="上移分组内优先级">↑</button>` : ''}
        ${idx < totalLen - 1 ? `<button class="chip-op" data-move-group="${esc(tep.group_id)}" data-move-idx="${idx}" data-move-dir="1" title="下移分组内优先级">↓</button>` : ''}`
      : `
        ${idx > 0 ? `<button class="chip-op" data-move-ep="${esc(tep.id)}" data-move-idx="${idx}" data-move-dir="-1" title="上移优先级">↑</button>` : ''}
        ${idx < totalLen - 1 ? `<button class="chip-op" data-move-ep="${esc(tep.id)}" data-move-idx="${idx}" data-move-dir="1" title="下移优先级">↓</button>` : ''}
        <button class="chip-op" data-unbind-ep="${esc(tep.id)}" data-unbind-node="${esc(nid)}" title="解绑该节点">×</button>`;
    const flowStateAttr = isFlowing ? 'flowing' : (isRecent ? 'recent' : (isActive ? 'active' : (isDown ? 'down' : 'idle')));
    return `
      <div class="flow-node-row flow-target-row ${isFlowing ? 'is-flowing' : ''} ${isRecent ? 'is-recent' : ''} ${isActive && !isRecent ? 'is-active' : ''} ${isDown ? 'is-down' : ''}"
           style="--node-flow-col:${primaryCol}"
           ${hasAnchor ? 'data-flow-anchor="1"' : ''}
           data-select-ep="${esc(tep.id)}"
           data-select-node="${esc(nid)}"
           data-flow-node="${esc(nid)}"
           data-flow-state="${flowStateAttr}"
           data-node-flowing="${isFlowing ? '1' : '0'}"
           data-node-bps="${nBps}"
           data-node-colors="${esc(cols.join(','))}"
           title="${esc(fmtNodeTooltip(nr.health))}">
        <div class="flow-node-left">
          <span class="${leadDot}"></span>
          <span class="flow-node-rank mono">#${idx + 1}</span>
          ${nodeFlagHtml(nr.health, '', nr.node.country_code)}
          <span class="flow-node-name">${esc(nr.node.name)}</span>
          ${isFlowing ? renderPortTagsHtml(nid, false) : (isRecent ? renderFocusPortTagsHtml(nid, false) : '')}
          <span class="flow-node-host mono">${esc(nr.node.server)}:${nr.node.port}</span>
        </div>
        <div class="flow-node-right">
          <span class="flow-node-state mono">${esc(stateText)}</span>
          <span class="node-ops">${opsHtml}</span>
        </div>
      </div>`;
  };

  // Collapsible group block renderer: collapsed by default (flow lines attach to the group row);
  // manually expanded to reveal all nodes inside the group for viewing and manual switching.
  // opts.autoExpand: the group is on a used / recently used path → expanded unless the user collapsed it;
  // opts.usedNodeIds + opts.used ('flowing' | 'recent'): the concrete member nodes on that path, which
  // receive the (animated or static) line instead of the group row or the other members.
  const renderFlowGroupBlockHtml = (gid, gname, expandKey, boundEps, showStandbyTags = true, opts = {}) => {
    const memberIds = nodes.filter(nr => nr.node.group_id === gid).map(nr => nr.node.id);
    const memberSet = new Set(memberIds);
    const usedNodeIds = new Set(Array.from(opts.usedNodeIds || []).filter(id => memberSet.has(id)));
    const used = usedNodeIds.size > 0 ? (opts.used || '') : '';
    flowGroupKeyGid.set(expandKey, gid);
    const isExpanded = expandedFlowGroups.has(expandKey) || (!!opts.autoExpand && !collapsedFlowGroups.has(expandKey));

    let chosenEp = boundEps.find(e => e.endpoint.id === overviewGroupTargetEp[gid]);
    if (!chosenEp) {
      chosenEp = boundEps.find(isEndpointFlowing) || boundEps[0];
    }

    let groupUp = 0;
    let groupDown = 0;
    let groupConns = 0;
    const liveSrcMap = new Map();
    const nodeBpsInGroup = Object.create(null);
    if (focusLive) {
      // Sources are the ports whose shown routes actually reach a member of this group — not every
      // port bound to it (a bound port may be going direct while another port uses the group).
      flowFocus.routes.forEach(r => {
        if (r.isDirect || !memberSet.has(r.nodeId) || !epById[r.epId]) return;
        nodeBpsInGroup[r.nodeId] = (nodeBpsInGroup[r.nodeId] || 0) + r.bps;
        liveSrcMap.set(r.epId, epById[r.epId]);
      });
      const routedEps = new Set();
      liveRoutes.forEach(r => {
        if (!r.flowing || r.is_direct || !r.node_id || !memberSet.has(r.node_id) || !liveSrcMap.has(r.endpoint_id)) return;
        groupUp += Number(r.up_bps) || 0;
        groupDown += Number(r.down_bps) || 0;
        groupConns += Number(r.active_connections) || 0;
        routedEps.add(r.endpoint_id);
      });
      // Routes resolved from the port-level fallback have no per-route numbers; use the port's.
      liveSrcMap.forEach((item, epId) => {
        if (routedEps.has(epId)) return;
        const ef = liveEpById[epId];
        if (!ef) return;
        groupUp += Number(ef.up_bps) || 0;
        groupDown += Number(ef.down_bps) || 0;
        groupConns += Number(ef.active_connections) || 0;
      });
    }
    const liveSrcEps = Array.from(liveSrcMap.values());
    const liveSrcIdSet = new Set(liveSrcEps.map(x => x.endpoint.id));
    const isGroupFlowing = !!(running && liveSrcEps.length > 0);
    const isGroupRecent = !isGroupFlowing && used === 'recent';
    const isGroupActive = boundEps.some(e => e.endpoint.enabled && !e.all_down && e.active_node_id);
    const onlineCnt = memberIds.filter(id => nodeById[id]?.health?.status === 'healthy').length;
    const isGroupDown = boundEps.every(e => e.all_down) || (memberIds.length > 0 && memberIds.every(id => nodeById[id]?.health?.status === 'down'));
    const groupBps = groupUp + groupDown;
    let cols = liveSrcEps.map(x => epColorById[x.endpoint.id]);
    if (isGroupRecent) {
      cols = [];
      flowFocus.routes.forEach(r => {
        const col = epColorById[r.epId];
        if (!r.isDirect && memberSet.has(r.nodeId) && col && !cols.includes(col)) cols.push(col);
      });
    }
    const primaryCol = cols[0] || (chosenEp ? epColorById[chosenEp.endpoint.id] : flowAccentColor(0));

    // Representative current exit node for the collapsed summary
    let repNodeId = '';
    let maxNBps = -1;
    Object.keys(nodeBpsInGroup).forEach(nid => {
      if (nodeBpsInGroup[nid] > maxNBps) {
        maxNBps = nodeBpsInGroup[nid];
        repNodeId = nid;
      }
    });
    if (!repNodeId && usedNodeIds.size > 0) {
      repNodeId = memberIds.find(id => usedNodeIds.has(id)) || '';
    }
    if (!repNodeId && chosenEp && chosenEp.active_node_id && nodeById[chosenEp.active_node_id]) {
      repNodeId = chosenEp.active_node_id;
    }
    if (!repNodeId) {
      const anyActiveEp = boundEps.find(e => e.active_node_id && nodeById[e.active_node_id]);
      if (anyActiveEp) repNodeId = anyActiveEp.active_node_id;
    }
    const repNr = repNodeId ? nodeById[repNodeId] : null;
    const repMs = repNr ? (repNr.health.latency_ms || 0) : 0;
    const repLatStr = repMs > 0 ? `${repMs} ms` : '';

    let stateText = t('ports.standby');
    if (isGroupFlowing) {
      const rateTxt = fmtLiveFlowBadge({ flowing: true, down_bps: groupDown, up_bps: groupUp, active_connections: groupConns });
      stateText = repLatStr ? `${rateTxt} · ${repLatStr}` : rateTxt;
    } else if (isGroupRecent) {
      stateText = ['最近使用', focusRecentAgo, repLatStr].filter(Boolean).join(' · ');
    } else if (isGroupActive) {
      stateText = repLatStr ? `${t('ports.serving')} · ${repLatStr}` : t('ports.serving');
    } else if (isGroupDown) {
      stateText = t('ports.allDown');
    } else if (memberIds.length === 0) {
      stateText = '暂无节点';
    }

    const leadDot = isGroupFlowing
      ? 'dot ok pulse-ok'
      : (isGroupRecent ? 'dot ok' : (isGroupActive ? (running ? 'dot ok' : 'dot ink') : (isGroupDown ? 'dot down' : 'dot ring')));
    const flowStateAttr = isGroupFlowing ? 'flowing' : (isGroupRecent ? 'recent' : (isGroupActive ? 'active' : (isGroupDown ? 'down' : 'idle')));

    const portChips = liveSrcEps.map(item => {
      const col = epColorById[item.endpoint.id];
      return `<span class="flow-port-tag is-live mono" style="--tag-col:${col}" data-focus-ep="${esc(item.endpoint.id)}" title="${esc(item.endpoint.name)} (:${item.endpoint.port}) 实时流量正经由此分组发出"><i class="flow-port-dot"></i>:${item.endpoint.port}</span>`;
    });
    if (showStandbyTags) {
      boundEps.forEach(item => {
        if (liveSrcIdSet.has(item.endpoint.id)) return;
        portChips.push(`<span class="flow-port-tag mono" data-focus-ep="${esc(item.endpoint.id)}" title="端口 ${esc(item.endpoint.name)} (:${item.endpoint.port}) 绑定该分组">:${item.endpoint.port}</span>`);
      });
    }
    const portTagsHtml = portChips.length ? `<span class="flow-port-tags">${portChips.join('')}</span>` : '';

    const curNodeSummaryHtml = repNr
      ? `<span class="flow-group-cur" title="${isGroupRecent ? '最近使用的出口节点' : '当前出口节点'}：${esc(repNr.node.name)}">→ ${nodeFlagHtml(repNr.health, 'xs', repNr.node.country_code)}<span>${esc(repNr.node.name)}</span></span>`
      : '';

    const anchorAttrs = isExpanded
      ? ''
      : `data-flow-anchor="1" data-flow-node="group:${esc(gid)}" data-flow-state="${flowStateAttr}" data-node-flowing="${isGroupFlowing ? '1' : '0'}" data-node-bps="${groupBps}" data-node-colors="${esc(cols.join(','))}"`;

    const grpMeta = (status.groups || []).find(g => g.id === gid);
    const isGrpFastest = !!(grpMeta && grpMeta.strategy === 'fastest');
    const grpStratBadge = `<span class="pill-badge ${isGrpFastest ? 'ok' : ''}" style="font-size:10px;padding:1px 6px;">${isGrpFastest ? '最快节点' : '顺序转移'}</span>`;

    let childrenHtml = '';
    if (isExpanded) {
      const epPickerHtml = boundEps.length > 1
        ? `<div class="flow-group-ep-picker">
             <span>手动切换端口：</span>
             ${boundEps.map(item => {
               const active = chosenEp && item.endpoint.id === chosenEp.endpoint.id;
               return `<button type="button" class="flow-group-ep-pill mono ${active ? 'is-active' : ''}" data-overview-group-target-ep="${esc(gid)}" data-target-ep-id="${esc(item.endpoint.id)}">${esc(item.endpoint.name)} :${item.endpoint.port}</button>`;
             }).join('')}
           </div>`
        : '';
      const rows = memberIds.length
        ? memberIds.map((nid, idx) => renderQueueNodeRowHtml(nid, idx, memberIds.length, chosenEp, true, {
            anchorUsedOnly: usedNodeIds.size > 0,
            used: usedNodeIds.has(nid) ? used : ''
          })).join('')
        : `<div class="empty">分组「${esc(gname)}」内暂无节点，请前往「节点」页将节点归入该分组</div>`;
      const barTip = isGrpFastest
        ? '点击任意节点可手动锁定出口 · 默认按组内真实延迟自动选择最快节点'
        : '点击任意节点可手动切换出口 · 默认按组内排序自动故障转移';
      childrenHtml = `
        <div class="flow-group-children">
          ${epPickerHtml}
          ${rows}
          <div class="flow-group-bar">
            <span class="flow-group-bar-left">${barTip}</span>
            <button type="button" class="ghost-text small" data-jump-group="${esc(gid)}">管理分组排序 ›</button>
          </div>
        </div>`;
    }

    const html = `
      <div class="flow-group-wrap ${isExpanded ? 'is-expanded' : ''}" data-flow-group-wrap="${esc(gid)}">
        <div class="flow-group-row ${!isExpanded ? 'flow-target-row' : ''} ${isGroupFlowing ? 'is-flowing' : ''} ${isGroupRecent ? 'is-recent' : ''} ${isGroupActive && !isGroupRecent ? 'is-active' : ''} ${isGroupDown ? 'is-down' : ''}"
             style="--node-flow-col:${primaryCol}"
             data-toggle-flow-group="${esc(expandKey)}"
             ${anchorAttrs}
             title="${isExpanded ? '点击收起分组节点列表' : '点击展开分组内全部节点以查看和手动切换'}">
          <div class="flow-group-left">
            <span class="${leadDot}"></span>
            <span class="flow-group-icon">${GROUP_ICON_SVG}</span>
            <span class="flow-group-name">${esc(gname)}</span>
            ${grpStratBadge}
            <span class="flow-group-count mono">${memberIds.length ? `${onlineCnt}/${memberIds.length}` : '0 节点'}</span>
            ${portTagsHtml}
            ${!isExpanded ? curNodeSummaryHtml : ''}
          </div>
          <div class="flow-group-right">
            <span class="flow-group-state mono">${esc(stateText)}</span>
            <button type="button" class="flow-group-toggle-btn" data-toggle-flow-group="${esc(expandKey)}" aria-expanded="${isExpanded ? 'true' : 'false'}">
              <span>${isExpanded ? '收起' : '展开'}</span>
              <span class="flow-group-toggle-chev">${CHEVRON_SVG}</span>
            </button>
          </div>
        </div>
        ${childrenHtml}
      </div>`;

    return {
      html,
      flowing: isGroupFlowing,
      recent: isGroupRecent,
      bps: groupBps,
      active: isGroupActive,
      down: isGroupDown
    };
  };

  if (overviewFiltered) {
    // Only the used (or most recently used) paths. A group-bound port expands its group and the line
    // points at the concrete member node carrying the traffic; manual-queue ports show the used node.
    const usedGroups = new Map();
    const groupOfUsedNode = Object.create(null);
    const standaloneIds = [];
    let usesDirect = false;
    flowFocus.routes.forEach(r => {
      const item = epById[r.epId];
      if (!item) return;
      if (r.isDirect) {
        usesDirect = true;
        return;
      }
      const gid = item.endpoint.group_id;
      if (gid && item.group_name && nodeById[r.nodeId]?.node.group_id === gid) {
        if (!usedGroups.has(gid)) usedGroups.set(gid, { name: item.group_name, eps: [], nodeIds: new Set() });
        const g = usedGroups.get(gid);
        if (!g.eps.includes(item)) g.eps.push(item);
        g.nodeIds.add(r.nodeId);
        groupOfUsedNode[r.nodeId] = gid;
      } else if (!standaloneIds.includes(r.nodeId)) {
        standaloneIds.push(r.nodeId);
      }
    });

    const entries = [];
    usedGroups.forEach((g, gid) => {
      entries.push(renderFlowGroupBlockHtml(gid, g.name, `overview:${gid}`, g.eps, true, {
        autoExpand: true,
        usedNodeIds: g.nodeIds,
        used: focusUsedState
      }));
    });
    // A node shared with a manual-queue port gets its own row unless its group block is expanded
    // (then the member row already carries the line).
    const groupBlockExpanded = gid => expandedFlowGroups.has(`overview:${gid}`) || !collapsedFlowGroups.has(`overview:${gid}`);
    standaloneIds.filter(nid => !(groupOfUsedNode[nid] && groupBlockExpanded(groupOfUsedNode[nid]))).forEach(nid => {
      const nFlow = liveNodeById[nid];
      entries.push({
        html: renderOverviewNodeRowHtml(nid, false, focusUsedState),
        flowing: focusUsedState === 'flowing',
        bps: nFlow ? ((Number(nFlow.down_bps) || 0) + (Number(nFlow.up_bps) || 0)) : 0
      });
    });
    if (flowFocus.mode === 'live') {
      entries.sort((a, b) => (b.bps || 0) - (a.bps || 0));
    }

    let directHtml = '';
    if (usesDirect) {
      if (flowFocus.mode === 'live') {
        directHtml = renderLiveDirectRowHtml();
      } else {
        directHtml = renderRecentDirectRowHtml(null);
      }
    }
    document.getElementById('flowNodes').innerHTML = entries.map(x => x.html).join('') + directHtml;
  } else if (isOverviewMode) {
    // No usage record yet: full idle overview. Group-bound endpoints aggregate into collapsible
    // group rows; manual-queue endpoints display individual nodes.
    const epsByGroupId = new Map();
    const coveredNodeIds = new Set();
    eps.forEach(item => {
      const ep = item.endpoint;
      if (ep.group_id && item.group_name) {
        if (!epsByGroupId.has(ep.group_id)) {
          epsByGroupId.set(ep.group_id, { name: item.group_name, eps: [] });
        }
        epsByGroupId.get(ep.group_id).eps.push(item);
        nodes.forEach(nr => {
          if (nr.node.group_id === ep.group_id) coveredNodeIds.add(nr.node.id);
        });
      }
    });

    const entries = [];
    epsByGroupId.forEach((gInfo, gid) => {
      const blk = renderFlowGroupBlockHtml(gid, gInfo.name, `overview:${gid}`, gInfo.eps, true);
      entries.push(blk);
    });

    const standaloneNodeSet = new Set();
    eps.forEach(item => {
      const ep = item.endpoint;
      if (ep.group_id && item.group_name) return;
      if (item.active_node_id && nodeById[item.active_node_id] && !coveredNodeIds.has(item.active_node_id)) {
        standaloneNodeSet.add(item.active_node_id);
      }
      if (ep.enabled) {
        (ep.node_ids || []).forEach(id => {
          if (nodeById[id] && !coveredNodeIds.has(id)) standaloneNodeSet.add(id);
        });
      }
    });
    standaloneNodeSet.forEach(nid => {
      const nFlow = liveNodeById[nid];
      const liveSrc = flowingSourceEpsForNode(nid);
      const isFlowing = !!(running && liveSrc.length > 0);
      const bps = nFlow ? ((Number(nFlow.down_bps) || 0) + (Number(nFlow.up_bps) || 0)) : 0;
      const active = standbySourceEpsForNode(nid).length > 0;
      const down = nodeById[nid]?.health?.status === 'down';
      entries.push({
        html: renderOverviewNodeRowHtml(nid, false),
        flowing: isFlowing,
        bps,
        active,
        down
      });
    });

    entries.sort((a, b) => {
      if (a.flowing !== b.flowing) return (b.flowing ? 1 : 0) - (a.flowing ? 1 : 0);
      if (a.bps !== b.bps) return b.bps - a.bps;
      if (a.active !== b.active) return (b.active ? 1 : 0) - (a.active ? 1 : 0);
      if (a.down !== b.down) return (a.down ? 1 : 0) - (b.down ? 1 : 0);
      return 0;
    });

    const rowsHtml = entries.map(x => x.html).join('') + renderLiveDirectRowHtml();
    document.getElementById('flowNodes').innerHTML = rowsHtml || `<div class="empty">${esc(t('ports.noNodes'))}</div>`;
  } else {
    // Focused single-port queue view (still animating live traffic across ALL flowing ports & nodes!)
    let primaryHtml = '';
    // When the queue carries a used / recently used path (by this or another port), expand the
    // group and link only the used members.
    const fepUsedNodes = focusNodeIdsByEp[fep.id] || new Set();
    let queueIds = boundIds;
    if (isGroupBound) {
      queueIds = nodes.filter(nr => nr.node.group_id === fep.group_id).map(nr => nr.node.id);
      const usedInGroup = focusNodeIdsInGroup(fep.group_id);
      const grpBlk = renderFlowGroupBlockHtml(fep.group_id, focused.group_name, `focus:${fep.id}:${fep.group_id}`, [focused], false,
        usedInGroup.size > 0 ? { autoExpand: true, usedNodeIds: usedInGroup, used: focusUsedState } : {});
      primaryHtml = grpBlk.html;
    } else {
      const usedInQueue = new Set(boundIds.filter(nid => focusNodeColors[nid]));
      const nodeRowsHtml = boundIds.map((nid, idx) => renderQueueNodeRowHtml(nid, idx, boundIds.length, focused, false,
        usedInQueue.size > 0 ? { anchorUsedOnly: true, used: usedInQueue.has(nid) ? focusUsedState : '' } : {})).join('');
      const emptyNodesHtml = `<div class="empty">${esc(t('ports.noNodes'))}</div>`;
      primaryHtml = nodeRowsHtml || emptyNodesHtml;
    }
    // Exits this port used that are no longer in its queue (node moved out of the group or unbound).
    const queueIdSet = new Set(queueIds);
    primaryHtml += Array.from(fepUsedNodes)
      .filter(nid => !queueIdSet.has(nid))
      .map(nid => renderOverviewNodeRowHtml(nid, true, focusUsedState))
      .join('');
    primaryHtml += renderRecentDirectRowHtml(new Set([fep.id]));

    // Other ports' live exits right below; their groups expand onto the node actually in use.
    const otherGroupMap = new Map();
    const extraFlowNodeIds = [];
    const shownNodeIds = new Set([...queueIds, ...fepUsedNodes]);
    if (focusLive) {
      flowFocus.routes.forEach(r => {
        // A node already shown above (this port's queue / used exits) keeps its single line anchor;
        // its row lists every port flowing through it.
        if (r.epId === fep.id || r.isDirect || shownNodeIds.has(r.nodeId)) return;
        const item = epById[r.epId];
        const gid = item.endpoint.group_id;
        if (gid && item.group_name && gid !== fep.group_id && nodeById[r.nodeId].node.group_id === gid) {
          if (!otherGroupMap.has(gid)) otherGroupMap.set(gid, { name: item.group_name, eps: [], nodeIds: new Set() });
          const g = otherGroupMap.get(gid);
          if (!g.eps.includes(item)) g.eps.push(item);
          g.nodeIds.add(r.nodeId);
        } else if (!shownNodeIds.has(r.nodeId) && !extraFlowNodeIds.includes(r.nodeId)) {
          extraFlowNodeIds.push(r.nodeId);
        }
      });
    }
    otherGroupMap.forEach(g => g.nodeIds.forEach(nid => {
      const i = extraFlowNodeIds.indexOf(nid);
      if (i >= 0) extraFlowNodeIds.splice(i, 1);
    }));
    const extraGroupHtml = Array.from(otherGroupMap.entries())
      .map(([gid, gInfo]) => renderFlowGroupBlockHtml(gid, gInfo.name, `extra:${gid}`, gInfo.eps, true, {
        autoExpand: true,
        usedNodeIds: gInfo.nodeIds,
        used: 'flowing'
      }).html)
      .join('');
    const directRowHtml = renderLiveDirectRowHtml();
    const extraFlowHtml = (extraGroupHtml || extraFlowNodeIds.length > 0 || directRowHtml)
      ? `<div class="flow-other-divider">实时活跃出口</div>${extraGroupHtml}${extraFlowNodeIds.map(id => renderOverviewNodeRowHtml(id, true, 'flowing')).join('')}${directRowHtml}`
      : '';

    let flowNodesFooter = '';
    if (!isGroupBound && unboundNodes.length > 0) {
      flowNodesFooter = `
        <select class="flow-bind-select" data-bind-select="${esc(fep.id)}">
          <option value="">${esc(t('ports.bindAdd'))}</option>
          ${unboundNodes.map(nr => {
            const ft = countryFlagText(nr.health.country_code || nr.node.country_code, nr.health.country_flag);
            return `<option value="${esc(nr.node.id)}">${esc((ft ? ft + ' ' : '') + nr.node.name)}</option>`;
          }).join('')}
        </select>`;
    }

    document.getElementById('flowNodes').innerHTML = primaryHtml + extraFlowHtml + flowNodesFooter;
  }
  // A manual collapse only sticks while the group stays on a highlighted path (in any view).
  Array.from(collapsedFlowGroups).forEach(key => {
    if (!focusGroupIds.has(flowGroupKeyGid.get(key))) collapsedFlowGroups.delete(key);
  });

  let leadHtml = '';
  if (anyFlowing) {
    const segs = [];
    flowingEps.forEach(item => {
      const ep = item.endpoint;
      const ef = liveEpById[ep.id] || { flowing: true };
      const rate = fmtLiveFlowBadge(ef);
      const epRoutes = flowFocus.routes.filter(r => r.epId === ep.id);
      const activeNids = epRoutes.filter(r => !r.isDirect).map(r => r.nodeId);
      if (activeNids.length > 0) {
        const nr = nodeById[activeNids[0]];
        const flHtml = nodeFlagHtml(nr.health, 'sm inline', nr.node.country_code);
        const extra = activeNids.length > 1 ? ` 等 ${activeNids.length} 节点` : '';
        segs.push(`${esc(`${ep.name} (:${ep.port}) → `)}${flHtml}${esc(`${nr.node.name}${extra}`)} <span class="mono muted">(${esc(rate)})</span>`);
      } else if (epRoutes.some(r => r.isDirect)) {
        segs.push(`${esc(`${ep.name} (:${ep.port}) → 直连出口`)} <span class="mono muted">(${esc(rate)})</span>`);
      } else if (item.active_node_id && nodeById[item.active_node_id]) {
        const nr = nodeById[item.active_node_id];
        const flHtml = nodeFlagHtml(nr.health, 'sm inline', nr.node.country_code);
        segs.push(`${esc(`${ep.name} (:${ep.port}) → `)}${flHtml}${esc(nr.node.name)} <span class="mono muted">(${esc(rate)})</span>`);
      }
    });
    leadHtml = `实时流量：${segs.join(' · ')}`;
  } else if (flowFocus.mode === 'recent' && (!focused || focusEpIds.has(fep.id))) {
    const segs = [];
    const epOrderIds = [];
    flowFocus.routes.forEach(r => { if (!epOrderIds.includes(r.epId)) epOrderIds.push(r.epId); });
    epOrderIds.forEach(epId => {
      const item = epById[epId];
      if (!item) return;
      const outs = flowFocus.routes.filter(r => r.epId === epId).map(r => {
        if (r.isDirect) return esc('直连出口');
        const nr = nodeById[r.nodeId];
        return `${nodeFlagHtml(nr.health, 'sm inline', nr.node.country_code)}${esc(nr.node.name)}`;
      });
      segs.push(`${esc(`${item.endpoint.name} (:${item.endpoint.port}) → `)}${outs.join('、')}`);
    });
    leadHtml = `${esc(`最近使用${focusRecentAgo ? `（${focusRecentAgo}）` : ''}：`)}${segs.join(' · ')}`;
  } else if (focused) {
    const activeNr = focused.active_node_id ? nodeById[focused.active_node_id] : null;
    leadHtml = esc(isGroupBound ? `分组「${focused.group_name}」暂无可用节点` : t('ports.noNodes'));
    if (focused.all_down) {
      leadHtml = esc(`${fep.name} (:${fep.port}) · ${t('ports.allDown')}`);
    } else if (activeNr) {
      const flHtml = nodeFlagHtml(activeNr.health, 'sm inline', activeNr.node.country_code);
      const l = activeNr.health.latency_ms > 0 ? `（${activeNr.health.latency_ms} ms）` : '';
      const grpNote = isGroupBound ? `（分组「${focused.group_name}」）` : '';
      leadHtml = `${esc(`${fep.name} (:${fep.port})${grpNote} 当前就绪出口：` )}${flHtml}${esc(`${activeNr.node.name}${l}`)}`;
    }
  } else {
    const readyCount = eps.filter(e => e.endpoint.enabled && !e.all_down && e.active_node_id).length;
    leadHtml = esc(`当前所有端口处于空闲待命（${readyCount}/${eps.length} 个端口就绪），产生代理流量时将自动点亮实时路径`);
  }

  const evs = (status.recent_events || []).slice(0, 3);
  const healthyNodes = nodes.filter(nr => nr.health.status === 'healthy').length;
  const downPorts = eps.filter(e => e.all_down).length;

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
  const epIdSet = new Set(eps.map(e => e.endpoint.id));
  Array.from(selectedPortIds).forEach(id => {
    if (!epIdSet.has(id)) selectedPortIds.delete(id);
  });
  const canSortPorts = eps.length > 1;
  portsListEl.classList.toggle('select-mode-list', portsSelectMode);
  portsListEl.innerHTML = eps.map(item => {
    const ep = item.endpoint;
    const isChecked = portsSelectMode && selectedPortIds.has(ep.id);
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const rawHost = isLan ? '127.0.0.1' : ep.listen;
    const hostForCopy = rawHost.includes(':') ? `[${rawHost}]` : rawHost;
    const authPrefix = ep.auth?.enabled ? `${encodeURIComponent(ep.auth.username)}:<密码>@` : '';
    const httpUrl = `http://${authPrefix}${hostForCopy}:${ep.port}`;
    const socksUrl = `socks5h://${authPrefix}${hostForCopy}:${ep.port}`;

    const protoIcon = ep.protocol === 'http' ? 'HTTP' : (ep.protocol === 'socks5' ? 'S5' : '混合');
    const epFlow = liveEpById[ep.id];
    const isFlowing = isEndpointFlowing(item);
    const dCls = !ep.enabled ? '' : (item.listen_unavailable ? 'warn' : (item.all_down ? 'down' : (isFlowing ? 'ok pulse-ok' : (item.active_node_id ? 'ok' : 'warn'))));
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
      <div class="group-row clickable ${item.all_down ? 'all-down' : ''} ${isChecked ? 'is-batch-selected' : ''}" data-focus-ep="${esc(ep.id)}" data-sort-id="${esc(ep.id)}">
        <div class="row-leading">
          ${portsSelectMode ? `<input type="checkbox" class="batch-check" data-port-check="${esc(ep.id)}" ${isChecked ? 'checked' : ''} aria-label="选择端口 ${esc(ep.name)}" />` : ''}
          ${portsSelectMode && canSortPorts ? `<span class="drag-handle" data-stop-prop="1" title="上下拖动调整端口顺序（已选多项时整批拖动）">${DRAG_HANDLE_SVG}</span>` : ''}
          <span class="dot ${dCls}"></span>
          <span class="row-icon ${item.all_down ? 'down' : ''}">${protoIcon}</span>
          <div class="row-main">
            <div class="row-title">
              <span class="mono">${esc(ep.listen)}:${ep.port}</span>
              <span>${esc(ep.name)}</span>
              ${isFlowing ? `<span class="pill-badge ok mono">${esc(fmtLiveFlowBadge(epFlow || { flowing: true }))}</span>` : ''}
              ${item.group_name ? `<span class="pill-badge group-badge">分组 · ${esc(item.group_name)}</span>` : ''}
              ${item.group_strategy === 'fastest' ? `<span class="pill-badge ok" title="该分组已开启按真实延迟自动切换最快节点">自动最快</span>` : ''}
              ${ep.auth?.enabled ? `<span class="pill-badge ok">${esc(t('ports.authOn'))}</span>` : ''}
              ${item.all_down ? `<span class="pill-badge down">${esc(t('ports.allDown'))}</span>` : ''}
              ${ep.enabled && item.listen_unavailable ? `<span class="pill-badge warn" title="监听地址尚未出现在本机网卡上（例如 Docker 网桥还没创建），地址出现后会自动开始监听">等待监听</span>` : ''}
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

  syncPortsBatchUI();

  attachVerticalDragSort(portsListEl, '.group-row[data-sort-id]', async orderedIds => {
    try {
      await api('POST', '/api/endpoints/reorder', { endpoint_ids: orderedIds });
      toast('已更新代理端口顺序');
      await refresh();
    } catch (err) {
      toast(err.message);
      await refresh();
    }
  }, '.drag-handle', {
    longPressMs: 340,
    longPressSelector: '.group-row[data-sort-id]',
    getBatchIds: () => (portsSelectMode ? selectedPortIds : null)
  });

  drawFlowLines(false);
  requestAnimationFrame(() => drawFlowLines(false));
}

function syncPortsBatchUI() {
  const eps = (status && status.endpoints) || [];
  const groups = (status && status.groups) || [];
  const btn = document.getElementById('portsSelectModeBtn');
  const bar = document.getElementById('portsBatchBar');
  if (btn) {
    btn.textContent = portsSelectMode ? '完成' : '多选';
    btn.classList.toggle('is-select-active', portsSelectMode);
    btn.classList.toggle('hidden', eps.length === 0);
  }
  if (!bar) return;
  if (!portsSelectMode || eps.length === 0) {
    bar.classList.add('hidden');
    return;
  }
  bar.classList.remove('hidden');

  const count = selectedPortIds.size;
  const total = eps.length;
  const countEl = document.getElementById('portsSelectedCount');
  if (countEl) countEl.textContent = `已选 ${count} / ${total}`;

  const allChk = document.getElementById('portsSelectAllChk');
  if (allChk) {
    allChk.checked = total > 0 && count === total;
    allChk.indeterminate = count > 0 && count < total;
  }

  const selEl = document.getElementById('portsBatchGroupSelect');
  if (selEl) {
    const hadOpts = selEl.options.length > 0;
    const prevVal = selEl.value;
    const opts = groups.map(g => `<option value="${esc(g.id)}">分组：${esc(g.name)}</option>`);
    selEl.innerHTML = opts.join('');
    if (hadOpts && Array.from(selEl.options).some(o => o.value === prevVal)) {
      selEl.value = prevVal;
    }
  }

  const bindBtn = document.getElementById('portsBatchBindBtn');
  const delBtn = document.getElementById('portsBatchDeleteBtn');
  if (bindBtn) bindBtn.disabled = count === 0;
  if (delBtn) delBtn.disabled = count === 0;

  document.querySelectorAll('#portsList .group-row[data-sort-id]').forEach(row => {
    const id = row.dataset.sortId;
    const checked = selectedPortIds.has(id);
    row.classList.toggle('is-batch-selected', checked);
    const chk = row.querySelector('input[data-port-check]');
    if (chk) chk.checked = checked;
  });
}

function drawFlowLines(force = false) {
  if (IS_POPOVER) return;
  const stage = document.getElementById('flowStage');
  const svg = document.getElementById('flowSvg');
  const hub = document.getElementById('flowHub');
  if (!stage || !svg || !hub || stage.offsetParent === null) return;

  const sRect = stage.getBoundingClientRect();
  if (sRect.width === 0 || sRect.height === 0) return;

  const st = (status && status.stats) || {};
  const liveBps = (st.down_bps || 0) + (st.up_bps || 0);
  const globalTier = flowSpeedTier(liveBps);
  const dashDur = globalTier === 3 ? '0.75s' : (globalTier === 2 ? '1.1s' : (globalTier === 1 ? '1.45s' : '1.85s'));
  svg.style.setProperty('--flow-dur', dashDur);

  const running = !!(status && status.core && status.core.running);
  const hRect = hub.getBoundingClientRect();
  const hubL = { x: hRect.left - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };
  const hubR = { x: hRect.right - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };

  const epBoxes = Array.from(stage.querySelectorAll('.flow-ep-box'));
  const nodeRows = Array.from(stage.querySelectorAll('.flow-target-row[data-flow-anchor="1"]'));

  const reducedMotion = prefersReducedMotion();
  // Build layout + quantized-tier signature so 1s SSE speed jitter never resets SVG <animateMotion> particles.
  const sigParts = [
    Math.round(sRect.width), Math.round(sRect.height),
    Math.round(hubL.x), Math.round(hubL.y), Math.round(hubR.x),
    running ? 1 : 0,
    isDarkMode() ? 'd' : 'l',
    reducedMotion ? 'rm' : 'm',
    ...epBoxes.map(el => {
      const r = el.getBoundingClientRect();
      const tier = flowSpeedTier(el.dataset.epBps);
      return `e:${el.dataset.focusEp}:${Math.round(r.top - sRect.top)}:${el.dataset.epFlowing || 0}:${el.dataset.epRecent || 0}:${tier}:${el.dataset.epColor || ''}:${el.classList.contains('selected') ? 1 : 0}:${el.classList.contains('all-down') ? 1 : 0}`;
    }),
    ...nodeRows.map(el => {
      const r = el.getBoundingClientRect();
      const tier = flowSpeedTier(el.dataset.nodeBps);
      return `n:${el.dataset.flowNode}:${Math.round(r.top - sRect.top)}:${el.dataset.flowState}:${el.dataset.nodeFlowing || 0}:${tier}:${el.dataset.nodeColors || ''}`;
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
  const tierParams = tier => {
    if (tier >= 3) return { count: 2, dur: 1.05 };
    if (tier === 2) return { count: 2, dur: 1.5 };
    if (tier === 1) return { count: 2, dur: 1.95 };
    return { count: 1, dur: 2.2 };
  };
  const animatedPackets = (pathD, colors, count, durSec) => {
    if (reducedMotion) return '';
    const palette = Array.isArray(colors) && colors.length ? colors : [cOk];
    const total = Math.max(count, palette.length);
    let out = '';
    for (let i = 0; i < total; i++) {
      const col = palette[i % palette.length];
      const begin = (-(durSec / total) * i).toFixed(2);
      out += `
        <circle r="3.2" fill="${col}" opacity="0.95">
          <animateMotion dur="${durSec.toFixed(2)}s" begin="${begin}s" repeatCount="indefinite" path="${pathD}" />
        </circle>
        <circle r="6.4" fill="${col}" opacity="0.20">
          <animateMotion dur="${durSec.toFixed(2)}s" begin="${begin}s" repeatCount="indefinite" path="${pathD}" />
        </circle>`;
    }
    return out;
  };

  epBoxes.forEach(el => {
    const r = el.getBoundingClientRect();
    const x1 = r.right - sRect.left;
    const y1 = r.top - sRect.top + r.height / 2;
    const selected = el.classList.contains('selected');
    const down = el.classList.contains('all-down');
    const flowing = el.dataset.epFlowing === '1';
    const col = el.dataset.epColor || cOk;
    const tier = flowSpeedTier(el.dataset.epBps);
    const d = curveD(x1, y1, hubL.x, hubL.y);

    // A port whose proxy nodes are all down can still be carrying live direct traffic.
    if (running && flowing) {
      const p = tierParams(tier);
      els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="4.5" class="flow-line-glow" stroke-linecap="round"/>`);
      if (reducedMotion) {
        els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="1.9" stroke-linecap="round"/>`);
      } else {
        els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="1.9" stroke-dasharray="5 4" class="flow-line-moving-in" stroke-linecap="round"/>`);
        els.push(animatedPackets(d, [col], p.count, p.dur * 0.92));
      }
      els.push(`<circle cx="${x1.toFixed(1)}" cy="${y1.toFixed(1)}" r="2.8" fill="${col}"/>`);
      els.push(`<circle cx="${hubL.x.toFixed(1)}" cy="${hubL.y.toFixed(1)}" r="2.8" fill="${col}"/>`);
    } else if (down) {
      els.push(`<path d="${d}" fill="none" stroke="${cDown}" stroke-width="1.35" stroke-dasharray="3 4" stroke-linecap="round"/>`);
    } else if (el.dataset.epRecent === '1' || (flowing && !running)) {
      // Most recently used path: keep it visible in the port colour, without any motion.
      els.push(`<path d="${d}" fill="none" stroke="${col}" stroke-width="1.8" opacity="0.6" stroke-linecap="round"/>`);
      els.push(`<circle cx="${x1.toFixed(1)}" cy="${y1.toFixed(1)}" r="2.4" fill="${col}" opacity="0.75"/>`);
    } else if (selected) {
      els.push(`<path d="${d}" fill="none" stroke="${cActive}" stroke-width="1.45" opacity="0.65" stroke-linecap="round"/>`);
    } else {
      els.push(`<path d="${d}" fill="none" stroke="${cIdle}" stroke-width="1.1" opacity="0.82" stroke-linecap="round"/>`);
    }
  });

  nodeRows.forEach(el => {
    const r = el.getBoundingClientRect();
    const x2 = r.left - sRect.left;
    const y2 = r.top - sRect.top + r.height / 2;
    const stState = el.dataset.flowState;
    const flowing = el.dataset.nodeFlowing === '1';
    const cols = (el.dataset.nodeColors || '').split(',').map(s => s.trim()).filter(Boolean);
    const primaryCol = cols[0] || cOk;
    const tier = flowSpeedTier(el.dataset.nodeBps);
    const d = curveD(hubR.x, hubR.y, x2, y2);

    if (running && flowing) {
      const p = tierParams(tier);
      els.push(`<path d="${d}" fill="none" stroke="${primaryCol}" stroke-width="5" class="flow-line-glow" stroke-linecap="round"/>`);
      if (reducedMotion) {
        els.push(`<path d="${d}" fill="none" stroke="${primaryCol}" stroke-width="2" stroke-linecap="round"/>`);
      } else {
        els.push(`<path d="${d}" fill="none" stroke="${primaryCol}" stroke-width="2" stroke-dasharray="6 5" class="flow-line-moving-out" stroke-linecap="round"/>`);
        els.push(animatedPackets(d, cols.length ? cols : [primaryCol], p.count, p.dur));
      }
      els.push(`<circle cx="${hubR.x.toFixed(1)}" cy="${hubR.y.toFixed(1)}" r="2.9" fill="${primaryCol}"/>`);
      els.push(`<circle cx="${x2.toFixed(1)}" cy="${y2.toFixed(1)}" r="2.9" fill="${primaryCol}"/>`);
    } else if (stState === 'recent' || (flowing && !running)) {
      els.push(`<path d="${d}" fill="none" stroke="${primaryCol}" stroke-width="1.8" opacity="0.6" stroke-linecap="round"/>`);
      els.push(`<circle cx="${x2.toFixed(1)}" cy="${y2.toFixed(1)}" r="2.4" fill="${primaryCol}" opacity="0.75"/>`);
    } else if (stState === 'active') {
      if (running) {
        els.push(`<path d="${d}" fill="none" stroke="${cOk}" stroke-width="1.5" opacity="0.48" stroke-linecap="round"/>`);
        els.push(`<circle cx="${x2.toFixed(1)}" cy="${y2.toFixed(1)}" r="2.2" fill="${cOk}" opacity="0.55"/>`);
      } else {
        els.push(`<path d="${d}" fill="none" stroke="${cActive}" stroke-width="1.4" stroke-dasharray="4 4" opacity="0.55" stroke-linecap="round"/>`);
      }
    } else if (stState === 'down') {
      els.push(`<path d="${d}" fill="none" stroke="${cDown}" stroke-width="1.25" stroke-dasharray="3 4" stroke-linecap="round"/>`);
    } else {
      els.push(`<path d="${d}" fill="none" stroke="${cIdle}" stroke-width="1.1" stroke-dasharray="2.5 4" opacity="0.72" stroke-linecap="round"/>`);
    }
  });

  svg.setAttribute('viewBox', `0 0 ${sRect.width} ${sRect.height}`);
  svg.innerHTML = els.join('');
}

window.addEventListener('resize', () => requestAnimationFrame(() => {
  if (IS_POPOVER) {
    drawPopFlowLines(true);
  } else {
    drawFlowLines(true);
  }
}));
document.addEventListener('visibilitychange', () => {
  if (document.hidden) return;
  if (IS_POPOVER) {
    drawPopFlowLines(true);
  } else if (activeTab === 'ports') {
    drawFlowLines(true);
  }
});
if (typeof ResizeObserver !== 'undefined') {
  const stageEl = document.getElementById('flowStage');
  if (stageEl) {
    new ResizeObserver(() => drawFlowLines(true)).observe(stageEl);
  }
  const popStageEl = document.getElementById('popFlowStage');
  if (popStageEl) {
    new ResizeObserver(() => drawPopFlowLines(true)).observe(popStageEl);
  }
  const popBodyInnerEl = document.getElementById('popBodyInner');
  if (popBodyInnerEl) {
    new ResizeObserver(() => schedulePopoverResize()).observe(popBodyInnerEl);
  }
}

const NODE_SWITCH_ICON_SVG = `<svg viewBox="0 0 16 16" width="13.5" height="13.5" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.8 5.2h9.2"/><path d="M9.4 2.7 12 5.2 9.4 7.7"/><path d="M13.2 10.8H4"/><path d="M6.6 8.3 4 10.8l2.6 2.5"/></svg>`;
const NODE_ACTIVE_CHECK_SVG = `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.4 8.4 6.5 11.4 12.6 5.2"/></svg>`;

function renderNodeRowHtml(nr, eps, prog, rankIdx = -1, allowDrag = true, nodeByIdMap = null, ctx = null) {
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
  const hostPort = (n.server && n.server.includes(':') && !n.server.startsWith('['))
    ? `[${n.server}]:${n.port}`
    : `${n.server}:${n.port}`;
  const subMeta = hostPort;
  const subTooltip = [
    hostPort,
    n.fingerprint ? `指纹:${n.fingerprint}` : '',
    n.insecure ? '跳过证书校验' : '',
    errNotes
  ].filter(Boolean).join(' · ');

  const coreRunning = !!(status && status.core && status.core.running);
  const hostOnline = !isHostOffline(status);
  const groupBoundCount = (ctx && Number(ctx.groupBoundCount)) || 0;
  const isSingleGroupPort = groupBoundCount === 1;

  const liveActiveEps = eps.filter(e =>
    coreRunning && hostOnline && e.endpoint.enabled && !e.all_down && !e.listen_unavailable && e.active_node_id === n.id
  );
  const standbySelectedEps = eps.filter(e =>
    e.endpoint.enabled && !e.all_down && e.active_node_id === n.id && !liveActiveEps.includes(e)
  );
  const isInUse = liveActiveEps.length > 0;
  const isPinned = liveActiveEps.some(e => !!e.manual_pinned);

  // Inside a single-port group, the group header already displays `绑定 :端口`; avoid repeating `:端口` on every row.
  const activePortBadges = liveActiveEps.map(e => {
    const pinTxt = e.manual_pinned ? ' · 锁定' : '';
    const tip = `端口「${e.endpoint.name}」(:${e.endpoint.port}) 当前正在使用此节点${e.manual_pinned ? '（已手动锁定）' : ''}`;
    const label = isSingleGroupPort && liveActiveEps.length === 1 ? `使用中${pinTxt}` : `使用中 :${e.endpoint.port}${pinTxt}`;
    return `<span class="pill-badge ok ${isSingleGroupPort && liveActiveEps.length === 1 ? '' : 'mono '}node-inuse-badge" title="${esc(tip)}"><span class="dot ok"></span>${esc(label)}</span>`;
  }).join('') + standbySelectedEps.map(e => {
    const reason = !coreRunning ? '内核已停止' : (e.listen_unavailable ? '等待监听就绪' : '等待网络');
    const tip = `端口「${e.endpoint.name}」(:${e.endpoint.port}) 已选此节点（${reason}）`;
    const label = isSingleGroupPort && standbySelectedEps.length === 1 ? '已选出口' : `已选 :${e.endpoint.port}`;
    return `<span class="pill-badge ${isSingleGroupPort && standbySelectedEps.length === 1 ? '' : 'mono'}" title="${esc(tip)}">${esc(label)}</span>`;
  }).join('');

  const switchableEps = (!nodesSelectMode && n.enabled !== false)
    ? eps.filter(e => {
        if (!e.endpoint.enabled) return false;
        const effIds = Array.isArray(e.effective_node_ids) ? e.effective_node_ids : (e.endpoint.node_ids || []);
        return effIds.includes(n.id) && (e.active_node_id !== n.id || e.all_down);
      })
    : [];
  const switchableEpIdSet = new Set(switchableEps.map(e => e.endpoint.id));

  // Vertically aligned switch icon slot placed in `.row-trailing` (no repeated `:port` text).
  let switchSlotHtml = '';
  if (!nodesSelectMode) {
    if (switchableEps.length === 1) {
      const targetEp = switchableEps[0];
      const disabledAttr = !coreRunning ? 'disabled' : '';
      const downNote = isDown ? '（上次探测异常，仍可手动切换）' : '';
      const tip = coreRunning
        ? `将端口「${targetEp.endpoint.name}」(:${targetEp.endpoint.port}) 切换至「${n.name}」${downNote}`
        : `代理内核未运行，启动后可切换至「${n.name}」`;
      switchSlotHtml = `
        <span class="node-switch-slot">
          <button type="button" class="node-switch-icon-btn" data-node-switch-ep="${esc(targetEp.endpoint.id)}" data-node-switch-node="${esc(n.id)}" ${disabledAttr} title="${esc(tip)}" aria-label="${esc(tip)}">${NODE_SWITCH_ICON_SVG}</button>
        </span>`;
    } else if (switchableEps.length > 1) {
      const disabledAttr = !coreRunning ? 'disabled' : '';
      const tip = coreRunning
        ? `选择要切换至「${n.name}」的代理端口（${switchableEps.length} 个可选）`
        : '代理内核未运行，启动后可切换端口出口节点';
      switchSlotHtml = `
        <span class="node-switch-slot">
          <button type="button" class="node-switch-icon-btn is-multi" data-node-switch-menu="${esc(n.id)}" aria-haspopup="menu" aria-expanded="false" ${disabledAttr} title="${esc(tip)}" aria-label="${esc(tip)}">${NODE_SWITCH_ICON_SVG}<span class="node-switch-count mono">${switchableEps.length}</span></button>
        </span>`;
    } else if (isInUse) {
      const tip = liveActiveEps.map(e => `端口「${e.endpoint.name}」(:${e.endpoint.port}) 当前出口${e.manual_pinned ? '（已锁定）' : ''}`).join('；');
      switchSlotHtml = `
        <span class="node-switch-slot">
          <span class="node-active-emblem ${isPinned ? 'is-pinned' : ''}" title="${esc(tip)}" aria-label="${esc(tip)}">${NODE_ACTIVE_CHECK_SVG}</span>
        </span>`;
    } else if (groupBoundCount > 0) {
      switchSlotHtml = `<span class="node-switch-slot" aria-hidden="true"></span>`;
    }
  }

  const boundPorts = eps
    .filter(e => !e.endpoint.group_id && (e.endpoint.node_ids || []).includes(n.id) && e.active_node_id !== n.id && !switchableEpIdSet.has(e.endpoint.id))
    .map(e => `<span class="pill-badge mono">:${e.endpoint.port}</span>`)
    .join('');

  const countryCode = normalizeCountryCodeClient(h.country_code || n.country_code);
  const hasFlag = !!(countryCode || h.country_flag);
  const tipPrefix = countryFlagText(countryCode, h.country_flag);
  const flagTip = hasFlag
    ? `${tipPrefix ? tipPrefix + ' ' : ''}${h.country_name || countryCode}${isManualGeo ? ' · 手动指定' : (h.exit_ip ? ` · ${h.geo_source === 'server' ? '服务器 IP' : '出口 IP'} ${h.exit_ip}` : '')}（点击修改国家代码）`
    : '未获取到国家信息 · 点击选择或搜索国家代码';

  const isChecked = nodesSelectMode && selectedNodeIds.has(n.id);

  return `
    <div class="group-row clickable node-item-row ${isChecked ? 'is-batch-selected' : ''} ${isInUse ? 'is-active-node' : ''}" data-node-id="${esc(n.id)}" data-node-group="${esc(n.group_id || '')}">
      <div class="row-leading">
        ${nodesSelectMode ? `<input type="checkbox" class="batch-check" data-node-check="${esc(n.id)}" ${isChecked ? 'checked' : ''} aria-label="选择节点 ${esc(n.name)}" />` : ''}
        ${nodesSelectMode && allowDrag ? `<span class="drag-handle node-drag-handle" title="上下拖动排序，或拖入其他分组（已选多项时整批拖动）">${DRAG_HANDLE_SVG}</span>` : ''}
        <span class="dot ${dotClass(h.status)}"></span>
        ${rankIdx >= 0 ? `<span class="node-rank-tag mono">#${rankIdx + 1}</span>` : ''}
        <button type="button" class="row-flag clickable ${isDown ? 'down' : ''} ${hasFlag ? '' : 'is-unknown'} ${isManualGeo && hasFlag ? 'is-manual' : ''}" data-pick-country="${esc(n.id)}" title="${esc(flagTip)}" aria-label="${esc(flagTip)}">${hasFlag ? renderFlagGraphic(countryCode, h.country_flag) : '🌐'}</button>
        <div class="row-main" data-edit-node="${esc(n.id)}">
          <div class="row-title">
            <span>${esc(n.name)}</span>
            ${activePortBadges}
            ${n.enabled === false ? `<span class="pill-badge warn" title="该节点已停用，点击节点名称在编辑窗口中重新启用">已停用</span>` : ''}
            ${boundPorts}
          </div>
          <div class="row-sub mono" title="${esc(subTooltip)}">${esc(subMeta)}</div>
        </div>
      </div>
      <div class="row-trailing">
        ${switchSlotHtml}
        <div class="latency-group mono">
          <button type="button" class="lat-pill clickable ${realCls}" data-probe-node="${esc(n.id)}" data-probe-mode="real" title="${esc('点击单独测试真实代理延迟（预热多采样稳态值）' + (h.latency_jitter_ms > 0 ? ' · 抖动 ±' + h.latency_jitter_ms + 'ms' : '') + (h.last_error ? '（上次错误：' + h.last_error + '）' : ''))}">
            <span class="lat-k">真实</span>${esc(realText)}
          </button>
          <button type="button" class="lat-pill clickable ${tcpCls}" data-probe-node="${esc(n.id)}" data-probe-mode="tcp" title="${esc('点击单独测试直连 TCP Ping 延迟' + (h.tcp_ping_error ? '（上次错误：' + h.tcp_ping_error + '）' : ''))}">
            <span class="lat-k">TCP</span>${esc(tcpText)}
          </button>
          <button type="button" class="lat-pill clickable ${spdCls}" data-probe-node="${esc(n.id)}" data-probe-mode="speed" title="${esc('点击单独测试真实下载速度' + (h.speed_error ? '（上次错误：' + h.speed_error + '）' : ''))}">
            <span class="lat-k">速度</span>${esc(spdText)}
          </button>
        </div>
        <button type="button" class="ghost-text" data-probe-node="${esc(n.id)}" data-probe-mode="all" ${testingAll ? 'disabled' : ''} title="依次测试真实延迟、TCP Ping 与真实速度">${testingAll ? '全测中…' : esc(t('nodes.probeAll'))}</button>
        <button type="button" class="ghost-text" data-share-node="${esc(n.id)}" title="打开二维码与完整 anytls:// 分享链接">${esc(t('nodes.share'))}</button>
        <button type="button" class="ghost-text" data-edit-node="${esc(n.id)}">${esc(t('action.edit'))}</button>
      </div>
    </div>`;
}

function attachNodesCrossGroupDrag(rootEl) {
  if (!rootEl || rootEl.dataset.crossDragWired === '1') return;
  rootEl.dataset.crossDragWired = '1';

  const LONG_PRESS_MS = 340;
  let draggingEl = null;
  let batchRows = [];
  let batchRowSet = new Set();
  let origGroup = '';
  let targetList = null;
  let targetRow = null;
  let insertAfter = false;
  let lpTimer = null;
  let lpOrigin = null;

  const clearDropState = () => {
    rootEl.querySelectorAll('.node-item-row.drop-before, .node-item-row.drop-after').forEach(el => {
      el.classList.remove('drop-before', 'drop-after');
    });
    rootEl.querySelectorAll('.node-drop-list.is-drop-target').forEach(el => {
      el.classList.remove('is-drop-target');
    });
  };

  const cancelLongPress = () => {
    if (lpTimer) {
      clearTimeout(lpTimer);
      lpTimer = null;
    }
    lpOrigin = null;
  };

  const detachWindowListeners = () => {
    window.removeEventListener('pointermove', onWindowMove, { passive: false });
    window.removeEventListener('pointerup', onWindowUp);
    window.removeEventListener('pointercancel', onWindowUp);
  };

  const canDragNodesNow = () => {
    const totalRows = rootEl.querySelectorAll('.node-item-row[data-node-id]').length;
    const totalLists = rootEl.querySelectorAll('.node-drop-list[data-drop-group]').length;
    return totalRows >= 2 || totalLists >= 2;
  };

  const beginDrag = row => {
    cancelLongPress();
    if (!row || !row.isConnected || !rootEl.contains(row)) {
      detachWindowListeners();
      return;
    }
    if (!canDragNodesNow()) return;

    isDraggingUI = true;
    draggingEl = row;
    origGroup = row.dataset.nodeGroup || '';
    targetList = null;
    targetRow = null;
    insertAfter = false;

    batchRows = [row];
    batchRowSet = new Set([row]);
    if (nodesSelectMode && selectedNodeIds.size > 1 && selectedNodeIds.has(row.dataset.nodeId)) {
      const allSelectedRows = Array.from(rootEl.querySelectorAll('.node-item-row[data-node-id]'))
        .filter(el => selectedNodeIds.has(el.dataset.nodeId));
      if (allSelectedRows.length > 1) {
        batchRows = allSelectedRows;
        batchRowSet = new Set(allSelectedRows);
      }
    }

    document.body.classList.add('is-drag-sorting');
    try { window.getSelection && window.getSelection().removeAllRanges(); } catch {}
    draggingEl.classList.add('is-dragging');
    rootEl.classList.add('is-node-dragging');
    if (batchRows.length > 1) {
      draggingEl.dataset.dragBadge = String(batchRows.length);
      batchRows.forEach(el => {
        if (el !== draggingEl) el.classList.add('is-dragging-batch');
      });
    }
  };

  const onWindowMove = e => {
    if (lpOrigin && !draggingEl) {
      if (Math.hypot(e.clientX - lpOrigin.x, e.clientY - lpOrigin.y) > 6) {
        cancelLongPress();
        detachWindowListeners();
      }
      return;
    }
    if (!draggingEl) return;
    e.preventDefault();
    clearDropState();
    targetList = null;
    targetRow = null;

    const y = e.clientY;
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
          if (card.classList.contains('is-collapsed')) {
            collapsedNodeGroups.delete(card.dataset.groupId || '__ungrouped__');
            saveCollapsedNodeGroups();
            card.classList.remove('is-collapsed');
            const togBtn = card.querySelector('[data-toggle-group]');
            if (togBtn) togBtn.setAttribute('aria-expanded', 'true');
            syncNodesToggleAllBtn();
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

    const rows = Array.from(targetList.querySelectorAll('.node-item-row[data-node-id]')).filter(el => !batchRowSet.has(el));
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
  };

  const onWindowUp = async () => {
    cancelLongPress();
    detachWindowListeners();
    if (!draggingEl) return;

    const moved = draggingEl;
    const movedList = batchRows.length ? [...batchRows] : [moved];
    const prevGroups = new Set(movedList.map(el => el.dataset.nodeGroup || ''));
    const dropList = targetList;
    const refRow = targetRow;
    const after = insertAfter;

    document.body.classList.remove('is-drag-sorting');
    moved.classList.remove('is-dragging');
    delete moved.dataset.dragBadge;
    movedList.forEach(el => el.classList.remove('is-dragging-batch'));
    rootEl.classList.remove('is-node-dragging');
    clearDropState();

    draggingEl = null;
    batchRows = [];
    batchRowSet = new Set();
    targetList = null;
    targetRow = null;
    isDraggingUI = false;
    suppressNextClickUntil = Date.now() + 380;

    if (!dropList) return;
    const nextGroup = dropList.dataset.dropGroup || '';
    const emptyEl = dropList.querySelector('.node-group-empty');
    if (emptyEl) emptyEl.remove();

    if (refRow && !movedList.includes(refRow) && dropList.contains(refRow)) {
      if (after) {
        let anchor = refRow;
        movedList.forEach(el => {
          anchor.after(el);
          anchor = el;
        });
      } else {
        movedList.forEach(el => refRow.before(el));
      }
    } else {
      movedList.forEach(el => dropList.appendChild(el));
    }
    movedList.forEach(el => { el.dataset.nodeGroup = nextGroup; });

    // Collect canonical node order + group assignments across all drop lists.
    const nextPayload = [];
    rootEl.querySelectorAll('.node-drop-list[data-drop-group]').forEach(listEl => {
      const gid = listEl.dataset.dropGroup || '';
      listEl.querySelectorAll('.node-item-row[data-node-id]').forEach(rowEl => {
        nextPayload.push({ id: rowEl.dataset.nodeId, group_id: gid });
      });
    });
    // Preserve any nodes currently in the 5-second undo-delete window so drag-reorder still succeeds.
    const curNodes = (status && status.nodes) || [];
    if (pendingNodeDeletes.size > 0) {
      const included = new Set(nextPayload.map(x => x.id));
      curNodes.forEach(nr => {
        if (pendingNodeDeletes.has(nr.node.id) && !included.has(nr.node.id)) {
          nextPayload.push({ id: nr.node.id, group_id: nr.node.group_id || '' });
        }
      });
    }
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
      const groupChanged = prevGroups.size > 1 || !prevGroups.has(nextGroup);
      if (groupChanged) {
        const gObj = ((status && status.groups) || []).find(g => g.id === nextGroup);
        const cntTxt = movedList.length > 1 ? ` ${movedList.length} 个节点` : '';
        toast(gObj ? `已将${cntTxt || '节点'}移入分组「${gObj.name}」并同步路由排序` : `已将${cntTxt || '节点'}移回「未分组」`);
      } else {
        toast(movedList.length > 1 ? `已更新 ${movedList.length} 个节点顺序` : '已更新节点顺序');
      }
      await refresh();
    } catch (err) {
      toast(err.message);
      await refresh();
    }
  };

  rootEl.addEventListener('pointerdown', e => {
    if (e.button !== 0 || !canDragNodesNow()) return;

    const handle = e.target.closest('.node-drag-handle');
    if (handle && rootEl.contains(handle)) {
      const row = handle.closest('.node-item-row[data-node-id]');
      if (!row || !rootEl.contains(row)) return;
      e.preventDefault();
      e.stopPropagation();
      beginDrag(row);
      window.addEventListener('pointermove', onWindowMove, { passive: false });
      window.addEventListener('pointerup', onWindowUp);
      window.addEventListener('pointercancel', onWindowUp);
      return;
    }

    // Long-press on a node row (excluding interactive controls) starts drag seamlessly.
    if (e.target.closest(DRAG_INTERACTIVE_SELECTOR)) return;
    const row = e.target.closest('.node-item-row[data-node-id]');
    if (!row || !rootEl.contains(row)) return;

    cancelLongPress();
    lpOrigin = { x: e.clientX, y: e.clientY, row };
    window.addEventListener('pointermove', onWindowMove, { passive: false });
    window.addEventListener('pointerup', onWindowUp);
    window.addEventListener('pointercancel', onWindowUp);
    lpTimer = setTimeout(() => {
      if (!lpOrigin) return;
      beginDrag(lpOrigin.row);
    }, LONG_PRESS_MS);
  });
}

function syncNodesBatchUI() {
  const list = (status && status.nodes) || [];
  const groups = (status && status.groups) || [];
  const btn = document.getElementById('nodesSelectModeBtn');
  const bar = document.getElementById('nodesBatchBar');
  if (btn) {
    btn.textContent = nodesSelectMode ? '完成' : '多选';
    btn.classList.toggle('is-select-active', nodesSelectMode);
    btn.classList.toggle('hidden', list.length === 0);
  }
  if (!bar) return;
  if (!nodesSelectMode || list.length === 0) {
    bar.classList.add('hidden');
    return;
  }
  bar.classList.remove('hidden');

  const count = selectedNodeIds.size;
  const total = list.length;
  const countEl = document.getElementById('nodesSelectedCount');
  if (countEl) countEl.textContent = `已选 ${count} / ${total}`;

  const allChk = document.getElementById('nodesSelectAllChk');
  if (allChk) {
    allChk.checked = total > 0 && count === total;
    allChk.indeterminate = count > 0 && count < total;
  }

  const selEl = document.getElementById('nodesBatchGroupSelect');
  if (selEl) {
    const hadOpts = selEl.options.length > 0;
    const prevVal = selEl.value;
    const opts = groups.map(g => `<option value="${esc(g.id)}">分组：${esc(g.name)}</option>`);
    selEl.innerHTML = opts.join('');
    if (hadOpts && Array.from(selEl.options).some(o => o.value === prevVal)) {
      selEl.value = prevVal;
    }
  }

  const moveBtn = document.getElementById('nodesBatchMoveBtn');
  const delBtn = document.getElementById('nodesBatchDeleteBtn');
  if (moveBtn) moveBtn.disabled = count === 0;
  if (delBtn) delBtn.disabled = count === 0;

  document.querySelectorAll('#nodesList .node-item-row[data-node-id]').forEach(row => {
    const id = row.dataset.nodeId;
    const checked = selectedNodeIds.has(id);
    row.classList.toggle('is-batch-selected', checked);
    const chk = row.querySelector('input[data-node-check]');
    if (chk) chk.checked = checked;
  });

  // Sync per-group select checkboxes (checked / indeterminate).
  document.querySelectorAll('#nodesList input[data-group-check]').forEach(gChk => {
    const gid = gChk.dataset.groupCheck;
    const dropKey = gid === '__ungrouped__' ? '' : gid;
    const listEl = document.querySelector(`#nodesList .node-drop-list[data-drop-group="${CSS.escape(dropKey)}"]`);
    const ids = listEl
      ? Array.from(listEl.querySelectorAll('.node-item-row[data-node-id]')).map(el => el.dataset.nodeId)
      : [];
    const hit = ids.filter(id => selectedNodeIds.has(id)).length;
    gChk.disabled = ids.length === 0;
    gChk.checked = ids.length > 0 && hit === ids.length;
    gChk.indeterminate = hit > 0 && hit < ids.length;
  });
}

function renderNodes() {
  if (isDraggingUI) return;
  const wrap = document.getElementById('nodesList');
  const list = (status.nodes || []).filter(nr => !pendingNodeDeletes.has(nr.node.id));
  const groups = status.groups || [];
  const eps = status.endpoints || [];
  const prog = status.probe_progress || {};

  // Scrub deleted node IDs from current multi-selection.
  const nodeIdSet = new Set(list.map(nr => nr.node.id));
  Array.from(selectedNodeIds).forEach(id => {
    if (!nodeIdSet.has(id)) selectedNodeIds.delete(id);
  });
  if (!list.length && nodesSelectMode) {
    nodesSelectMode = false;
    selectedNodeIds.clear();
  }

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

  wrap.classList.toggle('select-mode-list', nodesSelectMode);

  if (!list.length && !groups.length) {
    wrap.innerHTML = `<div class="surface empty">${esc(t('nodes.empty'))}</div>`;
    syncNodesToggleAllBtn();
    syncNodesBatchUI();
    return;
  }

  // No groups yet: render clean single surface list with long-press / multi-select drag-reorder & clickable country icons.
  const nodeById = Object.create(null);
  list.forEach(nr => { nodeById[nr.node.id] = nr; });
  if (!groups.length) {
    const canDrag = list.length > 1;
    wrap.innerHTML = `
      <div class="surface group-list node-drop-list" data-drop-group="">
        ${list.map(nr => renderNodeRowHtml(nr, eps, prog, -1, canDrag, nodeById)).join('')}
      </div>`;
    attachNodesCrossGroupDrag(wrap);
    syncNodesToggleAllBtn();
    syncNodesBatchUI();
    return;
  }

  const groupIdSet = new Set(groups.map(g => g.id));
  let prunedCollapsed = false;
  Array.from(collapsedNodeGroups).forEach(gid => {
    if (!groupIdSet.has(gid)) {
      collapsedNodeGroups.delete(gid);
      prunedCollapsed = true;
    }
  });
  if (prunedCollapsed) saveCollapsedNodeGroups();
  const defaultGid = (groups.find(g => g.is_default || g.id === 'grp-default') || groups[0] || {}).id || '';
  const membersByGroup = {};
  groups.forEach(g => { membersByGroup[g.id] = []; });
  list.forEach(nr => {
    const gid = nr.node.group_id || '';
    if (gid && groupIdSet.has(gid)) {
      membersByGroup[gid].push(nr);
    } else if (defaultGid && membersByGroup[defaultGid]) {
      membersByGroup[defaultGid].push(nr);
    }
  });

  const canDragGroups = groups.length > 1;
  const groupsHtml = groups.map(g => {
    const members = membersByGroup[g.id] || [];
    const onlineCnt = members.filter(nr => nr.health.status === 'healthy').length;
    const collapsed = collapsedNodeGroups.has(g.id);
    const isDefaultGroup = !!(g.is_default || g.id === 'grp-default');
    const isFastest = g.strategy === 'fastest';
    const boundEps = eps.filter(e => e.endpoint.group_id === g.id);
    const boundPortBadges = boundEps
      .map(e => `<span class="pill-badge ok mono" title="端口 ${esc(e.endpoint.name)} 已绑定该分组">绑定 :${e.endpoint.port}</span>`)
      .join('');
    // Show active exit node summary in group header (only when core is running & port listening).
    const coreRunning = !!(status && status.core && status.core.running);
    const hostOnline = !isHostOffline(status);
    const activeNodeNames = [];
    const seenActiveIds = new Set();
    boundEps.forEach(e => {
      if (!e.endpoint.enabled || e.all_down || !e.active_node_id) return;
      if (seenActiveIds.has(e.active_node_id)) return;
      const nr = nodeById[e.active_node_id];
      if (nr) {
        seenActiveIds.add(e.active_node_id);
        activeNodeNames.push({
          nr,
          port: e.endpoint.port,
          live: coreRunning && hostOnline && !e.listen_unavailable
        });
      }
    });
    const hasLiveActive = activeNodeNames.some(x => x.live);
    const activeSummaryLabel = hasLiveActive ? '当前' : '已选';
    const activeSummaryHtml = activeNodeNames.length
      ? `<span class="node-group-active-chip" title="${activeSummaryLabel}出口节点：${esc(activeNodeNames.map(x => `${x.nr.node.name} (:${x.port})`).join('、'))}">${activeSummaryLabel} ${nodeFlagHtml(activeNodeNames[0].nr.health, 'xs', activeNodeNames[0].nr.node.country_code)}<strong>${esc(activeNodeNames[0].nr.node.name)}</strong>${activeNodeNames.length > 1 ? ` 等 ${activeNodeNames.length} 个` : ''}</span>`
      : '';
    const strategyBadge = isFastest
      ? `<button type="button" class="pill-badge ok node-strategy-badge" data-toggle-group-strategy="${esc(g.id)}" title="当前路由策略：最快节点（自动选择组内延迟最低的健康节点）· 点击切换为「顺序转移」">最快节点</button>`
      : `<button type="button" class="pill-badge node-strategy-badge" data-toggle-group-strategy="${esc(g.id)}" title="当前路由策略：顺序转移（按列表顺序优先使用，故障时顺延切换）· 点击切换为「最快节点」">顺序转移</button>`;
    const rowsHtml = members.length
      ? members.map((nr, idx) => renderNodeRowHtml(nr, eps, prog, idx, true, nodeById, { groupBoundCount: boundEps.length })).join('')
      : `<div class="node-group-empty">暂无节点，可长按或拖动节点到此处，或点击右侧「编辑分组」归类节点</div>`;
    return `
      <div class="surface node-group-card ${collapsed ? 'is-collapsed' : ''}" data-group-id="${esc(g.id)}" data-sort-id="${esc(g.id)}">
        <div class="node-group-head">
          <div class="node-group-head-left">
            ${nodesSelectMode ? `<span class="node-group-check-wrap" data-stop-prop="1"><input type="checkbox" class="batch-check" data-group-check="${esc(g.id)}" title="全选 / 取消全选该分组内节点" aria-label="选择分组 ${esc(g.name)} 内全部节点" /></span>` : ''}
            ${nodesSelectMode && canDragGroups ? `<span class="drag-handle group-drag-handle" title="上下拖动调整分组顺序">${DRAG_HANDLE_SVG}</span>` : ''}
            <button type="button" class="node-group-toggle" data-toggle-group="${esc(g.id)}" aria-expanded="${collapsed ? 'false' : 'true'}">
              <span class="node-group-chev">${CHEVRON_SVG}</span>
              <span class="node-group-name">${esc(g.name)}</span>
            </button>
            ${isDefaultGroup ? `<span class="pill-badge">默认</span>` : ''}
            ${strategyBadge}
            <span class="pill-badge mono">${members.length} 节点</span>
            ${members.length > 0 ? `<span class="pill-badge ${onlineCnt > 0 ? 'ok' : ''} mono">${onlineCnt}/${members.length} 在线</span>` : ''}
            ${boundPortBadges}
            ${activeSummaryHtml}
          </div>
          <div class="node-group-head-right">
            <button type="button" class="ghost-text small" data-edit-group="${esc(g.id)}">编辑分组</button>
            ${(!isDefaultGroup && groups.length > 1) ? `<button type="button" class="ghost-text small danger" data-del-group="${esc(g.id)}">删除</button>` : ''}
          </div>
        </div>
        <div class="node-group-body">
          <div class="node-group-body-inner">
            <div class="group-list node-drop-list" data-drop-group="${esc(g.id)}">${rowsHtml}</div>
          </div>
        </div>
      </div>`;
  }).join('');

  wrap.innerHTML = `<div class="node-groups-sortable" id="nodeGroupsSortable">${groupsHtml}</div>`;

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
    }, '.group-drag-handle', {
      longPressMs: 340,
      longPressSelector: '.node-group-head'
    });
  }

  attachNodesCrossGroupDrag(wrap);
  syncNodesToggleAllBtn();
  syncNodesBatchUI();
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

const DNS_SPLIT_MODE_LABELS = {
  direct_proxy: '极速直交',
  cn_whitelist: '国内 IP 白名单',
  strict: '严防泄露复查'
};

const DNS_SPLIT_MODE_DESC = {
  direct_proxy: '已知中国大陆与私有域名走直连 DNS，海外与未收录域名直接交由远端代理节点解析（速度最快、0 额外本地 RTT，且不向国内泄露海外域名）',
  cn_whitelist: '未收录域名并行由直连 DNS 与远端 DNS 竞速：若返回属于国内 IP 白名单（geoip-cn / china_ip_list）则零代理等待直接返回，防污染同时保持国内新域名极速解析',
  strict: '未收录域名先由远端 DNS 解析，仅当结果命中中国大陆 IP（geoip-cn）时再转由直连 DNS 复查获取就近国内 CDN（最严防域名泄露）'
};

function renderRouting() {
  const rt = status.routing;
  const dns = status.dns || {};
  const finalAction = rt.final_action || 'proxy';
  const blAct = rt.blacklist_action || 'proxy';
  const splitMode = dns.split_mode || 'direct_proxy';

  if (routingInFlight === 0) {
    document.querySelectorAll('#routeModeSeg .seg-btn').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.mode === rt.mode);
    });
    document.getElementById('routeModeSub').textContent = routingModeSubText(rt.mode, finalAction, blAct);

    document.querySelectorAll('#finalActionSeg .seg-btn[data-final]').forEach(btn => {
      const on = btn.dataset.final === finalAction;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-checked', on ? 'true' : 'false');
    });
    const finalSub = document.getElementById('finalActionSub');
    if (finalSub) finalSub.textContent = finalActionSubText(finalAction);

    const ipv6Mode = rt.ipv6_mode || 'reject';
    document.querySelectorAll('#ipv6ModeSeg .seg-btn').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.ipv6 === ipv6Mode);
    });
    const ipv6Sub = document.getElementById('ipv6ModeSub');
    if (ipv6Sub) {
      ipv6Sub.textContent = ipv6Mode === 'allow'
        ? '允许 IPv6 流量按当前 DNS 解析策略路由（需本机或上游节点支持 IPv6）'
        : '立即拒绝公网 IPv6 目标并返回空 AAAA 响应，避免无 IPv6 环境下连接超时（开启局域网直连时保留私有 IPv6）';
    }
    setSwitch(document.getElementById('bypassPrivateChk'), !!rt.bypass_private);
    setSwitch(document.getElementById('blockAdsChk'), !!rt.block_ads);
    setSwitch(document.getElementById('blockUdp443Chk'), !!rt.block_udp_443);

    document.getElementById('blacklistActionSel').value = blAct;
    document.querySelectorAll('#blacklistActionSeg .seg-btn').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.bl === blAct);
    });
    const blSub = document.getElementById('blacklistActionSub');
    if (blSub) {
      blSub.textContent = blAct === 'block'
        ? '命中黑名单的域名或 IP 将被直接拦截拒绝'
        : (finalAction === 'direct'
            ? '命中黑名单的流量经代理节点转发，未命中流量按上方设置走本地直连'
            : '命中黑名单的流量优先经代理节点转发');
    }
    document.getElementById('blacklistActionWrap').classList.toggle('hidden', rt.mode !== 'blacklist');
  }

  // Integrated DNS split mode selector on Routing page
  if (!isSysFieldProtected('dnsSplitModeSeg')) {
    document.querySelectorAll('#dnsSplitModeSeg .seg-btn[data-dns-split]').forEach(btn => {
      const on = btn.dataset.dnsSplit === splitMode;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-checked', on ? 'true' : 'false');
    });
    const splitSub = document.getElementById('dnsSplitModeSub');
    if (splitSub) {
      const baseDesc = DNS_SPLIT_MODE_DESC[splitMode] || DNS_SPLIT_MODE_DESC.direct_proxy;
      splitSub.textContent = finalAction === 'direct'
        ? `当前兜底为「本地直连」：已知海外与代理名单走远端 DNS，其余未收录域名直接走直连 DNS（切换回代理兜底后按「${DNS_SPLIT_MODE_LABELS[splitMode] || splitMode}」生效）`
        : baseDesc;
    }
  }
  const legacyRow = document.getElementById('dnsLegacySpeedupRow');
  if (legacyRow) {
    const showLegacy = finalAction !== 'direct' && splitMode === 'direct_proxy' && !!dns.resolve_for_ip_rules;
    legacyRow.classList.toggle('hidden', !showLegacy);
  }

  // Mode / switches above save via PATCH; each rule textarea independently keeps unsaved drafts untouched.
  if (!routingDirtyAreas.has('whitelistArea')) {
    document.getElementById('whitelistArea').value = (rt.whitelist || []).join('\n');
  }
  if (!routingDirtyAreas.has('blacklistArea')) {
    document.getElementById('blacklistArea').value = (rt.blacklist || []).join('\n');
  }
  if (!routingDirtyAreas.has('blockArea')) {
    document.getElementById('blockArea').value = (rt.block || []).join('\n');
  }
  updateRuleCounts();
  updateDirtyBadges();

  const loaded = status.core.loaded_rule_sets || [];
  document.getElementById('ruleSetsSummary').textContent = loaded.length ? `已加载 ${loaded.length} 套规则` : '未加载规则集';
}

function renderSystem() {
  const setVal = (id, v) => {
    const el = document.getElementById(id);
    if (el && !isSysFieldProtected(id)) el.value = v;
  };
  const setSw = (id, v) => {
    const el = document.getElementById(id);
    if (el && !isSysFieldProtected(id)) setSwitch(el, v);
  };
  const uc = status.update_config;
  const us = status.update_state;
  const hc = status.health_config;
  const ac = status.alert_config;

  document.getElementById('sysCoreVer').textContent = status.core.version || us.core_version || '—';
  setSw('coreAutoChk', !!uc.core_auto_update);
  setVal('coreIntervalNum', uc.core_interval_hours || 24);
  const coreTimeText = fmtDateTime(us.core_updated_at || us.core_checked_at);
  const coreIsBundled = (status.core.binary_source || us.core_source) === 'bundled';
  document.getElementById('coreMetaLine').textContent = us.core_error || (
    coreTimeText !== '—' ? `最近检查：${coreTimeText}` : (
      coreIsBundled ? '内置内核 · 接入节点后自动更新' : '—'
    )
  );

  const rulesTotal = us.rules_total || 8;
  document.getElementById('sysRulesCount').textContent = `${(us.rules_installed || []).length} / ${rulesTotal} 套`;
  setSw('rulesAutoChk', !!uc.rules_auto_update);
  setVal('rulesIntervalNum', uc.rules_interval_hours || 24);
  const rulesTimeText = fmtDateTime(us.rules_updated_at || us.rules_checked_at);
  document.getElementById('rulesMetaLine').textContent = us.rules_error || (
    rulesTimeText !== '—' ? `最近检查：${rulesTimeText}` : (
      (us.rules_installed || []).length >= rulesTotal ? '内置规则 · 接入节点后自动更新' : '—'
    )
  );

  setVal('hInterval', hc.interval_sec);
  setVal('hTimeout', hc.timeout_ms);
  setVal('hFailThr', hc.fail_threshold);
  setVal('hRecThr', hc.recover_threshold);
  setVal('hProbeUrl', hc.probe_url);
  setSw('hAutoRecover', !!hc.auto_recover);

  setSw('aDesktopChk', !!ac.desktop_notify);
  setSw('aCriticalChk', !!ac.critical_popup);
  setVal('aWebhook', ac.webhook_url || '');
  setVal('uMirror', uc.github_mirror || '');

  const evCfg = (ac && ac.notify_events) || {};
  NOTIFY_EVENT_FIELDS.forEach(f => {
    const enabled = evCfg[f.key] !== false;
    setSw(f.id, enabled);
  });
  updateNotifyEventsSummaryBadge();
  renderWindowsTakeoverCard();

  const mirrorBadge = document.getElementById('mirrorSummaryBadge');
  if (mirrorBadge) {
    const m = (uc.github_mirror || '').trim();
    mirrorBadge.textContent = m ? '已配置镜像' : '直连';
    mirrorBadge.className = 'pill-badge mono' + (m ? ' ok' : '');
  }

  const dns = status.dns || {};
  const splitMode = dns.split_mode || 'direct_proxy';
  setVal('dnsStrategy', dns.strategy ?? 'prefer_ipv4');
  setVal('dnsCacheCapNum', dns.cache_capacity || 8192);
  setSw('dnsAutoFailoverChk', dns.auto_failover !== false);
  setSw('dnsOptimisticChk', dns.optimistic_cache !== false);
  setSw('dnsHijackChk', !!dns.hijack_dns);
  setSw('dnsResolveIPChk', !!dns.resolve_for_ip_rules);

  const splitLinkBtn = document.getElementById('dnsSplitLinkBtn');
  if (splitLinkBtn) {
    const rtFinal = (status.routing && status.routing.final_action) || 'proxy';
    const label = rtFinal === 'direct'
      ? '兜底直连'
      : (DNS_SPLIT_MODE_LABELS[splitMode] || '极速直交');
    splitLinkBtn.textContent = `分流解析：${label} ›`;
  }

  const dnsAdvBadge = document.getElementById('dnsAdvSummaryBadge');
  if (dnsAdvBadge) {
    const stratLabels = { prefer_ipv4: '优先 IPv4', ipv4_only: '仅 IPv4', prefer_ipv6: '优先 IPv6', ipv6_only: '仅 IPv6', '': '自动' };
    const directList = Array.isArray(dns.direct_dns_list) && dns.direct_dns_list.length
      ? dns.direct_dns_list
      : [dns.direct_dns || 'local'];
    const primaryDirect = guessDNSProviderName(dns.direct_dns || directList[0] || 'local');
    const backupCount = Math.max(0, directList.length - 1);
    const parts = [backupCount > 0 ? `${primaryDirect} +${backupCount}兜底` : primaryDirect];
    if (dns.direct_strategy === 'fastest') parts.push('自动选优');
    parts.push(stratLabels[dns.strategy ?? 'prefer_ipv4'] || '自动');
    if (dns.optimistic_cache !== false) parts.push('乐观缓存');
    dnsAdvBadge.textContent = parts.join(' · ');
  }
  document.getElementById('sysPlatform').textContent = `v${status.version} · ${status.os}/${status.arch} · ${status.deployment_label || buildModeLabel(status.build_mode)}`;

  const allBadge = document.getElementById('backupAllSummaryBadge');
  if (allBadge) {
    allBadge.textContent = `${(status.nodes || []).length} 节点 · ${(status.endpoints || []).length} 端口`;
  }
  const nodesBadge = document.getElementById('backupNodesSummaryBadge');
  if (nodesBadge) {
    nodesBadge.textContent = `${(status.groups || []).length} 分组 · ${(status.nodes || []).length} 节点`;
  }
  updateDirtyBadges();
}

async function fetchAppUpdateInfo() {
  appUpdateInfo.fetched = true;
  try {
    const res = await api('GET', '/api/updates');
    const src = (res && (res.state || res.update_state)) || res || {};
    appUpdateInfo.mode = src.app_update_mode || 'self';
    appUpdateInfo.hint = src.app_update_hint || '';
    renderAppUpdateCard();
  } catch {}
}

function appUpdateMode() {
  const us = (status && status.update_state) || {};
  return (status && status.app_update_mode) || us.app_update_mode || appUpdateInfo.mode || 'self';
}

function appUpdateHint() {
  const us = (status && status.update_state) || {};
  return (status && status.app_update_hint) || us.app_update_hint || appUpdateInfo.hint || '';
}

// Render a hint sentence, showing any trailing shell command in monospace.
function hintToHTML(hint) {
  const m = String(hint || '').match(/^(.*?)((?:sudo |hs-prx |docker |systemctl )\S.*)$/);
  if (!m) return esc(hint);
  return `${esc(m[1])}<code class="mono" data-copy-cmd="${esc(m[2])}" style="user-select:all;cursor:copy;">${esc(m[2])}</code>`;
}

function showAppUpdateHintModal(hint) {
  const text = hint || '当前安装方式不支持在界面内就地升级，请参考服务器上的升级说明。';
  openModal('升级方式说明', `
    <div class="stack-sm">
      <div class="small" style="line-height:1.7;">${hintToHTML(text)}</div>
      <div class="modal-foot">
        <button type="button" class="btn" id="appHintCopyBtn">复制命令</button>
        <button type="button" class="btn primary" onclick="closeModal()">知道了</button>
      </div>
    </div>`);
  document.getElementById('appHintCopyBtn').addEventListener('click', () => {
    const el = document.querySelector('#modalBackdrop [data-copy-cmd]');
    copyText(el ? el.getAttribute('data-copy-cmd') : text);
  });
}

function renderAppUpdateCard() {
  if (!status) return;
  if (!appUpdateInfo.fetched && !IS_POPOVER) fetchAppUpdateInfo();
  const us = status.update_state || {};
  const badge = document.getElementById('appUpdateBadge');
  const meta = document.getElementById('appUpdateMetaLine');
  const upgradeBtn = document.getElementById('upgradeAppBtn');
  const guideBtn = document.getElementById('appUpdateGuideBtn');
  if (!badge || !meta || !upgradeBtn) return;

  const curVer = status.version || us.app_version || '—';
  const deployEnv = currentDeployEnv();
  const deployLabel = status.deployment_label || buildModeLabel(status.build_mode);
  const archNote = status.os === 'darwin' && status.arch === 'arm64'
    ? '纯原生 M 系列 arm64'
    : `${status.os}/${status.arch}`;
  const envNote = `${deployLabel} · ${archNote}`;
  const inAppUpgrade = status.capabilities ? status.capabilities.in_app_upgrade !== false : deployEnv !== 'docker';
  const showGuideBtn = !isDesktopClient() && isWebGuideDeployEnv();

  const updMode = appUpdateMode();
  const updHint = appUpdateHint();
  const externalUpgrade = updMode !== 'self';
  upgradeBtn.classList.toggle('hidden', !inAppUpgrade && !externalUpgrade);
  if (guideBtn) {
    guideBtn.classList.toggle('hidden', !showGuideBtn);
    if (!inAppUpgrade) {
      guideBtn.className = 'btn sm primary';
      guideBtn.textContent = us.app_has_update && us.app_latest ? `查看 v${us.app_latest} 容器升级指引` : '查看容器升级指引';
    } else {
      guideBtn.className = 'btn sm';
      guideBtn.textContent = '升级说明';
    }
  }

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
  } else if (externalUpgrade && updHint) {
    const head = us.app_has_update && us.app_latest
      ? `当前 v${curVer} → 最新 v${us.app_latest}；`
      : `当前 v${curVer}；`;
    meta.innerHTML = esc(head) + hintToHTML(updHint);
  } else if (!inAppUpgrade) {
    if (us.app_has_update && us.app_latest) {
      meta.textContent = `当前 v${curVer}（${envNote}）→ 最新 v${us.app_latest}；容器部署请通过拉取最新镜像并重建容器升级，点击「查看容器升级指引」获取步骤`;
    } else {
      const chkTime = fmtDateTime(us.app_updated_at || us.app_checked_at);
      meta.textContent = chkTime !== '—'
        ? `已是最新版（${envNote}）· 最近检查：${chkTime}`
        : `当前 v${curVer}（${envNote}）· 容器部署请通过更新镜像并重建容器完成升级，配置卷自动保留`;
    }
  } else if (us.app_has_update && us.app_latest) {
    meta.textContent = deployEnv === 'linux_headless' || deployEnv === 'macos_headless'
      ? `当前 v${curVer}（${envNote}）→ 最新 v${us.app_latest}；可点击「一键升级」或在终端执行 hs-prx update app，经 SHA-256 校验后平滑重启`
      : `当前 v${curVer}（${envNote}）→ 最新 v${us.app_latest}；点击一键升级将经 SHA-256 校验后原地替换并自动重启，配置全保留`;
  } else {
    const chkTime = fmtDateTime(us.app_updated_at || us.app_checked_at);
    meta.textContent = chkTime !== '—'
      ? `已是最新版（${envNote}）· 最近检查：${chkTime}`
      : `当前 v${curVer}（${envNote}）· 支持经代理通道一键下载、SHA-256 校验并原地重启升级`;
  }
}

const FALLBACK_DNS_PRESETS = {
  remote_udp: [
    { address: '1.1.1.1', provider: 'Cloudflare', label: 'Cloudflare UDP' },
    { address: '8.8.8.8', provider: 'Google', label: 'Google UDP' },
    { address: '9.9.9.9', provider: 'Quad9', label: 'Quad9 UDP' },
    { address: '94.140.14.14', provider: 'AdGuard', label: 'AdGuard UDP' },
    { address: '208.67.222.222', provider: 'OpenDNS', label: 'OpenDNS UDP' }
  ],
  remote_doh: [
    { address: 'https://1.1.1.1/dns-query', provider: 'Cloudflare', label: 'Cloudflare DoH' },
    { address: 'https://8.8.8.8/dns-query', provider: 'Google', label: 'Google DoH' },
    { address: 'https://9.9.9.9/dns-query', provider: 'Quad9', label: 'Quad9 DoH' },
    { address: 'https://94.140.14.14/dns-query', provider: 'AdGuard', label: 'AdGuard DoH' },
    { address: 'https://146.112.41.2/dns-query', provider: 'OpenDNS', label: 'OpenDNS DoH' }
  ],
  direct: [
    { address: 'local', provider: '系统默认 DNS', label: '系统默认' },
    { address: 'https://223.5.5.5/dns-query', provider: '阿里 DNS', label: '阿里 DoH' },
    { address: 'https://1.12.12.12/dns-query', provider: '腾讯 DNSPod', label: '腾讯 DoH' },
    { address: '223.5.5.5', provider: '阿里 DNS', label: '阿里 UDP' },
    { address: '119.29.29.29', provider: '腾讯 DNSPod', label: '腾讯 UDP' }
  ],
  direct_doh: [
    { address: 'https://223.5.5.5/dns-query', provider: '阿里 DNS', label: '阿里 DoH' },
    { address: 'https://1.12.12.12/dns-query', provider: '腾讯 DNSPod', label: '腾讯 DoH' },
    { address: 'local', provider: '系统默认 DNS', label: '系统默认' }
  ],
  direct_udp: [
    { address: '223.5.5.5', provider: '阿里 DNS', label: '阿里 UDP' },
    { address: '119.29.29.29', provider: '腾讯 DNSPod', label: '腾讯 UDP' },
    { address: 'local', provider: '系统默认 DNS', label: '系统默认' }
  ]
};

function getDNSPresetCatalog() {
  const srv = status && status.dns_cache && status.dns_cache.presets;
  return {
    remote_udp: (srv && Array.isArray(srv.remote_udp) && srv.remote_udp.length) ? srv.remote_udp : FALLBACK_DNS_PRESETS.remote_udp,
    remote_doh: (srv && Array.isArray(srv.remote_doh) && srv.remote_doh.length) ? srv.remote_doh : FALLBACK_DNS_PRESETS.remote_doh,
    direct: (srv && Array.isArray(srv.direct) && srv.direct.length) ? srv.direct : FALLBACK_DNS_PRESETS.direct,
    direct_doh: (srv && Array.isArray(srv.direct_doh) && srv.direct_doh.length) ? srv.direct_doh : FALLBACK_DNS_PRESETS.direct_doh,
    direct_udp: (srv && Array.isArray(srv.direct_udp) && srv.direct_udp.length) ? srv.direct_udp : FALLBACK_DNS_PRESETS.direct_udp
  };
}

function extractDNSHostClient(addr) {
  const s = String(addr || '').trim();
  if (!s) return '';
  if (s.toLowerCase() === 'local') return 'local';
  if (!s.includes('://')) {
    return s.replace(/^\[|\]$/g, '').split(':')[0].toLowerCase();
  }
  try {
    return new URL(s).hostname.replace(/\.$/, '').toLowerCase();
  } catch {
    return s.toLowerCase();
  }
}

function guessDNSProviderName(addr) {
  const host = extractDNSHostClient(addr);
  const exact = {
    'local': '系统默认 DNS',
    '1.1.1.1': 'Cloudflare',
    '1.0.0.1': 'Cloudflare',
    'cloudflare-dns.com': 'Cloudflare',
    'one.one.one.one': 'Cloudflare',
    '8.8.8.8': 'Google',
    '8.8.4.4': 'Google',
    'dns.google': 'Google',
    '9.9.9.9': 'Quad9',
    '149.112.112.112': 'Quad9',
    'dns.quad9.net': 'Quad9',
    '94.140.14.14': 'AdGuard',
    '94.140.15.15': 'AdGuard',
    'dns.adguard-dns.com': 'AdGuard',
    'dns.adguard.com': 'AdGuard',
    '146.112.41.2': 'OpenDNS',
    '146.112.41.3': 'OpenDNS',
    '208.67.222.222': 'OpenDNS',
    '208.67.220.220': 'OpenDNS',
    'doh.opendns.com': 'OpenDNS',
    'dns.opendns.com': 'OpenDNS',
    '223.5.5.5': '阿里 DNS',
    '223.6.6.6': '阿里 DNS',
    'dns.alidns.com': '阿里 DNS',
    '1.12.12.12': '腾讯 DNSPod',
    '120.53.53.53': '腾讯 DNSPod',
    '119.29.29.29': '腾讯 DNSPod',
    'doh.pub': '腾讯 DNSPod',
    '114.114.114.114': '114 DNS',
    '114.114.115.115': '114 DNS',
    '180.76.76.76': '百度 DNS',
    '117.50.10.10': 'OneDNS',
    '101.226.4.6': 'DNSPai'
  };
  if (exact[host]) return exact[host];
  if (host.includes('cloudflare')) return 'Cloudflare';
  if (host.includes('dns.google')) return 'Google';
  if (host.includes('quad9')) return 'Quad9';
  if (host.includes('adguard')) return 'AdGuard';
  if (host.includes('opendns') || host.includes('umbrella')) return 'OpenDNS';
  if (host.includes('nextdns')) return 'NextDNS';
  if (host.includes('alidns')) return '阿里 DNS';
  if (host.includes('dnspod') || host.includes('doh.pub')) return '腾讯 DNSPod';
  return '自定义 DNS';
}

function dnsProtocolBadge(addr) {
  const s = String(addr || '').trim().toLowerCase();
  if (s.startsWith('https://')) return '<span class="pill-badge mono">DoH</span>';
  if (s.startsWith('h3://')) return '<span class="pill-badge mono">DoH3</span>';
  if (s.startsWith('tls://')) return '<span class="pill-badge mono">DoT</span>';
  if (s.startsWith('quic://')) return '<span class="pill-badge mono">DoQ</span>';
  if (s.startsWith('tcp://')) return '<span class="pill-badge mono">TCP</span>';
  return '<span class="pill-badge ok mono">代理直通 UDP</span>';
}

function dnsRowEffectiveScore(srv) {
  if (!srv || srv.status !== 'healthy' || !(srv.latency_ms > 0)) return Number.POSITIVE_INFINITY;
  if (Number(srv.effective_score_ms) > 0) return Number(srv.effective_score_ms);
  const jitter = Number(srv.jitter_ms) > 0 ? Number(srv.jitter_ms) : 0;
  return Number(srv.latency_ms) + Math.min(Math.floor(jitter / 4), 20);
}

function captureDNSListFocus(wrap) {
  const act = document.activeElement;
  if (!wrap || !act || !wrap.contains(act)) return null;
  const row = act.closest('.dns-row[data-sort-id]');
  if (!row) return null;
  const addr = row.dataset.sortId;
  if (act.classList.contains('dns-drag-handle')) return { addr, kind: 'handle' };
  if (act.dataset.dnsMove) return { addr, kind: 'move', dir: act.dataset.dnsMove };
  if (act.dataset.directDnsMove) return { addr, kind: 'move', dir: act.dataset.directDnsMove };
  if (act.hasAttribute('data-dns-select') || act.hasAttribute('data-direct-dns-select')) return { addr, kind: 'select' };
  if (act.hasAttribute('data-dns-remove') || act.hasAttribute('data-direct-dns-remove')) return { addr, kind: 'remove' };
  return null;
}

function restoreDNSListFocus(wrap, saved) {
  if (!wrap || !saved || !saved.addr) return;
  const row = Array.from(wrap.querySelectorAll('.dns-row[data-sort-id]')).find(r => r.dataset.sortId === saved.addr);
  if (!row) return;
  let target = null;
  if (saved.kind === 'handle') {
    target = row.querySelector('.dns-drag-handle');
  } else if (saved.kind === 'move') {
    target = row.querySelector(`[data-dns-move="${saved.dir}"]:not(:disabled), [data-direct-dns-move="${saved.dir}"]:not(:disabled)`)
      || row.querySelector('.dns-move-btn:not(:disabled)')
      || row.querySelector('.dns-drag-handle');
  } else if (saved.kind === 'select') {
    target = row.querySelector('[data-dns-select], [data-direct-dns-select]');
  } else if (saved.kind === 'remove') {
    target = row.querySelector('[data-dns-remove], [data-direct-dns-remove]');
  }
  if (target) {
    try { target.focus({ preventScroll: true }); } catch { target.focus(); }
  }
}

function dnsLatencyTooltip(srv, scopeLabel) {
  const jitter = srv.jitter_ms > 0 ? `，抖动 ±${srv.jitter_ms} ms` : '';
  if (srv.status === 'down') {
    return srv.last_error ? `最近探测失败：${srv.last_error}` : '最近探测失败';
  }
  if (srv.status === 'healthy' && srv.latency_ms > 0) {
    if (srv.conn_reused === true) {
      const cold = srv.cold_ms > 0 ? `（首连握手 ${srv.cold_ms} ms${jitter}）` : (jitter ? `（${jitter.slice(1)}）` : '');
      return `${scopeLabel}长连接复用稳态耗时 ${srv.latency_ms} ms${cold}`;
    }
    if (srv.conn_reused === false) {
      return `${scopeLabel}单次建连耗时 ${srv.latency_ms} ms（服务端未复用长连接，每次查询均含握手耗时${jitter}）`;
    }
    return `${scopeLabel}多采样稳态 DNS 解析耗时 ${srv.latency_ms} ms${jitter ? `（${jitter.slice(1)}）` : ''}`;
  }
  return `${scopeLabel}多采样稳态 DNS 解析耗时`;
}

function announceDNSReorder(msg) {
  const el = document.getElementById('dnsReorderLiveRegion');
  if (!el) return;
  el.textContent = '';
  requestAnimationFrame(() => {
    el.textContent = msg;
  });
}

function syncDNSStrategySeg(segId, attrName, activeMode) {
  const seg = document.getElementById(segId);
  if (!seg) return;
  seg.querySelectorAll('.route-seg-btn').forEach(btn => {
    const isAct = btn.dataset[attrName] === activeMode;
    btn.classList.toggle('active', isAct);
    btn.setAttribute('aria-checked', String(isAct));
  });
}

function renderDNSProviders() {
  if (isDraggingUI) return;
  const wrap = document.getElementById('dnsProvidersList');
  if (!wrap || !status) return;
  const dns = status.dns || {};
  const cache = status.dns_cache || {};
  const preferredAddr = dns.remote_dns || FALLBACK_DNS_PRESETS.remote_udp[0].address;
  const activeAddr = cache.active_remote_dns || preferredAddr;
  const remoteStrategy = dns.remote_strategy === 'fastest' ? 'fastest' : 'order';
  const isOverride = !!(cache.runtime_failover && activeAddr && activeAddr !== preferredAddr);

  syncDNSStrategySeg('dnsRemoteStrategySeg', 'dnsStrategy', remoteStrategy);

  let rows = Array.isArray(status.dns_status) && status.dns_status.length ? status.dns_status : null;
  if (!rows) {
    const list = (Array.isArray(dns.remote_dns_list) && dns.remote_dns_list.length) ? dns.remote_dns_list : [preferredAddr];
    rows = list.map(addr => ({
      address: addr,
      provider: guessDNSProviderName(addr),
      active: addr === activeAddr,
      status: 'unknown',
      latency_ms: 0
    }));
  }

  const prefRow = rows.find(r => r.address === preferredAddr);
  const prefIsDown = !!(prefRow && prefRow.status === 'down');
  const isFastestActive = isOverride && remoteStrategy === 'fastest' && !prefIsDown;

  const mainBadge = document.getElementById('dnsMainSummaryBadge');
  if (mainBadge) {
    const actName = guessDNSProviderName(activeAddr);
    const stratTxt = remoteStrategy === 'fastest' ? '自动选优' : '顺序优先';
    if (isOverride && !isFastestActive) {
      mainBadge.textContent = `兜底中 · ${actName} · ${rows.length} 家`;
      mainBadge.className = 'pill-badge mono warn';
    } else if (isFastestActive) {
      mainBadge.textContent = `${actName} · 自动选优 · ${rows.length} 家`;
      mainBadge.className = 'pill-badge mono ok';
    } else {
      mainBadge.textContent = `${actName} · ${stratTxt} · ${rows.length} 家`;
      mainBadge.className = 'pill-badge mono';
    }
  }

  const foBanner = document.getElementById('dnsRuntimeFailoverBanner');
  const foTitle = document.getElementById('dnsRuntimeFailoverTitle');
  const foSub = document.getElementById('dnsRuntimeFailoverSub');
  if (foBanner && foSub) {
    if (isOverride) {
      foBanner.classList.remove('hidden');
      foBanner.classList.toggle('is-warn', !isFastestActive);
      if (isFastestActive) {
        if (foTitle) foTitle.textContent = '自动选优最快实时生效中';
        foSub.textContent = `当前由「自动选优最快」策略实时选用 ${guessDNSProviderName(activeAddr)}（${activeAddr}），配置顺位 #1 为 ${guessDNSProviderName(preferredAddr)}（${preferredAddr}），未改写列表顺序。`;
      } else {
        if (foTitle) foTitle.textContent = '当前处于运行时备用远端 DNS 兜底状态';
        foSub.textContent = `主选 ${guessDNSProviderName(preferredAddr)}（${preferredAddr}）暂时异常，当前运行时已临时切至 ${guessDNSProviderName(activeAddr)}（${activeAddr}），未改写您的持久化配置，主选恢复后自动回切。`;
      }
    } else {
      foBanner.classList.add('hidden');
    }
  }

  const savedFocus = captureDNSListFocus(wrap);
  const canReorder = rows.length > 1;
  wrap.innerHTML = rows.map((srv, idx) => {
    const isActive = !!srv.active || srv.address === activeAddr;
    const isPreferred = srv.address === preferredAddr;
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
    let stateTag = '';
    if (isActive && isFastestActive) {
      stateTag = '<span class="pill-badge ok">自动选优中</span>';
    } else if (isActive && isOverride) {
      stateTag = '<span class="pill-badge warn">临时兜底中</span>';
    } else if (isActive) {
      stateTag = '<span class="pill-badge ok">当前生效</span>';
    } else if (isPreferred && isOverride) {
      stateTag = `<span class="pill-badge">${isFastestActive ? '顺位 #1' : '用户主选'}</span>`;
    }
    const noReuseTag = (isHealthy && srv.conn_reused === false)
      ? '<span class="pill-badge dns-noreuse-tag" title="服务端未复用长连接，每次查询均需重新握手建连，延迟会高于支持长连接复用或 UDP 的服务">无复用</span>'
      : '';
    const provider = srv.provider || guessDNSProviderName(srv.address);
    const moveBtns = canReorder
      ? `<span class="dns-move-btns">
          <button type="button" class="dns-move-btn" data-dns-move="up" data-dns-addr="${esc(srv.address)}" aria-label="上移 ${esc(provider)}" title="上移优先级（支持 ↑ 方向键）" ${idx === 0 ? 'disabled' : ''}>↑</button>
          <button type="button" class="dns-move-btn" data-dns-move="down" data-dns-addr="${esc(srv.address)}" aria-label="下移 ${esc(provider)}" title="下移优先级（支持 ↓ 方向键）" ${idx === rows.length - 1 ? 'disabled' : ''}>↓</button>
        </span>`
      : '';
    return `
      <div class="dns-row ${isActive ? 'is-active' : ''}" data-sort-id="${esc(srv.address)}">
        <div class="dns-row-main">
          ${canReorder ? `<span class="drag-handle dns-drag-handle" tabindex="0" role="button" aria-label="调整 ${esc(provider)} 顺序，可拖拽或按上下方向键移动" title="上下拖动或聚焦后按 ↑↓ 方向键调整顺序">${DRAG_HANDLE_SVG}</span>` : ''}
          <span class="dns-rank mono" title="优先级顺位">#${idx + 1}</span>
          <span class="dot ${dCls}"></span>
          <span class="dns-vendor">${esc(provider)}</span>
          ${dnsProtocolBadge(srv.address)}
          <span class="dns-url mono" title="${esc(srv.address)}">${esc(srv.address)}</span>
          ${stateTag}
          ${noReuseTag}
        </div>
        <div class="dns-row-right">
          <span class="lat-pill mono ${latCls}" title="${esc(dnsLatencyTooltip(srv, '经代理出口'))}">${esc(latText)}</span>
          ${moveBtns}
          ${isPreferred ? '' : `<button type="button" class="ghost-text" data-dns-select="${esc(srv.address)}">设为主用</button>`}
          ${canRemove ? `<button type="button" class="ghost-text danger" data-dns-remove="${esc(srv.address)}">移除</button>` : ''}
        </div>
      </div>`;
  }).join('');

  restoreDNSListFocus(wrap, savedFocus);
  attachVerticalDragSort(wrap, '.dns-row[data-sort-id]', (ordered, dragMeta) => {
    saveRemoteDNSOrder(ordered, null, dragMeta);
  }, '.dns-drag-handle', {
    longPressMs: 300,
    longPressSelector: '.dns-row'
  });
}

function directDnsProtocolBadge(addr) {
  const s = String(addr || '').trim().toLowerCase();
  if (s === 'local') return '<span class="pill-badge ok mono">系统默认</span>';
  if (s.startsWith('https://')) return '<span class="pill-badge mono">DoH</span>';
  if (s.startsWith('h3://')) return '<span class="pill-badge mono">DoH3</span>';
  if (s.startsWith('tls://')) return '<span class="pill-badge mono">DoT</span>';
  if (s.startsWith('quic://')) return '<span class="pill-badge mono">DoQ</span>';
  if (s.startsWith('tcp://')) return '<span class="pill-badge mono">TCP</span>';
  return '<span class="pill-badge mono">直连 UDP</span>';
}

function renderDirectDNSProviders() {
  if (isDraggingUI) return;
  const wrap = document.getElementById('dnsDirectList');
  if (!wrap || !status) return;
  const dns = status.dns || {};
  const cache = status.dns_cache || {};
  const preferredAddr = dns.direct_dns || 'local';
  const activeAddr = cache.active_direct_dns || preferredAddr;
  const directStrategy = dns.direct_strategy === 'fastest' ? 'fastest' : 'order';
  const isOverride = !!(cache.direct_runtime_failover && activeAddr && activeAddr !== preferredAddr);

  syncDNSStrategySeg('dnsDirectStrategySeg', 'directDnsStrategy', directStrategy);

  let rows = Array.isArray(status.direct_dns_status) && status.direct_dns_status.length ? status.direct_dns_status : null;
  if (!rows) {
    const list = (Array.isArray(dns.direct_dns_list) && dns.direct_dns_list.length) ? dns.direct_dns_list : [preferredAddr];
    rows = list.map(addr => ({
      address: addr,
      provider: guessDNSProviderName(addr),
      active: addr === activeAddr,
      status: 'unknown',
      latency_ms: 0
    }));
  }

  const prefRow = rows.find(r => r.address === preferredAddr);
  const prefIsDown = !!(prefRow && prefRow.status === 'down');
  const isFastestActive = isOverride && directStrategy === 'fastest' && !prefIsDown;

  const foBanner = document.getElementById('dnsDirectRuntimeFailoverBanner');
  const foTitle = document.getElementById('dnsDirectRuntimeFailoverTitle');
  const foSub = document.getElementById('dnsDirectRuntimeFailoverSub');
  if (foBanner && foSub) {
    if (isOverride) {
      foBanner.classList.remove('hidden');
      foBanner.classList.toggle('is-warn', !isFastestActive);
      if (isFastestActive) {
        if (foTitle) foTitle.textContent = '直连自动选优最快实时生效中';
        foSub.textContent = `当前由「自动选优最快」策略实时选用 ${guessDNSProviderName(activeAddr)}（${activeAddr}），配置顺位 #1 为 ${guessDNSProviderName(preferredAddr)}（${preferredAddr}），未改写列表顺序。`;
      } else {
        if (foTitle) foTitle.textContent = '当前处于运行时备用直连 DNS 兜底状态';
        foSub.textContent = `主选直连 ${guessDNSProviderName(preferredAddr)}（${preferredAddr}）暂时异常，运行时已临时切换至 ${guessDNSProviderName(activeAddr)}（${activeAddr}），未改写持久化配置，主选恢复后自动回切。`;
      }
    } else {
      foBanner.classList.add('hidden');
    }
  }

  const cntBadge = document.getElementById('dnsDirectCountBadge');
  if (cntBadge) cntBadge.textContent = `${rows.length} 家`;

  // Identify the exact active in-core backup server (matching sing-box's runtime backup order & auto_failover).
  let firstBackupAddr = '';
  if (dns.auto_failover !== false) {
    if (typeof cache.active_direct_backup_dns === 'string') {
      firstBackupAddr = cache.active_direct_backup_dns;
    } else {
      const nonActive = rows.filter(r => !r.active && r.address !== activeAddr);
      const picked = isOverride
        ? (nonActive.find(r => r.address !== preferredAddr) || nonActive[0])
        : nonActive[0];
      firstBackupAddr = picked ? picked.address : '';
    }
  }

  const savedFocus = captureDNSListFocus(wrap);
  const canReorder = rows.length > 1;
  wrap.innerHTML = rows.map((srv, idx) => {
    const isActive = !!srv.active || srv.address === activeAddr;
    const isPreferred = srv.address === preferredAddr;
    const isFirstBackup = !isActive && srv.address === firstBackupAddr;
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
    let stateTag = '';
    if (isActive && isFastestActive) {
      stateTag = '<span class="pill-badge ok">自动选优中</span>';
    } else if (isActive && isOverride) {
      stateTag = '<span class="pill-badge warn">临时兜底中</span>';
    } else if (isActive) {
      stateTag = '<span class="pill-badge ok">主用生效</span>';
    } else if (isPreferred && isOverride) {
      stateTag = `<span class="pill-badge">${isFastestActive ? '顺位 #1' : '用户主选'}</span>`;
    } else if (isFirstBackup) {
      stateTag = '<span class="pill-badge" title="主用直连 DNS 超时或失败时，内核将在单次查询中即时回退到此备用地址">第一兜底</span>';
    }
    const noReuseTag = (isHealthy && srv.conn_reused === false)
      ? '<span class="pill-badge dns-noreuse-tag" title="服务端未复用长连接，每次查询均需重新握手建连，延迟会高于支持长连接复用或 UDP 的服务">无复用</span>'
      : '';
    const provider = srv.provider || guessDNSProviderName(srv.address);
    const moveBtns = canReorder
      ? `<span class="dns-move-btns">
          <button type="button" class="dns-move-btn" data-direct-dns-move="up" data-dns-addr="${esc(srv.address)}" aria-label="上移 ${esc(provider)}" title="上移优先级（支持 ↑ 方向键）" ${idx === 0 ? 'disabled' : ''}>↑</button>
          <button type="button" class="dns-move-btn" data-direct-dns-move="down" data-dns-addr="${esc(srv.address)}" aria-label="下移 ${esc(provider)}" title="下移优先级（支持 ↓ 方向键）" ${idx === rows.length - 1 ? 'disabled' : ''}>↓</button>
        </span>`
      : '';
    return `
      <div class="dns-row ${isActive ? 'is-active' : ''}" data-sort-id="${esc(srv.address)}">
        <div class="dns-row-main">
          ${canReorder ? `<span class="drag-handle dns-drag-handle" tabindex="0" role="button" aria-label="调整 ${esc(provider)} 顺序，可拖拽或按上下方向键移动" title="上下拖动或聚焦后按 ↑↓ 方向键调整顺序">${DRAG_HANDLE_SVG}</span>` : ''}
          <span class="dns-rank mono" title="优先级顺位">#${idx + 1}</span>
          <span class="dot ${dCls}"></span>
          <span class="dns-vendor">${esc(provider)}</span>
          ${directDnsProtocolBadge(srv.address)}
          <span class="dns-url mono" title="${esc(srv.address)}">${esc(srv.address)}</span>
          ${stateTag}
          ${noReuseTag}
        </div>
        <div class="dns-row-right">
          <span class="lat-pill mono ${latCls}" title="${esc(dnsLatencyTooltip(srv, '本机直连'))}">${esc(latText)}</span>
          ${moveBtns}
          ${isPreferred ? '' : `<button type="button" class="ghost-text" data-direct-dns-select="${esc(srv.address)}">设为主用</button>`}
          ${canRemove ? `<button type="button" class="ghost-text danger" data-direct-dns-remove="${esc(srv.address)}">移除</button>` : ''}
        </div>
      </div>`;
  }).join('');

  restoreDNSListFocus(wrap, savedFocus);
  attachVerticalDragSort(wrap, '.dns-row[data-sort-id]', (ordered, dragMeta) => {
    saveDirectDNSOrder(ordered, null, dragMeta);
  }, '.dns-drag-handle', {
    longPressMs: 300,
    longPressSelector: '.dns-row'
  });
}

function renderDNSCache() {
  if (!status) return;
  const cache = status.dns_cache || {};
  const dns = status.dns || {};
  const capBadge = document.getElementById('dnsCacheCapBadge');
  const optBadge = document.getElementById('dnsCacheOptBadge');
  const flushBadge = document.getElementById('dnsCacheFlushBadge');
  const scopeNote = document.getElementById('dnsCacheScopeNote');
  const enumNote = document.getElementById('dnsCacheEnumNote');
  const tbody = document.getElementById('dnsRecentQueriesBody');

  if (capBadge) capBadge.textContent = `容量 ${cache.capacity || dns.cache_capacity || 8192} 条`;
  if (optBadge) {
    const opt = cache.optimistic_cache !== undefined ? !!cache.optimistic_cache : (dns.optimistic_cache !== false);
    optBadge.textContent = opt ? '乐观缓存已开启' : '标准缓存';
    optBadge.className = 'pill-badge' + (opt ? ' ok' : '');
  }
  if (flushBadge) {
    const cnt = Number(cache.flush_count) || 0;
    const rel = fmtRelativeTime(cache.last_flushed_at);
    flushBadge.textContent = cnt > 0 ? `已清空 ${cnt} 次 · ${rel || fmtTime(cache.last_flushed_at)}` : '未手动清空';
  }
  if (scopeNote && cache.cache_scope_note) scopeNote.textContent = cache.cache_scope_note;
  if (enumNote && cache.enumeration_note) enumNote.textContent = cache.enumeration_note;

  if (!tbody) return;
  const rows = Array.isArray(cache.recent_queries) ? cache.recent_queries : [];
  if (!rows.length) {
    tbody.innerHTML = '<tr><td colspan="6" class="table-empty">暂无手动解析记录，可在上方输入域名实时测试内核解析</td></tr>';
    return;
  }
  tbody.innerHTML = rows.map(rec => {
    const answers = Array.isArray(rec.answers) ? rec.answers : [];
    let ansHtml = '';
    let ttlText = '—';
    if (rec.error) {
      ansHtml = `<span class="dns-ans-err">${esc(rec.error)}</span>`;
    } else if (answers.length) {
      ansHtml = `<div class="dns-ans-list">${answers.map(a => `<span class="dns-ip-pill mono">${esc(a.data)}</span>`).join('')}</div>`;
      const ttls = answers.map(a => Number(a.TTL ?? a.ttl)).filter(n => Number.isFinite(n) && n >= 0);
      if (ttls.length) ttlText = `${Math.min(...ttls)}s`;
    } else {
      ansHtml = `<span class="muted">无记录（状态码 ${rec.status ?? 0}）</span>`;
    }
    const latText = rec.latency_ms > 0 ? `${rec.latency_ms} ms` : '—';
    return `
      <tr>
        <td data-label="域名" class="mono">${esc(rec.domain)}</td>
        <td data-label="类型"><span class="pill-badge mono">${esc(rec.type || 'A')}</span></td>
        <td data-label="解析结果">${ansHtml}</td>
        <td data-label="TTL" class="mono muted">${esc(ttlText)}</td>
        <td data-label="耗时" class="mono">${esc(latText)}</td>
        <td data-label="时间" class="mono muted">${esc(fmtTime(rec.queried_at))}</td>
      </tr>`;
  }).join('');
}

function renderDNSHosts() {
  if (!status) return;
  const hosts = (status.dns && Array.isArray(status.dns.hosts)) ? status.dns.hosts : [];
  const badge = document.getElementById('dnsHostsCountBadge');
  if (badge) badge.textContent = `${hosts.length} 条`;
  const tbody = document.getElementById('dnsHostsList');
  if (!tbody) return;
  if (!hosts.length) {
    tbody.innerHTML = '<tr><td colspan="5" class="table-empty">暂无手动解析条目，可在上方添加或批量导入标准 Hosts</td></tr>';
    return;
  }
  tbody.innerHTML = hosts.map(h => {
    const ips = Array.isArray(h.addresses) ? h.addresses : [];
    return `
      <tr class="${h.enabled ? '' : 'is-disabled-row'}">
        <td data-label="域名" class="mono">${esc(h.domain)}</td>
        <td data-label="映射 IP"><div class="dns-ans-list">${ips.map(ip => `<span class="dns-ip-pill mono">${esc(ip)}</span>`).join('')}</div></td>
        <td data-label="备注" class="muted">${esc(h.comment || '—')}</td>
        <td data-label="启用">
          <label class="switch" title="启用或停用该 Hosts 条目">
            <input type="checkbox" data-host-toggle="${esc(h.domain)}" ${h.enabled ? 'checked' : ''} />
            <span class="switch-track"></span>
          </label>
        </td>
        <td data-label="操作">
          <div class="row-actions">
            <button type="button" class="ghost-text" data-host-edit="${esc(h.domain)}">编辑</button>
            <button type="button" class="ghost-text danger" data-host-del="${esc(h.domain)}">删除</button>
          </div>
        </td>
      </tr>`;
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
    const serveBtn = document.getElementById('daemonInstallServeBtn');
    const appBtn = document.getElementById('daemonInstallAppBtn');

    detail.textContent = info.detail || (info.installed ? '开机自启已配置' : '未开启开机自动启动');

    if (serveBtn) {
      serveBtn.textContent = info.system_installed ? '✓ 开机后台自启（已开启）' : '开机后台自启';
      serveBtn.classList.toggle('is-active-service', !!info.system_installed);
    }
    if (appBtn) {
      appBtn.textContent = info.user_installed ? '✓ 登录后托盘自启（已开启）' : '登录后托盘自启';
      appBtn.classList.toggle('is-active-service', !!info.user_installed);
    }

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

function updateNotifyEventsSummaryBadge() {
  const badge = document.getElementById('notifyEventsSummaryBadge');
  if (!badge) return;
  let onCount = 0;
  NOTIFY_EVENT_FIELDS.forEach(f => {
    const el = document.getElementById(f.id);
    if (el && el.checked) onCount++;
  });
  const total = NOTIFY_EVENT_FIELDS.length;
  if (onCount === total) {
    badge.textContent = '全部开启';
    badge.className = 'pill-badge ok mono';
  } else if (onCount === 0) {
    badge.textContent = '已全部关闭';
    badge.className = 'pill-badge warn mono';
  } else {
    badge.textContent = `已开 ${onCount}/${total}`;
    badge.className = 'pill-badge mono';
  }
}

function renderEvents() {
  const el = document.getElementById('eventsList');
  const evs = status.recent_events || [];
  const cntBadge = document.getElementById('eventsCountBadge');
  if (cntBadge) cntBadge.textContent = `${evs.length} 条`;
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

async function refresh({ allowRevReset = false } = {}) {
  const mySeq = ++statusFetchSeq;
  const next = await api('GET', '/api/status');
  if (mySeq < statusFetchSeq) return;
  applyIncomingStatus(next, { allowRevReset });
}

function openModal(title, html) {
  clearTimeout(modalCloseTimer);
  modalSessionSeq++;
  const backdrop = document.getElementById('modalBackdrop');
  backdrop.removeAttribute('data-closing');
  document.getElementById('modalTitle').textContent = title;
  document.getElementById('modalBody').innerHTML = html;
  backdrop.classList.remove('hidden');
}
function closeModal() {
  modalSessionSeq++;
  const backdrop = document.getElementById('modalBackdrop');
  if (!backdrop || backdrop.classList.contains('hidden')) return;
  if (prefersReducedMotion()) {
    backdrop.classList.add('hidden');
    return;
  }
  backdrop.setAttribute('data-closing', '1');
  clearTimeout(modalCloseTimer);
  modalCloseTimer = setTimeout(() => {
    backdrop.classList.add('hidden');
    backdrop.removeAttribute('data-closing');
  }, 160);
}

async function copyText(str, opts = {}) {
  const text = String(str ?? '');
  const okMsg = opts.toastMsg || t('msg.copied');
  const silent = !!opts.silent;
  if (!text) return false;

  // Prefer native macOS NSPasteboard bridge inside WKWebView so async copy (e.g. after API fetch) always succeeds.
  if (HAS_NATIVE_BRIDGE && postNative({ action: 'copyText', text })) {
    if (!silent) toast(okMsg);
    return true;
  }

  let copied = false;
  if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {}
  }

  if (!copied) {
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.top = '-9999px';
      ta.style.left = '-9999px';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.focus();
      ta.select();
      ta.setSelectionRange(0, text.length);
      copied = !!document.execCommand('copy');
      document.body.removeChild(ta);
    } catch {
      copied = false;
    }
  }

  if (copied) {
    if (!silent) toast(okMsg);
    return true;
  }
  if (!silent && opts.warnOnFail !== false) {
    toast('当前浏览器环境拒绝自动写入剪贴板，请手动复制');
  }
  return false;
}

// ============================================================
// 5-Second Undoable Node Delete (deferred DELETE /api/nodes/{id})
// ============================================================
const UNDO_DELETE_MS = 5000;
const pendingNodeDeletes = new Map();
let activeUndoNodeId = '';
let undoTickTimer = null;

function updateUndoDeleteBar() {
  const bar = document.getElementById('undoDeleteBar');
  if (!bar) return;
  if (!pendingNodeDeletes.size) {
    bar.classList.add('hidden');
    activeUndoNodeId = '';
    if (undoTickTimer) {
      clearInterval(undoTickTimer);
      undoTickTimer = null;
    }
    return;
  }
  if (!pendingNodeDeletes.has(activeUndoNodeId)) {
    const keys = Array.from(pendingNodeDeletes.keys());
    activeUndoNodeId = keys[keys.length - 1];
  }
  const entry = pendingNodeDeletes.get(activeUndoNodeId);
  const remainMS = Math.max(0, entry.deadline - Date.now());
  const remainSec = Math.max(1, Math.ceil(remainMS / 1000));
  const pct = Math.max(0, Math.min(100, (remainMS / UNDO_DELETE_MS) * 100));

  const extra = pendingNodeDeletes.size > 1 ? `（另有 ${pendingNodeDeletes.size - 1} 个待删）` : '';
  const txtEl = document.getElementById('undoDeleteText');
  const cntEl = document.getElementById('undoDeleteCountdown');
  const fillEl = document.getElementById('undoDeleteFill');
  if (txtEl) txtEl.textContent = `已删除节点「${entry.node.name || entry.node.id}」${extra}`;
  if (cntEl) cntEl.textContent = `${remainSec}s`;
  if (fillEl) fillEl.style.width = `${pct.toFixed(1)}%`;
  bar.classList.remove('hidden');
}

async function commitPendingDelete(nodeId) {
  const entry = pendingNodeDeletes.get(nodeId);
  if (!entry) return;
  clearTimeout(entry.timerId);
  pendingNodeDeletes.delete(nodeId);
  updateUndoDeleteBar();
  try {
    await api('DELETE', `/api/nodes/${encodeURIComponent(nodeId)}`);
    await refresh();
  } catch (err) {
    toast(err.message || '删除节点失败');
    await refresh();
  }
}

function scheduleDeleteNodeWithUndo(node) {
  if (!node || !node.id) return;
  const nodeId = node.id;
  if (pendingNodeDeletes.has(nodeId)) return;

  const deadline = Date.now() + UNDO_DELETE_MS;
  const timerId = setTimeout(() => {
    commitPendingDelete(nodeId);
  }, UNDO_DELETE_MS);

  pendingNodeDeletes.set(nodeId, { node, deadline, timerId });
  activeUndoNodeId = nodeId;
  selectedNodeIds.delete(nodeId);
  renderNodes();
  updateUndoDeleteBar();
  if (!undoTickTimer) {
    undoTickTimer = setInterval(updateUndoDeleteBar, 100);
  }
}

function undoLatestPendingDelete() {
  if (!pendingNodeDeletes.size) return;
  const targetId = pendingNodeDeletes.has(activeUndoNodeId)
    ? activeUndoNodeId
    : Array.from(pendingNodeDeletes.keys()).pop();
  const entry = pendingNodeDeletes.get(targetId);
  if (!entry) return;
  clearTimeout(entry.timerId);
  pendingNodeDeletes.delete(targetId);
  updateUndoDeleteBar();
  renderNodes();
  toast(`已撤回删除「${entry.node.name || entry.node.id}」`);
}

document.getElementById('undoDeleteBtn')?.addEventListener('click', () => undoLatestPendingDelete());
window.addEventListener('pagehide', () => {
  if (!pendingNodeDeletes.size) return;
  const headers = {};
  if (apiToken) headers.Authorization = `Bearer ${apiToken}`;
  for (const [nodeId, entry] of pendingNodeDeletes.entries()) {
    clearTimeout(entry.timerId);
    try {
      fetch(`/api/nodes/${encodeURIComponent(nodeId)}`, {
        method: 'DELETE',
        headers,
        credentials: 'same-origin',
        keepalive: true
      });
    } catch {}
  }
  pendingNodeDeletes.clear();
});

function showShareLinkModal(title, uri) {
  let qrHtml = '';
  let qrErr = '';
  try {
    if (window.HSPRXQR && typeof window.HSPRXQR.toSvg === 'function') {
      qrHtml = window.HSPRXQR.toSvg(uri, { size: 220, margin: 4 });
    }
  } catch (err) {
    qrHtml = '';
    qrErr = (err && err.message) ? err.message : '链接过长，无法生成二维码';
  }
  openModal(title || '分享节点', `
    <div class="stack-sm share-modal-wrap">
      ${qrHtml ? `
        <div class="share-qr-stage">
          <div class="share-qr-card">${qrHtml}</div>
          <div class="small muted">使用其他设备扫描二维码，或直接点击下方链接复制导入</div>
        </div>` : `<div class="small muted">${esc(qrErr ? `${qrErr}，请直接点击下方链接复制导入：` : '可直接在其他设备的 HS-PRX「节点 → 导入链接 / 订阅」中粘贴导入：')}</div>`}
      <div class="share-uri-box mono" id="shareLinkBox" role="button" tabindex="0" title="点击即可复制完整分享链接">${esc(uri)}</div>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">关闭</button>
        <button type="button" class="btn sm primary" id="shareLinkCopyBtn">复制完整链接</button>
      </div>
    </div>`);
  const box = document.getElementById('shareLinkBox');
  const btn = document.getElementById('shareLinkCopyBtn');
  const doCopy = async (closeAfter = false) => {
    const ok = await copyText(uri, { toastMsg: '已复制完整节点分享链接' });
    if (ok && closeAfter) closeModal();
  };
  if (box) {
    box.addEventListener('click', () => doCopy(false));
    box.addEventListener('keydown', e => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        doCopy(false);
      }
    });
  }
  if (btn) {
    btn.addEventListener('click', () => doCopy(true));
  }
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

  const initialStrategy = (isEdit && group.strategy === 'fastest') ? 'fastest' : 'order';
  const initialFastestNotify = !(status && status.alert_config && status.alert_config.notify_events && status.alert_config.notify_events.fastest_switch === false);

  openModal(isEdit ? `编辑分组 · ${group.name}` : '新建节点分组', `
    <form id="groupForm" class="stack-sm">
      <label class="field">
        <span>分组名称</span>
        <input type="text" name="name" id="groupNameInput" value="${esc(isEdit ? group.name : '')}" placeholder="例如：US、日本、香港主力" required />
      </label>
      <div class="field">
        <div class="modal-section-head">
          <span>节点路由策略</span>
          <div class="seg" id="groupStrategySeg">
            <button type="button" class="seg-btn ${initialStrategy === 'order' ? 'active' : ''}" data-group-strategy="order">顺序转移</button>
            <button type="button" class="seg-btn ${initialStrategy === 'fastest' ? 'active' : ''}" data-group-strategy="fastest">最快节点</button>
          </div>
        </div>
        <div class="modal-section-tip" id="groupStrategyTip">
          ${initialStrategy === 'fastest'
            ? '基于预热多采样真实代理延迟与抖动评估，发现明显更快节点时自动平滑切换（故障时立即回落）。'
            : '按下方节点顺序依次使用主节点，主节点异常时自动故障转移到下一个可用节点。'}
        </div>
      </div>
      ${isDesktopClient() ? `
      <div class="group-notify-opt ${initialStrategy === 'fastest' ? '' : 'hidden'}" id="groupFastestNotifyWrap">
        <div class="group-notify-opt-meta">
          <div class="group-notify-opt-title">自动切换最快节点时发送通知（全局）</div>
          <div class="group-notify-opt-sub">作用于所有「最快节点」分组；关闭后将静默切换（保留事件流记录，也可在设置页调整）</div>
        </div>
        <label class="switch ${initialFastestNotify ? 'is-on' : ''}">
          <input type="checkbox" id="groupFastestNotifyChk" ${initialFastestNotify ? 'checked' : ''} />
          <span class="switch-track"></span>
        </label>
      </div>` : ''}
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

  let chosenStrategy = initialStrategy;
  const strategySeg = document.getElementById('groupStrategySeg');
  const strategyTip = document.getElementById('groupStrategyTip');
  const fastestNotifyWrap = document.getElementById('groupFastestNotifyWrap');
  if (strategySeg) {
    strategySeg.addEventListener('click', e => {
      const btn = e.target.closest('[data-group-strategy]');
      if (!btn) return;
      chosenStrategy = btn.dataset.groupStrategy === 'fastest' ? 'fastest' : 'order';
      strategySeg.querySelectorAll('.seg-btn').forEach(b => b.classList.toggle('active', b === btn));
      if (strategyTip) {
        strategyTip.textContent = chosenStrategy === 'fastest'
          ? '基于预热多采样真实代理延迟与抖动评估，发现明显更快节点时自动平滑切换（故障时立即回落）。'
          : '按下方节点顺序依次使用主节点，主节点异常时自动故障转移到下一个可用节点。';
      }
      if (fastestNotifyWrap) {
        fastestNotifyWrap.classList.toggle('hidden', chosenStrategy !== 'fastest');
      }
    });
  }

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
      const fastNotifyChk = document.getElementById('groupFastestNotifyChk');
      const wantMuteFirst = isDesktopClient() && chosenStrategy === 'fastest' && fastNotifyChk && !fastNotifyChk.checked && initialFastestNotify;
      const wantEnableAfter = isDesktopClient() && chosenStrategy === 'fastest' && fastNotifyChk && fastNotifyChk.checked && !initialFastestNotify;
      // Apply mute BEFORE switching group strategy so immediate EvaluateNow never fires an unwanted alert.
      if (wantMuteFirst) {
        await api('PATCH', '/api/alerts', {
          notify_events: { fastest_switch: false }
        });
      }
      if (isEdit) {
        await api('PUT', `/api/groups/${encodeURIComponent(group.id)}`, { name, strategy: chosenStrategy, node_ids: ordered });
      } else {
        await api('POST', '/api/groups', { name, strategy: chosenStrategy, node_ids: ordered });
      }
      if (wantEnableAfter) {
        await api('PATCH', '/api/alerts', {
          notify_events: { fastest_switch: true }
        });
      }
      toast(isEdit ? `已保存分组「${name}」` : `已创建分组「${name}」`);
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
      <div class="small muted">确认删除分组「<b>${esc(g.name)}</b>」？组内节点不会被删除，将自动移入「默认分组」；绑定该分组的代理端口也会自动切回「默认分组」，并平滑重载配置。</div>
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
  saveCollapsedNodeGroups();
  switchTab('nodes');
  syncNodesToggleAllBtn();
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
  const nodes = status.nodes || [];
  const groups = status.groups || [];
  const defaultGid = (groups.find(g => g.is_default || g.id === 'grp-default') || groups[0] || {}).id || '';
  const data = ep || {
    name: '',
    protocol: 'mixed',
    listen: '127.0.0.1',
    port: 23334,
    auth: { enabled: false, username: '', password: '' },
    group_id: defaultGid,
    enabled: true
  };

  const hasCustomQueue = isEdit && !data.group_id && Array.isArray(data.node_ids) && data.node_ids.length > 0;
  const initialSelectedGroup = hasCustomQueue
    ? '__custom__'
    : ((data.group_id && groups.some(g => g.id === data.group_id)) ? data.group_id : defaultGid);

  const customQueueOptionHtml = hasCustomQueue ? `
      <label class="ep-group-option ${initialSelectedGroup === '__custom__' ? 'is-selected' : ''}" data-ep-group-opt="__custom__">
        <div class="ep-group-option-head">
          <span class="ep-group-option-title">
            <input type="radio" name="group_id" value="__custom__" ${initialSelectedGroup === '__custom__' ? 'checked' : ''} />
            <span>保留当前自定义节点队列</span>
            <span class="pill-badge ok">自定义</span>
          </span>
          <span class="pill-badge mono">${data.node_ids.length} 节点</span>
        </div>
        <div class="ep-group-preview"><span class="small muted">保留现有跨分组/子集显式节点顺序，避免被默认分组覆盖</span></div>
      </label>` : '';

  const groupOptionsHtml = customQueueOptionHtml + (groups.length ? groups.map(g => {
    const members = nodes.filter(nr => nr.node.group_id === g.id);
    const isSel = initialSelectedGroup === g.id;
    const isFastest = g.strategy === 'fastest';
    const previewHtml = members.length
      ? members.slice(0, 6).map((nr, i) => {
          const mcc = normalizeCountryCodeClient(nr.health.country_code || nr.node.country_code);
          const mf = (mcc || nr.health.country_flag) ? countryFlagHtml(mcc, nr.health.country_flag, 'xs') : '';
          return `<span class="ep-group-node-chip"><span class="mono">#${i + 1}</span>${mf} ${esc(nr.node.name)}</span>`;
        }).join('') + (members.length > 6 ? `<span class="small muted">+${members.length - 6}</span>` : '')
      : `<span class="small muted">分组内暂无节点，可在「节点」页添加或拖入</span>`;
    return `
      <label class="ep-group-option ${isSel ? 'is-selected' : ''}" data-ep-group-opt="${esc(g.id)}">
        <div class="ep-group-option-head">
          <span class="ep-group-option-title">
            <input type="radio" name="group_id" value="${esc(g.id)}" ${isSel ? 'checked' : ''} />
            <span>${esc(g.name)}</span>
            ${g.is_default || g.id === 'grp-default' ? '<span class="pill-badge">默认</span>' : ''}
            ${isFastest ? '<span class="pill-badge ok">自动最快</span>' : ''}
          </span>
          <span class="pill-badge mono">${members.length} 节点</span>
        </div>
        <div class="ep-group-preview">${previewHtml}</div>
      </label>`;
  }).join('') : (hasCustomQueue ? '' : `<div class="empty" style="padding:16px;">暂无节点分组，请先前往「节点」页点击「+ 新建分组」</div>`));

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
          <span>绑定节点分组</span>
          <span class="modal-section-tip">主节点故障时自动回落至组内其他可用节点</span>
        </div>
        <div class="ep-group-picker" id="epGroupPicker">${groupOptionsHtml}</div>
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

  const groupPickerEl = document.getElementById('epGroupPicker');
  if (groupPickerEl) {
    groupPickerEl.addEventListener('change', () => {
      groupPickerEl.querySelectorAll('.ep-group-option').forEach(opt => {
        const r = opt.querySelector('input[type="radio"]');
        opt.classList.toggle('is-selected', !!(r && r.checked));
      });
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

    const chosenGroupID = String(fd.get('group_id') || defaultGid || '').trim();
    if (!chosenGroupID) {
      toast('请先选择一个节点分组');
      return;
    }

    const keepCustomQueue = hasCustomQueue && chosenGroupID === '__custom__';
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
      group_id: keepCustomQueue ? '' : chosenGroupID,
      node_ids: keepCustomQueue ? [...data.node_ids] : []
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
  const groups = status.groups || [];
  const defaultGid = (groups.find(g => g.is_default || g.id === 'grp-default') || groups[0] || {}).id || '';
  const data = node || {
    name: '',
    group_id: defaultGid,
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
  const selectedGid = (data.group_id && groups.some(g => g.id === data.group_id)) ? data.group_id : defaultGid;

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
            ${groups.map(g => `<option value="${esc(g.id)}" ${selectedGid === g.id ? 'selected' : ''}>${esc(g.name)}</option>`).join('')}
          </select>
        </label>
        <label><span>国家代码（留空自动识别）</span><input type="text" name="country_code" class="mono" maxlength="2" value="${esc(data.country_code || '')}" placeholder="如 US / HK / JP" /></label>
      </div>
      <label class="field"><span>${esc(t('form.alpn'))}</span><input type="text" name="alpn" class="mono" value="${esc((data.alpn || []).join(','))}" placeholder="h2,http/1.1" /></label>
      <div class="switch-row">
        <span>${esc(t('form.insecure'))}</span>
        <label class="switch ${data.insecure ? 'is-on' : ''}"><input type="checkbox" name="insecure" ${data.insecure ? 'checked' : ''} /><span class="switch-track"></span></label>
      </div>
      ${isEdit ? `
        <div class="switch-row">
          <span>启用节点（停用后不参与端口路由与健康检测）</span>
          <label class="switch ${data.enabled ? 'is-on' : ''}"><input type="checkbox" name="enabled" ${data.enabled ? 'checked' : ''} /><span class="switch-track"></span></label>
        </div>` : ''}
      <div class="modal-foot ${isEdit ? 'modal-foot-split' : ''}">
        ${isEdit ? `<button type="button" class="btn sm danger-outline" id="nodeModalDeleteBtn">删除节点</button>` : ''}
        <div class="modal-foot-right">
          <button type="button" class="btn sm" onclick="closeModal()">${esc(t('action.cancel'))}</button>
          <button type="submit" class="btn sm primary">${esc(t('action.save'))}</button>
        </div>
      </div>
    </form>`);

  if (isEdit) {
    const delBtn = document.getElementById('nodeModalDeleteBtn');
    if (delBtn) {
      delBtn.addEventListener('click', () => {
        closeModal();
        scheduleDeleteNodeWithUndo(node);
      });
    }
  }

  document.getElementById('nodeForm').addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.target);
    const alpn = (fd.get('alpn') || '').split(',').map(s => s.trim()).filter(Boolean);
    const payload = {
      name: (fd.get('name') || '').trim(),
      group_id: (fd.get('group_id') || defaultGid || '').trim(),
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
      enabled: isEdit ? fd.get('enabled') === 'on' : true
    };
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
  const groups = status.groups || [];
  const defaultGid = (groups.find(g => g.is_default || g.id === 'grp-default') || groups[0] || {}).id || '';
  openModal(t('modal.importNode'), `
    <form id="importForm" class="stack-sm">
      <label class="field">
        <span>${esc(t('form.importInput'))}</span>
        <textarea name="input" class="code-area" style="min-height:150px;" required placeholder="anytls://密码@服务器:443/?sni=域名#香港-01"></textarea>
      </label>
      ${groups.length ? `
        <label class="field"><span>导入后归入分组</span>
          <select name="group_id">
            ${groups.map(g => `<option value="${esc(g.id)}" ${g.id === defaultGid ? 'selected' : ''}>${esc(g.name)}</option>`).join('')}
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
        group_id: fd.get('group_id') || defaultGid || ''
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
document.getElementById('popHeatCard').addEventListener('click', e => {
  if (popOrganizeMode) return;
  if (e.target.closest('#popUsageRangePills')) return;
  openStandaloneWindow('stats');
});
document.getElementById('popUsageRangePills')?.addEventListener('click', e => {
  e.stopPropagation();
  const btn = e.target.closest('[data-pop-days]');
  if (!btn) return;
  const days = Number(btn.dataset.popDays);
  if (days === 7 || days === 14 || days === 30) {
    saveDesktopConfig({ popover_usage_days: days }, { silentToast: true });
  }
});
document.getElementById('popOrganizeBtn')?.addEventListener('click', () => {
  popOrganizeMode = !popOrganizeMode;
  if (status) applyPopoverLayout(normalizePopoverPrefs(status.desktop));
  if (!popOrganizeMode) {
    requestAnimationFrame(() => drawPopFlowLines(true));
  }
});
document.getElementById('popOrganizeResetBtn')?.addEventListener('click', () => {
  saveDesktopConfig({
    popover_show_switch: true,
    popover_show_routing: true,
    popover_order: [...DEFAULT_POPOVER_ORDER],
    popover_hidden: []
  }, { toastMsg: '已恢复状态卡默认布局' });
});
document.getElementById('popBlocks')?.addEventListener('change', e => {
  const visChk = e.target.closest('input[data-pop-vis]');
  if (visChk) {
    const id = visChk.dataset.popVis;
    const prefs = normalizePopoverPrefs(status && status.desktop);
    if (visChk.checked) prefs.hiddenSet.delete(id);
    else prefs.hiddenSet.add(id);
    saveDesktopConfig({ popover_hidden: Array.from(prefs.hiddenSet) }, { silentToast: true });
    return;
  }
  if (e.target.id === 'popOrgSwitchChk') {
    saveDesktopConfig({ popover_show_switch: e.target.checked }, { silentToast: true });
    return;
  }
  if (e.target.id === 'popOrgRoutingChk') {
    saveDesktopConfig({ popover_show_routing: e.target.checked }, { silentToast: true });
  }
});
(() => {
  const popBlocksEl = document.getElementById('popBlocks');
  if (!popBlocksEl) return;
  attachVerticalDragSort(popBlocksEl, '.pop-block[data-sort-id]', async orderedIds => {
    await saveDesktopConfig({ popover_order: orderedIds }, { silentToast: true });
    requestAnimationFrame(() => drawPopFlowLines(true));
  }, '.pop-org-drag');
})();
document.getElementById('popOpenStatsBtn').addEventListener('click', () => openStandaloneWindow('stats'));
document.getElementById('popOpenNodesBtn').addEventListener('click', () => openStandaloneWindow('nodes'));
document.getElementById('popOpenFlowBtn').addEventListener('click', () => openStandaloneWindow('ports'));
document.getElementById('popFlowCard').addEventListener('click', e => {
  const epBtn = e.target.closest('[data-pop-flow-ep]');
  if (epBtn) {
    const epId = epBtn.dataset.popFlowEp;
    const card = document.querySelector(`#popPortsWrap .pop-port-card[data-pop-port-card="${CSS.escape(epId)}"]`);
    const portsBlockHidden = !card || !!card.closest('.pop-block.hidden');
    if (card && !portsBlockHidden) {
      expandedPopPorts.add(epId);
      card.classList.add('is-expanded');
      const head = card.querySelector('[data-pop-toggle-ep]');
      if (head) head.setAttribute('aria-expanded', 'true');
      card.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      return;
    }
    openStandaloneWindow('ports');
    return;
  }
  if (e.target.closest('[data-pop-flow-open]')) {
    openStandaloneWindow('ports');
  }
});
document.getElementById('popUpdatePill').addEventListener('click', () => openAppUpdateTarget());
const topUpdatePillBtn = document.getElementById('topUpdatePill');
if (topUpdatePillBtn) {
  topUpdatePillBtn.addEventListener('click', () => openAppUpdateTarget());
}
const appUpdateGuideBtn = document.getElementById('appUpdateGuideBtn');
if (appUpdateGuideBtn) {
  appUpdateGuideBtn.addEventListener('click', () => openUpdateGuidePage());
}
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
    schedulePopoverResize();
    setTimeout(schedulePopoverResize, 240);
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

async function saveDesktopConfig(partial, opts = {}) {
  const payload = { ...partial };
  if (payload.hide_menu_bar_icon) {
    payload.hide_dock_icon = false;
    payload.popover_mode = false;
  }
  desktopInFlight++;
  if (status && status.desktop) {
    status.desktop = { ...status.desktop, ...payload };
    if (IS_POPOVER) applyPopoverLayout(normalizePopoverPrefs(status.desktop));
  }
  try {
    await api('PATCH', '/api/desktop', payload);
    await refresh();
    if (!opts.silentToast) {
      toast(opts.toastMsg || '窗口与状态栏设置已生效');
    }
  } catch (err) {
    toast(err.message);
    await refresh();
  } finally {
    desktopInFlight = Math.max(0, desktopInFlight - 1);
    if (!IS_POPOVER && status) renderDesktopChrome();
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
document.getElementById('deskPopShowSwitchChk')?.addEventListener('change', e => {
  saveDesktopConfig({ popover_show_switch: e.target.checked });
});
document.getElementById('deskPopShowRoutingChk')?.addEventListener('change', e => {
  saveDesktopConfig({ popover_show_routing: e.target.checked });
});
document.getElementById('deskPopUsageDaysSeg')?.addEventListener('click', e => {
  const btn = e.target.closest('[data-desk-days]');
  if (!btn) return;
  const days = Number(btn.dataset.deskDays);
  if (days === 7 || days === 14 || days === 30) {
    saveDesktopConfig({ popover_usage_days: days });
  }
});

document.getElementById('routeQuickSeg').addEventListener('click', e => {
  const btn = e.target.closest('.route-seg-btn[data-mode]');
  if (!btn) return;
  selectRoutingMode(btn.dataset.mode);
});
document.getElementById('statusFinalDirectPill')?.addEventListener('click', () => switchTab('routing'));
document.getElementById('popFinalDirectPill')?.addEventListener('click', () => openStandaloneWindow('routing'));
document.getElementById('dnsSplitLinkBtn')?.addEventListener('click', () => switchTab('routing', 'dns-split'));

function showWebAuthModal() {
  const hasExisting = !!(status && status.web_auth_enabled);
  const curUser = (status && status.web_username) || '';
  openModal(hasExisting ? '修改管理账号与密码' : '设置管理账号与密码', `
    <form id="webAuthForm" class="stack-sm">
      <div class="small muted">开启账号密码验证后，通过浏览器访问 Web 管理界面需登录验证；修改密码后其他已登录浏览器将自动失效。</div>
      <label class="field">
        <span>管理账号（可直接修改）</span>
        <input type="text" name="username" value="${esc(curUser)}" autocomplete="username" required />
      </label>
      ${hasExisting ? `
      <label class="field">
        <span>当前密码</span>
        <input type="password" name="current_password" autocomplete="current-password" placeholder="验证当前密码" required />
      </label>` : ''}
      <label class="field">
        <span>${hasExisting ? '新密码（至少 8 位；留空则仅修改账号）' : '设置登录密码（至少 8 位）'}</span>
        <input type="password" name="new_password" autocomplete="new-password" placeholder="至少 8 位字符" ${hasExisting ? '' : 'required'} />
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
    if (newPassword && newPassword.length < 8) {
      toast('登录密码长度至少为 8 位');
      return;
    }
    try {
      await api('PUT', '/api/auth/credentials', {
        username,
        current_password: currentPassword,
        new_password: newPassword
      });
      closeModal();
      toast(newPassword ? '管理账号与密码已更新并立即生效' : '管理账号已更新并立即生效');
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
        if (initTab || initFocus) switchTab(initTab || 'system', initFocus);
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
    // Behind a reverse proxy (or any remote browser) the backend loopback address is useless to
    // share; copy the address this page was opened with. Desktop clients keep the local address.
    copyText(isDesktopClient() ? buildAccessibleWebURL(status.api_listen) : window.location.origin);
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
      const deployEnv = currentDeployEnv();
      let reopenHint = '关闭后，外部浏览器将立即无法访问管理页面。如需重新开启，请在终端执行 <code class="mono">hs-prx web on</code> 或 <code class="mono">hs-prx web enable</code>。';
      if (deployEnv === 'docker') {
        reopenHint = '关闭后，外部浏览器将立即无法访问管理页面。容器环境如需重新开启，请在宿主机执行 <code class="mono">docker exec -it &lt;容器名&gt; hs-prx web on</code>。';
      } else if (deployEnv === 'macos_desktop' || deployEnv === 'linux_desktop') {
        reopenHint = '关闭后，外部浏览器将立即无法访问管理页面。如需重新开启，请在 HS-PRX 桌面客户端「设置 → Web 管理界面」中打开开关，或在本机终端执行 <code class="mono">hs-prx web on</code>。';
      }
      openModal('确认关闭 Web 管理界面', `
        <div class="stack-sm">
          <div class="small muted" style="line-height:1.6;">
            ${reopenHint}
          </div>
          <div class="modal-foot">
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
    window.location.replace('/');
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
  if (e.key !== 'Escape') return;
  const swMenu = document.getElementById('nodeSwitchMenu');
  if (swMenu && !swMenu.classList.contains('hidden')) {
    closeNodeSwitchMenu({ restoreFocus: true });
    return;
  }
  if (!document.getElementById('modalBackdrop').classList.contains('hidden')) {
    closeModal();
    return;
  }
  if (portsSelectMode) {
    portsSelectMode = false;
    selectedPortIds.clear();
    lastSelectedPortId = '';
    renderPorts();
  }
  if (nodesSelectMode) {
    nodesSelectMode = false;
    selectedNodeIds.clear();
    lastSelectedNodeId = '';
    renderNodes();
  }
});

document.getElementById('addPortBtn').addEventListener('click', () => showEndpointModal(null));
document.getElementById('addGroupBtn').addEventListener('click', () => showGroupModal(null));
document.getElementById('addGroupFootBtn').addEventListener('click', () => showGroupModal(null));
document.getElementById('addNodeBtn').addEventListener('click', () => showNodeModal(null));
document.getElementById('addNodeFootBtn').addEventListener('click', () => showNodeModal(null));
document.getElementById('importNodeBtn').addEventListener('click', () => showImportModal());
document.getElementById('importNodeFootBtn').addEventListener('click', () => showImportModal());

function getExpandedGroupNodeIds() {
  const list = ((status && status.nodes) || []).filter(nr => !pendingNodeDeletes.has(nr.node.id));
  const groups = (status && status.groups) || [];
  if (!list.length) return [];
  if (!groups.length) {
    return list.filter(nr => nr.node.enabled).map(nr => nr.node.id);
  }
  const expandedGroupIds = new Set(groups.filter(g => !collapsedNodeGroups.has(g.id)).map(g => g.id));
  if (expandedGroupIds.size === 0) return [];
  const defaultGid = (groups.find(g => g.is_default || g.id === 'grp-default') || groups[0] || {}).id || '';
  return list
    .filter(nr => nr.node.enabled && expandedGroupIds.has(nr.node.group_id || defaultGid))
    .map(nr => nr.node.id);
}

async function probeRealAction(btnEl, nodeIds = null) {
  if (btnEl) btnEl.classList.add('is-spinning');
  const isScoped = Array.isArray(nodeIds);
  if (isScoped && nodeIds.length === 0) {
    if (btnEl) btnEl.classList.remove('is-spinning');
    toast('当前没有展开的分组或展开分组内暂无启用节点，请先展开需要测试的分组');
    return;
  }
  toast(isScoped ? `正在检测展开分组内 ${nodeIds.length} 个节点的真实延迟…` : '正在检测全部节点真实延迟…');
  try {
    const payload = isScoped ? { mode: 'real', node_ids: nodeIds } : { mode: 'real' };
    await api('POST', '/api/nodes/probe', payload);
    await refresh();
    if (isHostOffline(status)) {
      toast(status.host_network.message || '当前本机未连接网络，恢复联网后将自动重测');
    } else {
      const list = (status && status.nodes) || [];
      const idSet = isScoped ? new Set(nodeIds) : null;
      const targetList = idSet ? list.filter(x => idSet.has(x.node.id)) : list;
      const okCount = targetList.filter(x => x.health.status === 'healthy').length;
      toast(`真实延迟检测完成：${okCount}/${targetList.length} 个节点在线`);
    }
  } catch (err) {
    toast(err.message);
  } finally {
    if (btnEl) btnEl.classList.remove('is-spinning');
  }
}

document.getElementById('topProbeBtn').addEventListener('click', e => probeRealAction(e.currentTarget, null));
document.getElementById('portsProbeBtn').addEventListener('click', () => probeRealAction(null, null));
document.getElementById('criticalProbeBtn').addEventListener('click', () => probeRealAction(null, null));
document.getElementById('offlineProbeBtn')?.addEventListener('click', () => probeRealAction(null, null));

// 节点页批量四模式测速（默认仅测试当前已展开分组的节点）
document.getElementById('nodesProbeRealBtn').addEventListener('click', () => probeRealAction(null, getExpandedGroupNodeIds()));

document.getElementById('nodesProbeTcpBtn').addEventListener('click', async e => {
  const ids = getExpandedGroupNodeIds();
  if (!ids.length) {
    toast('当前没有展开的分组或展开分组内暂无启用节点，请先展开需要测试的分组');
    return;
  }
  const btn = e.currentTarget;
  btn.disabled = true;
  toast(`正在检测展开分组内 ${ids.length} 个节点的 TCP Ping 延迟…`);
  try {
    await api('POST', '/api/nodes/probe', { mode: 'tcp', node_ids: ids });
    await refresh();
    toast(`展开分组 TCP Ping 检测完成（${ids.length} 个节点）`);
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
  }
});

document.getElementById('nodesProbeSpeedBtn').addEventListener('click', async () => {
  const ids = getExpandedGroupNodeIds();
  if (!ids.length) {
    toast('当前没有展开的分组或展开分组内暂无启用节点，请先展开需要测试的分组');
    return;
  }
  try {
    await api('POST', '/api/nodes/probe', { mode: 'speed', node_ids: ids, async: true });
    toast(`已启动顺序测速：将逐一测试展开分组内 ${ids.length} 个节点的真实下载速度`);
    await refresh();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('nodesProbeAllBtn').addEventListener('click', async () => {
  const ids = getExpandedGroupNodeIds();
  if (!ids.length) {
    toast('当前没有展开的分组或展开分组内暂无启用节点，请先展开需要测试的分组');
    return;
  }
  try {
    await api('POST', '/api/nodes/probe', { mode: 'all', node_ids: ids, async: true });
    toast(`已启动逐一全测：按顺序测试展开分组内 ${ids.length} 个节点（真实延迟 → TCP Ping → 真实速度）`);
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
  const clearFocusBtn = e.target.closest('[data-clear-focus-ep]');
  if (clearFocusBtn) {
    e.stopPropagation();
    focusedEndpointId = '';
    renderPorts();
    return;
  }

  const jumpBtn = e.target.closest('[data-jump-group]');
  if (jumpBtn) {
    e.stopPropagation();
    jumpToGroup(jumpBtn.dataset.jumpGroup);
    return;
  }

  const pickGrpEpBtn = e.target.closest('[data-overview-group-target-ep]');
  if (pickGrpEpBtn) {
    e.stopPropagation();
    overviewGroupTargetEp[pickGrpEpBtn.dataset.overviewGroupTargetEp] = pickGrpEpBtn.dataset.targetEpId;
    renderPorts();
    return;
  }

  const focusEp = e.target.closest('[data-focus-ep]');
  if (focusEp) {
    e.stopPropagation();
    const targetId = focusEp.dataset.focusEp;
    const epCount = (status && status.endpoints || []).length;
    if (focusEp.classList.contains('flow-ep-box') && focusedEndpointId === targetId && epCount > 1) {
      focusedEndpointId = '';
    } else {
      focusedEndpointId = targetId;
    }
    renderPorts();
    return;
  }

  const toggleGrpRow = e.target.closest('[data-toggle-flow-group]');
  if (toggleGrpRow) {
    e.stopPropagation();
    const key = toggleGrpRow.dataset.toggleFlowGroup;
    const wrap = toggleGrpRow.closest('.flow-group-wrap');
    const isExpandedNow = wrap ? wrap.classList.contains('is-expanded') : expandedFlowGroups.has(key);
    if (isExpandedNow) {
      expandedFlowGroups.delete(key);
      collapsedFlowGroups.add(key);
    } else {
      expandedFlowGroups.add(key);
      collapsedFlowGroups.delete(key);
    }
    lastFlowSig = '';
    renderPorts();
    drawFlowLines(true);
    requestAnimationFrame(() => drawFlowLines(true));
    return;
  }

  const overviewFocus = e.target.closest('[data-overview-focus-ep]');
  if (overviewFocus) {
    focusedEndpointId = overviewFocus.dataset.overviewFocusEp;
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
    try {
      await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, ep);
    } catch (err) {
      toast(err.message);
    }
    await refresh();
    return;
  }

  const unbindBtn = e.target.closest('[data-unbind-ep]');
  if (unbindBtn) {
    e.stopPropagation();
    const item = status.endpoints.find(x => x.endpoint.id === unbindBtn.dataset.unbindEp);
    if (!item) return;
    const ep = { ...item.endpoint, node_ids: (item.endpoint.node_ids || []).filter(id => id !== unbindBtn.dataset.unbindNode) };
    try {
      await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, ep);
    } catch (err) {
      toast(err.message);
    }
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
  if (!targetSel) return;
  const item = status.endpoints.find(x => x.endpoint.id === targetSel.dataset.epTargetSelect);
  if (!item) return;
  const val = targetSel.value || '';
  if (!val.startsWith('group:')) return;
  const ep = { ...item.endpoint, group_id: val.slice('group:'.length), node_ids: [] };
  try {
    await api('PUT', `/api/endpoints/${encodeURIComponent(ep.id)}`, ep);
    const gObj = (status.groups || []).find(g => g.id === ep.group_id);
    toast(`端口「${ep.name}」已绑定分组「${gObj ? gObj.name : ep.group_id}」`);
    await refresh();
  } catch (err) {
    toast(err.message);
    await refresh();
  }
});

// 代理端口列表交互（支持多选批量绑定分组/排序/删除 + 长按排序防误触）
function togglePortSelection(epId, forceState = null, shiftKey = false) {
  const orderedIds = Array.from(document.querySelectorAll('#portsList .group-row[data-sort-id]')).map(el => el.dataset.sortId);
  const nextChecked = forceState === null ? !selectedPortIds.has(epId) : !!forceState;
  if (shiftKey && lastSelectedPortId && orderedIds.includes(lastSelectedPortId) && orderedIds.includes(epId)) {
    const a = orderedIds.indexOf(lastSelectedPortId);
    const b = orderedIds.indexOf(epId);
    const [lo, hi] = a < b ? [a, b] : [b, a];
    for (let i = lo; i <= hi; i++) {
      if (nextChecked) selectedPortIds.add(orderedIds[i]);
      else selectedPortIds.delete(orderedIds[i]);
    }
  } else {
    if (nextChecked) selectedPortIds.add(epId);
    else selectedPortIds.delete(epId);
  }
  lastSelectedPortId = epId;
  syncPortsBatchUI();
}

function setPortsSelectMode(enabled) {
  portsSelectMode = !!enabled;
  if (!portsSelectMode) {
    selectedPortIds.clear();
    lastSelectedPortId = '';
  }
  renderPorts();
}

document.getElementById('portsSelectModeBtn').addEventListener('click', () => setPortsSelectMode(!portsSelectMode));
document.getElementById('portsSelectDoneBtn').addEventListener('click', () => setPortsSelectMode(false));

document.getElementById('portsSelectAllChk').addEventListener('change', e => {
  const eps = (status && status.endpoints) || [];
  if (e.target.checked) {
    eps.forEach(item => selectedPortIds.add(item.endpoint.id));
  } else {
    selectedPortIds.clear();
  }
  syncPortsBatchUI();
});

document.getElementById('portsBatchBindBtn').addEventListener('click', async e => {
  const ids = Array.from(selectedPortIds);
  if (!ids.length) return;
  const selEl = document.getElementById('portsBatchGroupSelect');
  const targetGroupId = selEl ? selEl.value : '';
  if (!targetGroupId) {
    toast('请先选择要绑定的分组');
    return;
  }
  const btn = e.currentTarget;
  btn.disabled = true;
  try {
    const res = await api('POST', '/api/endpoints/batch-bind-group', {
      endpoint_ids: ids,
      group_id: targetGroupId
    });
    toast(`已将 ${res.count || ids.length} 个代理端口绑定至分组「${res.group_name || targetGroupId}」`);
    selectedPortIds.clear();
    lastSelectedPortId = '';
    await refresh();
  } catch (err) {
    toast(err.message || '批量绑定分组失败');
  } finally {
    btn.disabled = selectedPortIds.size === 0;
  }
});

document.getElementById('portsBatchDeleteBtn').addEventListener('click', () => {
  const ids = Array.from(selectedPortIds);
  if (!ids.length) return;
  const eps = (status && status.endpoints) || [];
  const names = ids.map(id => {
    const found = eps.find(x => x.endpoint.id === id);
    return found ? `${found.endpoint.name} (:${found.endpoint.port})` : id;
  });
  const preview = names.slice(0, 5).join('、') + (names.length > 5 ? ` 等共 ${names.length} 个` : '');
  openModal(`批量删除 ${ids.length} 个代理端口`, `
    <div class="stack-sm">
      <div class="backup-preview-box is-warn">
        确定要永久删除以下 <b>${ids.length}</b> 个代理端口吗？删除后将立即停止对应本地监听端口并重载内核：<br/>
        <span class="mono">${esc(preview)}</span>
      </div>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="button" class="btn sm danger-outline" id="confirmBatchDelPortsBtn">确认删除 ${ids.length} 个端口</button>
      </div>
    </div>`);
  document.getElementById('confirmBatchDelPortsBtn').addEventListener('click', async ev => {
    const btn = ev.currentTarget;
    btn.disabled = true;
    btn.textContent = '删除中…';
    try {
      await api('POST', '/api/endpoints/batch-delete', { endpoint_ids: ids });
      closeModal();
      selectedPortIds.clear();
      lastSelectedPortId = '';
      if (ids.includes(focusedEndpointId)) focusedEndpointId = '';
      toast(`已批量删除 ${ids.length} 个代理端口`);
      await refresh();
    } catch (err) {
      toast(err.message || '批量删除端口失败');
      btn.disabled = false;
      btn.textContent = `确认删除 ${ids.length} 个端口`;
    }
  });
});

document.getElementById('portsList').addEventListener('click', async e => {
  if (Date.now() < suppressNextClickUntil) return;
  if (e.target.closest('[data-stop-prop]')) return;

  const portChk = e.target.closest('input[data-port-check]');
  if (portChk) {
    e.stopPropagation();
    togglePortSelection(portChk.dataset.portCheck, portChk.checked, e.shiftKey);
    return;
  }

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
    try {
      await api('DELETE', `/api/endpoints/${encodeURIComponent(delBtn.dataset.delEp)}`);
      toast('已删除代理端口');
    } catch (err) {
      toast(err.message);
    }
    await refresh();
    return;
  }

  const focusRow = e.target.closest('[data-focus-ep]');
  if (focusRow) {
    if (portsSelectMode) {
      togglePortSelection(focusRow.dataset.focusEp, null, e.shiftKey);
      return;
    }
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

// 节点批量多选交互
function toggleNodeSelection(nodeId, forceState = null, shiftKey = false) {
  const orderedIds = Array.from(document.querySelectorAll('#nodesList .node-item-row[data-node-id]')).map(el => el.dataset.nodeId);
  const nextChecked = forceState === null ? !selectedNodeIds.has(nodeId) : !!forceState;
  if (shiftKey && lastSelectedNodeId && orderedIds.includes(lastSelectedNodeId) && orderedIds.includes(nodeId)) {
    const a = orderedIds.indexOf(lastSelectedNodeId);
    const b = orderedIds.indexOf(nodeId);
    const [lo, hi] = a < b ? [a, b] : [b, a];
    for (let i = lo; i <= hi; i++) {
      if (nextChecked) selectedNodeIds.add(orderedIds[i]);
      else selectedNodeIds.delete(orderedIds[i]);
    }
  } else {
    if (nextChecked) selectedNodeIds.add(nodeId);
    else selectedNodeIds.delete(nodeId);
  }
  lastSelectedNodeId = nodeId;
  syncNodesBatchUI();
}

function setNodesSelectMode(enabled) {
  nodesSelectMode = !!enabled;
  if (!nodesSelectMode) {
    selectedNodeIds.clear();
    lastSelectedNodeId = '';
  }
  renderNodes();
}

document.getElementById('nodesToggleAllGroupsBtn')?.addEventListener('click', () => {
  const btn = document.getElementById('nodesToggleAllGroupsBtn');
  const groups = (status && Array.isArray(status.groups)) ? status.groups : [];
  if (!btn || !groups.length) return;
  const allExpanded = btn.getAttribute('aria-expanded') === 'true';
  if (allExpanded) {
    groups.forEach(g => collapsedNodeGroups.add(g.id));
  } else {
    groups.forEach(g => collapsedNodeGroups.delete(g.id));
  }
  saveCollapsedNodeGroups();
  document.querySelectorAll('#nodesList .node-group-card[data-group-id]').forEach(card => {
    const gid = card.dataset.groupId;
    const isCollapsed = collapsedNodeGroups.has(gid);
    card.classList.toggle('is-collapsed', isCollapsed);
    const tog = card.querySelector('[data-toggle-group]');
    if (tog) tog.setAttribute('aria-expanded', String(!isCollapsed));
  });
  syncNodesToggleAllBtn();
});

document.getElementById('nodesSelectModeBtn').addEventListener('click', () => setNodesSelectMode(!nodesSelectMode));
document.getElementById('nodesSelectDoneBtn').addEventListener('click', () => setNodesSelectMode(false));

document.getElementById('nodesSelectAllChk').addEventListener('change', e => {
  const list = (status && status.nodes) || [];
  if (e.target.checked) {
    list.forEach(nr => selectedNodeIds.add(nr.node.id));
  } else {
    selectedNodeIds.clear();
  }
  syncNodesBatchUI();
});

document.getElementById('nodesBatchMoveBtn').addEventListener('click', async e => {
  const ids = Array.from(selectedNodeIds);
  if (!ids.length) return;
  const selEl = document.getElementById('nodesBatchGroupSelect');
  const targetGroupId = selEl ? selEl.value : '';
  const btn = e.currentTarget;
  btn.disabled = true;
  try {
    const res = await api('POST', '/api/nodes/batch-move', {
      node_ids: ids,
      group_id: targetGroupId
    });
    if (targetGroupId) {
      toast(`已将 ${res.count || ids.length} 个节点移入分组「${res.group_name || targetGroupId}」`);
    } else {
      toast(`已将 ${res.count || ids.length} 个节点移回「未分组」`);
    }
    selectedNodeIds.clear();
    lastSelectedNodeId = '';
    await refresh();
  } catch (err) {
    toast(err.message || '批量移动节点失败');
  } finally {
    btn.disabled = selectedNodeIds.size === 0;
  }
});

document.getElementById('nodesBatchDeleteBtn').addEventListener('click', () => {
  const ids = Array.from(selectedNodeIds);
  if (!ids.length) return;
  const list = (status && status.nodes) || [];
  const names = ids.map(id => {
    const found = list.find(x => x.node.id === id);
    return found ? found.node.name : id;
  });
  const preview = names.slice(0, 6).join('、') + (names.length > 6 ? ` 等共 ${names.length} 个` : '');
  openModal(`批量删除 ${ids.length} 个节点`, `
    <div class="stack-sm">
      <div class="backup-preview-box is-warn">
        确定要永久删除以下 <b>${ids.length}</b> 个节点吗？端口中对这些节点的手动绑定引用也会一并清理并重载内核：<br/>
        <span class="mono">${esc(preview)}</span>
      </div>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="button" class="btn sm danger-outline" id="confirmBatchDelNodesBtn">确认删除 ${ids.length} 个节点</button>
      </div>
    </div>`);
  document.getElementById('confirmBatchDelNodesBtn').addEventListener('click', async ev => {
    const btn = ev.currentTarget;
    btn.disabled = true;
    btn.textContent = '删除中…';
    try {
      await api('POST', '/api/nodes/batch-delete', { node_ids: ids });
      closeModal();
      selectedNodeIds.clear();
      lastSelectedNodeId = '';
      toast(`已批量删除 ${ids.length} 个节点`);
      await refresh();
    } catch (err) {
      toast(err.message || '批量删除节点失败');
      btn.disabled = false;
      btn.textContent = `确认删除 ${ids.length} 个节点`;
    }
  });
});

let activeSwitchMenuBtn = null;
let activeSwitchMenuNodeId = '';

function closeNodeSwitchMenu({ restoreFocus = false } = {}) {
  const menu = document.getElementById('nodeSwitchMenu');
  const prevBtn = activeSwitchMenuBtn;
  if (menu) {
    menu.classList.add('hidden');
    menu.style.maxHeight = '';
    menu.innerHTML = '';
  }
  if (prevBtn) {
    prevBtn.setAttribute('aria-expanded', 'false');
    activeSwitchMenuBtn = null;
  }
  activeSwitchMenuNodeId = '';
  if (restoreFocus && prevBtn && prevBtn.isConnected) {
    try { prevBtn.focus(); } catch {}
  }
}

function openNodeSwitchMenu(anchorBtn, nodeId) {
  const menu = document.getElementById('nodeSwitchMenu');
  if (!menu || !status) return;
  if (activeSwitchMenuBtn === anchorBtn && !menu.classList.contains('hidden')) {
    closeNodeSwitchMenu({ restoreFocus: true });
    return;
  }
  closeNodeSwitchMenu();
  const eps = status.endpoints || [];
  const nodeById = Object.create(null);
  (status.nodes || []).forEach(nr => { nodeById[nr.node.id] = nr; });
  const targetNr = nodeById[nodeId];
  const switchableEps = eps.filter(e => {
    if (!e.endpoint.enabled) return false;
    const effIds = Array.isArray(e.effective_node_ids) ? e.effective_node_ids : (e.endpoint.node_ids || []);
    return effIds.includes(nodeId) && (e.active_node_id !== nodeId || e.all_down);
  });
  if (!switchableEps.length) return;

  menu.innerHTML = `
    <div class="node-switch-menu-head">切换端口出口至「${esc(targetNr ? targetNr.node.name : nodeId)}」</div>
    ${switchableEps.map(e => {
      const curNr = e.active_node_id ? nodeById[e.active_node_id] : null;
      const curName = curNr ? `当前 ${curNr.node.name}` : '未选节点';
      return `
        <button type="button" class="node-switch-menu-item" role="menuitem" data-menu-switch-ep="${esc(e.endpoint.id)}" data-menu-switch-node="${esc(nodeId)}">
          <div class="node-switch-menu-main">
            <span class="node-switch-menu-title">${esc(e.endpoint.name)}</span>
            <span class="node-switch-menu-sub">${esc(curName)}</span>
          </div>
          <span class="node-switch-menu-port mono">:${e.endpoint.port}</span>
        </button>`;
    }).join('')}`;

  menu.style.maxHeight = '';
  menu.classList.remove('hidden');
  activeSwitchMenuBtn = anchorBtn;
  activeSwitchMenuNodeId = nodeId;
  anchorBtn.setAttribute('aria-expanded', 'true');

  // Position near anchor button with full viewport clamping (including short viewports).
  const rect = anchorBtn.getBoundingClientRect();
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const mw = menu.offsetWidth || 230;
  const naturalH = menu.scrollHeight || menu.offsetHeight || 120;
  const spaceBelow = vh - rect.bottom - 16;
  const spaceAbove = rect.top - 16;
  let left = rect.right - mw;
  if (left < 10) left = Math.max(10, rect.left);
  if (left + mw > vw - 10) left = Math.max(10, vw - mw - 10);

  let top = rect.bottom + 6;
  let maxH = Math.min(320, Math.max(120, vh - 20));
  if (naturalH <= spaceBelow) {
    top = rect.bottom + 6;
    menu.style.transformOrigin = 'top right';
  } else if (naturalH <= spaceAbove) {
    top = rect.top - naturalH - 6;
    menu.style.transformOrigin = 'bottom right';
  } else if (spaceAbove > spaceBelow) {
    maxH = Math.max(100, Math.min(320, spaceAbove));
    top = Math.max(10, rect.top - Math.min(naturalH, maxH) - 6);
    menu.style.transformOrigin = 'bottom right';
  } else {
    maxH = Math.max(100, Math.min(320, spaceBelow));
    top = Math.min(Math.max(10, rect.bottom + 6), Math.max(10, vh - Math.min(naturalH, maxH) - 10));
    menu.style.transformOrigin = 'top right';
  }
  menu.style.maxHeight = `${Math.round(maxH)}px`;
  menu.style.left = `${Math.round(left)}px`;
  menu.style.top = `${Math.round(top)}px`;

  requestAnimationFrame(() => {
    const firstItem = menu.querySelector('.node-switch-menu-item');
    if (firstItem && !menu.classList.contains('hidden')) {
      firstItem.focus();
    }
  });
}

document.getElementById('nodeSwitchMenu')?.addEventListener('click', async e => {
  const item = e.target.closest('button[data-menu-switch-ep]');
  if (!item) return;
  e.stopPropagation();
  const epId = item.dataset.menuSwitchEp;
  const nodeId = item.dataset.menuSwitchNode;
  closeNodeSwitchMenu();
  await switchEndpointNodeFromNodesPage(epId, nodeId, null);
});

document.getElementById('nodeSwitchMenu')?.addEventListener('keydown', e => {
  const menu = e.currentTarget;
  if (!menu || menu.classList.contains('hidden')) return;
  const items = Array.from(menu.querySelectorAll('.node-switch-menu-item'));
  if (!items.length) return;
  const idx = items.indexOf(document.activeElement);
  if (e.key === 'ArrowDown') {
    e.preventDefault();
    items[(idx + 1) % items.length].focus();
  } else if (e.key === 'ArrowUp') {
    e.preventDefault();
    items[(idx <= 0 ? items.length : idx) - 1].focus();
  } else if (e.key === 'Home') {
    e.preventDefault();
    items[0].focus();
  } else if (e.key === 'End') {
    e.preventDefault();
    items[items.length - 1].focus();
  } else if (e.key === 'Tab') {
    closeNodeSwitchMenu({ restoreFocus: true });
  }
});

document.addEventListener('click', e => {
  const menu = document.getElementById('nodeSwitchMenu');
  if (!menu || menu.classList.contains('hidden')) return;
  if (menu.contains(e.target) || (activeSwitchMenuBtn && activeSwitchMenuBtn.contains(e.target))) return;
  closeNodeSwitchMenu();
});
window.addEventListener('resize', () => closeNodeSwitchMenu());
window.addEventListener('scroll', e => {
  const menu = document.getElementById('nodeSwitchMenu');
  if (!menu || menu.classList.contains('hidden')) return;
  if (e.target && e.target !== document && e.target !== window && menu.contains(e.target)) return;
  closeNodeSwitchMenu();
}, { passive: true, capture: true });

async function switchEndpointNodeFromNodesPage(epId, nodeId, triggerEl) {
  if (!epId || !nodeId) return;
  if (triggerEl) triggerEl.disabled = true;
  try {
    await api('POST', `/api/endpoints/${encodeURIComponent(epId)}/select`, { node_id: nodeId });
    await refresh();
    const row = document.querySelector(`#nodesList .node-item-row[data-node-id="${CSS.escape(nodeId)}"]`);
    if (row && !prefersReducedMotion()) {
      row.classList.remove('just-switched');
      void row.offsetWidth;
      row.classList.add('just-switched');
      setTimeout(() => row.classList.remove('just-switched'), 720);
    }
    const epItem = (status && status.endpoints || []).find(x => x.endpoint.id === epId);
    const nr = (status && status.nodes || []).find(x => x.node.id === nodeId);
    const epLabel = epItem ? `「${epItem.endpoint.name}」(:${epItem.endpoint.port})` : epId;
    const nodeLabel = nr ? `「${nr.node.name}」` : nodeId;
    const pinNote = (epItem && epItem.manual_pinned) ? '（已锁定）' : '';
    toast(`端口${epLabel}已切换至${nodeLabel}${pinNote}`);
  } catch (err) {
    toast(err.message || '切换节点失败');
    if (triggerEl) {
      triggerEl.disabled = false;
    }
  }
}

// 节点列表交互（支持国旗点击选国家、分组折叠/编辑/删除、多选勾选、组内直切出口节点、单项/逐项测速与节点管理）
document.getElementById('nodesList').addEventListener('click', async e => {
  if (Date.now() < suppressNextClickUntil) return;

  const switchMenuBtn = e.target.closest('button[data-node-switch-menu]');
  if (switchMenuBtn) {
    e.stopPropagation();
    openNodeSwitchMenu(switchMenuBtn, switchMenuBtn.dataset.nodeSwitchMenu);
    return;
  }

  const switchBtn = e.target.closest('button[data-node-switch-ep]');
  if (switchBtn) {
    e.stopPropagation();
    closeNodeSwitchMenu();
    await switchEndpointNodeFromNodesPage(switchBtn.dataset.nodeSwitchEp, switchBtn.dataset.nodeSwitchNode, switchBtn);
    return;
  }

  const grpChk = e.target.closest('input[data-group-check]');
  if (grpChk) {
    e.stopPropagation();
    const gid = grpChk.dataset.groupCheck;
    const dropKey = gid === '__ungrouped__' ? '' : gid;
    const listEl = document.querySelector(`#nodesList .node-drop-list[data-drop-group="${CSS.escape(dropKey)}"]`);
    const ids = listEl
      ? Array.from(listEl.querySelectorAll('.node-item-row[data-node-id]')).map(el => el.dataset.nodeId)
      : [];
    if (grpChk.checked) {
      ids.forEach(id => selectedNodeIds.add(id));
    } else {
      ids.forEach(id => selectedNodeIds.delete(id));
    }
    syncNodesBatchUI();
    return;
  }

  const nodeChk = e.target.closest('input[data-node-check]');
  if (nodeChk) {
    e.stopPropagation();
    toggleNodeSelection(nodeChk.dataset.nodeCheck, nodeChk.checked, e.shiftKey);
    return;
  }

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
    saveCollapsedNodeGroups();
    syncNodesToggleAllBtn();
    return;
  }

  const stratBtn = e.target.closest('[data-toggle-group-strategy]');
  if (stratBtn) {
    e.stopPropagation();
    const gid = stratBtn.dataset.toggleGroupStrategy;
    const g = (status.groups || []).find(x => x.id === gid);
    if (!g) return;
    const nextStrategy = g.strategy === 'fastest' ? 'order' : 'fastest';
    const nextLabel = nextStrategy === 'fastest' ? '最快节点' : '顺序转移';
    stratBtn.disabled = true;
    try {
      await api('PUT', `/api/groups/${encodeURIComponent(g.id)}`, {
        strategy: nextStrategy
      });
      toast(`分组「${g.name}」已切换为「${nextLabel}」`);
      await refresh();
    } catch (err) {
      toast(err.message);
      stratBtn.disabled = false;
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

  const shareBtn = e.target.closest('[data-share-node]');
  if (shareBtn) {
    e.stopPropagation();
    const nodeId = shareBtn.dataset.shareNode;
    const nr = (status && status.nodes || []).find(x => x.node.id === nodeId);
    const nodeName = nr ? nr.node.name : '节点';
    try {
      const res = await api('GET', `/api/nodes/${encodeURIComponent(nodeId)}/uri`);
      const uri = String((res && res.uri) || '').trim();
      if (!uri || !uri.startsWith('anytls://')) {
        throw new Error('未获取到有效的 anytls:// 分享链接');
      }
      showShareLinkModal(`分享节点 · ${nodeName}`, uri);
    } catch (err) {
      toast(err.message || '获取节点分享信息失败');
    }
    return;
  }
  if (nodesSelectMode) {
    const row = e.target.closest('.node-item-row[data-node-id]');
    if (row && !e.target.closest('button[data-edit-node]')) {
      toggleNodeSelection(row.dataset.nodeId, null, e.shiftKey);
      return;
    }
  }
  const editBtn = e.target.closest('[data-edit-node]');
  if (editBtn) {
    const nr = status.nodes.find(x => x.node.id === editBtn.dataset.editNode);
    if (nr) showNodeModal(nr.node);
  }
});

// 分流设置交互（所有开关与模式按钮均按单字段 PATCH，不提交未保存的规则草稿）
document.getElementById('routeModeSeg').addEventListener('click', async e => {
  const btn = e.target.closest('.seg-btn[data-mode]');
  if (!btn) return;
  const mode = btn.dataset.mode;
  const curFinal = (status && status.routing && status.routing.final_action) || 'proxy';
  const curBl = (status && status.routing && status.routing.blacklist_action) || 'proxy';
  document.querySelectorAll('#routeModeSeg .seg-btn').forEach(b => b.classList.toggle('active', b === btn));
  document.getElementById('routeModeSub').textContent = routingModeSubText(mode, curFinal, curBl);
  document.getElementById('blacklistActionWrap').classList.toggle('hidden', mode !== 'blacklist');
  syncRouteSelectors(mode, curFinal);
  await patchRouting({ mode }, `已切换至「${t('routing.' + mode)}」模式`);
});

document.getElementById('finalActionSeg')?.addEventListener('click', async e => {
  const btn = e.target.closest('.seg-btn[data-final]');
  if (!btn) return;
  const finalAction = btn.dataset.final;
  const curMode = (status && status.routing && status.routing.mode) || 'bypass_cn';
  const curBl = (status && status.routing && status.routing.blacklist_action) || 'proxy';
  document.querySelectorAll('#finalActionSeg .seg-btn[data-final]').forEach(b => {
    const on = b === btn;
    b.classList.toggle('active', on);
    b.setAttribute('aria-checked', on ? 'true' : 'false');
  });
  const finalSub = document.getElementById('finalActionSub');
  if (finalSub) finalSub.textContent = finalActionSubText(finalAction);
  document.getElementById('routeModeSub').textContent = routingModeSubText(curMode, finalAction, curBl);
  syncRouteSelectors(curMode, finalAction);
  await patchRouting({ final_action: finalAction }, finalAction === 'direct' ? '未命中流量兜底已切换为「本地直连」' : '未命中流量兜底已切换为「走代理节点」');
});

document.getElementById('blacklistActionSeg').addEventListener('click', async e => {
  const btn = e.target.closest('.seg-btn[data-bl]');
  if (!btn) return;
  const action = btn.dataset.bl;
  const curMode = (status && status.routing && status.routing.mode) || 'blacklist';
  const curFinal = (status && status.routing && status.routing.final_action) || 'proxy';
  document.getElementById('blacklistActionSel').value = action;
  document.querySelectorAll('#blacklistActionSeg .seg-btn').forEach(b => b.classList.toggle('active', b === btn));
  document.getElementById('routeModeSub').textContent = routingModeSubText(curMode, curFinal, action);
  await patchRouting({ blacklist_action: action });
});

['whitelistArea', 'blacklistArea', 'blockArea'].forEach(id => {
  document.getElementById(id).addEventListener('input', () => {
    if (routingDirtyAreas.size === 0) {
      routingBaseRev = currentConfigRev();
    }
    routingDirty = true;
    routingDirtyAreas.add(id);
    routingEditSeq++;
    updateRuleCounts();
    updateDirtyBadges();
  });
});
document.getElementById('ipv6ModeSeg')?.addEventListener('click', async e => {
  const btn = e.target.closest('.seg-btn[data-ipv6]');
  if (!btn) return;
  const ipv6Mode = btn.dataset.ipv6;
  document.querySelectorAll('#ipv6ModeSeg .seg-btn').forEach(b => b.classList.toggle('active', b === btn));
  await patchRouting({ ipv6_mode: ipv6Mode });
});
document.getElementById('bypassPrivateChk').addEventListener('change', e => {
  patchRouting({ bypass_private: !!e.target.checked });
});
document.getElementById('blockAdsChk')?.addEventListener('change', e => {
  patchRouting({ block_ads: !!e.target.checked });
});
document.getElementById('blockUdp443Chk')?.addEventListener('change', e => {
  patchRouting({ block_udp_443: !!e.target.checked });
});
document.getElementById('saveRoutingBtn').addEventListener('click', saveRoutingRules);

async function saveRoutingRules() {
  const editSeqSnap = routingEditSeq;
  const splitLines = id => document.getElementById(id).value.split('\n').map(s => s.trim()).filter(Boolean);
  const payload = {};
  const dirtyList = routingDirtyAreas.size > 0
    ? Array.from(routingDirtyAreas)
    : ['whitelistArea', 'blacklistArea', 'blockArea'];
  if (dirtyList.includes('whitelistArea')) payload.whitelist = splitLines('whitelistArea');
  if (dirtyList.includes('blacklistArea')) payload.blacklist = splitLines('blacklistArea');
  if (dirtyList.includes('blockArea')) payload.block = splitLines('blockArea');
  const expectedRev = routingBaseRev || currentConfigRev();
  routingInFlight++;
  try {
    const saved = await api('PATCH', '/api/routing', payload, { headers: ifMatchHeaders(expectedRev) });
    if (status && saved && typeof saved === 'object') status.routing = saved;
    if (routingEditSeq === editSeqSnap) {
      routingDirty = false;
      routingDirtyAreas.clear();
      routingBaseRev = 0;
      updateDirtyBadges();
    }
    toast('分流规则已保存');
    await refresh();
  } catch (err) {
    toast(err.message);
    if (err && err.conflict) {
      await refresh({ allowRevReset: true });
    }
  } finally {
    routingInFlight = Math.max(0, routingInFlight - 1);
  }
}

// 内核与规则独立自动更新设置（按单字段 PATCH，不互相覆盖未保存的镜像草稿）
async function patchUpdatesFields(fieldIds, payload, successMsg = t('msg.saved'), useIfMatch = false) {
  const snap = sysDirtySnapshot(fieldIds);
  const expectedRev = useIfMatch ? baseRevForSysFields(fieldIds) : 0;
  beginSysInFlight(fieldIds);
  let released = false;
  const release = () => { if (!released) { released = true; endSysInFlight(fieldIds); } };
  try {
    await api('PATCH', '/api/updates', payload, { headers: ifMatchHeaders(expectedRev) });
    clearSysDirty(fieldIds, snap);
    release();
    toast(successMsg);
    await refresh();
  } catch (err) {
    release();
    toast(err.message);
    await refresh({ allowRevReset: !!(err && err.conflict) });
  } finally {
    release();
  }
}
document.getElementById('coreAutoChk')?.addEventListener('change', e => {
  patchUpdatesFields(['coreAutoChk'], { core_auto_update: !!e.target.checked });
});
document.getElementById('coreIntervalNum')?.addEventListener('change', e => {
  patchUpdatesFields(['coreIntervalNum'], { core_interval_hours: Number(e.target.value) || 24 });
});
document.getElementById('rulesAutoChk')?.addEventListener('change', e => {
  patchUpdatesFields(['rulesAutoChk'], { rules_auto_update: !!e.target.checked });
});
document.getElementById('rulesIntervalNum')?.addEventListener('change', e => {
  patchUpdatesFields(['rulesIntervalNum'], { rules_interval_hours: Number(e.target.value) || 24 });
});
document.getElementById('saveMirrorBtn')?.addEventListener('click', () => {
  patchUpdatesFields(['uMirror'], { github_mirror: document.getElementById('uMirror').value.trim() }, 'GitHub 镜像设置已保存', true);
});

// Typing in manual-save fields marks them dirty so status pushes never overwrite unsaved drafts.
['coreIntervalNum', 'rulesIntervalNum', 'hInterval', 'hTimeout', 'hFailThr', 'hRecThr', 'hProbeUrl', 'aWebhook', 'uMirror', 'dnsStrategy', 'dnsCacheCapNum'].forEach(id => {
  const el = document.getElementById(id);
  if (el) el.addEventListener('input', () => markSysDirty(id));
});
document.getElementById('dnsStrategy')?.addEventListener('change', () => markSysDirty('dnsStrategy'));

// Health auto_recover switch saves immediately via PATCH without clobbering numeric drafts.
document.getElementById('hAutoRecover')?.addEventListener('change', async e => {
  const fieldIds = ['hAutoRecover'];
  beginSysInFlight(fieldIds);
  let released = false;
  const release = () => { if (!released) { released = true; endSysInFlight(fieldIds); } };
  try {
    await api('PATCH', '/api/health-config', { auto_recover: !!e.target.checked });
    release();
    toast(e.target.checked ? '已开启高优先级节点恢复自动切回' : '已关闭高优先级节点自动切回');
    await refresh();
  } catch (err) {
    release();
    toast(err.message);
    await refresh();
  } finally {
    release();
  }
});

// Desktop notification switches save immediately via PATCH so toggling a switch never feels lost.
async function patchAlertField(fieldId, payload, successMsg = t('msg.saved')) {
  beginSysInFlight([fieldId]);
  let released = false;
  const release = () => { if (!released) { released = true; endSysInFlight([fieldId]); } };
  try {
    await api('PATCH', '/api/alerts', payload);
    release();
    toast(successMsg);
    await refresh();
  } catch (err) {
    release();
    toast(err.message);
    await refresh();
  } finally {
    release();
  }
}
document.getElementById('aDesktopChk')?.addEventListener('change', e => {
  patchAlertField('aDesktopChk', { desktop_notify: !!e.target.checked });
});
document.getElementById('aCriticalChk')?.addEventListener('change', e => {
  patchAlertField('aCriticalChk', { critical_popup: !!e.target.checked });
});
NOTIFY_EVENT_FIELDS.forEach(f => {
  const el = document.getElementById(f.id);
  if (el) {
    el.addEventListener('change', () => {
      updateNotifyEventsSummaryBadge();
      patchAlertField(f.id, { notify_events: { [f.key]: !!el.checked } });
    });
  }
});

// Surgical PATCH for DNS fields: never submits unrelated drafts or clobbers custom hosts.
async function patchDNSFields(fieldIds, payload, successMsg = t('msg.saved'), { expectedRev = 0 } = {}) {
  const ids = Array.isArray(fieldIds) ? fieldIds : [];
  const snap = ids.length ? sysDirtySnapshot(ids) : null;
  if (ids.length) beginSysInFlight(ids);
  let released = false;
  const release = () => {
    if (!released) {
      released = true;
      if (ids.length) endSysInFlight(ids);
    }
  };
  try {
    const saved = await api('PATCH', '/api/dns', payload, { headers: ifMatchHeaders(expectedRev) });
    if (status && saved && typeof saved === 'object') status.dns = saved;
    if (ids.length) clearSysDirty(ids, snap);
    release();
    toast(successMsg);
    await refresh();
  } catch (err) {
    release();
    if (err && typeof err === 'object') err._toasted = true;
    toast(err.message);
    await refresh({ allowRevReset: !!(err && err.conflict) });
    throw err;
  } finally {
    release();
  }
}

document.getElementById('saveDnsBtn').addEventListener('click', async () => {
  const payload = {};
  const dirty = SYS_FIELDS_DNS_MANUAL.filter(id => sysDirtyIds.has(id));
  const targetIds = dirty.length ? dirty : SYS_FIELDS_DNS_MANUAL;
  if (targetIds.includes('dnsStrategy')) payload.strategy = document.getElementById('dnsStrategy').value;
  if (targetIds.includes('dnsCacheCapNum')) payload.cache_capacity = Number(document.getElementById('dnsCacheCapNum').value) || 8192;
  try {
    await patchDNSFields(targetIds, payload, 'DNS 高级参数已保存', { expectedRev: baseRevForSysFields(targetIds) });
  } catch {}
});

document.getElementById('dnsSplitModeSeg')?.addEventListener('click', async e => {
  const btn = e.target.closest('.seg-btn[data-dns-split]');
  if (!btn) return;
  const mode = btn.dataset.dnsSplit;
  document.querySelectorAll('#dnsSplitModeSeg .seg-btn[data-dns-split]').forEach(b => {
    const on = b === btn;
    b.classList.toggle('active', on);
    b.setAttribute('aria-checked', on ? 'true' : 'false');
  });
  const sub = document.getElementById('dnsSplitModeSub');
  if (sub) {
    const rtFinal = (status && status.routing && status.routing.final_action) || 'proxy';
    const baseDesc = DNS_SPLIT_MODE_DESC[mode] || DNS_SPLIT_MODE_DESC.direct_proxy;
    sub.textContent = rtFinal === 'direct'
      ? `当前兜底为「本地直连」：已知海外与代理名单走远端 DNS，其余未收录域名直接走直连 DNS（切换回代理兜底后按「${DNS_SPLIT_MODE_LABELS[mode] || mode}」生效）`
      : baseDesc;
  }
  const labels = { direct_proxy: '极速直交', cn_whitelist: '国内 IP 白名单加速', strict: '严防泄露复查' };
  try {
    await patchDNSFields(['dnsSplitModeSeg'], { split_mode: mode }, `已切换至「${labels[mode] || mode}」分流解析模式`);
  } catch {}
});

document.getElementById('dnsLegacySpeedupBtn')?.addEventListener('click', async () => {
  try {
    await patchDNSFields(['dnsResolveIPChk'], { resolve_for_ip_rules: false }, '已关闭前置远端解析，海外流量将直交远端节点解析提速');
  } catch {}
});

[
  { id: 'dnsAutoFailoverChk', key: 'auto_failover' },
  { id: 'dnsOptimisticChk', key: 'optimistic_cache' },
  { id: 'dnsHijackChk', key: 'hijack_dns' },
  { id: 'dnsResolveIPChk', key: 'resolve_for_ip_rules' }
].forEach(item => {
  document.getElementById(item.id)?.addEventListener('change', async e => {
    try {
      await patchDNSFields([item.id], { [item.key]: !!e.target.checked });
    } catch {}
  });
});

let remoteDNSReorderBusy = false;
let directDNSReorderBusy = false;

function sameSetOfStrings(a, b) {
  if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
  const setA = new Set(a);
  if (setA.size !== b.length) return false;
  return b.every(x => setA.has(x));
}

async function saveRemoteDNSOrder(ordered, focusInfo = null, dragMeta = null) {
  const list = Array.isArray(ordered) ? ordered.filter(Boolean) : [];
  if (list.length < 2) return;
  if (remoteDNSReorderBusy) {
    renderDNSProviders();
    return;
  }
  if (dragMeta && Array.isArray(dragMeta.origIds)) {
    const liveList = (status && status.dns && Array.isArray(status.dns.remote_dns_list)) ? status.dns.remote_dns_list : [];
    if (liveList.length && !sameSetOfStrings(dragMeta.origIds, liveList)) {
      toast('远端 DNS 候选列表在拖拽期间已变更，已刷新最新列表');
      renderDNSProviders();
      return;
    }
  }
  const expectedRev = (dragMeta && dragMeta.baseRev > 0) ? dragMeta.baseRev : currentConfigRev();
  remoteDNSReorderBusy = true;
  try {
    const primaryName = guessDNSProviderName(list[0]);
    await patchDNSFields([], {
      remote_dns: list[0],
      remote_dns_list: list
    }, `已更新远端 DNS 顺序，顺位 #1：${primaryName}`, { expectedRev });
    if (focusInfo && focusInfo.addr) {
      const idx = list.indexOf(focusInfo.addr);
      if (idx >= 0) {
        announceDNSReorder(`${guessDNSProviderName(focusInfo.addr)} 已移至远端 DNS 第 ${idx + 1} 位`);
        if (focusInfo.kind === 'handle') {
          const row = Array.from(document.querySelectorAll('#dnsProvidersList .dns-row[data-sort-id]'))
            .find(r => r.dataset.sortId === focusInfo.addr);
          const h = row && row.querySelector('.dns-drag-handle');
          if (h) h.focus();
        } else {
          const preferredDir = (focusInfo.dir === 'up' && idx === 0) ? 'down'
            : ((focusInfo.dir === 'down' && idx === list.length - 1) ? 'up' : focusInfo.dir);
          const targetBtn = Array.from(document.querySelectorAll('#dnsProvidersList [data-dns-move]'))
            .find(b => b.dataset.dnsAddr === focusInfo.addr && b.dataset.dnsMove === preferredDir);
          if (targetBtn) targetBtn.focus();
        }
      }
    } else {
      announceDNSReorder(`已更新远端 DNS 顺序，主选 ${primaryName}`);
    }
  } catch {} finally {
    remoteDNSReorderBusy = false;
  }
}

async function saveDirectDNSOrder(ordered, focusInfo = null, dragMeta = null) {
  const list = Array.isArray(ordered) ? ordered.filter(Boolean) : [];
  if (list.length < 2) return;
  if (directDNSReorderBusy) {
    renderDirectDNSProviders();
    return;
  }
  if (dragMeta && Array.isArray(dragMeta.origIds)) {
    const liveList = (status && status.dns && Array.isArray(status.dns.direct_dns_list)) ? status.dns.direct_dns_list : [];
    if (liveList.length && !sameSetOfStrings(dragMeta.origIds, liveList)) {
      toast('直连 DNS 候选列表在拖拽期间已变更，已刷新最新列表');
      renderDirectDNSProviders();
      return;
    }
  }
  const expectedRev = (dragMeta && dragMeta.baseRev > 0) ? dragMeta.baseRev : currentConfigRev();
  directDNSReorderBusy = true;
  try {
    const primaryName = guessDNSProviderName(list[0]);
    await patchDNSFields([], {
      direct_dns: list[0],
      direct_dns_list: list
    }, `已更新直连 DNS 顺序，顺位 #1：${primaryName}`, { expectedRev });
    if (focusInfo && focusInfo.addr) {
      const idx = list.indexOf(focusInfo.addr);
      if (idx >= 0) {
        announceDNSReorder(`${guessDNSProviderName(focusInfo.addr)} 已移至直连 DNS 第 ${idx + 1} 位`);
        if (focusInfo.kind === 'handle') {
          const row = Array.from(document.querySelectorAll('#dnsDirectList .dns-row[data-sort-id]'))
            .find(r => r.dataset.sortId === focusInfo.addr);
          const h = row && row.querySelector('.dns-drag-handle');
          if (h) h.focus();
        } else {
          const preferredDir = (focusInfo.dir === 'up' && idx === 0) ? 'down'
            : ((focusInfo.dir === 'down' && idx === list.length - 1) ? 'up' : focusInfo.dir);
          const targetBtn = Array.from(document.querySelectorAll('#dnsDirectList [data-direct-dns-move]'))
            .find(b => b.dataset.dnsAddr === focusInfo.addr && b.dataset.directDnsMove === preferredDir);
          if (targetBtn) targetBtn.focus();
        }
      }
    } else {
      announceDNSReorder(`已更新直连 DNS 顺序，主选 ${primaryName}`);
    }
  } catch {} finally {
    directDNSReorderBusy = false;
  }
}

async function sortDNSListByLatency(kind, btn) {
  const isDirect = kind === 'direct';
  const lbl = btn.querySelector('span') || btn;
  const orig = lbl.textContent;
  btn.disabled = true;
  lbl.textContent = '排序中…';
  try {
    const cur = (status && status.dns) || {};
    const currentList = isDirect
      ? ((Array.isArray(cur.direct_dns_list) && cur.direct_dns_list.length) ? [...cur.direct_dns_list] : [cur.direct_dns || 'local'])
      : ((Array.isArray(cur.remote_dns_list) && cur.remote_dns_list.length) ? [...cur.remote_dns_list] : [cur.remote_dns || getDNSPresetCatalog().remote_udp[0].address]);
    if (currentList.length < 2) {
      toast('当前仅有一个候选 DNS，无需排序');
      return;
    }

    let servers = isDirect ? (status && status.direct_dns_status) : (status && status.dns_status);
    let probed = false;
    const staleThresholdMs = 120 * 1000;
    const nowMs = Date.now();
    const byAddrPre = Object.create(null);
    (Array.isArray(servers) ? servers : []).forEach(s => {
      if (s && s.address) byAddrPre[s.address] = s;
    });
    const allFresh = currentList.every(addr => {
      const s = byAddrPre[addr];
      if (!s || (s.status !== 'healthy' && s.status !== 'down') || !s.last_checked_at) return false;
      const ts = Date.parse(s.last_checked_at);
      return Number.isFinite(ts) && (nowMs - ts) <= staleThresholdMs;
    });
    if (!allFresh) {
      lbl.textContent = '测速中…';
      const probePath = isDirect ? '/api/dns/direct/probe' : '/api/dns/probe';
      const res = await api('POST', probePath, {}, { timeoutMs: 55000 });
      servers = (res && Array.isArray(res.servers)) ? res.servers : [];
      probed = true;
    }

    const byAddr = Object.create(null);
    (servers || []).forEach(s => {
      if (s && s.address) byAddr[s.address] = s;
    });
    const healthyCount = currentList.filter(addr => {
      const s = byAddr[addr];
      return s && s.status === 'healthy' && s.latency_ms > 0;
    }).length;
    if (healthyCount === 0) {
      toast(isDirect ? '所有候选直连 DNS 测速失败，无法按延迟排序' : '所有候选远端 DNS 测速失败，无法按延迟排序');
      if (probed) await refresh();
      return;
    }

    const bucketOf = addr => {
      const s = byAddr[addr];
      if (s && s.status === 'healthy' && s.latency_ms > 0) return 0;
      if (s && s.status === 'down') return 2;
      return 1;
    };
    const sorted = currentList
      .map((addr, idx) => ({ addr, idx, bucket: bucketOf(addr), srv: byAddr[addr] }))
      .sort((a, b) => {
        if (a.bucket !== b.bucket) return a.bucket - b.bucket;
        if (a.bucket === 0) {
          const sa = dnsRowEffectiveScore(a.srv);
          const sb = dnsRowEffectiveScore(b.srv);
          if (sa !== sb) return sa - sb;
          if (a.srv.latency_ms !== b.srv.latency_ms) return a.srv.latency_ms - b.srv.latency_ms;
        }
        return a.idx - b.idx;
      })
      .map(x => x.addr);

    const unchanged = sorted.every((addr, i) => addr === currentList[i]);
    if (unchanged) {
      const topSrv = byAddr[sorted[0]];
      const latNote = topSrv && topSrv.status === 'healthy' && topSrv.latency_ms > 0
        ? `（当前顺位 #1：${guessDNSProviderName(sorted[0])} ${topSrv.latency_ms} ms）`
        : '';
      toast(`当前候选列表已按综合延迟从快到慢排序${latNote}`);
      if (probed) await refresh();
      return;
    }
    const topSrv = byAddr[sorted[0]];
    const topLat = topSrv && topSrv.status === 'healthy' && topSrv.latency_ms > 0 ? `（${topSrv.latency_ms} ms）` : '';
    const payload = isDirect
      ? { direct_dns: sorted[0], direct_dns_list: sorted }
      : { remote_dns: sorted[0], remote_dns_list: sorted };
    const scopeText = isDirect ? '直连 DNS' : '远端 DNS';
    await patchDNSFields([], payload, `已按综合延迟排序${scopeText}，顺位 #1：${guessDNSProviderName(sorted[0])}${topLat}`, { expectedRev: currentConfigRev() });
    announceDNSReorder(`已按综合延迟重排${scopeText}，顺位第一为 ${guessDNSProviderName(sorted[0])}`);
  } catch (err) {
    if (err && err.message && !err._toasted) toast(err.message);
  } finally {
    btn.disabled = false;
    lbl.textContent = orig;
  }
}

function wireRadioGroupKeyboard(segId) {
  const seg = document.getElementById(segId);
  if (!seg) return;
  seg.addEventListener('keydown', e => {
    if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(e.key)) return;
    const btns = Array.from(seg.querySelectorAll('[role="radio"]:not(:disabled)'));
    if (btns.length < 2) return;
    const idx = btns.indexOf(document.activeElement);
    if (idx < 0) return;
    e.preventDefault();
    const delta = (e.key === 'ArrowRight' || e.key === 'ArrowDown') ? 1 : -1;
    const next = btns[(idx + delta + btns.length) % btns.length];
    next.focus();
    next.click();
  });
}
wireRadioGroupKeyboard('dnsRemoteStrategySeg');
wireRadioGroupKeyboard('dnsDirectStrategySeg');

function handleDNSListKeydown(e, isDirect) {
  if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
  const target = e.target;
  const onHandle = !!target.closest('.dns-drag-handle');
  const onMoveBtn = !!target.closest('.dns-move-btn');
  if (!onHandle && !onMoveBtn && !e.altKey) return;
  const row = target.closest('.dns-row[data-sort-id]');
  if (!row) return;
  const addr = row.dataset.sortId;
  const dir = e.key === 'ArrowUp' ? 'up' : 'down';
  const cur = (status && status.dns) || {};
  const list = isDirect
    ? ((Array.isArray(cur.direct_dns_list) && cur.direct_dns_list.length) ? [...cur.direct_dns_list] : [cur.direct_dns || 'local'])
    : ((Array.isArray(cur.remote_dns_list) && cur.remote_dns_list.length) ? [...cur.remote_dns_list] : [cur.remote_dns || getDNSPresetCatalog().remote_udp[0].address]);
  const idx = list.indexOf(addr);
  const nextIdx = dir === 'up' ? idx - 1 : idx + 1;
  if (idx < 0 || nextIdx < 0 || nextIdx >= list.length) return;
  e.preventDefault();
  [list[idx], list[nextIdx]] = [list[nextIdx], list[idx]];
  const focusInfo = { addr, dir, kind: onHandle ? 'handle' : 'move' };
  if (isDirect) {
    saveDirectDNSOrder(list, focusInfo);
  } else {
    saveRemoteDNSOrder(list, focusInfo);
  }
}
document.getElementById('dnsProvidersList')?.addEventListener('keydown', e => handleDNSListKeydown(e, false));
document.getElementById('dnsDirectList')?.addEventListener('keydown', e => handleDNSListKeydown(e, true));

let dnsStrategyBusy = false;

document.getElementById('dnsRemoteStrategySeg')?.addEventListener('click', async e => {
  const btn = e.target.closest('[data-dns-strategy]');
  if (!btn || btn.disabled || dnsStrategyBusy) return;
  const mode = btn.dataset.dnsStrategy === 'fastest' ? 'fastest' : 'order';
  const curMode = (status && status.dns && status.dns.remote_strategy === 'fastest') ? 'fastest' : 'order';
  if (mode === curMode) return;
  dnsStrategyBusy = true;
  const seg = document.getElementById('dnsRemoteStrategySeg');
  seg?.querySelectorAll('button').forEach(b => { b.disabled = true; });
  syncDNSStrategySeg('dnsRemoteStrategySeg', 'dnsStrategy', mode);
  const label = mode === 'fastest' ? '自动选优最快（后台定期择优）' : '顺序优先（按列表顺位与故障兜底）';
  try {
    await patchDNSFields([], { remote_strategy: mode }, `远端 DNS 策略已切换为「${label}」`, { expectedRev: currentConfigRev() });
  } catch {} finally {
    dnsStrategyBusy = false;
    seg?.querySelectorAll('button').forEach(b => { b.disabled = false; });
  }
});

document.getElementById('dnsDirectStrategySeg')?.addEventListener('click', async e => {
  const btn = e.target.closest('[data-direct-dns-strategy]');
  if (!btn || btn.disabled || dnsStrategyBusy) return;
  const mode = btn.dataset.directDnsStrategy === 'fastest' ? 'fastest' : 'order';
  const curMode = (status && status.dns && status.dns.direct_strategy === 'fastest') ? 'fastest' : 'order';
  if (mode === curMode) return;
  dnsStrategyBusy = true;
  const seg = document.getElementById('dnsDirectStrategySeg');
  seg?.querySelectorAll('button').forEach(b => { b.disabled = true; });
  syncDNSStrategySeg('dnsDirectStrategySeg', 'directDnsStrategy', mode);
  const label = mode === 'fastest' ? '自动选优最快（后台定期择优）' : '顺序优先（按列表顺位与故障兜底）';
  try {
    await patchDNSFields([], { direct_strategy: mode }, `直连 DNS 策略已切换为「${label}」`, { expectedRev: currentConfigRev() });
  } catch {} finally {
    dnsStrategyBusy = false;
    seg?.querySelectorAll('button').forEach(b => { b.disabled = false; });
  }
});

document.getElementById('sortDnsByLatBtn')?.addEventListener('click', e => {
  sortDNSListByLatency('remote', e.currentTarget);
});

document.getElementById('sortDirectDnsByLatBtn')?.addEventListener('click', e => {
  sortDNSListByLatency('direct', e.currentTarget);
});

document.getElementById('dnsProvidersList').addEventListener('click', async e => {
  const moveBtn = e.target.closest('[data-dns-move]');
  if (moveBtn) {
    const dir = moveBtn.dataset.dnsMove;
    const addr = moveBtn.dataset.dnsAddr;
    const cur = (status && status.dns) || {};
    const list = (Array.isArray(cur.remote_dns_list) && cur.remote_dns_list.length)
      ? [...cur.remote_dns_list]
      : [cur.remote_dns || getDNSPresetCatalog().remote_udp[0].address];
    const idx = list.indexOf(addr);
    const nextIdx = dir === 'up' ? idx - 1 : idx + 1;
    if (idx < 0 || nextIdx < 0 || nextIdx >= list.length) return;
    [list[idx], list[nextIdx]] = [list[nextIdx], list[idx]];
    await saveRemoteDNSOrder(list, { addr, dir });
    return;
  }
  const selBtn = e.target.closest('[data-dns-select]');
  if (selBtn) {
    const addr = selBtn.dataset.dnsSelect;
    try {
      await patchDNSFields([], { remote_dns: addr }, `已切换主远端 DNS 至 ${guessDNSProviderName(addr)}`, { expectedRev: currentConfigRev() });
    } catch {}
    return;
  }
  const rmBtn = e.target.closest('[data-dns-remove]');
  if (rmBtn) {
    const addr = rmBtn.dataset.dnsRemove;
    const cur = (status && status.dns) || {};
    const list = (cur.remote_dns_list || [cur.remote_dns]).filter(x => x && x !== addr);
    if (!list.length) {
      toast('至少保留一个远端 DNS 候选地址');
      return;
    }
    const payload = { remote_dns_list: list };
    if (cur.remote_dns === addr) payload.remote_dns = list[0];
    try {
      await patchDNSFields([], payload, `已移除候选 DNS：${guessDNSProviderName(addr)}`, { expectedRev: currentConfigRev() });
    } catch {}
  }
});

async function addDNSCandidate() {
  const input = document.getElementById('dnsAddInput');
  const raw = input.value.trim();
  if (!raw) return;
  const cur = (status && status.dns) || {};
  const list = Array.isArray(cur.remote_dns_list) && cur.remote_dns_list.length
    ? [...cur.remote_dns_list]
    : [cur.remote_dns || getDNSPresetCatalog().remote_udp[0].address];
  if (!list.includes(raw)) {
    list.push(raw);
  }
  try {
    await patchDNSFields([], { remote_dns_list: list }, `已添加候选远端 DNS：${guessDNSProviderName(raw)}`, { expectedRev: currentConfigRev() });
    if (input.value.trim() === raw) input.value = '';
  } catch {}
}

document.getElementById('dnsAddBtn').addEventListener('click', addDNSCandidate);
document.getElementById('dnsAddInput').addEventListener('keydown', e => {
  if (e.isComposing || e.keyCode === 229) return;
  if (e.key === 'Enter') {
    e.preventDefault();
    addDNSCandidate();
  }
});

document.getElementById('dnsPresetSelect')?.addEventListener('change', async e => {
  const sel = e.currentTarget;
  const val = sel.value;
  sel.value = '';
  if (!val) return;
  const cat = getDNSPresetCatalog();
  if (val === 'udp') {
    const addrs = cat.remote_udp.map(p => p.address);
    try {
      await patchDNSFields([], {
        remote_dns: addrs[0],
        remote_dns_list: addrs
      }, '已切换为 5 家极速代理直通 UDP 预设（含 OpenDNS）', { expectedRev: currentConfigRev() });
    } catch {}
  } else if (val === 'doh') {
    const addrs = cat.remote_doh.map(p => p.address);
    try {
      await patchDNSFields([], {
        remote_dns: addrs[0],
        remote_dns_list: addrs
      }, '已切换为 5 家纯 IP 加密 DoH 预设（含 OpenDNS）', { expectedRev: currentConfigRev() });
    } catch {}
  }
});

// 直连 DNS 候选池交互（拖拽/按钮排序、主用切换、移除、添加、预设、本机直连测速与优选最快）
document.getElementById('dnsDirectList')?.addEventListener('click', async e => {
  const moveBtn = e.target.closest('[data-direct-dns-move]');
  if (moveBtn) {
    const dir = moveBtn.dataset.directDnsMove;
    const addr = moveBtn.dataset.dnsAddr;
    const cur = (status && status.dns) || {};
    const list = (Array.isArray(cur.direct_dns_list) && cur.direct_dns_list.length)
      ? [...cur.direct_dns_list]
      : [cur.direct_dns || 'local'];
    const idx = list.indexOf(addr);
    const nextIdx = dir === 'up' ? idx - 1 : idx + 1;
    if (idx < 0 || nextIdx < 0 || nextIdx >= list.length) return;
    [list[idx], list[nextIdx]] = [list[nextIdx], list[idx]];
    await saveDirectDNSOrder(list, { addr, dir });
    return;
  }
  const selBtn = e.target.closest('[data-direct-dns-select]');
  if (selBtn) {
    const addr = selBtn.dataset.directDnsSelect;
    try {
      await patchDNSFields([], { direct_dns: addr }, `已切换主用直连 DNS 至 ${guessDNSProviderName(addr)}`, { expectedRev: currentConfigRev() });
    } catch {}
    return;
  }
  const rmBtn = e.target.closest('[data-direct-dns-remove]');
  if (rmBtn) {
    const addr = rmBtn.dataset.directDnsRemove;
    const cur = (status && status.dns) || {};
    const list = (cur.direct_dns_list || [cur.direct_dns || 'local']).filter(x => x && x !== addr);
    if (!list.length) {
      toast('至少保留一个直连 DNS 候选地址');
      return;
    }
    const payload = { direct_dns_list: list };
    if (cur.direct_dns === addr) payload.direct_dns = list[0];
    try {
      await patchDNSFields([], payload, `已移除候选直连 DNS：${guessDNSProviderName(addr)}`, { expectedRev: currentConfigRev() });
    } catch {}
  }
});

async function addDirectDNSCandidate() {
  const input = document.getElementById('dnsDirectAddInput');
  if (!input) return;
  const raw = input.value.trim();
  if (!raw) return;
  const cur = (status && status.dns) || {};
  const list = Array.isArray(cur.direct_dns_list) && cur.direct_dns_list.length
    ? [...cur.direct_dns_list]
    : [cur.direct_dns || 'local'];
  if (!list.includes(raw)) {
    list.push(raw);
  }
  try {
    await patchDNSFields([], { direct_dns_list: list }, `已添加候选直连 DNS：${guessDNSProviderName(raw)}`, { expectedRev: currentConfigRev() });
    if (input.value.trim() === raw) input.value = '';
  } catch {}
}

document.getElementById('dnsDirectAddBtn')?.addEventListener('click', addDirectDNSCandidate);
document.getElementById('dnsDirectAddInput')?.addEventListener('keydown', e => {
  if (e.isComposing || e.keyCode === 229) return;
  if (e.key === 'Enter') {
    e.preventDefault();
    addDirectDNSCandidate();
  }
});

document.getElementById('dnsDirectPresetSelect')?.addEventListener('change', async e => {
  const sel = e.currentTarget;
  const val = sel.value;
  sel.value = '';
  if (!val) return;
  const cat = getDNSPresetCatalog();
  if (val === 'doh') {
    const addrs = cat.direct_doh.map(p => p.address);
    try {
      await patchDNSFields([], {
        direct_dns: addrs[0],
        direct_dns_list: addrs
      }, '已切换直连 DNS 为防劫持 DoH 预设（阿里 / 腾讯 / 系统默认）', { expectedRev: currentConfigRev() });
    } catch {}
  } else if (val === 'udp') {
    const addrs = cat.direct_udp.map(p => p.address);
    try {
      await patchDNSFields([], {
        direct_dns: addrs[0],
        direct_dns_list: addrs
      }, '已切换直连 DNS 为极速 UDP 预设（阿里 / 腾讯 / 系统默认）', { expectedRev: currentConfigRev() });
    } catch {}
  }
});

document.getElementById('probeDirectDnsBtn')?.addEventListener('click', async e => {
  const btn = e.currentTarget;
  const lbl = btn.querySelector('span') || btn;
  btn.disabled = true;
  const orig = lbl.textContent;
  lbl.textContent = '测速中…';
  try {
    const res = await api('POST', '/api/dns/direct/probe', {}, { timeoutMs: 55000 });
    const healthy = (res.servers || []).filter(s => s.status === 'healthy' && s.latency_ms > 0).sort((a, b) => dnsRowEffectiveScore(a) - dnsRowEffectiveScore(b));
    if (healthy.length) {
      toast(`直连 DNS 测速完成：最快 ${healthy[0].provider}（${healthy[0].latency_ms} ms），${healthy.length}/${(res.servers || []).length} 家可用`);
    } else {
      toast('所有候选直连 DNS 探测均失败，请检查本机网络');
    }
    await refresh();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    lbl.textContent = orig;
  }
});

document.getElementById('fastestDirectDnsBtn')?.addEventListener('click', async e => {
  const btn = e.currentTarget;
  const lbl = btn.querySelector('span') || btn;
  btn.disabled = true;
  const orig = lbl.textContent;
  lbl.textContent = '优选中…';
  try {
    const res = await api('POST', '/api/dns/direct/select-fastest', {}, { timeoutMs: 55000, headers: ifMatchHeaders(currentConfigRev()) });
    const vendor = guessDNSProviderName(res.active);
    const msg = res.changed
      ? `已自动切换至最快直连 DNS：${vendor}（${res.latency_ms} ms）`
      : (res.kept_current
          ? `当前直连 DNS（${vendor}，${res.latency_ms} ms）与最快候选差距小于 10 ms，已保持当前不重载`
          : `当前已是解析最快的直连 DNS：${vendor}（${res.latency_ms} ms）`);
    toast(msg);
    await refresh();
  } catch (err) {
    toast(err.message);
    if (err && err.conflict) await refresh({ allowRevReset: true });
  } finally {
    btn.disabled = false;
    lbl.textContent = orig;
  }
});

// DNS 缓存管理：免重启清空 + 实时手动查询
document.getElementById('flushDnsCacheBtn')?.addEventListener('click', async e => {
  const btn = e.currentTarget;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '清空中…';
  try {
    await api('POST', '/api/dns/cache/flush', {});
    toast('已清空内核 DNS 缓存（免重启立即生效）');
    await refresh();
  } catch (err) {
    toast(err.message || '清空 DNS 缓存失败');
  } finally {
    btn.disabled = false;
    btn.textContent = orig;
  }
});

document.getElementById('dnsQueryForm')?.addEventListener('submit', async e => {
  e.preventDefault();
  const domainInp = document.getElementById('dnsQueryDomain');
  const typeSel = document.getElementById('dnsQueryType');
  const btn = document.getElementById('dnsQueryBtn');
  const statusEl = document.getElementById('dnsQueryStatus');
  const domain = (domainInp?.value || '').trim();
  const qtype = (typeSel?.value || 'A').trim();
  if (!domain) {
    toast('请输入需要解析的域名');
    domainInp?.focus();
    return;
  }
  if (btn) {
    btn.disabled = true;
    btn.textContent = '解析中…';
  }
  if (statusEl) statusEl.textContent = `正在通过当前运行内核查询 ${domain} (${qtype})…`;
  try {
    const rec = await api('POST', '/api/dns/query', { domain, type: qtype });
    const ans = Array.isArray(rec.answers) ? rec.answers : [];
    if (rec.error) {
      if (statusEl) statusEl.textContent = `解析失败：${rec.error}`;
      toast(`解析 ${domain} 失败：${rec.error}`);
    } else if (ans.length) {
      const vals = ans.map(a => a.data).join(', ');
      if (statusEl) statusEl.textContent = `解析成功（${rec.latency_ms} ms）：${vals}`;
      toast(`${domain} (${qtype}) → ${ans[0].data}（${rec.latency_ms} ms）`);
    } else {
      if (statusEl) statusEl.textContent = `无记录（状态码 ${rec.status ?? 0}，${rec.latency_ms} ms）`;
    }
    await refresh();
  } catch (err) {
    if (statusEl) statusEl.textContent = `解析请求失败：${err.message || err}`;
    toast(err.message || '手动 DNS 解析失败');
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.textContent = '立即解析';
    }
  }
});

// 手动解析（自定义 Hosts）管理
function getCurrentHostsCopy() {
  const list = (status && status.dns && Array.isArray(status.dns.hosts)) ? status.dns.hosts : [];
  return list.map(h => ({
    domain: String(h.domain || '').trim().toLowerCase(),
    addresses: Array.isArray(h.addresses) ? [...h.addresses] : [],
    enabled: !!h.enabled,
    comment: String(h.comment || '').trim()
  }));
}

document.getElementById('dnsHostAddForm')?.addEventListener('submit', async e => {
  e.preventDefault();
  const domEl = document.getElementById('dnsHostDomainInput');
  const ipsEl = document.getElementById('dnsHostIpsInput');
  const cmtEl = document.getElementById('dnsHostCommentInput');
  const domain = (domEl?.value || '').trim().toLowerCase().replace(/\.$/, '');
  const ips = (ipsEl?.value || '').split(/[\s,;]+/).map(s => s.trim()).filter(Boolean);
  const comment = (cmtEl?.value || '').trim();
  if (!domain) {
    toast('请输入精确域名');
    domEl?.focus();
    return;
  }
  if (!ips.length) {
    toast('请输入至少一个目标 IPv4 / IPv6 地址');
    ipsEl?.focus();
    return;
  }
  const baseRev = currentConfigRev();
  const hosts = getCurrentHostsCopy();
  const idx = hosts.findIndex(h => h.domain === domain);
  const keepEnabled = idx >= 0 ? hosts[idx].enabled : true;
  const entry = { domain, addresses: ips, enabled: keepEnabled, comment };
  if (idx >= 0) hosts[idx] = entry;
  else hosts.push(entry);
  try {
    await patchDNSFields([], { hosts }, idx >= 0 ? `已更新自定义 Hosts：${domain}` : `已添加自定义 Hosts：${domain}`, { expectedRev: baseRev });
    if (domEl) domEl.value = '';
    if (ipsEl) ipsEl.value = '';
    if (cmtEl) cmtEl.value = '';
  } catch {}
});

document.getElementById('dnsHostsList')?.addEventListener('change', async e => {
  const chk = e.target.closest('input[data-host-toggle]');
  if (!chk) return;
  const baseRev = currentConfigRev();
  const domain = chk.dataset.hostToggle.toLowerCase();
  const hosts = getCurrentHostsCopy();
  const target = hosts.find(h => h.domain === domain);
  if (!target) return;
  target.enabled = !!chk.checked;
  try {
    await patchDNSFields([], { hosts }, target.enabled ? `已启用 Hosts：${domain}` : `已停用 Hosts：${domain}`, { expectedRev: baseRev });
  } catch {}
});

document.getElementById('dnsHostsList')?.addEventListener('click', async e => {
  const editBtn = e.target.closest('[data-host-edit]');
  if (editBtn) {
    const domain = editBtn.dataset.hostEdit.toLowerCase();
    const target = getCurrentHostsCopy().find(h => h.domain === domain);
    if (!target) return;
    const domEl = document.getElementById('dnsHostDomainInput');
    const ipsEl = document.getElementById('dnsHostIpsInput');
    const cmtEl = document.getElementById('dnsHostCommentInput');
    if (domEl) domEl.value = target.domain;
    if (ipsEl) ipsEl.value = (target.addresses || []).join(', ');
    if (cmtEl) cmtEl.value = target.comment || '';
    ipsEl?.focus();
    return;
  }
  const delBtn = e.target.closest('[data-host-del]');
  if (delBtn) {
    const baseRev = currentConfigRev();
    const domain = delBtn.dataset.hostDel.toLowerCase();
    const hosts = getCurrentHostsCopy().filter(h => h.domain !== domain);
    try {
      await patchDNSFields([], { hosts }, `已删除自定义 Hosts：${domain}`, { expectedRev: baseRev });
    } catch {}
  }
});

document.getElementById('dnsHostsBulkBtn')?.addEventListener('click', () => {
  openModal('批量导入标准 Hosts', `
    <form id="dnsHostsBulkForm" class="stack-sm">
      <div class="small muted">支持标准 <code class="mono">/etc/hosts</code> 格式（每行 <code class="mono">IP 域名1 域名2 # 备注</code>）；支持单域名映射多个 IPv4 / IPv6。</div>
      <div class="backup-mode-grid" id="hostsImportModeGrid">
        <label class="backup-mode-card is-selected">
          <input type="radio" name="hosts_mode" value="merge" checked />
          <div>
            <div class="backup-mode-title">合并更新（推荐）</div>
            <div class="backup-mode-sub">保留现有条目，同名域名更新为新 IP</div>
          </div>
        </label>
        <label class="backup-mode-card">
          <input type="radio" name="hosts_mode" value="replace" />
          <div>
            <div class="backup-mode-title">覆盖替换</div>
            <div class="backup-mode-sub">用下方解析出的 Hosts 替换全部现有条目</div>
          </div>
        </label>
      </div>
      <label class="field">
        <span>Hosts 文本</span>
        <textarea id="dnsHostsBulkText" class="code-area mono" rows="7" autocorrect="off" autocapitalize="none" spellcheck="false" placeholder="10.0.0.8 api.internal.example # 测试环境&#10;2001:db8::8 api.internal.example"></textarea>
      </label>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="submit" class="btn sm primary" id="dnsHostsBulkSubmitBtn">解析并保存</button>
      </div>
    </form>`);
  const modeGrid = document.getElementById('hostsImportModeGrid');
  modeGrid?.addEventListener('change', () => {
    modeGrid.querySelectorAll('.backup-mode-card').forEach(card => {
      const rad = card.querySelector('input[type="radio"]');
      card.classList.toggle('is-selected', !!(rad && rad.checked));
    });
  });
  document.getElementById('dnsHostsBulkForm')?.addEventListener('submit', async e => {
    e.preventDefault();
    const myModalSeq = modalSessionSeq;
    const baseRev = currentConfigRev();
    const raw = (document.getElementById('dnsHostsBulkText')?.value || '').trim();
    if (!raw) {
      toast('请先输入 Hosts 文本');
      return;
    }
    const mode = document.querySelector('#dnsHostsBulkForm input[name="hosts_mode"]:checked')?.value || 'merge';
    const btn = document.getElementById('dnsHostsBulkSubmitBtn');
    if (btn) {
      btn.disabled = true;
      btn.textContent = '解析中…';
    }
    try {
      const parsed = await api('POST', '/api/dns/hosts/parse', { text: raw });
      if (modalSessionSeq !== myModalSeq) return; // Modal was closed/canceled while parsing.
      const incoming = Array.isArray(parsed.hosts) ? parsed.hosts : [];
      if (!incoming.length) {
        toast('未解析到有效的 Hosts 条目');
        return;
      }
      let nextHosts;
      if (mode === 'replace') {
        nextHosts = incoming;
      } else {
        nextHosts = getCurrentHostsCopy();
        const byDom = new Map(nextHosts.map((h, i) => [h.domain, i]));
        incoming.forEach(item => {
          const dom = String(item.domain || '').toLowerCase();
          if (byDom.has(dom)) {
            nextHosts[byDom.get(dom)] = item;
          } else {
            byDom.set(dom, nextHosts.length);
            nextHosts.push(item);
          }
        });
      }
      await patchDNSFields([], { hosts: nextHosts }, `已导入 ${incoming.length} 条自定义 Hosts`, { expectedRev: baseRev });
      if (modalSessionSeq === myModalSeq) closeModal();
    } catch (err) {
      if (modalSessionSeq === myModalSeq) toast(err.message || '解析 Hosts 失败');
    } finally {
      if (btn && modalSessionSeq === myModalSeq) {
        btn.disabled = false;
        btn.textContent = '解析并保存';
      }
    }
  });
});

document.getElementById('probeDnsBtn').addEventListener('click', async e => {
  const btn = e.currentTarget;
  const lbl = btn.querySelector('span') || btn;
  btn.disabled = true;
  const orig = lbl.textContent;
  lbl.textContent = '测速中…';
  try {
    const res = await api('POST', '/api/dns/probe', {}, { timeoutMs: 55000 });
    const healthy = (res.servers || []).filter(s => s.status === 'healthy' && s.latency_ms > 0).sort((a, b) => dnsRowEffectiveScore(a) - dnsRowEffectiveScore(b));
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
    lbl.textContent = orig;
  }
});

document.getElementById('fastestDnsBtn').addEventListener('click', async e => {
  const btn = e.currentTarget;
  const lbl = btn.querySelector('span') || btn;
  btn.disabled = true;
  const orig = lbl.textContent;
  lbl.textContent = '优选中…';
  try {
    const res = await api('POST', '/api/dns/select-fastest', {}, { timeoutMs: 55000, headers: ifMatchHeaders(currentConfigRev()) });
    const vendor = guessDNSProviderName(res.active);
    const msg = res.changed
      ? `已自动切换至最快远端 DNS：${vendor}（${res.latency_ms} ms）`
      : (res.kept_current
          ? `当前 DNS（${vendor}，${res.latency_ms} ms）与最快候选差距小于 10 ms，已保持当前不重载`
          : `当前已是解析最快的远端 DNS：${vendor}（${res.latency_ms} ms）`);
    toast(msg);
    await refresh();
  } catch (err) {
    toast(err.message);
    if (err && err.conflict) await refresh({ allowRevReset: true });
  } finally {
    btn.disabled = false;
    lbl.textContent = orig;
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
  const btn = e.currentTarget;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = isDesktopClient() ? '等待系统授权…' : '配置中…';
  let ok = false;
  try {
    await api('POST', '/api/daemon/install', { mode: 'serve', system: true });
    ok = true;
    toast('已开启系统级开机后台自启（重启无需登录即运行）');
    await refreshDaemonStatus();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    if (!ok) btn.textContent = orig;
  }
});

document.getElementById('daemonInstallAppBtn').addEventListener('click', async e => {
  const btn = e.currentTarget;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '配置中…';
  let ok = false;
  try {
    await api('POST', '/api/daemon/install', { mode: 'app', system: false });
    ok = true;
    toast('已开启登录后托盘自动启动（自动附着后台服务，不重复启动）');
    await refreshDaemonStatus();
  } catch (err) {
    toast(err.message);
  } finally {
    btn.disabled = false;
    if (!ok) btn.textContent = orig;
  }
});

document.getElementById('daemonUninstallBtn').addEventListener('click', async e => {
  const btn = e.currentTarget;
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

const winMigSvcBtnEl = document.getElementById('winMigrateSvcBtn');
if (winMigSvcBtnEl) {
  winMigSvcBtnEl.addEventListener('click', () => {
    openModal('升级为 Windows 系统服务', `
      <div class="stack-sm">
        <div class="row-sub">此向导会将个人版配置与规则集安全迁移至受管理员保护的 <code class="mono">%ProgramData%\\HS-PRX</code>，并注册 Windows 系统服务（开机免登录自动运行）。</div>
        <div class="row-sub">迁移过程中不会复制桌面密钥或运行锁；完成后重启桌面客户端将自动通过受信任命名管道附着到系统服务。</div>
        <label class="field" style="display:flex;align-items:flex-start;gap:8px;cursor:pointer;margin-top:6px;">
          <input type="checkbox" id="winMigEnableTUNChk" style="width:auto;margin-top:3px;" />
          <span><strong>启用 LocalSystem 权限以支持 Wintun TUN 虚拟网卡模式</strong><br/><span class="small muted">不勾选则使用最小权限虚拟服务账号 <code class="mono">NT SERVICE\\HS-PRX</code>（推荐仅做代理网关时使用）</span></span>
        </label>
        <div class="row-actions" style="justify-content:flex-end;margin-top:12px;">
          <button type="button" class="btn sm" id="winMigCancelBtn">取消</button>
          <button type="button" class="btn sm primary" id="winMigConfirmBtn">确认迁移</button>
        </div>
      </div>
    `);
    const cancelBtn = document.getElementById('winMigCancelBtn');
    const confirmBtn = document.getElementById('winMigConfirmBtn');
    if (cancelBtn) cancelBtn.addEventListener('click', closeModal);
    if (confirmBtn) {
      confirmBtn.addEventListener('click', async () => {
        const enableTUN = !!document.getElementById('winMigEnableTUNChk')?.checked;
        confirmBtn.disabled = true;
        confirmBtn.textContent = '迁移并等待 UAC 授权…';
        try {
          const data = await api('POST', '/api/daemon/migrate-to-service', { enable_tun: enableTUN });
          closeModal();
          toast(data.message || '已成功迁移并启动 Windows 系统服务', 6000);
          await refreshDaemonStatus();
        } catch (err) {
          toast(err.message || '迁移 Windows 系统服务失败', 7000);
          confirmBtn.disabled = false;
          confirmBtn.textContent = '确认迁移';
        }
      });
    }
  });
}

// 配置与节点导入 / 导出（跨设备一键迁移）
function inspectBackupPreview(scope, rawText) {
  const trimmed = String(rawText || '').trim();
  if (!trimmed) {
    return { cls: '', msg: '请选择备份文件，或在下方直接粘贴配置 JSON / anytls:// 节点链接' };
  }
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      const obj = JSON.parse(trimmed);
      if (obj && obj.format === 'hs-prx-backup') {
        if (obj.scope === 'all' && obj.config) {
          const c = obj.config;
          const gCnt = (c.groups || []).length;
          const nCnt = (c.nodes || []).length;
          const eCnt = (c.endpoints || []).length;
          const ver = obj.app_version ? `（v${obj.app_version}）` : '';
          if (scope === 'nodes') {
            return { cls: 'is-ok', msg: `已识别 HS-PRX 完整配置备份${ver}：将仅提取其中 ${gCnt} 个分组与 ${nCnt} 个节点` };
          }
          return { cls: 'is-ok', msg: `已识别 HS-PRX 完整配置备份${ver}：${gCnt} 个分组 · ${nCnt} 个节点 · ${eCnt} 个监听端口` };
        }
        if (obj.scope === 'nodes' || Array.isArray(obj.nodes)) {
          const gCnt = (obj.groups || []).length;
          const nCnt = (obj.nodes || []).length;
          if (scope === 'all') {
            return { cls: 'is-warn', msg: `该文件仅包含节点信息（${gCnt} 个分组、${nCnt} 个节点），请改用右侧「导入节点」入口` };
          }
          return { cls: 'is-ok', msg: `已识别 HS-PRX 节点备份：${gCnt} 个分组 · ${nCnt} 个节点` };
        }
      }
      if (Array.isArray(obj)) {
        if (scope === 'all') {
          return { cls: 'is-warn', msg: `检测到节点数组（${obj.length} 项），并非完整配置文件，请改用「导入节点」` };
        }
        return { cls: 'is-ok', msg: `已识别节点 JSON 列表：共 ${obj.length} 个节点` };
      }
      if (obj && (Array.isArray(obj.nodes) || Array.isArray(obj.endpoints) || obj.routing || obj.dns)) {
        const gCnt = (obj.groups || []).length;
        const nCnt = (obj.nodes || []).length;
        const eCnt = (obj.endpoints || []).length;
        if (scope === 'nodes') {
          return { cls: 'is-ok', msg: `已识别 HS-PRX config.json：将提取其中 ${gCnt} 个分组与 ${nCnt} 个节点` };
        }
        return { cls: 'is-ok', msg: `已识别 HS-PRX 原始 config.json：${gCnt} 个分组 · ${nCnt} 个节点 · ${eCnt} 个监听端口` };
      }
      return { cls: 'is-warn', msg: 'JSON 格式有效，但未检测到标准 HS-PRX 备份字段，提交后由服务端进一步校验' };
    } catch {
      return { cls: 'is-warn', msg: 'JSON 语法不完整，请检查是否粘贴完整' };
    }
  }
  if (scope === 'all') {
    return { cls: 'is-warn', msg: '全部配置导入需要 JSON 备份文件（由「导出全部配置」或 config.json 生成）' };
  }
  const uriMatches = trimmed.match(/anytls:\/\//gi);
  if (uriMatches && uriMatches.length > 0) {
    return { cls: 'is-ok', msg: `已识别 ${uriMatches.length} 条 anytls:// 节点分享链接` };
  }
  return { cls: '', msg: '已填入文本内容（支持 anytls:// 链接、Base64 订阅、Clash YAML 或节点备份 JSON）' };
}

function showBackupImportModal(scope) {
  const isAll = scope === 'all';
  const title = isAll ? '导入全部配置（一键恢复 / 换机迁移）' : '导入节点信息（节点与分组）';
  const placeholder = isAll
    ? '点击上方「选择备份文件」载入 hs-prx-backup-*.json 或 config.json，或直接粘贴 JSON 内容…'
    : '点击上方「选择备份文件」载入 hs-prx-nodes-*.json / config.json，或直接粘贴 anytls:// 分享链接（可多行）…';

  openModal(title, `
    <form id="backupImportForm" class="stack-sm">
      <div class="backup-file-row">
        <input type="file" id="backupFileInput" class="backup-file-input" accept=".json,.txt,.yaml,.yml,application/json,text/plain" />
        <button type="button" class="btn sm" id="backupPickFileBtn">选择备份文件…</button>
        <span class="backup-file-name mono" id="backupFileName">未选择文件</span>
      </div>
      ${isAll ? `
      <div class="backup-preview-box is-warn">
        导入全部配置将替换当前的节点、分组、监听端口、分流规则、加密 DNS、健康检测与告警设置，并自动执行 sing-box 预检与热重载；本机 API 管理端口、登录账号密码与内核路径将保持不变。
      </div>` : `
      <div class="backup-mode-grid" id="backupModeGrid">
        <label class="backup-mode-card is-selected">
          <input type="radio" name="import_mode" value="merge" checked />
          <div>
            <div class="backup-mode-title">合并去重（推荐）</div>
            <div class="backup-mode-sub">保留现有节点与端口绑定，按地址/端口/SNI 自动跳过重复节点</div>
          </div>
        </label>
        <label class="backup-mode-card">
          <input type="radio" name="import_mode" value="replace" />
          <div>
            <div class="backup-mode-title">覆盖替换</div>
            <div class="backup-mode-sub">替换为导入的节点与分组，并自动清理端口中的失效引用</div>
          </div>
        </label>
      </div>`}
      <label class="field">
        <span>备份内容</span>
        <textarea id="backupRawInput" class="code-area mono" rows="7" spellcheck="false" placeholder="${esc(placeholder)}"></textarea>
      </label>
      <div class="backup-preview-box" id="backupPreviewBox">请选择备份文件，或在上方粘贴备份内容</div>
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">取消</button>
        <button type="submit" class="btn sm primary" id="backupImportSubmitBtn">${isAll ? '确认覆盖并导入' : '立即导入节点'}</button>
      </div>
    </form>`);

  const fileInput = document.getElementById('backupFileInput');
  const pickBtn = document.getElementById('backupPickFileBtn');
  const fileNameEl = document.getElementById('backupFileName');
  const rawInput = document.getElementById('backupRawInput');
  const previewBox = document.getElementById('backupPreviewBox');
  const modeGrid = document.getElementById('backupModeGrid');

  const refreshPreview = () => {
    const info = inspectBackupPreview(scope, rawInput.value);
    previewBox.textContent = info.msg;
    previewBox.className = 'backup-preview-box' + (info.cls ? ' ' + info.cls : '');
  };

  if (pickBtn && fileInput) {
    pickBtn.addEventListener('click', () => fileInput.click());
    fileInput.addEventListener('change', async () => {
      const f = fileInput.files && fileInput.files[0];
      if (!f) return;
      fileNameEl.textContent = f.name;
      try {
        const text = await f.text();
        rawInput.value = text;
        refreshPreview();
      } catch (err) {
        toast(`读取文件失败：${err.message || err}`);
      }
    });
  }
  if (rawInput) {
    rawInput.addEventListener('input', refreshPreview);
  }
  if (modeGrid) {
    modeGrid.addEventListener('change', () => {
      modeGrid.querySelectorAll('.backup-mode-card').forEach(card => {
        const rad = card.querySelector('input[type="radio"]');
        card.classList.toggle('is-selected', !!(rad && rad.checked));
      });
    });
  }

  document.getElementById('backupImportForm').addEventListener('submit', async e => {
    e.preventDefault();
    const raw = (rawInput.value || '').trim();
    if (!raw) {
      toast('请先选择备份文件或粘贴导入内容');
      return;
    }
    const modeEl = document.querySelector('#backupImportForm input[name="import_mode"]:checked');
    const mode = isAll ? 'replace' : (modeEl ? modeEl.value : 'merge');
    const submitBtn = document.getElementById('backupImportSubmitBtn');
    const origLabel = submitBtn.textContent;
    submitBtn.disabled = true;
    submitBtn.textContent = '校验并导入中…';
    try {
      const res = await api('POST', '/api/config/import', { scope, mode, raw });
      const sum = (res && res.summary) || {};
      closeModal();
      if (isAll) {
        sysDirtyIds.clear();
        sysFieldBaseRev.clear();
        routingDirty = false;
        routingDirtyAreas.clear();
        routingBaseRev = 0;
        updateDirtyBadges();
        toast(`已导入全部配置：${sum.imported_groups || 0} 个分组、${sum.imported_nodes || 0} 个节点、${sum.imported_endpoints || 0} 个端口`);
      } else if (sum.mode === 'replace') {
        toast(`已替换导入节点：共 ${sum.total_nodes || 0} 个节点、${sum.total_groups || 0} 个分组`);
      } else {
        const skipTxt = sum.skipped_duplicates > 0 ? `，跳过重复 ${sum.skipped_duplicates} 个` : '';
        toast(`已合并导入 ${sum.imported_nodes || 0} 个节点${skipTxt}（当前共 ${sum.total_nodes || 0} 个）`);
      }
      await refresh();
    } catch (err) {
      toast(err.message || '导入失败');
    } finally {
      submitBtn.disabled = false;
      submitBtn.textContent = origLabel;
    }
  });
}

const exportAllConfigBtn = document.getElementById('exportAllConfigBtn');
if (exportAllConfigBtn) {
  exportAllConfigBtn.addEventListener('click', async e => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      const data = await api('GET', '/api/config/export?scope=all&format=json');
      const content = JSON.stringify(data, null, 2) + '\n';
      const filename = `hs-prx-backup-${formatExportTimestamp()}.json`;
      const res = await saveTextFile(filename, content);
      if (res.status === 'ok') {
        toast(`已导出全部配置（${res.detail || filename}）`);
      } else if (res.status !== 'canceled') {
        toast(`导出失败：${res.detail || '请重试'}`);
      }
    } catch (err) {
      toast(err.message || '导出全部配置失败');
    } finally {
      btn.disabled = false;
    }
  });
}

const importAllConfigBtn = document.getElementById('importAllConfigBtn');
if (importAllConfigBtn) {
  importAllConfigBtn.addEventListener('click', () => showBackupImportModal('all'));
}

const exportNodesJsonBtn = document.getElementById('exportNodesJsonBtn');
if (exportNodesJsonBtn) {
  exportNodesJsonBtn.addEventListener('click', async e => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      const data = await api('GET', '/api/config/export?scope=nodes&format=json');
      const content = JSON.stringify(data, null, 2) + '\n';
      const filename = `hs-prx-nodes-${formatExportTimestamp()}.json`;
      const res = await saveTextFile(filename, content);
      if (res.status === 'ok') {
        toast(`已导出节点备份（${(data.nodes || []).length} 个节点）`);
      } else if (res.status !== 'canceled') {
        toast(`导出失败：${res.detail || '请重试'}`);
      }
    } catch (err) {
      toast(err.message || '导出节点备份失败');
    } finally {
      btn.disabled = false;
    }
  });
}

const exportNodesUriBtn = document.getElementById('exportNodesUriBtn');
if (exportNodesUriBtn) {
  exportNodesUriBtn.addEventListener('click', async e => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      const data = await api('GET', '/api/config/export?scope=nodes&format=uris');
      const uris = String((data && data.uris) || '').trim();
      if (!uris) {
        toast('当前暂无可导出的节点');
        return;
      }
      const copied = await copyText(uris, { silent: true, warnOnFail: false });
      if (copied) {
        toast(`已复制全部 ${data.count || 0} 个节点的完整 anytls:// 分享链接`);
      } else {
        showShareLinkModal(`全部节点分享链接（共 ${data.count || 0} 个）`, uris);
      }
    } catch (err) {
      toast(err.message || '获取节点分享链接失败');
    } finally {
      btn.disabled = false;
    }
  });
}

const importNodesBtn = document.getElementById('importNodesBtn');
if (importNodesBtn) {
  importNodesBtn.addEventListener('click', () => showBackupImportModal('nodes'));
}

document.getElementById('checkAppUpdateBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '检查中…';
  try {
    const res = await api('POST', '/api/updates/app/check', {});
    const canInApp = appUpdateMode() === 'self' && (status && status.capabilities ? status.capabilities.in_app_upgrade !== false : currentDeployEnv() !== 'docker');
    appUpdateInfo.fetched = false;
    toast(res.has_update
      ? (canInApp
          ? `发现新版本 HS-PRX v${res.latest_version}（当前 v${res.current_version}），点击「一键升级」即可原地升级`
          : `发现新版本 HS-PRX v${res.latest_version}（当前 v${res.current_version}），${appUpdateMode() === 'self' ? '请点击「查看容器升级指引」按镜像方式升级' : '请点击「一键升级」查看升级方式'}`)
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
  if (appUpdateMode() !== 'self') {
    showAppUpdateHintModal(appUpdateHint());
    return;
  }
  btn.disabled = true;
  const orig = btn.textContent;
  btn.textContent = '下载校验中…';
  try {
    const res = await api('POST', '/api/updates/app', {});
    toast(res.message || (res.updated ? `已升级至 v${res.version}` : `当前已是最新版 v${res.version}`));
    if (res.updated && res.restarting) {
      btn.textContent = '重启中…';
      // Notify native macOS desktop shell directly as a reliable fallback alongside SSE `app_restarting`,
      // so attached desktop instances never miss a restart signal even if SSE is momentarily reconnecting.
      postNative({
        action: 'relaunchApp',
        target_kind: res.target_kind || '',
        target_path: res.target_path || '',
        version: res.version || '',
        server_pid: res.server_pid || 0
      });
      const targetVer = res.version;
      const started = Date.now();
      const poll = async () => {
        if (Date.now() - started > 30000) {
          btn.disabled = false;
          btn.textContent = orig;
          toast(`已升级至 v${targetVer}；若界面未自动刷新，请从「应用程序」重新打开 HS-PRX`);
          return;
        }
        try {
          const st = await api('GET', '/api/status');
          if (st && st.version === targetVer) {
            if (!postNative({ action: 'reloadWindow', tab: 'system', focus: 'app-update' })) {
              window.location.reload();
            }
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
  const dirty = SYS_FIELDS_HEALTH_MANUAL.filter(id => sysDirtyIds.has(id));
  const targetIds = dirty.length ? dirty : SYS_FIELDS_HEALTH_MANUAL;
  const snap = sysDirtySnapshot(targetIds);
  const expectedRev = baseRevForSysFields(targetIds);
  const payload = {};
  if (targetIds.includes('hInterval')) payload.interval_sec = Number(document.getElementById('hInterval').value);
  if (targetIds.includes('hTimeout')) payload.timeout_ms = Number(document.getElementById('hTimeout').value);
  if (targetIds.includes('hFailThr')) payload.fail_threshold = Number(document.getElementById('hFailThr').value);
  if (targetIds.includes('hRecThr')) payload.recover_threshold = Number(document.getElementById('hRecThr').value);
  if (targetIds.includes('hProbeUrl')) payload.probe_url = document.getElementById('hProbeUrl').value.trim();
  beginSysInFlight(targetIds);
  try {
    await api('PATCH', '/api/health-config', payload, { headers: ifMatchHeaders(expectedRev) });
    clearSysDirty(targetIds, snap);
    toast(t('msg.saved'));
    await refresh();
  } catch (err) {
    toast(err.message);
    if (err && err.conflict) await refresh({ allowRevReset: true });
  } finally {
    endSysInFlight(targetIds);
  }
});

document.getElementById('saveAlertsBtn').addEventListener('click', async () => {
  const snap = sysDirtySnapshot(SYS_FIELDS_ALERTS_MANUAL);
  const expectedRev = baseRevForSysFields(SYS_FIELDS_ALERTS_MANUAL);
  beginSysInFlight(SYS_FIELDS_ALERTS_MANUAL);
  try {
    await api('PATCH', '/api/alerts', {
      webhook_url: document.getElementById('aWebhook').value.trim()
    }, { headers: ifMatchHeaders(expectedRev) });
    clearSysDirty(SYS_FIELDS_ALERTS_MANUAL, snap);
    toast('告警回调设置已保存');
    await refresh();
  } catch (err) {
    toast(err.message);
    if (err && err.conflict) await refresh({ allowRevReset: true });
  } finally {
    endSysInFlight(SYS_FIELDS_ALERTS_MANUAL);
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

let sseReconnectTimer = null;

function connectSSE() {
  if (authGateOpen) return;
  clearTimeout(sseReconnectTimer);
  sseReconnectTimer = null;
  if (sseSource) {
    sseSource.close();
    sseSource = null;
  }
  const q = apiToken ? `stream=1&token=${encodeURIComponent(apiToken)}` : 'stream=1';
  const es = new EventSource(`/api/events?${q}`);
  sseSource = es;
  es.addEventListener('status', ev => {
    try {
      applyIncomingStatus(JSON.parse(ev.data));
    } catch {}
  });
  es.addEventListener('traffic', ev => {
    try {
      const payload = JSON.parse(ev.data);
      if (status && payload && payload.stats) {
        status.stats = payload.stats;
        renderTrafficOnly();
      }
    } catch {}
  });
  es.addEventListener('heartbeat', () => {
    // Lightweight keepalive; no DOM rebuild needed.
  });
  es.addEventListener('alert', ev => {
    try {
      const alert = JSON.parse(ev.data);
      if (!alert.muted && alert.message) toast(alert.message);
    } catch {}
  });
  es.onerror = () => {
    es.close();
    if (sseSource === es) sseSource = null;
    if (authGateOpen) return;
    clearTimeout(sseReconnectTimer);
    sseReconnectTimer = setTimeout(async () => {
      sseReconnectTimer = null;
      if (authGateOpen) return;
      // The stream also closes when the session is revoked (password / token change, Web turned
      // off). Probe with a normal request first: api() handles 401 by showing the sign-in page.
      // A probe that hangs (e.g. behind a stalled reverse proxy) is aborted so retries continue.
      try {
        await api('GET', '/api/status', undefined, { timeoutMs: 10000 });
      } catch (err) {
        if (err && err.status === 401) return;
      }
      connectSSE();
    }, 3000);
  };
}

const initTab = URL_PARAMS.get('tab');
const initFocus = URL_PARAMS.get('focus') || '';
fetchAuthInfo().then(() => refresh()).then(() => {
  if (!IS_POPOVER) {
    if (initTab || initFocus) switchTab(initTab || 'system', initFocus);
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

// ---- Windows Traffic Takeover Card (System Proxy + Wintun TUN) ----
let winTakeoverInFlight = 0;

function renderWindowsTakeoverCard() {
  const card = document.getElementById('winTakeoverCard');
  if (!card || !status || IS_POPOVER) return;
  const caps = status.capabilities || {};
  const show = !!(caps.system_proxy_takeover || caps.wintun_tun);
  card.classList.toggle('hidden', !show);
  if (!show || winTakeoverInFlight > 0) return;

  const spCfg = status.system_proxy_config || {};
  const spSt = status.system_proxy_status || {};
  const tunCfg = status.tun_config || {};
  const tunSt = status.tun_status || {};

  const badge = document.getElementById('winTakeoverBadge');
  if (badge) {
    if (tunSt.active) {
      badge.textContent = 'Wintun TUN 运行中';
      badge.className = 'pill-badge ok';
    } else if (spSt.active && spCfg.enabled) {
      badge.textContent = `系统代理 · ${spSt.server || ''}`;
      badge.className = 'pill-badge ok';
    } else {
      badge.textContent = '纯净网关';
      badge.className = 'pill-badge';
    }
  }

  const spRow = document.getElementById('winSysProxyRow');
  const spEpRow = document.getElementById('winSysProxyEpRow');
  if (spRow) spRow.classList.toggle('hidden', !caps.system_proxy_takeover);
  if (spEpRow) spEpRow.classList.toggle('hidden', !caps.system_proxy_takeover);
  setSwitch(document.getElementById('winSysProxyChk'), !!spCfg.enabled);
  const spBadge = document.getElementById('winSysProxyBadge');
  if (spBadge) {
    if (spSt.active && spCfg.enabled) {
      spBadge.textContent = spSt.server || '已接管';
      spBadge.className = 'pill-badge mono ok';
    } else if (spSt.stale_detected) {
      spBadge.textContent = '检测到残留';
      spBadge.className = 'pill-badge mono warn';
    } else {
      spBadge.textContent = '未开启';
      spBadge.className = 'pill-badge mono';
    }
  }

  const tunRow = document.getElementById('winTunRow');
  const tunEpRow = document.getElementById('winTunEpRow');
  const tunStrictRow = document.getElementById('winTunStrictRow');
  if (tunRow) tunRow.classList.toggle('hidden', !caps.wintun_tun);
  if (tunEpRow) tunEpRow.classList.toggle('hidden', !caps.wintun_tun);
  if (tunStrictRow) tunStrictRow.classList.toggle('hidden', !caps.wintun_tun);
  setSwitch(document.getElementById('winTunChk'), !!tunCfg.enabled);
  const tunBadge = document.getElementById('winTunBadge');
  if (tunBadge) {
    if (tunSt.active) {
      tunBadge.textContent = `${tunSt.interface_name || 'hs-prx-tun'} · ${tunSt.stack || 'mixed'}`;
      tunBadge.className = 'pill-badge mono ok';
    } else if (tunSt.needs_elevation) {
      tunBadge.textContent = '需管理员 / 系统服务';
      tunBadge.className = 'pill-badge mono warn';
    } else {
      tunBadge.textContent = '未开启';
      tunBadge.className = 'pill-badge mono';
    }
  }
  const tunPrivHint = document.getElementById('winTunPrivHint');
  if (tunPrivHint) {
    tunPrivHint.textContent = tunSt.needs_elevation
      ? '当前为普通用户权限；请以管理员身份运行或迁移为 Windows 系统服务（LocalSystem）后再开启 TUN'
      : '已具备 Wintun 驱动权限；TUN 将跟随所选端口的节点分组与故障转移规则';
  }
  const stackSel = document.getElementById('winTunStackSel');
  if (stackSel) stackSel.value = tunCfg.stack || 'mixed';
  setSwitch(document.getElementById('winTunStrictChk'), tunCfg.strict_route !== false);

  const eps = (status.endpoints || []).map(er => er.endpoint).filter(Boolean);
  const fillEpSelect = (selId, currentId, onlyHTTP) => {
    const sel = document.getElementById(selId);
    if (!sel) return;
    const opts = ['<option value="">自动选择首个可用端口</option>'];
    eps.forEach(ep => {
      if (onlyHTTP && ep.protocol === 'socks5') return;
      opts.push(`<option value="${esc(ep.id)}">${esc(ep.name || ep.id)} (:${ep.port} · ${esc(ep.protocol)})</option>`);
    });
    sel.innerHTML = opts.join('');
    sel.value = currentId || '';
  };
  fillEpSelect('winSysProxyEpSel', spCfg.endpoint_id || '', true);
  fillEpSelect('winTunEpSel', tunCfg.endpoint_id || '', false);
}

(function bindWindowsTakeoverHandlers() {
  const spChk = document.getElementById('winSysProxyChk');
  const spEpSel = document.getElementById('winSysProxyEpSel');
  const spRestoreBtn = document.getElementById('winSysProxyRestoreBtn');
  const tunChk = document.getElementById('winTunChk');
  const tunEpSel = document.getElementById('winTunEpSel');
  const tunStackSel = document.getElementById('winTunStackSel');
  const tunStrictChk = document.getElementById('winTunStrictChk');

  const saveSysProxy = async payload => {
    winTakeoverInFlight++;
    try {
      await api('PUT', '/api/sysproxy', payload);
      toast(payload.enabled === false ? '已关闭系统代理并恢复原设置' : '系统代理设置已更新');
      await refresh();
    } catch (err) {
      toast(err.message || '更新系统代理失败');
      await refresh();
    } finally {
      winTakeoverInFlight = Math.max(0, winTakeoverInFlight - 1);
    }
  };
  if (spChk) spChk.addEventListener('change', () => saveSysProxy({ enabled: spChk.checked, endpoint_id: spEpSel ? spEpSel.value : '' }));
  if (spEpSel) spEpSel.addEventListener('change', () => saveSysProxy({ enabled: spChk ? spChk.checked : false, endpoint_id: spEpSel.value }));
  if (spRestoreBtn) {
    spRestoreBtn.addEventListener('click', async () => {
      winTakeoverInFlight++;
      try {
        await api('POST', '/api/sysproxy/restore', { force: true });
        toast('已恢复 Windows 系统代理设置');
        await refresh();
      } catch (err) {
        toast(err.message || '恢复系统代理失败');
      } finally {
        winTakeoverInFlight = Math.max(0, winTakeoverInFlight - 1);
      }
    });
  }

  const saveTUN = async payload => {
    winTakeoverInFlight++;
    try {
      await api('PUT', '/api/tun', payload);
      toast(payload.enabled ? 'Wintun TUN 虚拟网卡模式已开启' : 'Wintun TUN 设置已更新');
      await refresh();
    } catch (err) {
      toast(err.message || '更新 Wintun TUN 失败');
      await refresh();
    } finally {
      winTakeoverInFlight = Math.max(0, winTakeoverInFlight - 1);
    }
  };
  const collectTUN = enabledOverride => ({
    enabled: enabledOverride !== undefined ? enabledOverride : (tunChk ? tunChk.checked : false),
    endpoint_id: tunEpSel ? tunEpSel.value : '',
    stack: tunStackSel ? tunStackSel.value : 'mixed',
    strict_route: tunStrictChk ? tunStrictChk.checked : true,
    disable_system_proxy: enabledOverride === true
  });
  if (tunChk) tunChk.addEventListener('change', () => saveTUN(collectTUN(tunChk.checked)));
  if (tunEpSel) tunEpSel.addEventListener('change', () => saveTUN(collectTUN()));
  if (tunStackSel) tunStackSel.addEventListener('change', () => saveTUN(collectTUN()));
  if (tunStrictChk) tunStrictChk.addEventListener('change', () => saveTUN(collectTUN()));
})();
