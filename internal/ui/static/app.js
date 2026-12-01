const I18N = {
  zh: {
    'tab.ports': '端口',
    'tab.nodes': '节点',
    'tab.routing': '分流',
    'tab.system': '设置',
    'action.probe': '立即检测',
    'action.probeAll': '全部检测',
    'action.save': '保存',
    'action.cancel': '取消',
    'action.edit': '编辑',
    'action.delete': '删除',
    'action.copy': '复制',
    'ports.topology': '实时故障转移',
    'ports.section': '代理端口',
    'ports.add': '+ 添加端口',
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
    'ports.metricDown': '故障端口',
    'ports.headSub': '按序故障转移 · 异常自动切至下一节点 · 恢复自动切回',
    'nodes.section': 'ANYTLS 节点',
    'nodes.import': '导入链接 / 订阅',
    'nodes.add': '+ 添加节点',
    'nodes.empty': '暂无节点',
    'nodes.copyUri': '链接',
    'nodes.probe': '测速',
    'routing.section': '分流规则',
    'routing.modeLabel': '分流模式',
    'routing.bypass_cn': '绕过中国大陆',
    'routing.whitelist': '白名单',
    'routing.blacklist': '黑名单',
    'routing.sub.bypass_cn': 'CN / LAN → 直连 · 其他 → 代理',
    'routing.sub.whitelist': '白名单 / LAN → 直连 · 其他 → 代理',
    'routing.sub.blacklist': '黑名单 → 规则动作 · 其他 → 代理',
    'routing.bypassPrivate': '局域网与私有地址直连',
    'routing.blAction': '黑名单动作',
    'routing.proxy': '代理',
    'routing.block': '拦截',
    'routing.whiteListTitle': '白名单 · 直连',
    'routing.blackListTitle': '黑名单 · 代理 / 拦截',
    'routing.blockListTitle': '拦截 · 拒绝',
    'sys.secUpdates': '内核与规则更新',
    'sys.secFailover': '故障转移与提醒',
    'sys.secInfra': 'DNS 防泄露与开机自启',
    'sys.core': 'sing-box 内核',
    'sys.rules': '路由规则集',
    'sys.autoUpdate': '自动更新',
    'sys.updateNow': '立即更新',
    'sys.updating': '更新中…',
    'sys.restart': '重启内核',
    'sys.health': '健康检测与故障转移',
    'sys.interval': '间隔 (s)',
    'sys.timeout': '超时 (ms)',
    'sys.failThr': '故障阈值',
    'sys.recThr': '恢复阈值',
    'sys.probeUrl': '探测 URL',
    'sys.autoRecover': '高优先级节点恢复时自动切回',
    'sys.alerts': '异常提醒与镜像',
    'sys.desktopNotify': '切换 / 恢复系统通知',
    'sys.criticalPopup': '全部节点故障强提醒弹窗',
    'sys.mirror': 'GitHub 镜像前缀',
    'sys.testNotify': '测试通知',
    'sys.testCritical': '测试强弹窗',
    'sys.dns': 'DNS 防泄露',
    'sys.remoteDns': '远端加密 DNS（走代理出口）',
    'sys.directDns': '直连 DNS（仅 CN / 局域网 / 引导）',
    'sys.dnsStrategy': '解析策略',
    'sys.dnsHijack': '劫持代理端口 DNS 请求',
    'sys.dnsResolveIP': 'IP / GeoIP 规则前走加密分流解析',
    'sys.autostart': '系统重启自启服务',
    'sys.installServe': '后台自启',
    'sys.installApp': '托盘自启',
    'sys.uninstallDaemon': '卸载自启',
    'sys.events': '事件流',
    'core.running': '运行中',
    'core.stopped': '已停止',
    'msg.saved': '已保存',
    'msg.copied': '已复制',
    'msg.probed': '检测完成',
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
    'form.bindNodes': '故障转移队列（按顺序）',
    'form.server': '服务器地址',
    'form.sni': 'SNI',
    'form.insecure': '跳过证书校验 (insecure)',
    'form.alpn': 'ALPN（逗号分隔）',
    'form.fp': 'uTLS 指纹',
    'form.bindTarget': '导入后绑定到端口',
    'form.none': '不自动绑定',
    'form.importInput': 'anytls:// 链接（可多行）、Base64、Clash YAML 或订阅 URL',
    'form.importBtn': '导入',
  },
  en: {
    'tab.ports': 'Ports',
    'tab.nodes': 'Nodes',
    'tab.routing': 'Routing',
    'tab.system': 'Settings',
    'action.probe': 'Probe',
    'action.probeAll': 'Probe all',
    'action.save': 'Save',
    'action.cancel': 'Cancel',
    'action.edit': 'Edit',
    'action.delete': 'Delete',
    'action.copy': 'Copy',
    'ports.topology': 'LIVE FAILOVER',
    'ports.section': 'PROXY ENDPOINTS',
    'ports.add': '+ Add endpoint',
    'ports.empty': 'No endpoints',
    'ports.noNodes': 'No nodes bound',
    'ports.bindAdd': '+ Bind fallback node',
    'ports.lan': 'LAN',
    'ports.local': 'Local',
    'ports.authOn': 'Auth',
    'ports.allDown': 'All nodes down',
    'ports.disabled': 'Disabled',
    'ports.serving': 'serving',
    'ports.standby': 'standby',
    'ports.down': 'down',
    'ports.inOrder': 'In order',
    'ports.live': 'ordered failover',
    'ports.metricPorts': 'endpoints',
    'ports.metricHealthy': 'healthy nodes',
    'ports.metricDown': 'down ports',
    'ports.headSub': 'In order: primary node until it fails, automatic recovery when healthy.',
    'nodes.section': 'ANYTLS NODES',
    'nodes.import': 'Import URI / Sub',
    'nodes.add': '+ Add node',
    'nodes.empty': 'No nodes',
    'nodes.copyUri': 'URI',
    'nodes.probe': 'Probe',
    'routing.section': 'ROUTING',
    'routing.modeLabel': 'Routing mode',
    'routing.bypass_cn': 'Bypass CN',
    'routing.whitelist': 'Whitelist',
    'routing.blacklist': 'Blacklist',
    'routing.sub.bypass_cn': 'CN / LAN → Direct · Unmatched → Proxy',
    'routing.sub.whitelist': 'Whitelist / LAN → Direct · Unmatched → Proxy',
    'routing.sub.blacklist': 'Blacklist → Action · Unmatched → Proxy',
    'routing.bypassPrivate': 'Bypass LAN & private networks',
    'routing.blAction': 'Blacklist action',
    'routing.proxy': 'Proxy',
    'routing.block': 'Block',
    'routing.whiteListTitle': 'Whitelist · Direct',
    'routing.blackListTitle': 'Blacklist · Proxy / Block',
    'routing.blockListTitle': 'Block · Reject',
    'sys.secUpdates': 'CORE & RULES UPDATES',
    'sys.secFailover': 'FAILOVER & ALERTS',
    'sys.secInfra': 'DNS LEAK PROTECTION & AUTO-START',
    'sys.core': 'sing-box Core',
    'sys.rules': 'Rule Sets',
    'sys.autoUpdate': 'Auto update',
    'sys.updateNow': 'Update now',
    'sys.updating': 'Updating…',
    'sys.restart': 'Restart',
    'sys.health': 'Health & Failover',
    'sys.interval': 'Interval (s)',
    'sys.timeout': 'Timeout (ms)',
    'sys.failThr': 'Fail threshold',
    'sys.recThr': 'Recover threshold',
    'sys.probeUrl': 'Probe URL',
    'sys.autoRecover': 'Auto-recover to higher-priority node',
    'sys.alerts': 'Alerts & Mirror',
    'sys.desktopNotify': 'Desktop notify on switch / recovery',
    'sys.criticalPopup': 'Critical popup when all nodes fail',
    'sys.mirror': 'GitHub mirror prefix',
    'sys.testNotify': 'Test notify',
    'sys.testCritical': 'Test popup',
    'sys.dns': 'DNS Leak Protection',
    'sys.remoteDns': 'Remote encrypted DNS (via proxy)',
    'sys.directDns': 'Direct DNS (CN / LAN / bootstrap)',
    'sys.dnsStrategy': 'Resolve strategy',
    'sys.dnsHijack': 'Hijack DNS queries on proxy ports',
    'sys.dnsResolveIP': 'Split-resolve before IP / GeoIP rules',
    'sys.autostart': 'Auto-Start on Reboot',
    'sys.installServe': 'Daemon',
    'sys.installApp': 'Tray Login',
    'sys.uninstallDaemon': 'Uninstall',
    'sys.events': 'ACTIVITY',
    'core.running': 'Running',
    'core.stopped': 'Stopped',
    'msg.saved': 'Saved',
    'msg.copied': 'Copied',
    'msg.probed': 'Probe complete',
    'msg.criticalPrefix': 'All nodes down: ',
    'modal.addPort': 'Add Endpoint',
    'modal.editPort': 'Edit Endpoint',
    'modal.addNode': 'Add AnyTLS Node',
    'modal.editNode': 'Edit AnyTLS Node',
    'modal.importNode': 'Import AnyTLS URIs or Subscription',
    'form.name': 'Name',
    'form.protocol': 'Protocol',
    'form.listen': 'Listen IP',
    'form.port': 'Port',
    'form.authEnable': 'Require username / password',
    'form.username': 'Username',
    'form.password': 'Password',
    'form.passwordKeep': 'Password (blank = keep)',
    'form.enabled': 'Enabled',
    'form.bindNodes': 'Failover queue (ordered)',
    'form.server': 'Server',
    'form.sni': 'SNI',
    'form.insecure': 'Skip cert verify (insecure)',
    'form.alpn': 'ALPN (comma-separated)',
    'form.fp': 'uTLS fingerprint',
    'form.bindTarget': 'Bind imported nodes to endpoint',
    'form.none': 'Do not auto-bind',
    'form.importInput': 'anytls:// URIs (one per line), Base64, Clash YAML, or subscription URL',
    'form.importBtn': 'Import',
  }
};

