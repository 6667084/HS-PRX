const TEXT = {
  'action.probe': '立即检测',
  'action.probeAll': '全部测速',
  'action.probing': '测速中…',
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
  'ports.metricDown': '故障端口',
  'nodes.empty': '暂无节点，点击右上角导入链接或添加节点',
  'nodes.copyUri': '链接',
  'nodes.probe': '测速',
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

let status = null;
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
  return TEXT[key] || key;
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
  toastTimer = setTimeout(() => el.classList.add('hidden'), 3200);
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
    throw new Error(data.error || `请求失败（HTTP ${resp.status}）`);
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

function formatDualLatencyInline(h) {
  const parts = [];
  if (h.latency_ms > 0) {
    parts.push(`真实 ${h.latency_ms}ms`);
  }
  if (h.tcp_ping_ms > 0) {
    parts.push(`TCP ${h.tcp_ping_ms}ms`);
  } else if (h.tcp_ping_error) {
    parts.push('TCP 不通');
  }
  return parts.join(' / ');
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

function renderDesktopChrome() {
  const desk = status.desktop || { popover_mode: true, hide_dock_icon: true, hide_menu_bar_icon: false, hide_status_bar: false };
  const shell = document.getElementById('appShell');
  shell.classList.toggle('hide-status-bar', !!desk.hide_status_bar);

  const winBtn = document.getElementById('windowModeBtn');
  if (status.build_mode === 'desktop' && status.os === 'darwin') {
    winBtn.classList.remove('hidden');
    if (desk.popover_mode && !desk.hide_menu_bar_icon) {
      winBtn.dataset.mode = 'popover';
      winBtn.title = '弹出为独立窗口';
    } else {
      winBtn.dataset.mode = 'window';
      winBtn.title = '吸附到顶部菜单栏';
    }
  } else {
    winBtn.classList.add('hidden');
  }

  document.getElementById('deskPopoverChk').checked = !!desk.popover_mode;
  document.getElementById('deskHideDockChk').checked = !!desk.hide_dock_icon;
  document.getElementById('deskHideMenuBarChk').checked = !!desk.hide_menu_bar_icon;
  document.getElementById('deskHideStatusBarChk').checked = !!desk.hide_status_bar;

  // 隐藏顶部菜单栏图标时，自动禁用“吸附顶部菜单栏”和“隐藏程序坞”，防止找不到入口
  document.getElementById('deskPopoverChk').disabled = !!desk.hide_menu_bar_icon;
  document.getElementById('deskHideDockChk').disabled = !!desk.hide_menu_bar_icon;
}

function renderAll() {
  if (!status) return;
  document.documentElement.lang = 'zh-CN';

  renderDesktopChrome();

  const hasCrit = !!(status.critical_down && status.critical_down.length > 0);
  const coreDot = document.getElementById('coreDot');
  coreDot.className = 'dot ' + (status.core.running ? (hasCrit ? 'down' : 'ok') : '');
  document.getElementById('coreVer').textContent = status.core.running
    ? (status.core.version ? `sing-box ${status.core.version}` : t('core.running'))
    : t('core.stopped');
  document.getElementById('corePowerSwitch').checked = !!status.core.running;
  document.getElementById('routeQuickBtn').textContent = t('routing.' + status.routing.mode);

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

  const nodeRowsHtml = boundIds.map((nid, idx) => {
    const nr = nodeById[nid];
    if (!nr) return '';
    const isActive = focused.active_node_id === nid && !focused.all_down;
    const isDown = nr.health.status === 'down';
    const dual = formatDualLatencyInline(nr.health);
    let stateText = t('ports.standby');
    if (isActive) {
      stateText = dual ? `${t('ports.serving')} · ${dual}` : t('ports.serving');
    } else if (isDown) {
      const tcpInfo = nr.health.tcp_ping_ms > 0 ? `TCP ${nr.health.tcp_ping_ms} ms` : (nr.health.tcp_ping_error ? 'TCP 不通' : '');
      const reason = nr.health.last_error || tcpInfo;
      stateText = reason ? `${t('ports.down')} · ${reason}` : t('ports.down');
    } else if (dual) {
      stateText = `${t('ports.standby')} · ${dual}`;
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
      ${unboundNodes.map(nr => `<option value="${esc(nr.node.id)}">${esc(nr.node.name)}</option>`).join('')}
    </select>` : '';

  document.getElementById('flowNodes').innerHTML =
    (nodeRowsHtml || `<div class="empty">${esc(t('ports.noNodes'))}</div>`) + bindSelect;

  const activeNr = focused.active_node_id ? nodeById[focused.active_node_id] : null;
  let leadLine = t('ports.noNodes');
  if (focused.all_down) {
    leadLine = `${fep.name} (:${fep.port}) · ${t('ports.allDown')}`;
  } else if (activeNr) {
    const dual = formatDualLatencyInline(activeNr.health);
    const l = dual ? `（${dual}）` : '';
    leadLine = `${fep.name} (:${fep.port}) 当前由 ${activeNr.node.name}${l} 承载流量`;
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

  document.getElementById('portsList').innerHTML = eps.map(item => {
    const ep = item.endpoint;
    const isLan = ep.listen === '0.0.0.0' || ep.listen === '::';
    const rawHost = isLan ? '127.0.0.1' : ep.listen;
    const hostForCopy = rawHost.includes(':') ? `[${rawHost}]` : rawHost;
    const authPrefix = ep.auth?.enabled ? `${encodeURIComponent(ep.auth.username)}:<密码>@` : '';
    const httpUrl = `http://${authPrefix}${hostForCopy}:${ep.port}`;
    const socksUrl = `socks5h://${authPrefix}${hostForCopy}:${ep.port}`;

    const protoIcon = ep.protocol === 'http' ? 'HTTP' : (ep.protocol === 'socks5' ? 'S5' : '混合');
    const dCls = !ep.enabled ? '' : (item.all_down ? 'down' : (item.active_node_id ? 'ok' : 'warn'));
    const activeName = item.active_node_name || (item.all_down ? t('ports.allDown') : t('ports.noNodes'));
    const subParts = [
      protoLabel(ep.protocol),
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
          ${ep.protocol !== 'socks5' ? `<button class="copy-pill" data-copy="${esc(httpUrl)}" title="复制 HTTP 代理地址">HTTP</button>` : ''}
          ${ep.protocol !== 'http' ? `<button class="copy-pill" data-copy="${esc(socksUrl)}" title="复制 SOCKS5 代理地址（防 DNS 泄露）">SOCKS5</button>` : ''}
          <button class="ghost-text" data-edit-ep="${esc(ep.id)}">${esc(t('action.edit'))}</button>
          <button class="ghost-text danger" data-del-ep="${esc(ep.id)}">${esc(t('action.delete'))}</button>
          <label class="switch" data-stop-prop="1" title="启用 / 停用该代理端口">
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
    const realFailed = isDown || (h.latency_ms === 0 && !!h.last_error);
    const tcpFailed = h.tcp_ping_ms === 0 && !!h.tcp_ping_error;

    const realText = h.latency_ms > 0 ? `${h.latency_ms} ms` : (realFailed ? '故障' : '—');
    const tcpText = h.tcp_ping_ms > 0 ? `${h.tcp_ping_ms} ms` : (tcpFailed ? '不通' : '—');
    const realCls = latencyTierClass(h.latency_ms, realFailed);
    const tcpCls = latencyTierClass(h.tcp_ping_ms, tcpFailed);

    const errNotes = [h.last_error, (!h.last_error || h.last_error !== h.tcp_ping_error) ? h.tcp_ping_error : ''].filter(Boolean).join(' · ');
    const subMeta = [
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

    const badgeTxt = (n.name || '节点').replace(/[^\u4e00-\u9fa5A-Za-z0-9]/g, '').slice(0, 2).toUpperCase() || '节点';

    return `
      <div class="group-row clickable">
        <div class="row-leading" data-edit-node="${esc(n.id)}">
          <span class="row-icon ${isDown ? 'down' : ''}">${esc(badgeTxt)}</span>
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
            <span class="lat-pill ${realCls}" title="经 AnyTLS 节点转发访问探测地址的端到端真实代理延迟${h.last_error ? '：' + h.last_error : ''}">
              <span class="lat-k">真实</span>${esc(realText)}
            </span>
            <span class="lat-pill ${tcpCls}" title="本机直连节点服务器端口的 TCP 握手延迟${h.tcp_ping_error ? '：' + h.tcp_ping_error : ''}">
              <span class="lat-k">TCP</span>${esc(tcpText)}
            </span>
          </div>
          <button class="ghost-text" data-probe-node="${esc(n.id)}" title="测试真实延迟与 TCP Ping">${esc(t('nodes.probe'))}</button>
          <button class="ghost-text" data-uri-node="${esc(n.id)}" title="复制 anytls:// 节点链接">${esc(t('nodes.copyUri'))}</button>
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
  document.getElementById('ruleSetsSummary').textContent = loaded.length ? `已加载 ${loaded.length} 套规则` : '未加载规则集';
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
    coreTimeText !== '—' ? `最近检查：${coreTimeText}` : (
      coreIsBundled ? '内置内核 · 接入节点后自动更新' : '—'
    )
  );

  document.getElementById('sysRulesCount').textContent = `${(us.rules_installed || []).length} / 3 套`;
  document.getElementById('rulesAutoChk').checked = !!uc.rules_auto_update;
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
  document.getElementById('hAutoRecover').checked = !!hc.auto_recover;

  document.getElementById('aDesktopChk').checked = !!ac.desktop_notify;
  document.getElementById('aCriticalChk').checked = !!ac.critical_popup;
  document.getElementById('aWebhook').value = ac.webhook_url || '';
  document.getElementById('uMirror').value = uc.github_mirror || '';

  const dns = status.dns || {};
  document.getElementById('dnsDirect').value = dns.direct_dns || 'local';
  document.getElementById('dnsStrategy').value = dns.strategy ?? 'prefer_ipv4';
  document.getElementById('dnsCacheCapNum').value = dns.cache_capacity || 8192;
  document.getElementById('dnsAutoFailoverChk').checked = dns.auto_failover !== false;
  document.getElementById('dnsOptimisticChk').checked = dns.optimistic_cache !== false;
  document.getElementById('dnsHijackChk').checked = !!dns.hijack_dns;
  document.getElementById('dnsResolveIPChk').checked = !!dns.resolve_for_ip_rules;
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
      latCls = 'bad';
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

// 导航与顶栏交互
document.getElementById('navTabs').addEventListener('click', e => {
  const btn = e.target.closest('.tab');
  if (!btn) return;
  activeTab = btn.dataset.tab;
  document.querySelectorAll('.tab').forEach(b => b.classList.toggle('active', b === btn));
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === 'view-' + activeTab));
  if (activeTab === 'ports') requestAnimationFrame(drawFlowLines);
  if (activeTab === 'system') {
    refreshDaemonStatus();
    refreshNotifyPermission();
  }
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

document.getElementById('windowModeBtn').addEventListener('click', async () => {
  if (!status) return;
  const cur = status.desktop || { popover_mode: true, hide_dock_icon: true, hide_menu_bar_icon: false, hide_status_bar: false };
  const wantPopover = !(cur.popover_mode && !cur.hide_menu_bar_icon);
  await saveDesktopConfig({
    popover_mode: wantPopover,
    hide_menu_bar_icon: false
  });
});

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

document.getElementById('routeQuickBtn').addEventListener('click', async () => {
  if (!status) return;
  const order = ['bypass_cn', 'whitelist', 'blacklist'];
  const next = order[(order.indexOf(status.routing.mode) + 1) % order.length];
  await api('PUT', '/api/routing', { ...status.routing, mode: next });
  routingDirty = false;
  toast(`已切换至「${t('routing.' + next)}」模式`);
  await refresh();
});

document.getElementById('corePowerSwitch').addEventListener('change', async e => {
  if (!status) return;
  const wantRun = e.target.checked;
  try {
    await api('POST', wantRun ? '/api/core/start' : '/api/core/stop');
    toast(wantRun ? '代理内核已启动' : '代理内核已停止');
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

async function probeAllAction() {
  toast('正在检测全部节点（真实延迟 + TCP Ping）…');
  try {
    await api('POST', '/api/nodes/probe', {});
    await refresh();
    const list = (status && status.nodes) || [];
    const okCount = list.filter(x => x.health.status === 'healthy').length;
    toast(`全部测速完成：${okCount}/${list.length} 个节点在线`);
  } catch (err) {
    toast(err.message);
  }
}
document.getElementById('topProbeBtn').addEventListener('click', probeAllAction);
document.getElementById('portsProbeBtn').addEventListener('click', probeAllAction);
document.getElementById('nodesProbeBtn').addEventListener('click', probeAllAction);
document.getElementById('criticalProbeBtn').addEventListener('click', probeAllAction);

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
    tog.checked = !!item.endpoint.enabled;
    toast(err.message);
  }
});

// 节点列表交互（单节点真实延迟 + TCP Ping 测速）
document.getElementById('nodesList').addEventListener('click', async e => {
  const probeBtn = e.target.closest('[data-probe-node]');
  if (probeBtn) {
    const nodeId = probeBtn.dataset.probeNode;
    const nr = (status.nodes || []).find(x => x.node.id === nodeId);
    const nodeName = nr ? nr.node.name : nodeId;
    probeBtn.disabled = true;
    probeBtn.textContent = t('action.probing');
    try {
      const res = await api('POST', '/api/nodes/probe', { node_id: nodeId });
      const st = res.status || {};
      const realPart = st.latency_ms > 0 ? `真实 ${st.latency_ms} ms` : `真实失败（${st.last_error || res.error || '不可达'}）`;
      const tcpPart = st.tcp_ping_ms > 0 ? `TCP ${st.tcp_ping_ms} ms` : (st.tcp_ping_error ? `TCP 失败（${st.tcp_ping_error}）` : 'TCP —');
      toast(`${nodeName}：${realPart} · ${tcpPart}`);
      await refresh();
    } catch (err) {
      toast(err.message);
    } finally {
      probeBtn.disabled = false;
      probeBtn.textContent = t('nodes.probe');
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
      // Poll until the newly launched HS-PRX version comes back online, then reload the UI cleanly.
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
  refreshNotifyPermission();
  connectSSE();
}).catch(err => {
  toast(err.message);
  setTimeout(connectSSE, 2000);
});