let status = null;
let lang = 'zh';
let activeTab = 'ports';
let focusedEndpointId = '';
let routingDirty = false;
let sysDirty = false;
let toastTimer = null;

function initTheme() {
  const qp = new URLSearchParams(window.location.search).get('theme');
  if (qp === 'dark' || qp === 'light') {
    document.documentElement.setAttribute('data-theme', qp);
    return;
  }
  const saved = localStorage.getItem('hs-prx-theme');
  if (saved === 'dark' || saved === 'light') {
    document.documentElement.setAttribute('data-theme', saved);
  }
}

function isDarkMode() {
  const attr = document.documentElement.getAttribute('data-theme');
  if (attr === 'dark') return true;
  if (attr === 'light') return false;
  return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
}

function toggleTheme() {
  const next = isDarkMode() ? 'light' : 'dark';
  document.documentElement.setAttribute('data-theme', next);
  try { localStorage.setItem('hs-prx-theme', next); } catch {}
  requestAnimationFrame(drawFlowLines);
}

initTheme();

function t(key) {
  return (I18N[lang] && I18N[lang][key]) || key;
}

function esc(str) {
  return String(str ?? '').replace(/[&<>"']/g, s => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
  }[s]));
}

function toast(msg) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.classList.remove('hidden');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.add('hidden'), 2600);
}

const API_TOKEN = new URLSearchParams(window.location.search).get('token') || '';

async function api(method, path, body) {
  const opts = { method, headers: {} };
  if (API_TOKEN) {
    opts.headers['Authorization'] = `Bearer ${API_TOKEN}`;
  }
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const resp = await fetch(path, opts);
  const text = await resp.text();
  let data = {};
  try { data = text ? JSON.parse(text) : {}; } catch {}
  if (!resp.ok) {
    throw new Error(data.error || `HTTP ${resp.status}`);
  }
  return data;
}

function applyI18n() {
  document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN';
  document.querySelectorAll('[data-i18n]').forEach(el => {
    el.textContent = t(el.dataset.i18n);
  });
  document.getElementById('langBtn').textContent = lang === 'zh' ? 'EN' : '中文';
}

function dotClass(st) {
  if (st === 'healthy') return 'ok';
  if (st === 'degraded') return 'warn';
  if (st === 'down') return 'down';
  return '';
}

function fmtTime(iso) {
  if (!iso || iso.startsWith('0001-')) return '—';
  return new Date(iso).toLocaleTimeString([], { hour12: false });
}

function fmtDateTime(iso) {
  if (!iso || iso.startsWith('0001-')) return '—';
  return new Date(iso).toLocaleString([], { hour12: false });
}

function countNonEmptyLines(text) {
  return String(text || '').split('\n').map(s => s.trim()).filter(s => s && !s.startsWith('#')).length;
}

function renderAll() {
  if (!status) return;
  lang = status.language === 'en' ? 'en' : 'zh';
  applyI18n();

  const hasCrit = !!(status.critical_down && status.critical_down.length > 0);
  const coreDot = document.getElementById('coreDot');
  coreDot.className = 'dot ' + (status.core.running ? (hasCrit ? 'down' : 'ok') : '');
  document.getElementById('coreVer').textContent = status.core.version ? `sing-box ${status.core.version}` : t('core.stopped');
  document.getElementById('corePowerSwitch').checked = !!status.core.running;
  document.getElementById('routeQuickBtn').textContent = t('routing.' + status.routing.mode);

  const flowLiveDot = document.getElementById('flowLiveDot');
  flowLiveDot.className = 'dot ' + (status.core.running ? (hasCrit ? 'down' : 'ok') : '');
  document.getElementById('flowLiveSub').textContent = status.core.running ? t('ports.live') : t('core.stopped');

  const critBar = document.getElementById('criticalBar');
  if (hasCrit) {
    critBar.classList.remove('hidden');
    document.getElementById('criticalText').textContent = t('msg.criticalPrefix') + status.critical_down.join(', ');
  } else {
    critBar.classList.add('hidden');
  }

  renderPorts();
  renderNodes();
  if (!routingDirty) renderRouting();
  if (!sysDirty) renderSystem();
  renderEvents();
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

  // Topology header
  document.getElementById('flowHead').innerHTML = `
    <div class="flow-head-title">
      <span>${esc(fep.name)}</span>
      <span class="mono muted small">${esc(fep.listen)}:${fep.port} · ${esc(fep.protocol)} · ${boundIds.length} ${lang === 'en' ? 'nodes' : '节点'}</span>
    </div>`;

  // Left column: endpoints
  document.getElementById('flowEndpoints').innerHTML = eps.map(item => {
    const ep = item.endpoint;
    const isSel = ep.id === focused.endpoint.id;
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const dCls = !ep.enabled ? '' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn'));
    const tags = [ep.protocol, isLan ? t('ports.lan') : t('ports.local'), ep.auth?.enabled ? t('ports.authOn') : ''].filter(Boolean).join(' · ');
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

  // Center column: HS-PRX hub
  document.getElementById('flowCenter').innerHTML = `
    <div class="flow-hub" id="flowHub">
      <svg viewBox="0 0 24 24" width="22" height="22" fill="none">
        <rect width="24" height="24" rx="6" fill="currentColor"/>
        <path d="M7 8.5h4.2l1.8 3.5-1.8 3.5H7l1.8-3.5L7 8.5Z" fill="var(--mark-fg)"/>
        <circle cx="16.4" cy="12" r="2.2" fill="${focused.all_down ? '#ef4444' : '#22c55e'}"/>
      </svg>
      <div class="flow-hub-title">HS-PRX</div>
      <div class="flow-hub-addr mono">${esc(fep.listen)}:${fep.port}</div>
      <span class="flow-hub-pill">${esc(t('ports.inOrder'))}</span>
    </div>`;

  // Right column: ordered failover stack for focused endpoint
  const nodeRowsHtml = boundIds.map((nid, idx) => {
    const nr = nodeById[nid];
    if (!nr) return '';
    const isActive = focused.active_node_id === nid && !focused.all_down;
    const isDown = nr.health.status === 'down';
    const lat = nr.health.latency_ms > 0 ? `${nr.health.latency_ms} ms` : '';
    let stateText = t('ports.standby');
    if (isActive) {
      stateText = lat ? `${t('ports.serving')} · ${lat}` : t('ports.serving');
    } else if (isDown) {
      stateText = nr.health.last_error ? `${t('ports.down')} · ${nr.health.last_error}` : t('ports.down');
    } else if (lat) {
      stateText = `${t('ports.standby')} · ${lat}`;
    }
    const leadDot = isActive ? 'dot ink' : (isDown ? 'dot down' : 'dot ring');
    return `
      <div class="flow-node-row ${isActive ? 'is-active' : ''} ${isDown ? 'is-down' : ''}" data-select-ep="${esc(fep.id)}" data-select-node="${esc(nid)}" data-flow-node="${esc(nid)}" data-flow-state="${isActive ? 'active' : (isDown ? 'down' : 'idle')}">
        <div class="flow-node-left">
          <span class="${leadDot}"></span>
          <span class="flow-node-rank mono">#${idx + 1}</span>
          <span class="flow-node-name">${esc(nr.node.name)}</span>
          <span class="flow-node-host mono">${esc(nr.node.server)}:${nr.node.port}</span>
        </div>
        <div class="flow-node-right">
          <span class="flow-node-state mono">${esc(stateText)}</span>
          <span class="node-ops">
            ${idx > 0 ? `<button class="chip-op" data-move-ep="${esc(fep.id)}" data-move-idx="${idx}" data-move-dir="-1" title="Move up">↑</button>` : ''}
            ${idx < boundIds.length - 1 ? `<button class="chip-op" data-move-ep="${esc(fep.id)}" data-move-idx="${idx}" data-move-dir="1" title="Move down">↓</button>` : ''}
            <button class="chip-op" data-unbind-ep="${esc(fep.id)}" data-unbind-node="${esc(nid)}" title="Unbind">×</button>
          </span>
        </div>
      </div>`;
  }).join('');

  const bindSelect = unboundNodes.length > 0 ? `
    <select class="flow-bind-select" data-bind-select="${esc(fep.id)}">
      <option value="">${esc(t('ports.bindAdd'))}</option>
      ${unboundNodes.map(nr => `<option value="${esc(nr.node.id)}">${esc(nr.node.name)}</option>`).join('')}
    </select>` : '';

  document.getElementById('flowNodes').innerHTML =
    (nodeRowsHtml || `<div class="empty">${esc(t('ports.noNodes'))}</div>`) + bindSelect;

  // Footer trace + KPIs
  const activeNr = focused.active_node_id ? nodeById[focused.active_node_id] : null;
  let leadLine = t('ports.noNodes');
  if (focused.all_down) {
    leadLine = `${fep.name} (:${fep.port}) · ${t('ports.allDown')}`;
  } else if (activeNr) {
    const l = activeNr.health.latency_ms > 0 ? ` (${activeNr.health.latency_ms} ms)` : '';
    leadLine = lang === 'en'
      ? `${activeNr.node.name}${l} is serving ${fep.name} (:${fep.port}).`
      : `${fep.name} (:${fep.port}) 当前由 ${activeNr.node.name}${l} 承载流量`;
  }
  const evs = (status.recent_events || []).slice(0, 3);
  const healthyNodes = nodes.filter(nr => nr.health.status === 'healthy').length;
  const downPorts = eps.filter(e => e.all_down).length;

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
      <div>
        <div class="metric-val mono ${downPorts > 0 ? 'down' : ''}">${downPorts}</div>
        <div class="metric-lbl">${esc(t('ports.metricDown'))}</div>
      </div>
    </div>`;

  // Inset Grouped Endpoints List
  document.getElementById('portsList').innerHTML = eps.map(item => {
    const ep = item.endpoint;
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const rawHost = isLan ? '127.0.0.1' : ep.listen;
    const hostForCopy = rawHost.includes(':') ? `[${rawHost}]` : rawHost;
    const authPrefix = ep.auth?.enabled ? `${encodeURIComponent(ep.auth.username)}:<password>@` : '';
    const httpUrl = `http://${authPrefix}${hostForCopy}:${ep.port}`;
    const socksUrl = `socks5h://${authPrefix}${hostForCopy}:${ep.port}`;

    const protoIcon = ep.protocol === 'http' ? 'HTTP' : (ep.protocol === 'socks5' ? 'S5' : 'MIX');
    const dCls = !ep.enabled ? '' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn'));
    const activeName = item.active_node_name || (item.all_down ? t('ports.allDown') : t('ports.noNodes'));
    const subParts = [
      ep.protocol,
      isLan ? t('ports.lan') : t('ports.local'),
      ep.auth?.enabled ? t('ports.authOn') : '',
      ep.enabled ? activeName : t('ports.disabled')
    ].filter(Boolean).join(' · ');

    return `
      <div class="group-row clickable ${item.all_down ? 'all-down' : ''}" data-focus-ep="${esc(ep.id)}">
        <div class="row-leading">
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
          ${ep.protocol !== 'socks5' ? `<button class="copy-pill" data-copy="${esc(httpUrl)}">HTTP</button>` : ''}
          ${ep.protocol !== 'http' ? `<button class="copy-pill" data-copy="${esc(socksUrl)}">SOCKS5</button>` : ''}
          <button class="ghost-text" data-edit-ep="${esc(ep.id)}">${esc(t('action.edit'))}</button>
          <button class="ghost-text danger" data-del-ep="${esc(ep.id)}">${esc(t('action.delete'))}</button>
          <label class="switch" data-stop-prop="1">
            <input type="checkbox" data-toggle-ep="${esc(ep.id)}" ${ep.enabled ? 'checked' : ''} />
            <span class="switch-track"></span>
          </label>
        </div>
      </div>`;
  }).join('');

  requestAnimationFrame(drawFlowLines);
}

function drawFlowLines() {
  const stage = document.getElementById('flowStage');
  const svg = document.getElementById('flowSvg');
  const hub = document.getElementById('flowHub');
  if (!stage || !svg || !hub || stage.offsetParent === null) return;

  const sRect = stage.getBoundingClientRect();
  if (sRect.width === 0 || sRect.height === 0) return;

  const hRect = hub.getBoundingClientRect();
  const hubL = { x: hRect.left - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };
  const hubR = { x: hRect.right - sRect.left, y: hRect.top - sRect.top + hRect.height / 2 };

  const cs = getComputedStyle(document.documentElement);
  const cIdle = cs.getPropertyValue('--line-idle').trim() || '#d4d4d8';
  const cActive = cs.getPropertyValue('--line-active').trim() || '#18181b';
  const cDown = cs.getPropertyValue('--line-down').trim() || '#ef4444';
  const cOk = cs.getPropertyValue('--ok').trim() || '#16a34a';

  const paths = [];
  const curve = (x1, y1, x2, y2, stroke, width, dash) => {
    const dx = Math.abs(x2 - x1) * 0.5;
    const d = `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${(x1 + dx).toFixed(1)} ${y1.toFixed(1)}, ${(x2 - dx).toFixed(1)} ${y2.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`;
    return `<path d="${d}" fill="none" stroke="${stroke}" stroke-width="${width}" ${dash ? `stroke-dasharray="${dash}"` : ''} stroke-linecap="round"/>`;
  };

  stage.querySelectorAll('.flow-ep-box').forEach(el => {
    const r = el.getBoundingClientRect();
    const x1 = r.right - sRect.left;
    const y1 = r.top - sRect.top + r.height / 2;
    const selected = el.classList.contains('selected');
    const down = el.classList.contains('all-down');
    const color = down ? cDown : (selected ? cActive : cIdle);
    paths.push(curve(x1, y1, hubL.x, hubL.y, color, selected ? 1.6 : 1.15, selected ? '4 4' : ''));
  });

  stage.querySelectorAll('.flow-node-row').forEach(el => {
    const r = el.getBoundingClientRect();
    const x2 = r.left - sRect.left;
    const y2 = r.top - sRect.top + r.height / 2;
    const st = el.dataset.flowState;
    if (st === 'active') {
      paths.push(curve(hubR.x, hubR.y, x2, y2, cOk, 1.75, '4 4'));
    } else if (st === 'down') {
      paths.push(curve(hubR.x, hubR.y, x2, y2, cDown, 1.25, '3 4'));
    } else {
      paths.push(curve(hubR.x, hubR.y, x2, y2, cIdle, 1.15, ''));
    }
  });

  svg.setAttribute('viewBox', `0 0 ${sRect.width} ${sRect.height}`);
  svg.innerHTML = paths.join('');
}

window.addEventListener('resize', () => requestAnimationFrame(drawFlowLines));

function renderNodes() {
  const wrap = document.getElementById('nodesList');
  const list = status.nodes || [];
  const eps = status.endpoints || [];

  if (!list.length) {
    wrap.innerHTML = `<div class="empty">${esc(t('nodes.empty'))}</div>`;
    return;
  }

  wrap.innerHTML = list.map(nr => {
    const n = nr.node;
    const h = nr.health;
    const isDown = h.status === 'down';
    const lat = h.latency_ms > 0 ? `${h.latency_ms} ms` : (isDown ? 'DOWN' : '—');
    const subMeta = [
      `${n.server}:${n.port}`,
      n.sni && n.sni !== n.server ? `sni:${n.sni}` : '',
      n.fingerprint || '',
      n.insecure ? 'insecure' : '',
      h.last_error ? h.last_error : ''
    ].filter(Boolean).join(' · ');

    const boundPorts = eps
      .filter(e => (e.endpoint.node_ids || []).includes(n.id))
      .map(e => `<span class="pill-badge mono">:${e.endpoint.port}</span>`)
      .join('');

    const badgeTxt = (n.name || 'ND').replace(/[^A-Za-z0-9]/g, '').slice(0, 2).toUpperCase() || 'ND';

    return `
      <div class="group-row clickable">
        <div class="row-leading" data-edit-node="${esc(n.id)}">
          <span class="row-icon ${isDown ? 'down' : ''}">${esc(badgeTxt)}</span>
          <div class="row-main">
            <div class="row-title">
              <span>${esc(n.name)}</span>
              ${boundPorts}
            </div>
            <div class="row-sub mono">${esc(subMeta)}</div>
          </div>
        </div>
        <div class="row-trailing">
          <span class="dot ${dotClass(h.status)}"></span>
          <span class="mono small ${isDown ? 'danger' : ''}" style="min-width:48px;text-align:right;">${esc(lat)}</span>
          <button class="ghost-text" data-probe-node="${esc(n.id)}">${esc(t('nodes.probe'))}</button>
          <button class="ghost-text" data-uri-node="${esc(n.id)}">${esc(t('nodes.copyUri'))}</button>
          <button class="ghost-text" data-edit-node="${esc(n.id)}">${esc(t('action.edit'))}</button>
          <button class="ghost-text danger" data-del-node="${esc(n.id)}">${esc(t('action.delete'))}</button>
          <span class="chev" aria-hidden="true">›</span>
        </div>
      </div>`;
  }).join('');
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
  document.getElementById('bypassPrivateChk').checked = !!rt.bypass_private;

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
  document.getElementById('ruleSetsSummary').textContent = loaded.length ? loaded.join(' · ') : '0 .srs';
}

function renderSystem() {
  const uc = status.update_config;
  const us = status.update_state;
  const hc = status.health_config;
  const ac = status.alert_config;

  document.getElementById('sysCoreVer').textContent = status.core.version || us.core_version || '—';
  document.getElementById('coreAutoChk').checked = !!uc.core_auto_update;
  document.getElementById('coreIntervalNum').value = uc.core_interval_hours || 24;
  const coreTimeText = fmtDateTime(us.core_updated_at || us.core_checked_at);
  const coreIsBundled = (status.core.binary_source || us.core_source) === 'bundled';
  document.getElementById('coreMetaLine').textContent = us.core_error || (
    coreTimeText !== '—' ? coreTimeText : (
      coreIsBundled ? (lang === 'en' ? 'Bundled · auto-updates once online' : '内置内核 · 接入节点后自动更新') : '—'
    )
  );

  document.getElementById('sysRulesCount').textContent = `${(us.rules_installed || []).length} / 3 .srs`;
  document.getElementById('rulesAutoChk').checked = !!uc.rules_auto_update;
  document.getElementById('rulesIntervalNum').value = uc.rules_interval_hours || 24;
  const rulesTimeText = fmtDateTime(us.rules_updated_at || us.rules_checked_at);
  document.getElementById('rulesMetaLine').textContent = us.rules_error || (
    rulesTimeText !== '—' ? rulesTimeText : (
      (us.rules_installed || []).length >= 3 ? (lang === 'en' ? 'Bundled · auto-updates once online' : '内置规则 · 接入节点后自动更新') : '—'
    )
  );

  document.getElementById('hInterval').value = hc.interval_sec;
  document.getElementById('hTimeout').value = hc.timeout_ms;
  document.getElementById('hFailThr').value = hc.fail_threshold;
  document.getElementById('hRecThr').value = hc.recover_threshold;
  document.getElementById('hProbeUrl').value = hc.probe_url;
  document.getElementById('hAutoRecover').checked = !!hc.auto_recover;

  document.getElementById('aDesktopChk').checked = !!ac.desktop_notify;
  document.getElementById('aCriticalChk').checked = !!ac.critical_popup;
  document.getElementById('aWebhook').value = ac.webhook_url || '';
  document.getElementById('uMirror').value = uc.github_mirror || '';

  const dns = status.dns || {};
  document.getElementById('dnsRemote').value = dns.remote_dns || 'https://1.1.1.1/dns-query';
  document.getElementById('dnsDirect').value = dns.direct_dns || 'local';
  document.getElementById('dnsStrategy').value = dns.strategy ?? 'prefer_ipv4';
  document.getElementById('dnsHijackChk').checked = !!dns.hijack_dns;
  document.getElementById('dnsResolveIPChk').checked = !!dns.resolve_for_ip_rules;
  document.getElementById('sysPlatform').textContent = `v${status.version} · ${status.os}/${status.arch} · ${status.build_mode}`;
}

async function refreshDaemonStatus() {
  try {
    const info = await api('GET', '/api/daemon/status');
    const badge = document.getElementById('daemonBadge');
    const meta = document.getElementById('daemonMetaLine');
    const warnRow = document.getElementById('daemonWarnRow');
    const warn = document.getElementById('daemonWarnLine');
    if (info.installed) {
      badge.textContent = info.reboot_ready ? (lang === 'en' ? 'Reboot ready' : '已就绪') : (lang === 'en' ? 'Installed' : '已安装');
      badge.className = 'pill-badge ' + (info.reboot_ready ? 'ok' : '');
      meta.textContent = `${info.mode || 'serve'} · ${info.running ? 'running' : 'stopped'} · ${info.service_file}`;
    } else {
      badge.textContent = lang === 'en' ? 'Not installed' : '未安装';
      badge.className = 'pill-badge';
      meta.textContent = info.service_file || '—';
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
    el.innerHTML = `<div class="empty">—</div>`;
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
  const nodeBoxes = nodes.map(nr => `
    <div class="switch-row">
      <span>${esc(nr.node.name)} <span class="mono small muted">${esc(nr.node.server)}:${nr.node.port}</span></span>
      <label class="switch">
        <input type="checkbox" name="node_ids" value="${esc(nr.node.id)}" ${(data.node_ids || []).includes(nr.node.id) ? 'checked' : ''} />
        <span class="switch-track"></span>
      </label>
    </div>`).join('');

  openModal(isEdit ? t('modal.editPort') : t('modal.addPort'), `
    <form id="epForm" class="stack-sm">
      <div class="form-grid">
        <label><span>${esc(t('form.name'))}</span><input type="text" name="name" value="${esc(data.name)}" required /></label>
        <label><span>${esc(t('form.protocol'))}</span>
          <select name="protocol">
            <option value="mixed" ${data.protocol === 'mixed' ? 'selected' : ''}>mixed (HTTP+SOCKS5)</option>
            <option value="http" ${data.protocol === 'http' ? 'selected' : ''}>http</option>
            <option value="socks5" ${data.protocol === 'socks5' ? 'selected' : ''}>socks5</option>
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
        <label class="switch"><input type="checkbox" name="enabled" ${data.enabled ? 'checked' : ''} /><span class="switch-track"></span></label>
      </div>
      <div class="switch-row">
        <span>${esc(t('form.authEnable'))}</span>
        <label class="switch"><input type="checkbox" name="auth_enabled" id="epAuthChk" ${data.auth?.enabled ? 'checked' : ''} /><span class="switch-track"></span></label>
      </div>
      <div class="form-grid ${data.auth?.enabled ? '' : 'hidden'}" id="epAuthFields">
        <label><span>${esc(t('form.username'))}</span><input type="text" name="auth_user" value="${esc(data.auth?.username || '')}" /></label>
        <label><span>${esc(isEdit ? t('form.passwordKeep') : t('form.password'))}</span><input type="password" name="auth_pass" value="" /></label>
      </div>
      ${nodes.length ? `<div class="field"><span>${esc(t('form.bindNodes'))}</span><div class="bind-list">${nodeBoxes}</div></div>` : ''}
      <div class="modal-foot">
        <button type="button" class="btn sm" onclick="closeModal()">${esc(t('action.cancel'))}</button>
        <button type="submit" class="btn sm primary">${esc(t('action.save'))}</button>
      </div>
    </form>`);

  document.getElementById('epAuthChk').addEventListener('change', e => {
    document.getElementById('epAuthFields').classList.toggle('hidden', !e.target.checked);
  });

  document.getElementById('epForm').addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.target);
    const checked = new Set(fd.getAll('node_ids'));
    const ordered = (data.node_ids || []).filter(id => checked.has(id));
    checked.forEach(id => { if (!ordered.includes(id)) ordered.push(id); });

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
        <label><span>${esc(t('form.name'))}</span><input type="text" name="name" value="${esc(data.name)}" /></label>
        <label><span>${esc(t('form.server'))}</span><input type="text" name="server" class="mono" value="${esc(data.server)}" required /></label>
        <label><span>${esc(t('form.port'))}</span><input type="number" name="port" min="1" max="65535" class="mono" value="${data.port}" required /></label>
        <label><span>${esc(isEdit ? t('form.passwordKeep') : t('form.password'))}</span><input type="password" name="password" ${isEdit ? '' : 'required'} /></label>
        <label><span>${esc(t('form.sni'))}</span><input type="text" name="sni" class="mono" value="${esc(data.sni || '')}" /></label>
        <label><span>${esc(t('form.fp'))}</span><input type="text" name="fingerprint" class="mono" value="${esc(data.fingerprint || '')}" placeholder="chrome" /></label>
      </div>
      <label class="field"><span>${esc(t('form.alpn'))}</span><input type="text" name="alpn" class="mono" value="${esc((data.alpn || []).join(','))}" placeholder="h2,http/1.1" /></label>
      <div class="switch-row">
        <span>${esc(t('form.insecure'))}</span>
        <label class="switch"><input type="checkbox" name="insecure" ${data.insecure ? 'checked' : ''} /><span class="switch-track"></span></label>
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
        <textarea name="input" class="code-area" style="min-height:150px;" required placeholder="anytls://password@host:443/?sni=host#HK-01"></textarea>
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
      toast(`+${res.count}`);
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  });
}

// Navigation & Topbar events
document.getElementById('navTabs').addEventListener('click', e => {
  const btn = e.target.closest('.tab');
  if (!btn) return;
  activeTab = btn.dataset.tab;
  document.querySelectorAll('.tab').forEach(b => b.classList.toggle('active', b === btn));
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === 'view-' + activeTab));
  if (activeTab === 'ports') requestAnimationFrame(drawFlowLines);
});

document.getElementById('themeBtn').addEventListener('click', toggleTheme);

document.getElementById('langBtn').addEventListener('click', async () => {
  const next = lang === 'zh' ? 'en' : 'zh';
  await api('PUT', '/api/language', { language: next });
  await refresh();
});

document.getElementById('routeQuickBtn').addEventListener('click', async () => {
  if (!status) return;
  const order = ['bypass_cn', 'whitelist', 'blacklist'];
  const next = order[(order.indexOf(status.routing.mode) + 1) % order.length];
  await api('PUT', '/api/routing', { ...status.routing, mode: next });
  routingDirty = false;
  await refresh();
});

document.getElementById('corePowerSwitch').addEventListener('change', async e => {
  if (!status) return;
  const wantRun = e.target.checked;
  try {
    await api('POST', wantRun ? '/api/core/start' : '/api/core/stop');
    await refresh();
  } catch (err) {
    e.target.checked = !!status.core.running;
    toast(err.message);
  }
});

document.getElementById('modalCloseBtn').addEventListener('click', closeModal);
document.getElementById('modalBackdrop').addEventListener('click', e => {
  if (e.target.id === 'modalBackdrop') closeModal();
});

document.getElementById('addPortBtn').addEventListener('click', () => showEndpointModal(null));
document.getElementById('addNodeBtn').addEventListener('click', () => showNodeModal(null));
document.getElementById('addNodeFootBtn').addEventListener('click', () => showNodeModal(null));
document.getElementById('importNodeBtn').addEventListener('click', () => showImportModal());
document.getElementById('importNodeFootBtn').addEventListener('click', () => showImportModal());

async function probeAllAction() {
  try {
    await api('POST', '/api/nodes/probe', {});
    toast(t('msg.probed'));
    await refresh();
  } catch (err) {
    toast(err.message);
  }
}
document.getElementById('topProbeBtn').addEventListener('click', probeAllAction);
document.getElementById('portsProbeBtn').addEventListener('click', probeAllAction);
document.getElementById('nodesProbeBtn').addEventListener('click', probeAllAction);
document.getElementById('criticalProbeBtn').addEventListener('click', probeAllAction);

// Topology interactions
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

// Endpoints list interactions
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
    tog.checked = !!item.endpoint.enabled;
    toast(err.message);
  }
});

// Nodes list interactions
document.getElementById('nodesList').addEventListener('click', async e => {
  const probeBtn = e.target.closest('[data-probe-node]');
  if (probeBtn) {
    await api('POST', '/api/nodes/probe', { node_id: probeBtn.dataset.probeNode });
    toast(t('msg.probed'));
    await refresh();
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
    await refresh();
    return;
  }
  const editBtn = e.target.closest('[data-edit-node]');
  if (editBtn) {
    const nr = status.nodes.find(x => x.node.id === editBtn.dataset.editNode);
    if (nr) showNodeModal(nr.node);
  }
});

// Routing handlers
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

// Settings / Update handlers (independent core & rules auto-update)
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

['hInterval', 'hTimeout', 'hFailThr', 'hRecThr', 'hProbeUrl', 'hAutoRecover', 'aDesktopChk', 'aCriticalChk', 'aWebhook', 'uMirror', 'dnsRemote', 'dnsDirect', 'dnsStrategy', 'dnsHijackChk', 'dnsResolveIPChk'].forEach(id => {
  const el = document.getElementById(id);
  if (el) el.addEventListener('input', () => { sysDirty = true; });
});

document.getElementById('saveDnsBtn').addEventListener('click', async () => {
  try {
    await api('PUT', '/api/dns', {
      remote_dns: document.getElementById('dnsRemote').value.trim(),
      direct_dns: document.getElementById('dnsDirect').value.trim(),
      strategy: document.getElementById('dnsStrategy').value,
      hijack_dns: document.getElementById('dnsHijackChk').checked,
      resolve_for_ip_rules: document.getElementById('dnsResolveIPChk').checked
    });
    sysDirty = false;
    toast(t('msg.saved'));
    await refresh();
  } catch (err) {
    toast(err.message);
  }
});

document.getElementById('daemonInstallServeBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/daemon/install', { mode: 'serve' });
    toast(t('msg.saved'));
    await refreshDaemonStatus();
  } catch (err) { toast(err.message); }
});
document.getElementById('daemonInstallAppBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/daemon/install', { mode: 'app' });
    toast(t('msg.saved'));
    await refreshDaemonStatus();
  } catch (err) { toast(err.message); }
});
document.getElementById('daemonUninstallBtn').addEventListener('click', async () => {
  try {
    await api('POST', '/api/daemon/uninstall', {});
    toast(t('msg.saved'));
    await refreshDaemonStatus();
  } catch (err) { toast(err.message); }
});

document.getElementById('updateCoreBtn').addEventListener('click', async e => {
  const btn = e.target;
  btn.disabled = true;
  btn.textContent = t('sys.updating');
  try {
    const res = await api('POST', '/api/updates/core');
    toast(res.updated ? `sing-box ${res.version}` : `${res.version} (latest)`);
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
    toast(res.updated ? `Rules updated (${res.changed.length})` : 'Rules up to date');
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
  toast(t('sys.testNotify'));
});
document.getElementById('testCriticalBtn').addEventListener('click', async () => {
  await api('POST', '/api/alerts/test', { critical: true });
  toast(t('sys.testCritical'));
});

function connectSSE() {
  const q = API_TOKEN ? `stream=1&token=${encodeURIComponent(API_TOKEN)}` : 'stream=1';
  const es = new EventSource(`/api/events?${q}`);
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
    setTimeout(connectSSE, 3000);
  };
}

refresh().then(() => {
  refreshDaemonStatus();
  connectSSE();
}).catch(err => {
  toast(err.message);
  setTimeout(connectSSE, 2000);
});
