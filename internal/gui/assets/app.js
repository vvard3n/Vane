import {
  ACCENTS,
  ICONS,
  applyThemeAndPrefs,
  closeMenus,
  closeModal,
  copyText,
  esc,
  formatBytes,
  formatUptime,
  highlightINI,
  openMenu,
  openModal,
  pasteText,
  passwordFreshness,
  renderSegsHTML,
  showToast,
  splitBytes,
  splitRate,
} from './ui.js';
import { setLang, t } from './i18n.js';

const params = new URLSearchParams(window.location.search);
const isPanel = params.get('mode') === 'panel';

const VIEWS = {
  activity:   { group: '观测',      title: '活动' },
  connection: { group: '隧道与分流', title: '连接' },
  rules:      { group: '隧道与分流', title: '规则' },
  proxy:      { group: '集成与诊断', title: '代理配置' },
  logs:       { group: '集成与诊断', title: '日志' },
  settings:   { group: '设置',      title: '常规' },
};

const state = {
  meta: { version: '0.2.0', os: 'darwin', mode: 'desktop', on_top: false },
  view: params.get('view') || 'activity',
  visible: true,
  busy: false,
  config: null,
  status: { state: 'disconnected', proxy: { active_conns: 0, vpn_conns: 0, direct_conns: 0, bytes_up: 0, bytes_down: 0, listen_addr: '127.0.0.1:10808' } },
  interfaces: [],
  logs: [],
  lastLogId: 0,
  proxySnippet: '',

  // Live traffic rate tracking
  lastSampleAt: 0,
  lastUpBytes: 0,
  lastDownBytes: 0,
  upRate: 0,
  downRate: 0,
  upHistory: new Array(28).fill(0),
  downHistory: new Array(28).fill(0),

  // Local UI state
  trafficTab: 'domains',
  activityConnsExpanded: false,
  panelConnsExpanded: false,
  ruleSearch: '',
  ruleShowAdd: false,
  ruleSelectedIdx: -1,
  ruleDraftType: 'DOMAIN-SUFFIX',
  ruleDraftVal: '',
  ruleDraftPolicy: '',
  ruleDraftComment: '',
  ruleEditIdx: -1,
  ruleEditDraft: { type: '', value: '', policy: '', comment: '' },
  ruleSets: {},
  ruleSetsRefreshing: new Set(),
  ruleSetsBusy: false,
  logFilter: '',
  logLevel: 'ALL',
  logAutoScroll: true,

  // Tray panel inline quick password state
  panelShowPwd: false,
  panelPwdVal: '',
  panelPwdPlain: false,

  // Settings shell state
  settingsTab: 'general',
  settingsMenuOpen: false,
  settingsQuery: '',
  settingsAdvOpen: false,
  fonts: { loaded: false, available: false, families: [] },
  autostart: { supported: false, state: 'off', busy: false },
  about: null,
  updateCheck: { checking: false, status: '', latest: '', url: '', error: '' },
};

let pollTimer = null;

// ---- API Helpers ----

async function api(method, path, body = undefined) {
  const opts = { method, headers: {} };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  const text = await res.text();
  let data = {};
  if (text) {
    try { data = JSON.parse(text); } catch { data = { error: text }; }
  }
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return data;
}

function activeProfile() {
  const list = state.config?.profiles || [];
  return list.find((p) => p.id === state.config?.active_profile_id) || list[0] || null;
}

function profileNameById(id) {
  const list = state.config?.profiles || [];
  if (id) {
    const found = list.find((p) => p.id === id);
    if (found?.name) return found.name;
  }
  const def = activeProfile();
  return def?.name || def?.server || '未配置';
}

function connStatus(pid) {
  const list = state.status?.connections || [];
  return list.find((c) => c.profile_id === pid) || { state: 'disconnected' };
}

function isProfileLive(pid) {
  const s = connStatus(pid).state;
  return s === 'connecting' || s === 'connected' || s === 'error';
}

function onlineConnectionCount() {
  return (state.status?.connections || []).filter((c) => c.state === 'connected').length;
}

function partitionProfiles(expanded) {
  const profiles = state.config?.profiles || [];
  const primary = [];
  const extra = [];
  const activeId = state.config?.active_profile_id || '';
  for (const p of profiles) {
    if (isProfileLive(p.id)) {
      primary.push(p);
    } else {
      extra.push(p);
    }
  }
  if (primary.length === 0 && profiles.length > 0) {
    const defIdx = extra.findIndex((p) => p.id === activeId);
    const pickIdx = defIdx >= 0 ? defIdx : 0;
    primary.push(extra.splice(pickIdx, 1)[0]);
  }
  return {
    primary,
    extra,
    visible: expanded ? [...primary, ...extra] : primary,
  };
}

function activeProfileName() {
  const p = activeProfile();
  if (p?.name) return p.name;
  if (state.status?.active_profile_name) return state.status.active_profile_name;
  return state.config?.server || '未配置';
}

function normalizeProtocol(proto) {
  return String(proto || '').toLowerCase() === 'anyconnect' ? 'anyconnect' : 'ikev2';
}

function protocolLabel(proto) {
  return normalizeProtocol(proto) === 'anyconnect' ? 'AnyConnect' : 'IKEv2';
}

function profileSupportsPassword(p) {
  if (!p) return false;
  if (normalizeProtocol(p.protocol) === 'anyconnect') {
    return !String(p.cookie || '').trim();
  }
  return p.auth_mode !== 'psk';
}

function activeProtocolLabel() {
  return protocolLabel(state.status?.active_protocol || activeProfile()?.protocol);
}

function statusText(st = state.status?.state) {
  if (st === 'connected') return '已连接';
  if (st === 'connecting') return '正在握手...';
  if (st === 'error') return '连接失败';
  return '未连接';
}

function ifaceLabel(name) {
  if (!name) return '自动';
  const match = state.interfaces.find((i) => i.name === name);
  if (!match) return name;
  return `${match.display_name} (${match.name})`;
}

function ifaceFullLabel(iface) {
  const ip = iface.ipv4_addrs?.[0];
  return ip ? `${iface.display_name} (${iface.name}) — ${ip}` : `${iface.display_name} (${iface.name})`;
}

function isTunnelActive() {
  return state.status.state === 'connected' || state.status.state === 'connecting';
}

// ---- Core Actions ----

async function loadConfig() {
  state.config = await api('GET', '/api/config');
  setLang(state.config.lang || 'system');
  applyThemeAndPrefs(state.config);
  applyStaticI18n();
}

async function saveConfig(nextCfg = state.config, { notice = '配置已保存' } = {}) {
  state.busy = true;
  try {
    state.config = await api('PUT', '/api/config', nextCfg);
    setLang(state.config.lang || 'system');
    applyThemeAndPrefs(state.config);
    applyStaticI18n();
    if (notice) showToast(t(notice), 'ok');
    await Promise.all([refreshStatus(), refreshProxySnippet()]);
    render();
    return true;
  } catch (err) {
    showToast(t('保存失败：{err}', { err: err.message }), 'err', 4200);
    return false;
  } finally {
    state.busy = false;
  }
}

async function toggleConnection() {
  if (state.busy) return;
  state.busy = true;
  render();
  try {
    const multi = (state.config?.profiles || []).length > 1;
    const pLabel = activeProtocolLabel();
    if (isTunnelActive()) {
      state.status = await api('POST', '/api/disconnect');
      showToast(multi ? t('已断开全部隧道') : `已断开 ${pLabel} 隧道`, 'ok');
    } else {
      state.status = await api('POST', '/api/connect');
      showToast(multi ? t('正在建立隧道连接...') : `正在建立 ${pLabel} 连接...`, 'ok');
    }
  } catch (err) {
    showToast(err.message, 'err', 4500);
  } finally {
    state.busy = false;
    render();
  }
}

async function setProfileConnected(id, on, { reconnect = false } = {}) {
  if (state.busy) return;
  state.busy = true;
  render();
  try {
    const path = on ? '/api/profiles/connect' : '/api/profiles/disconnect';
    const body = on ? { id, reconnect } : { id };
    const resp = await api('POST', path, body);
    if (state.config && resp.config) {
      state.config.profiles = resp.config.profiles;
      state.config.active_profile_id = resp.config.active_profile_id;
    }
    if (resp.status) state.status = resp.status;
    const p = (state.config?.profiles || []).find((x) => x.id === id);
    showToast(
      on
        ? (reconnect ? `正在重连「${p?.name || '配置'}」...` : `正在连接「${p?.name || '配置'}」...`)
        : `已断开「${p?.name || '配置'}」`,
      'ok'
    );
    await refreshProxySnippet();
    render();
  } catch (err) {
    showToast(`${on ? '连接' : '断开'}失败：${err.message}`, 'err', 4500);
  } finally {
    state.busy = false;
    render();
  }
}

async function activateProfile(id, reconnect = false) {
  if (state.busy) return;
  state.busy = true;
  try {
    const resp = await api('POST', '/api/profiles/activate', { id, reconnect });
    state.config = resp.config;
    state.status = resp.status;
    const p = state.config.profiles.find((x) => x.id === id);
    showToast(reconnect ? `已设为默认连接并连接「${p?.name || '配置'}」` : `已设为默认连接「${p?.name || '配置'}」`, 'ok');
    await refreshProxySnippet();
    render();
  } catch (err) {
    showToast(`切换配置失败：${err.message}`, 'err', 4000);
  } finally {
    state.busy = false;
  }
}

async function updatePassword(profileID, password, reconnect) {
  if (!password) {
    showToast('密码不能为空', 'err');
    return false;
  }
  state.busy = true;
  try {
    const targetID = profileID || state.config.active_profile_id;
    const resp = await api('POST', '/api/profiles/password', {
      id: targetID,
      password,
      reconnect,
    });
    state.config = resp.config;
    state.status = resp.status;
    const target = state.config.profiles.find((x) => x.id === targetID);
    const isTargetActive = isProfileLive(targetID);
    showToast(
      reconnect && isTargetActive ? `「${target?.name || '配置'}」密码已更新，正在重连...` : `「${target?.name || '配置'}」密码已更新`,
      'ok'
    );
    render();
    return true;
  } catch (err) {
    showToast(`更新密码失败：${err.message}`, 'err', 4200);
    return false;
  } finally {
    state.busy = false;
  }
}

async function setRoutingMode(mode) {
  if (!state.config || state.config.routing_mode === mode) return;
  state.config.routing_mode = mode;
  const notice =
    mode === 'global'
      ? '已切换为全局模式（G）'
      : mode === 'split_rules'
      ? '已切换为内置规则分流（R）'
      : '已切换为外部代理分流（E）';
  await saveConfig(state.config, { notice });
}

async function resetStats() {
  try {
    state.status = await api('POST', '/api/stats/reset');
    state.lastUpBytes = 0;
    state.lastDownBytes = 0;
    state.upRate = 0;
    state.downRate = 0;
    state.upHistory.fill(0);
    state.downHistory.fill(0);
    showToast('已重置统计计数器', 'ok');
    render();
  } catch (err) {
    showToast(err.message, 'err');
  }
}

async function refreshInterfaces() {
  try {
    state.interfaces = await api('GET', '/api/interfaces');
  } catch {}
}

async function refreshProxySnippet() {
  try {
    const resp = await api('GET', '/api/proxy-config');
    state.proxySnippet = resp.snippet || '';
  } catch {}
}

async function refreshRuleSetStatuses() {
  try {
    const resp = await api('GET', '/api/rulesets');
    if (resp && resp.rulesets && typeof resp.rulesets === 'object') {
      state.ruleSets = resp.rulesets;
    }
  } catch {}
}

async function refreshRuleSets(url = '', force = true) {
  const key = url || '__all__';
  if (url) state.ruleSetsRefreshing.add(url);
  else state.ruleSetsBusy = true;
  if (state.view === 'rules') renderRules();
  try {
    const resp = await api('POST', '/api/rulesets/refresh', { url, force });
    if (resp && resp.rulesets && typeof resp.rulesets === 'object') {
      state.ruleSets = resp.rulesets;
    }
    const errs = resp?.errors || {};
    const errKeys = Object.keys(errs);
    if (errKeys.length > 0) {
      const msg = url ? (errs[url] || errs[errKeys[0]]) : t('{n} 个规则集刷新失败', { n: errKeys.length });
      showToast(t('规则集刷新失败：{err}', { err: msg }), 'err', 4500);
    } else if (url) {
      const count = state.ruleSets[url]?.rule_count ?? 0;
      showToast(t('规则集已更新（{n} 条规则）', { n: count }), 'ok');
    } else if (key === '__all__') {
      showToast(t('规则集已刷新'), 'ok');
    }
    return resp;
  } catch (err) {
    showToast(t('规则集刷新失败：{err}', { err: err.message }), 'err', 4500);
    return null;
  } finally {
    if (url) state.ruleSetsRefreshing.delete(url);
    else state.ruleSetsBusy = false;
    if (state.view === 'rules') renderRules();
  }
}

function stripOuterQuotes(s) {
  const t = String(s || '').trim();
  if (t.length >= 2 && ((t[0] === '"' && t[t.length - 1] === '"') || (t[0] === "'" && t[t.length - 1] === "'"))) {
    return t.slice(1, -1).trim();
  }
  return t;
}

function isValidHttpUrl(raw) {
  try {
    const u = new URL(raw);
    return (u.protocol === 'http:' || u.protocol === 'https:') && !!u.host;
  } catch {
    return false;
  }
}

function parseRuleDraft(draftType, rawVal, rawComment, draftPolicy, profiles, activeProfileId) {
  let type = String(draftType || 'DOMAIN-SUFFIX').toUpperCase().trim();
  let value = String(rawVal || '').trim();
  let comment = String(rawComment || '').trim();
  let policy = draftPolicy || activeProfileId;

  // Support pasting a full rule line such as:
  // RULE-SET,https://raw.githubusercontent.com/.../tiger.list,"set name"
  const m = value.match(/^(RULE-SET|DOMAIN-SUFFIX|DOMAIN-KEYWORD|DOMAIN|IP-CIDR6|IP-CIDR)\s*,\s*(.+)$/i);
  if (m) {
    type = m[1].toUpperCase();
    const rest = m[2];
    const parts = [];
    let cur = '';
    let quote = '';
    for (let i = 0; i < rest.length; i++) {
      const ch = rest[i];
      if (quote) {
        if (ch === quote) quote = '';
        else cur += ch;
      } else if (ch === '"' || ch === "'") {
        quote = ch;
      } else if (ch === ',') {
        parts.push(cur.trim());
        cur = '';
      } else {
        cur += ch;
      }
    }
    parts.push(cur.trim());
    value = stripOuterQuotes(parts[0] || '');
    const third = stripOuterQuotes(parts[1] || '');
    if (third) {
      const matched = (profiles || []).find((p) => p.name === third);
      if (matched) {
        policy = matched.id;
      } else if (!comment) {
        comment = third;
      }
    }
  } else {
    value = stripOuterQuotes(value);
  }

  return { type, value, comment, policy };
}

function formatRuleSetTime(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  return `${hh}:${mm}`;
}

function renderRuleSetMeta(url) {
  if (state.ruleSetsRefreshing.has(url) || (state.ruleSetsBusy && state.config?.rules?.some((r) => r.type === 'RULE-SET' && r.value === url && r.enabled))) {
    return `<div class="rule-meta">${esc(t('正在同步规则集...'))}</div>`;
  }
  const st = state.ruleSets[url];
  if (!st) {
    return `<div class="rule-meta">${esc(t('尚未同步'))}</div>`;
  }
  const parts = [];
  if (st.updated_at) {
    const timeStr = formatRuleSetTime(st.updated_at);
    const label = st.from_cache
      ? t('{n} 条规则 · 缓存于 {time}', { n: st.rule_count || 0, time: timeStr })
      : t('{n} 条规则 · 更新于 {time}', { n: st.rule_count || 0, time: timeStr });
    parts.push(`<span class="ok">${esc(label)}</span>`);
  } else if (!st.last_error) {
    parts.push(esc(t('尚未同步')));
  }
  if (st.skipped_count > 0) {
    parts.push(esc(t('已忽略 {n} 条不支持规则', { n: st.skipped_count })));
  }
  if (st.last_error) {
    parts.push(`<span class="err">${esc(t('拉取失败：{err}', { err: st.last_error }))}</span>`);
  }
  return `<div class="rule-meta">${parts.join(' · ')}</div>`;
}

async function refreshStatus() {
  try {
    const st = await api('GET', '/api/status');
    const now = Date.now();
    const up = Number(st.proxy?.bytes_up) || 0;
    const down = Number(st.proxy?.bytes_down) || 0;
    if (state.lastSampleAt > 0) {
      const dt = (now - state.lastSampleAt) / 1000;
      if (dt > 0.25) {
        const du = up >= state.lastUpBytes ? up - state.lastUpBytes : 0;
        const dd = down >= state.lastDownBytes ? down - state.lastDownBytes : 0;
        state.upRate = du / dt;
        state.downRate = dd / dt;
        state.upHistory.push(state.upRate);
        if (state.upHistory.length > 28) state.upHistory.shift();
        state.downHistory.push(state.downRate);
        if (state.downHistory.length > 28) state.downHistory.shift();
      }
    }
    state.lastSampleAt = now;
    state.lastUpBytes = up;
    state.lastDownBytes = down;
    state.status = st;
  } catch {}
}

async function refreshLogs() {
  try {
    const entries = await api('GET', `/api/logs?since=${state.lastLogId}`);
    if (Array.isArray(entries) && entries.length > 0) {
      state.logs.push(...entries);
      if (state.logs.length > 600) state.logs = state.logs.slice(-600);
      state.lastLogId = entries[entries.length - 1].id;
      return true;
    }
  } catch {}
  return false;
}

async function loadFonts() {
  try {
    const data = await api('GET', '/api/ui/fonts');
    state.fonts = {
      loaded: true,
      available: !!data.available,
      families: Array.isArray(data.families) ? data.families : [],
    };
  } catch {
    state.fonts = { loaded: true, available: false, families: [] };
  }
}

async function loadAutostart() {
  try {
    const data = await api('GET', '/api/ui/autostart');
    state.autostart = {
      supported: !!data.supported,
      state: data.state || 'off',
      busy: false,
    };
  } catch {
    state.autostart = { supported: false, state: 'off', busy: false };
  }
}

async function loadAbout() {
  try {
    state.about = await api('GET', '/api/ui/about');
  } catch {}
}

function applyStaticI18n() {
  if (isPanel) return;
  const navMap = {
    activity: '活动',
    connection: '连接',
    rules: '规则',
    proxy: '代理配置',
    logs: '日志',
    settings: '设置',
  };
  document.querySelectorAll('#nav button[data-view], #prefs').forEach((btn) => {
    const span = btn.querySelector('span');
    if (span && navMap[btn.dataset.view]) span.textContent = t(navMap[btn.dataset.view]);
  });
  const gls = document.querySelectorAll('#nav .nav-gl');
  if (gls[0]) gls[0].textContent = t('隧道与分流');
  if (gls[1]) gls[1].textContent = t('集成与诊断');
  const subGen = document.querySelector('#settingsSub button[data-set-tab="general"] span');
  if (subGen) subGen.textContent = t('常规');
  const subAbout = document.querySelector('#settingsSub button[data-set-tab="about"] span');
  if (subAbout) subAbout.textContent = t('关于');

  const setTitle = (id, key) => {
    const el = document.getElementById(id);
    if (el) el.title = t(key);
  };
  setTitle('sideToggle', '收起或展开侧边栏');
  setTitle('topSideToggle', '展开侧边栏');
  setTitle('refreshBtn', '刷新状态与网卡');
  setTitle('pinBtn', '窗口置顶');
  setTitle('winclose', '隐藏窗口');
  setTitle('sideGw', '查看活动与本地代理状态');
  document.querySelector('#wincap button[data-cap="min"]')?.setAttribute('title', t('最小化'));
  document.querySelector('#wincap button[data-cap="max"]')?.setAttribute('title', t('最大化'));
  document.querySelector('#wincap button[data-cap="close"]')?.setAttribute('title', t('隐藏到托盘'));

  const findEl = document.getElementById('setFind');
  if (findEl) {
    findEl.placeholder = t('查找设置');
    findEl.setAttribute('aria-label', t('查找设置'));
  }
  updateCrumb();
  updateSidebarGateway();
}

function updateCrumb() {
  const crumb = document.getElementById('crumb');
  if (!crumb) return;
  if (state.view === 'settings') {
    const subTitle = state.settingsTab === 'about' ? t('关于') : t('常规');
    crumb.innerHTML = `<span>${esc(t('设置'))}</span><i>/</i><b>${esc(subTitle)}</b>`;
    return;
  }
  const meta = VIEWS[state.view] || VIEWS.activity;
  crumb.innerHTML = `<span>${esc(t(meta.group))}</span><i>/</i><b>${esc(t(meta.title))}</b>`;
}

function syncSettingsSubUI() {
  const prefsBtn = document.getElementById('prefs');
  const sub = document.getElementById('settingsSub');
  const inSettings = state.view === 'settings';
  const showSub = inSettings && state.settingsMenuOpen;
  if (sub) sub.hidden = !showSub;
  if (prefsBtn) {
    prefsBtn.classList.toggle('sub-open', showSub);
    prefsBtn.setAttribute('aria-expanded', showSub ? 'true' : 'false');
    // When submenu is open, highlight the active child instead of putting double white cards.
    prefsBtn.classList.toggle('on', inSettings && !showSub);
  }
  document.querySelectorAll('#settingsSub button[data-set-tab]').forEach((btn) => {
    const on = inSettings && btn.dataset.setTab === state.settingsTab;
    btn.classList.toggle('on', on);
    if (on) btn.setAttribute('aria-current', 'page');
    else btn.removeAttribute('aria-current');
  });
  const findWrap = document.getElementById('setFindWrap');
  if (findWrap) findWrap.hidden = !inSettings;
}

// ---- Navigation & Polling ----

function navigate(view) {
  if (!VIEWS[view]) view = 'activity';
  const enteringSettings = view === 'settings' && state.view !== 'settings';
  if (view !== 'settings') {
    state.settingsMenuOpen = false;
    state.settingsQuery = '';
    const findEl = document.getElementById('setFind');
    if (findEl) findEl.value = '';
  } else if (enteringSettings) {
    state.settingsMenuOpen = true;
  }
  state.view = view;
  closeMenus();

  document.querySelectorAll('#nav button[data-view]').forEach((btn) => {
    const on = btn.dataset.view === view;
    btn.classList.toggle('on', on);
    if (on) btn.setAttribute('aria-current', 'page');
    else btn.removeAttribute('aria-current');
  });
  syncSettingsSubUI();

  Object.keys(VIEWS).forEach((k) => {
    const el = document.getElementById(`view-${k}`);
    if (el) el.hidden = k !== view;
  });

  updateCrumb();

  if (view === 'proxy') refreshProxySnippet().then(renderProxy);
  if (view === 'logs') refreshLogs().then(renderLogs);
  if (view === 'connection' || view === 'rules') refreshInterfaces().then(render);
  if (view === 'rules') refreshRuleSetStatuses().then(() => { if (state.view === 'rules') renderRules(); });
  if (view === 'settings') {
    const jobs = [];
    if (!state.fonts.loaded) jobs.push(loadFonts());
    jobs.push(loadAutostart());
    jobs.push(loadAbout());
    Promise.all(jobs).then(() => {
      if (state.view === 'settings') renderSettings();
    });
  }
  render();
}

function schedulePoll() {
  if (pollTimer) clearInterval(pollTimer);
  if (!state.visible) {
    // Stop frequent polling while window/panel is hidden
    return;
  }
  pollTimer = setInterval(async () => {
    if (!state.visible) return;
    await refreshStatus();
    if (!isPanel && state.view === 'logs') {
      if (await refreshLogs()) renderLogs();
    } else if (isPanel) {
      renderPanel();
    } else {
      updateSidebarGateway();
      if (state.view === 'activity') renderActivity();
      else if (state.view === 'connection') renderConnection();
      else if (state.view === 'rules') renderRulesHeaderProbe();
    }
  }, 1000);
}

// Exposed hooks for Wails v3 native host
window.ikev2Navigate = (view) => navigate(view);
window.ikev2SyncConfig = async () => {
  await loadConfig();
  await Promise.all([refreshStatus(), refreshRuleSetStatuses()]);
  render();
};
window.ikev2WindowVisibility = async (visible) => {
  state.visible = !!visible;
  if (state.visible) {
    await loadConfig();
    await Promise.all([refreshStatus(), refreshRuleSetStatuses()]);
    if (!isPanel && state.view === 'logs') await refreshLogs();
    render();
    schedulePoll();
  } else {
    closeMenus();
    schedulePoll();
  }
};

// ---- Sidebar Gateway Foot ----

function updateSidebarGateway() {
  const gw = document.getElementById('sideGw');
  if (!gw || !state.config) return;
  const addr = state.status.proxy?.listen_addr || state.config.listen_addr || '127.0.0.1:10808';
  let mod = 'off';
  if (state.status.state === 'connected') mod = 'on';
  else if (state.status.state === 'connecting') mod = 'connecting';
  else if (state.status.state === 'error') mod = 'error';
  const nextClass = `side-gw ${mod}`;
  if (gw.className !== nextClass) gw.className = nextClass;
  const label = gw.querySelector('span');
  const nextText = `${t('代理')} ${addr}`;
  if (label && label.textContent !== nextText) label.textContent = nextText;
}

// ---- Render Views ----

function render() {
  if (!state.config) return;
  if (isPanel) {
    renderPanel();
    return;
  }
  updateSidebarGateway();
  if (state.view === 'activity') renderActivity();
  else if (state.view === 'connection') renderConnection();
  else if (state.view === 'rules') renderRules();
  else if (state.view === 'proxy') renderProxy();
  else if (state.view === 'logs') renderLogs();
  else if (state.view === 'settings') renderSettings();
}

// 1. Activity View (Magpie Gateway Card + 4-Col KPI Strip + Rate Charts + Traffic Stat List)
function buildActivityBarsHTML(count) {
  return new Array(count).fill('<div class="chart-bar"><i></i></div>').join('');
}

function patchActivityBars(container, history, maxVal, colorVar) {
  if (!container) return;
  const bars = container.querySelectorAll('.chart-bar > i');
  for (let i = 0; i < bars.length; i++) {
    const v = history[i] || 0;
    const pct = Math.max(4, Math.round((v / maxVal) * 100));
    const el = bars[i];
    el.style.height = `${pct}%`;
    el.style.background = colorVar;
    el.style.opacity = v > 0 ? '.72' : '.16';
  }
}

function patchActivityLive(root) {
  const st = state.status;
  const listenAddr = st.proxy?.listen_addr || state.config.listen_addr;
  const protoLbl = activeProtocolLabel();
  const connected = st.state === 'connected';
  const up = Number(st.proxy?.bytes_up) || 0;
  const down = Number(st.proxy?.bytes_down) || 0;
  const [totVal, totUnit] = splitBytes(up + down);
  const enabledRules = (state.config.rules || []).filter((r) => r.enabled).length;

  const [upVal, upUnit] = splitRate(state.upRate);
  const [dnVal, dnUnit] = splitRate(state.downRate);
  const maxUp = Math.max(1024, ...state.upHistory);
  const maxDn = Math.max(1024, ...state.downHistory);

  const onlineCount = onlineConnectionCount();
  root.querySelectorAll('[data-conn-state]').forEach((el) => {
    const pid = el.dataset.connState;
    const cs = connStatus(pid);
    const nextTxt = cs.state === 'connected'
      ? `${t('已连接')} · ${formatUptime(cs.connected_at)}`
      : t(statusText(cs.state));
    if (el.textContent !== nextTxt) el.textContent = nextTxt;
  });

  const setText = (sel, txt) => {
    const el = root.querySelector(sel);
    if (el && el.textContent !== txt) el.textContent = txt;
  };

  setText('#actKpiConns', String(st.proxy?.active_conns || 0));
  setText('#actKpiConnsSub', `VPN ${st.proxy?.vpn_conns || 0} · ${t('直连')} ${st.proxy?.direct_conns || 0}`);

  const totEl = root.querySelector('#actKpiTotal');
  if (totEl) {
    const totHtml = `${esc(totVal)}<em class="u">${esc(totUnit)}</em>`;
    if (totEl.dataset.html !== totHtml) {
      totEl.innerHTML = totHtml;
      totEl.dataset.html = totHtml;
    }
  }
  setText('#actKpiTotalSub', `上传 ${formatBytes(up)} · 下载 ${formatBytes(down)}`);

  setText('#actKpiVpn', String(st.proxy?.vpn_conns || 0));
  setText('#actKpiVpnSub', `已启用规则 ${enabledRules} 条`);

  setText('#actKpiUptime', connected ? formatUptime(st.connected_at) : '--');
  setText('#actKpiUptimeSub', connected ? (onlineCount > 1 ? t('{n} 个连接在线', { n: onlineCount }) : t('隧道保持在线')) : t('等待建立连接'));

  const upRateEl = root.querySelector('#actUpRate');
  if (upRateEl) {
    const html = `${esc(upVal)}<span>${esc(upUnit)}</span>`;
    if (upRateEl.dataset.html !== html) {
      upRateEl.innerHTML = html;
      upRateEl.dataset.html = html;
    }
  }
  patchActivityBars(root.querySelector('#actUpBars'), state.upHistory, maxUp, 'var(--accent)');
  setText('#actUpPeak', `峰值 ${splitRate(maxUp).join(' ')}`);

  const dnRateEl = root.querySelector('#actDnRate');
  if (dnRateEl) {
    const html = `${esc(dnVal)}<span>${esc(dnUnit)}</span>`;
    if (dnRateEl.dataset.html !== html) {
      dnRateEl.innerHTML = html;
      dnRateEl.dataset.html = html;
    }
  }
  patchActivityBars(root.querySelector('#actDnBars'), state.downHistory, maxDn, 'var(--c5)');
  setText('#actDnPeak', `峰值 ${splitRate(maxDn).join(' ')}`);

  const listEl = root.querySelector('#actTrafficList');
  if (listEl) {
    const domains = st.proxy?.top_domains || [];
    const recents = (st.proxy?.recent_requests || []).slice(0, 30);
    const trafficKey = JSON.stringify({
      tab: state.trafficTab,
      listenAddr,
      protoLbl,
      items: state.trafficTab === 'domains' ? domains : recents,
    });
    if (listEl.dataset.trafficKey !== trafficKey) {
      listEl.dataset.trafficKey = trafficKey;
      const maxDomBytes = Math.max(1, ...domains.map((d) => (d.bytes_up || 0) + (d.bytes_down || 0)));
      listEl.innerHTML =
        state.trafficTab === 'domains'
          ? domains.length === 0
            ? `<div class="empty-state"><b>暂无代理流量</b>连接隧道并通过本地代理访问内网后，这里会实时统计各域名流量。</div>`
            : domains
                .map((d) => {
                  const tot = (d.bytes_up || 0) + (d.bytes_down || 0);
                  const pct = Math.max(3, Math.round((tot / maxDomBytes) * 100));
                  const isVPN = d.route === 'VPN';
                  return `<div class="row stat">
                    <div class="ic-tile ${isVPN ? 'accent' : ''}" style="width:26px;height:26px;border-radius:6px">${isVPN ? ICONS.shield : ICONS.arrowUpRight}</div>
                    <div class="who">
                      <div class="name"><code style="font-size:12.5px">${esc(d.host)}</code></div>
                      <div class="sub">${d.hits} 次请求 · ${isVPN ? esc(d.via || protoLbl) : esc(t('直连'))}</div>
                    </div>
                    <div class="share${isVPN ? '' : ' direct'}"><i style="width:${pct}%"></i></div>
                    <div class="num">
                      <b>${esc(formatBytes(tot))}</b>
                      <small>↑ ${esc(formatBytes(d.bytes_up))} · ↓ ${esc(formatBytes(d.bytes_down))}</small>
                    </div>
                  </div>`;
                })
                .join('')
          : recents.length === 0
          ? `<div class="empty-state"><b>暂无请求记录</b>通过 ${esc(listenAddr)} 发起的 SOCKS5 / HTTP 请求会实时展示在这里。</div>`
          : recents
              .map((r) => {
                const isVPN = r.route === 'VPN';
                const badgeText = isVPN ? (r.via || r.route) : r.route;
                const tot = (r.bytes_up || 0) + (r.bytes_down || 0);
                return `<div class="req-row">
                  <code class="req-time">${esc(r.timestamp)}</code>
                  <span class="badge sq mono req-via ${isVPN ? 'accent' : ''}" title="${esc(badgeText)}">${esc(badgeText)}</span>
                  <code class="req-host${r.status === 'error' ? ' err' : ''}">${esc(r.host)}:${esc(r.port)}</code>
                  ${r.status === 'active' ? '<i class="live-dot" title="活跃连接"></i>' : ''}
                  <code class="req-bytes">${esc(formatBytes(tot))}</code>
                </div>`;
              })
              .join('');
    }
  }
}

function renderActivity() {
  const root = document.getElementById('view-activity');
  if (!root || !state.config) return;

  const st = state.status;
  const profiles = state.config.profiles || [];
  const listenAddr = st.proxy?.listen_addr || state.config.listen_addr;
  const active = isTunnelActive();
  const onlineCount = onlineConnectionCount();
  const hasEnabled = profiles.some((p) => p.enabled);
  const { extra, visible } = partitionProfiles(state.activityConnsExpanded);
  const hasRowError = visible.some((p) => connStatus(p.id).state === 'error' && connStatus(p.id).last_error);
  const activeId = state.config.active_profile_id || '';
  const connKey = profiles.map((p) => {
    const cs = connStatus(p.id);
    return {
      id: p.id,
      name: p.name,
      protocol: cs.protocol || p.protocol,
      server: p.server || '',
      outbound_interface: cs.outbound_interface || p.outbound_interface || '',
      ifaceLabel: ifaceLabel(cs.outbound_interface || p.outbound_interface || ''),
      enabled: !!p.enabled,
      pwdAt: p.password_updated_at || '',
      canPwd: profileSupportsPassword(p),
      state: cs.state || 'disconnected',
      local_ip: cs.local_ip || '',
      tunnel_dns: cs.tunnel_dns || [],
      cipher_suite: cs.cipher_suite || '',
      last_error: cs.last_error || '',
    };
  });
  const structKey = JSON.stringify({
    state: st.state,
    err: hasRowError ? '' : (st.last_error || ''),
    onlineCount,
    listenAddr,
    activeId,
    expanded: state.activityConnsExpanded,
    conns: connKey,
    mode: state.config.routing_mode,
    sysProxyActive: !!st.system_proxy_active,
    sysProxyErr: st.system_proxy_error || '',
    busy: state.busy,
    tab: state.trafficTab,
  });

  if (root.dataset.structKey === structKey && root.querySelector('#actTrafficList')) {
    patchActivityLive(root);
    return;
  }
  root.dataset.structKey = structKey;

  const toggleLabel = active
    ? (profiles.length > 1 ? t('全部断开') : t('断开连接'))
    : (profiles.length > 1 && hasEnabled ? t('全部连接') : t('立即连接'));

  const connRowsHTML = profiles.length === 0
    ? `<div class="row gw-conn-empty"><span class="page-desc">${esc(t('暂无连接配置'))}</span></div>`
    : visible.map((p) => {
        const cs = connStatus(p.id);
        const liveConn = cs.state === 'connected';
        const liveDial = cs.state === 'connecting';
        const liveErr = cs.state === 'error';
        const swOn = liveConn || liveDial || liveErr;
        const isDef = p.id === activeId;
        const proto = normalizeProtocol(cs.protocol || p.protocol);
        const canPwd = profileSupportsPassword(p);
        const tileCls = liveConn ? 'green' : liveDial ? 'amber' : liveErr ? 'red' : '';
        const ifName = cs.outbound_interface || p.outbound_interface || '';
        const subParts = [p.server || t('未配置服务器')];
        if (liveConn && cs.local_ip) subParts.push(`IP ${cs.local_ip}`);
        if (liveConn && cs.tunnel_dns?.length) subParts.push(`DNS ${cs.tunnel_dns[0]}`);
        if (liveConn && cs.cipher_suite) subParts.push(cs.cipher_suite.toUpperCase());
        subParts.push(ifaceLabel(ifName));
        const subHTML = liveErr && cs.last_error
          ? `<div class="sub gw-conn-err">${esc(cs.last_error)}${p.server ? ` · ${esc(p.server)}` : ''}</div>`
          : `<div class="sub">${esc(subParts.join(' · '))}</div>`;

        return `<div class="row gw-conn-row" data-pid="${esc(p.id)}">
          <div class="ic-tile ${tileCls}">
            ${liveConn ? ICONS.shieldCheck : ICONS.shield}
          </div>
          <div class="who">
            <div class="name">
              <span>${esc(p.name)}</span>
              ${isDef && profiles.length > 1 ? `<span class="badge accent">${esc(t('默认'))}</span>` : ''}
              <span class="badge sq mono">${esc(protocolLabel(proto))}</span>
              <span class="gw-state ${esc(cs.state)}" data-conn-state="${esc(p.id)}"></span>
            </div>
            ${subHTML}
          </div>
          <div class="gw-conn-acts">
            ${canPwd ? `<button type="button" class="text action sm icon-only" data-act="pwd" title="${esc(t('改密码'))}" ${state.busy ? 'disabled' : ''}>${ICONS.key}</button>` : ''}
            <button type="button" class="lib-switch${swOn ? ' on' : ''}" data-act="switch" role="switch" aria-checked="${swOn}" aria-label="${esc(p.name)}" ${state.busy ? 'disabled' : ''}><i></i></button>
          </div>
        </div>`;
      }).join('');

  root.innerHTML = `
    ${st.last_error && !hasRowError ? `<div class="panel-err">${esc(st.last_error)}</div>` : ''}

    <section class="list gw-card">
      <div class="gw-bar">
        <div class="gw-bar-left">
          <i class="gw-dot ${esc(st.state)}" aria-hidden="true"></i>
          <div class="meta-item">
            <span class="k">${esc(t('本地代理'))}</span>
            <code class="v">${esc(listenAddr)}</code>
            <button type="button" class="icon" id="actCopyProxy" title="${esc(t('复制本地代理地址'))}" style="width:22px;height:22px">${ICONS.copy}</button>
          </div>
          ${st.system_proxy_active ? `<span class="badge green">${esc(t('系统代理'))}</span>` : st.system_proxy_error ? `<span class="badge red" title="${esc(st.system_proxy_error)}">${esc(t('代理异常'))}</span>` : ''}
          ${onlineCount > 1 ? `<span class="badge sq green">${esc(t('{n} 路在线', { n: onlineCount }))}</span>` : ''}
        </div>
        <div class="gw-bar-right">
          ${renderSegsHTML('act-mode', [
            { value: 'vpn_only', label: t('外部分流') },
            { value: 'split_rules', label: t('内置规则') },
            { value: 'global', label: t('全局') },
          ], state.config.routing_mode)}
          <button type="button" class="text ${active ? 'danger' : 'primary'}" id="actToggleConn" ${state.busy ? 'disabled' : ''}>
            ${esc(toggleLabel)}
          </button>
        </div>
      </div>

      ${connRowsHTML}

      <div class="gw-fold">
        <span></span>
        <div class="gw-fold-mid">
          ${
            extra.length > 0
              ? `<button type="button" class="text sm gw-fold-btn${state.activityConnsExpanded ? ' open' : ''}" id="actToggleMore" aria-expanded="${state.activityConnsExpanded}">
                  <span>${esc(state.activityConnsExpanded ? t('收起') : t('显示其余 {n} 个', { n: extra.length }))}</span>
                  ${ICONS.chevDown}
                </button>`
              : ''
          }
        </div>
        <div class="gw-fold-right">
          <button type="button" class="text sm gw-manage-btn" id="actManageConns" title="${esc(t('管理连接'))}">
            ${ICONS.listManage}<span>${esc(t('管理'))}</span>
          </button>
        </div>
      </div>
    </section>

    <section class="stats">
      <div class="kpi">
        <div class="kpi-top"><b id="actKpiConns"></b></div>
        <span class="kpi-label">${esc(t('活动连接'))}</span>
        <small id="actKpiConnsSub"></small>
      </div>
      <div class="kpi">
        <div class="kpi-top">
          <b id="actKpiTotal"></b>
          <button type="button" class="kpi-reset" id="actResetStats">${esc(t('重置'))}</button>
        </div>
        <span class="kpi-label">${esc(t('总计流量'))}</span>
        <small id="actKpiTotalSub"></small>
      </div>
      <div class="kpi">
        <div class="kpi-top"><b id="actKpiVpn"></b></div>
        <span class="kpi-label">${esc(t('VPN 请求'))}</span>
        <small id="actKpiVpnSub"></small>
      </div>
      <div class="kpi">
        <div class="kpi-top"><b id="actKpiUptime"></b></div>
        <span class="kpi-label">${esc(t('持续运行'))}</span>
        <small id="actKpiUptimeSub"></small>
      </div>
    </section>

    <section class="charts-grid">
      <div class="chart-card">
        <div class="chart-head">
          <span class="chart-title"><i class="chart-dot" style="background:var(--accent)"></i>${esc(t('上传速率'))}</span>
          <span class="chart-rate" id="actUpRate"></span>
        </div>
        <div class="chart-bars" id="actUpBars">${buildActivityBarsHTML(state.upHistory.length)}</div>
        <div class="chart-foot"><span>${esc(t('28s 前'))}</span><span id="actUpPeak"></span><span>${esc(t('现在'))}</span></div>
      </div>

      <div class="chart-card">
        <div class="chart-head">
          <span class="chart-title"><i class="chart-dot" style="background:var(--c5)"></i>${esc(t('下载速率'))}</span>
          <span class="chart-rate" id="actDnRate"></span>
        </div>
        <div class="chart-bars" id="actDnBars">${buildActivityBarsHTML(state.downHistory.length)}</div>
        <div class="chart-foot"><span>${esc(t('28s 前'))}</span><span id="actDnPeak"></span><span>${esc(t('现在'))}</span></div>
      </div>
    </section>

    <div class="row-head section">
      <span class="label">${esc(t('流量明细'))}</span>
      ${renderSegsHTML('traffic-tab', [
        { value: 'domains', label: t('域名排行') },
        { value: 'recent', label: t('最近请求') },
      ], state.trafficTab)}
    </div>

    <section class="list" id="actTrafficList"></section>
  `;

  root.querySelector('#actToggleConn')?.addEventListener('click', toggleConnection);
  root.querySelector('#actResetStats')?.addEventListener('click', resetStats);
  root.querySelector('#actToggleMore')?.addEventListener('click', () => {
    state.activityConnsExpanded = !state.activityConnsExpanded;
    renderActivity();
  });
  root.querySelector('#actManageConns')?.addEventListener('click', () => navigate('connection'));
  root.querySelector('#actCopyProxy')?.addEventListener('click', async (e) => {
    if (await copyText(listenAddr)) {
      const btn = e.currentTarget;
      btn.innerHTML = ICONS.check;
      btn.style.color = 'var(--green)';
      showToast(`已复制 ${listenAddr}`, 'ok');
      setTimeout(() => { btn.innerHTML = ICONS.copy; btn.style.color = ''; }, 1400);
    }
  });
  root.querySelectorAll('.gw-conn-row[data-pid]').forEach((row) => {
    const pid = row.dataset.pid;
    row.querySelector('[data-act="pwd"]')?.addEventListener('click', () => openQuickPasswordModal(pid));
    row.querySelector('[data-act="switch"]')?.addEventListener('click', () => {
      const on = isProfileLive(pid);
      setProfileConnected(pid, !on);
    });
  });
  bindSegs(root, {
    'act-mode': (v) => setRoutingMode(v),
    'traffic-tab': (v) => { state.trafficTab = v; renderActivity(); },
  });

  patchActivityLive(root);
}

// 2. Connection Profiles View
function renderConnection() {
  const root = document.getElementById('view-connection');
  if (!root || !state.config) return;
  const profiles = state.config.profiles || [];
  const renderKey = JSON.stringify({
    activeId: state.config.active_profile_id,
    busy: state.busy,
    profiles: profiles.map((p) => {
      const cs = connStatus(p.id);
      return {
        id: p.id,
        name: p.name,
        protocol: p.protocol,
        server: p.server,
        auth_mode: p.auth_mode,
        username: p.username,
        outbound_interface: p.outbound_interface,
        iface: ifaceLabel(p.outbound_interface),
        fresh: passwordFreshness(p.password_updated_at).label,
        state: cs.state,
        local_ip: cs.local_ip || '',
        last_error: cs.last_error || '',
      };
    }),
  });
  if (root.childElementCount > 0 && root.dataset.renderKey === renderKey) return;
  root.dataset.renderKey = renderKey;

  root.innerHTML = `
    <div class="row-head">
      <span class="page-desc">可同时开启多个 VPN 连接（IKEv2 / Cisco AnyConnect），在「规则」页为每条规则指定走哪个连接。</span>
      <button type="button" class="text primary" id="connAdd">${ICONS.plus}<span>新建配置</span></button>
    </div>

    <section class="list">
      ${
        profiles.length === 0
          ? `<div class="empty-state"><b>暂无连接配置</b>点击右上角「新建配置」添加你的第一个 VPN 连接。</div>`
          : profiles
              .map((p) => {
                const isDef = p.id === state.config.active_profile_id;
                const cs = connStatus(p.id);
                const liveConn = cs.state === 'connected';
                const liveDial = cs.state === 'connecting';
                const liveErr = cs.state === 'error';
                const swOn = liveConn || liveDial || liveErr;
                const proto = normalizeProtocol(p.protocol);
                const isAC = proto === 'anyconnect';
                const supportsPwd = profileSupportsPassword(p);
                const authBadge = isAC ? (String(p.cookie || '').trim() ? 'Cookie' : '账号') : (p.auth_mode === 'psk' ? 'PSK' : 'EAP');
                const fresh = passwordFreshness(p.password_updated_at);
                const subParts = [p.server || '未配置服务器'];
                if (isAC && p.auth_group) subParts.push(`组 ${p.auth_group}`);
                if (supportsPwd && p.username) subParts.push(p.username);
                subParts.push(ifaceLabel(p.outbound_interface));
                if (liveConn && cs.local_ip) subParts.push(cs.local_ip);
                const tileCls = liveConn ? 'green' : liveDial ? 'amber' : liveErr ? 'red' : '';
                return `<div class="row" data-pid="${esc(p.id)}">
                  <div class="ic-tile ${tileCls}">
                    ${liveConn ? ICONS.shieldCheck : ICONS.shield}
                  </div>
                  <div class="who">
                    <div class="name">
                      <span>${esc(p.name)}</span>
                      ${isDef ? `<span class="badge accent">默认</span>` : ''}
                      ${
                        liveConn
                          ? `<span class="badge green">已连接</span>`
                          : liveDial
                          ? `<span class="badge amber">连接中...</span>`
                          : liveErr
                          ? `<span class="badge red" title="${esc(cs.last_error || '')}">连接失败</span>`
                          : ''
                      }
                      <span class="badge sq mono">${esc(protocolLabel(proto))}</span>
                      <span class="badge sq mono">${esc(authBadge)}</span>
                      ${supportsPwd ? `<span class="badge sq ${fresh.isToday ? 'green' : 'amber'}">${esc(fresh.label)}</span>` : ''}
                    </div>
                    <div class="sub mono">${esc(subParts.join(' · '))}</div>
                  </div>
                  <div class="profile-acts">
                    ${
                      supportsPwd
                        ? `<button type="button" class="text action icon-only" data-act="pwd" title="快速更新此配置密码">${ICONS.key}</button>`
                        : ''
                    }
                    <button type="button" class="text action icon-only" data-act="edit" title="编辑配置">${ICONS.edit}</button>
                    <button type="button" class="text action icon-only" data-act="dup" title="复制配置">${ICONS.copy}</button>
                    <button type="button" class="text ${profiles.length > 1 ? 'danger' : 'action'} icon-only" data-act="del" title="${profiles.length > 1 ? '删除配置' : '至少保留一个配置'}" ${profiles.length <= 1 ? 'disabled' : ''}>${ICONS.trash}</button>
                    <button type="button" class="lib-switch${swOn ? ' on' : ''}" data-act="switch" role="switch" aria-checked="${swOn}" aria-label="连接开关" ${state.busy ? 'disabled' : ''}><i></i></button>
                  </div>
                </div>`;
              })
              .join('')
      }
    </section>
  `;

  root.querySelector('#connAdd')?.addEventListener('click', () => {
    openProfileEditorModal({
      id: `p-${Math.random().toString(16).slice(2, 10)}`,
      name: '新 VPN 配置',
      protocol: 'ikev2',
      enabled: false,
      server: '',
      remote_id: '',
      local_id: '',
      auth_mode: 'eap',
      auth_group: '',
      username: '',
      password: '',
      psk: '',
      cookie: '',
      insecure_skip_verify: false,
      user_agent: '',
      ca_cert_path: '',
      mtu: 1400,
      request_ipv6: false,
      outbound_interface: activeProfile()?.outbound_interface || '',
      dns_override: '',
      auto_reconnect: true,
    }, true);
  });

  root.querySelectorAll('.row[data-pid]').forEach((row) => {
    const pid = row.dataset.pid;
    const p = profiles.find((x) => x.id === pid);
    if (!p) return;
    row.querySelector('[data-act="switch"]')?.addEventListener('click', () => {
      const on = isProfileLive(pid);
      setProfileConnected(pid, !on);
    });
    row.querySelector('[data-act="pwd"]')?.addEventListener('click', () => openQuickPasswordModal(pid));
    row.querySelector('[data-act="edit"]')?.addEventListener('click', () => openProfileEditorModal({ ...p }, false));
    row.querySelector('[data-act="dup"]')?.addEventListener('click', async () => {
      const next = structuredClone(state.config);
      next.profiles.push({
        ...p,
        id: `p-${Math.random().toString(16).slice(2, 10)}`,
        name: `${p.name} 副本`,
        enabled: false,
      });
      await saveConfig(next, { notice: `已复制配置「${p.name} 副本」` });
    });
    row.querySelector('[data-act="del"]')?.addEventListener('click', async () => {
      if (profiles.length <= 1) return;
      const next = structuredClone(state.config);
      const wasActive = next.active_profile_id === pid;
      next.profiles = next.profiles.filter((x) => x.id !== pid);
      if (wasActive) {
        next.active_profile_id = next.profiles[0]?.id || '';
      }
      await saveConfig(next, { notice: `已删除配置「${p.name}」` });
    });
  });
}

// 3. Rules View
function renderRules() {
  const root = document.getElementById('view-rules');
  if (!root || !state.config) return;
  const rules = state.config.rules || [];
  const profiles = state.config.profiles || [];
  const q = state.ruleSearch.trim().toLowerCase();
  const filtered = rules
    .map((r, idx) => ({ r, idx }))
    .filter(({ r }) => !q || r.type.toLowerCase().includes(q) || r.value.toLowerCase().includes(q) || (r.comment || '').toLowerCase().includes(q) || profileNameById(r.policy).toLowerCase().includes(q));

  if (state.ruleSelectedIdx >= rules.length) state.ruleSelectedIdx = -1;
  if (state.ruleEditIdx >= rules.length) state.ruleEditIdx = -1;
  const selectedVisible = state.ruleSelectedIdx >= 0 && filtered.some(({ idx }) => idx === state.ruleSelectedIdx);

  const isSplit = state.config.routing_mode === 'split_rules';
  const isGlobal = state.config.routing_mode === 'global';
  const st = state.status;
  const modeHint = isGlobal
    ? '当前为「全局模式（G）」：连接隧道后自动接管系统代理，命中规则走对应连接，其余流量全部走默认连接；断开隧道、切回外部分流或退出时自动还原原系统代理。'
    : isSplit
    ? '当前为「内置规则（R）」：连接隧道后自动接管系统代理，命中规则走对应连接，其余直连；断开隧道、切回外部分流或退出时自动还原原系统代理。'
    : '当前为「外部代理分流（E）」：不修改系统代理，进入本地端口的流量命中规则走对应连接、其余走默认连接，适合配合上游本地代理客户端分流。';
  const sysBadge = st.system_proxy_active
    ? '<span class="badge green">系统代理已接管</span>'
    : st.system_proxy_error
    ? `<span class="badge red" title="${esc(st.system_proxy_error)}">系统代理异常</span>`
    : '';
  const draftPolicyId = state.ruleDraftPolicy || state.config.active_profile_id;
  const hasRuleSets = rules.some((r) => String(r.type || '').toUpperCase() === 'RULE-SET');
  const valPlaceholder =
    state.ruleDraftType === 'RULE-SET'
      ? 'https://... 或直接粘贴 RULE-SET,https://...,"名称"'
      : '域名、CIDR，或直接粘贴 RULE-SET,https://...,"名称"';
  const editIsRS = state.ruleEditDraft.type === 'RULE-SET';
  const editValPlaceholder = editIsRS
    ? 'https://... 或直接粘贴 RULE-SET,https://...,"名称"'
    : '域名、CIDR，或直接粘贴 RULE-SET,https://...,"名称"';

  root.innerHTML = `
    <div class="row-head">
      <span class="page-desc">规则按从上至下顺序匹配，保存后即时热生效，无需重连隧道。</span>
      <div class="form-inline" style="gap:8px">
        <input type="search" class="sess-filter" id="ruleSearch" placeholder="搜索规则..." value="${esc(state.ruleSearch)}">
      </div>
    </div>

    <section class="list">
      <div class="mode-box">
        <div class="mode-box-head">
          <div class="form-inline" style="gap:8px">
            <span class="mode-box-title">分流工作模式</span>
            <span id="rulesSysBadge">${sysBadge}</span>
          </div>
          ${renderSegsHTML('rules-mode', [
            { value: 'vpn_only', label: '外部代理分流' },
            { value: 'split_rules', label: '内置规则分流' },
            { value: 'global', label: '全局模式' },
          ], state.config.routing_mode)}
        </div>
        <p class="mode-box-hint">${modeHint}</p>
      </div>
    </section>

    <div id="rulesProbeSlot"></div>

    <section class="list">
      <div class="rule-tbl-head">
        <span></span>
        <span style="text-align:right">ID</span>
        <span>类型</span>
        <span>值</span>
        <span>连接</span>
        <span class="rule-col-comment">注释</span>
        <span></span>
      </div>

      ${
        filtered.length === 0
          ? `<div class="empty-state">${rules.length === 0 ? '暂无规则，点击左下角「+」新增。' : '没有匹配的规则。'}</div>`
          : filtered
              .map(({ r, idx }) => {
                if (idx === state.ruleEditIdx) {
                  const d = state.ruleEditDraft;
                  return `<div class="rule-add-bar rule-edit-bar" data-edit-ridx="${idx}">
                    <code style="color:var(--muted);width:28px;text-align:right">${idx + 1}</code>
                    <button type="button" class="pick-btn" id="ruleEditTypePick" style="width:146px;flex:none"><span>${esc(d.type)}</span>${ICONS.chevDown}</button>
                    <button type="button" class="pick-btn" id="ruleEditPolicyPick" style="width:140px;flex:none"><span>${esc(profileNameById(d.policy || state.config.active_profile_id))}</span>${ICONS.chevDown}</button>
                    <input type="text" class="field-in" id="ruleEditValIn" style="flex:1;min-width:180px" placeholder="${esc(editValPlaceholder)}" value="${esc(d.value)}">
                    <input type="text" class="field-in" id="ruleEditCommentIn" style="width:130px" placeholder="${esc(editIsRS ? '规则集名称（可选）' : '注释（可选）')}" value="${esc(d.comment)}">
                    <button type="button" class="text primary" id="ruleEditCommit">确定</button>
                    <button type="button" class="text action" id="ruleEditCancel">取消</button>
                  </div>`;
                }
                const isRS = String(r.type || '').toUpperCase() === 'RULE-SET';
                const isRefreshing = state.ruleSetsRefreshing.has(r.value);
                return `<div class="rule-row${isRS ? ' has-meta' : ''}${r.enabled ? '' : ' disabled'}${idx === state.ruleSelectedIdx ? ' selected' : ''}" data-ridx="${idx}" aria-selected="${idx === state.ruleSelectedIdx ? 'true' : 'false'}" title="双击编辑">
                  <input type="checkbox" data-role="en" ${r.enabled ? 'checked' : ''} aria-label="启用规则">
                  <code style="text-align:right;color:var(--muted)">${idx + 1}</code>
                  <code style="font-size:11.5px;color:var(--fg-2)">${esc(r.type)}</code>
                  ${
                    isRS
                      ? `<div class="rule-val-wrap"><code class="rule-val" title="${esc(r.value)}">${esc(r.value)}</code>${renderRuleSetMeta(r.value)}</div>`
                      : `<code class="rule-val" title="${esc(r.value)}">${esc(r.value)}</code>`
                  }
                  <button type="button" class="rule-policy" data-role="policy" title="切换此规则使用的连接">${esc(profileNameById(r.policy))}</button>
                  <span class="rule-col-comment" style="color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(r.comment || '')}</span>
                  <div class="rule-acts">
                    ${
                      isRS
                        ? `<button type="button" class="icon rule-refresh${isRefreshing ? ' spin' : ''}" data-role="refresh" title="${esc(t('刷新此规则集'))}" aria-label="${esc(t('刷新此规则集'))}" ${isRefreshing ? 'disabled' : ''}>${ICONS.refresh}</button>`
                        : ''
                    }
                    <button type="button" class="icon rule-del" data-role="del" title="删除此规则" style="width:24px;height:24px;color:var(--red)">${ICONS.trash}</button>
                  </div>
                </div>`;
              })
              .join('')
      }

      ${
        state.ruleShowAdd
          ? `<div class="rule-add-bar">
              <button type="button" class="pick-btn" id="ruleTypePick" style="width:146px;flex:none">
                <span>${esc(state.ruleDraftType)}</span>${ICONS.chevDown}
              </button>
              <button type="button" class="pick-btn" id="rulePolicyPick" style="width:140px;flex:none">
                <span>${esc(profileNameById(draftPolicyId))}</span>${ICONS.chevDown}
              </button>
              <input type="text" class="field-in" id="ruleValIn" style="flex:1;min-width:180px" placeholder="${esc(valPlaceholder)}" value="${esc(state.ruleDraftVal)}">
              <input type="text" class="field-in" id="ruleCommentIn" style="width:130px" placeholder="${esc(state.ruleDraftType === 'RULE-SET' ? '规则集名称（可选）' : '注释（可选）')}" value="${esc(state.ruleDraftComment)}">
              <button type="button" class="text primary" id="ruleAddCommit">确定</button>
              <button type="button" class="text action" id="ruleAddCancel">取消</button>
            </div>`
          : ''
      }

      <div class="rule-tbl-foot">
        <button type="button" class="text action sm rule-tbl-btn" id="ruleAddToggle" title="添加规则" aria-label="添加规则">${ICONS.plus}</button>
        <button type="button" class="text action sm rule-tbl-btn del" id="ruleDelSelected" title="删除选中规则" aria-label="删除选中规则" ${selectedVisible ? '' : 'disabled'}>${ICONS.minus}</button>
        <span class="grow"></span>
        ${
          hasRuleSets
            ? `<button type="button" class="text action sm" id="ruleRefreshAll" ${state.ruleSetsBusy ? 'disabled' : ''}>${ICONS.refresh}<span>${esc(t(state.ruleSetsBusy ? '正在同步规则集...' : '刷新规则集'))}</span></button>`
            : ''
        }
      </div>
    </section>

    <div class="rule-foot">
      <div class="form-inline" style="gap:12px;flex-wrap:wrap">
        <div class="form-inline" style="gap:8px">
          <span class="page-desc">${esc(t('默认连接'))}</span>
          <button type="button" class="pick-btn" id="defaultProfPick" style="min-width:160px">
            <span>${esc(profileNameById(state.config.active_profile_id))}</span>${ICONS.chevDown}
          </button>
        </div>
        ${
          isSplit
            ? `<div class="form-inline" style="gap:8px">
                <span class="page-desc">未命中直连网卡</span>
                <button type="button" class="pick-btn" id="directIfPick" style="min-width:190px">
                  <span>${esc(ifaceLabel(state.config.direct_interface))}</span>${ICONS.chevDown}
                </button>
              </div>`
            : ''
        }
      </div>
      <button type="button" class="text primary" id="rulesSaveBtn" ${state.busy ? 'disabled' : ''}>保存并应用规则</button>
    </div>
  `;

  renderRulesHeaderProbe();

  const search = root.querySelector('#ruleSearch');
  search?.addEventListener('input', (e) => {
    const pos = e.target.selectionStart;
    state.ruleSearch = e.target.value;
    state.ruleEditIdx = -1;
    renderRules();
    const el = document.getElementById('ruleSearch');
    if (el) { el.focus(); el.setSelectionRange(pos, pos); }
  });

  root.querySelector('#ruleAddToggle')?.addEventListener('click', () => {
    state.ruleEditIdx = -1;
    state.ruleShowAdd = !state.ruleShowAdd;
    if (state.ruleShowAdd && !state.ruleDraftPolicy) {
      state.ruleDraftPolicy = state.config.active_profile_id;
    }
    renderRules();
    if (state.ruleShowAdd) document.getElementById('ruleValIn')?.focus();
  });

  const profileMenuItems = profiles.map((p) => ({
    value: p.id,
    label: p.name,
    sub: protocolLabel(p.protocol),
  }));

  if (state.ruleShowAdd) {
    const ruleTypes = ['DOMAIN-SUFFIX', 'DOMAIN', 'DOMAIN-KEYWORD', 'IP-CIDR', 'IP-CIDR6', 'RULE-SET'].map((t) => ({ value: t, label: t }));
    root.querySelector('#ruleTypePick')?.addEventListener('click', (e) => {
      openMenu(e.currentTarget, ruleTypes, state.ruleDraftType, (val) => {
        state.ruleDraftType = val;
        renderRules();
      });
    });
    root.querySelector('#rulePolicyPick')?.addEventListener('click', (e) => {
      openMenu(e.currentTarget, profileMenuItems, draftPolicyId, (val) => {
        state.ruleDraftPolicy = val;
        renderRules();
      });
    });
    const commitAdd = () => {
      const rawVal = (document.getElementById('ruleValIn')?.value || '').trim();
      const rawComment = (document.getElementById('ruleCommentIn')?.value || '').trim();
      const parsed = parseRuleDraft(state.ruleDraftType, rawVal, rawComment, state.ruleDraftPolicy, profiles, state.config.active_profile_id);
      if (!parsed.value) {
        showToast(parsed.type === 'RULE-SET' ? t('请输入合法的 http/https 规则集 URL') : '请输入域名或 IP-CIDR', 'warn');
        return;
      }
      if (parsed.type === 'RULE-SET' && !isValidHttpUrl(parsed.value)) {
        showToast(t('请输入合法的 http/https 规则集 URL'), 'warn');
        return;
      }
      state.config.rules.push({
        type: parsed.type,
        value: parsed.value,
        policy: parsed.policy,
        comment: parsed.comment || undefined,
        enabled: true,
      });
      state.ruleDraftVal = '';
      state.ruleDraftComment = '';
      state.ruleShowAdd = false;
      renderRules();
    };
    root.querySelector('#ruleValIn')?.addEventListener('input', (e) => { state.ruleDraftVal = e.target.value; });
    root.querySelector('#ruleCommentIn')?.addEventListener('input', (e) => { state.ruleDraftComment = e.target.value; });
    root.querySelector('#ruleValIn')?.addEventListener('keydown', (e) => { if (e.key === 'Enter') commitAdd(); });
    root.querySelector('#ruleCommentIn')?.addEventListener('keydown', (e) => { if (e.key === 'Enter') commitAdd(); });
    root.querySelector('#ruleAddCommit')?.addEventListener('click', commitAdd);
    root.querySelector('#ruleAddCancel')?.addEventListener('click', () => { state.ruleShowAdd = false; renderRules(); });
  }

  if (state.ruleEditIdx >= 0) {
    const editTypes = ['DOMAIN-SUFFIX', 'DOMAIN', 'DOMAIN-KEYWORD', 'IP-CIDR', 'IP-CIDR6', 'RULE-SET'];
    if (state.ruleEditDraft.type && !editTypes.includes(state.ruleEditDraft.type)) {
      editTypes.push(state.ruleEditDraft.type);
    }
    const editTypeItems = editTypes.map((t) => ({ value: t, label: t }));
    root.querySelector('#ruleEditTypePick')?.addEventListener('click', (e) => {
      openMenu(e.currentTarget, editTypeItems, state.ruleEditDraft.type, (val) => {
        state.ruleEditDraft.type = val;
        renderRules();
      });
    });
    root.querySelector('#ruleEditPolicyPick')?.addEventListener('click', (e) => {
      openMenu(e.currentTarget, profileMenuItems, state.ruleEditDraft.policy || state.config.active_profile_id, (val) => {
        state.ruleEditDraft.policy = val;
        renderRules();
      });
    });
    const commitEdit = () => {
      const rawVal = (document.getElementById('ruleEditValIn')?.value || '').trim();
      const rawComment = (document.getElementById('ruleEditCommentIn')?.value || '').trim();
      const parsed = parseRuleDraft(state.ruleEditDraft.type, rawVal, rawComment, state.ruleEditDraft.policy, profiles, state.config.active_profile_id);
      if (!parsed.value) {
        showToast(parsed.type === 'RULE-SET' ? t('请输入合法的 http/https 规则集 URL') : '请输入域名或 IP-CIDR', 'warn');
        return;
      }
      if (parsed.type === 'RULE-SET' && !isValidHttpUrl(parsed.value)) {
        showToast(t('请输入合法的 http/https 规则集 URL'), 'warn');
        return;
      }
      const target = state.config.rules[state.ruleEditIdx];
      if (target) {
        Object.assign(target, {
          type: parsed.type,
          value: parsed.value,
          policy: parsed.policy,
          comment: parsed.comment || undefined,
        });
      }
      state.ruleEditIdx = -1;
      renderRules();
    };
    const cancelEdit = () => {
      state.ruleEditIdx = -1;
      renderRules();
    };
    const onEditKey = (e) => {
      if (e.key === 'Enter') commitEdit();
      else if (e.key === 'Escape') { e.preventDefault(); cancelEdit(); }
    };
    root.querySelector('#ruleEditValIn')?.addEventListener('input', (e) => { state.ruleEditDraft.value = e.target.value; });
    root.querySelector('#ruleEditCommentIn')?.addEventListener('input', (e) => { state.ruleEditDraft.comment = e.target.value; });
    root.querySelector('#ruleEditValIn')?.addEventListener('keydown', onEditKey);
    root.querySelector('#ruleEditCommentIn')?.addEventListener('keydown', onEditKey);
    root.querySelector('#ruleEditCommit')?.addEventListener('click', commitEdit);
    root.querySelector('#ruleEditCancel')?.addEventListener('click', cancelEdit);
  }

  root.querySelector('#ruleDelSelected')?.addEventListener('click', () => {
    const fPos = filtered.findIndex(({ idx }) => idx === state.ruleSelectedIdx);
    if (fPos < 0) return;
    state.ruleEditIdx = -1;
    state.config.rules.splice(state.ruleSelectedIdx, 1);
    const remaining = state.config.rules
      .map((r, idx) => ({ r, idx }))
      .filter(({ r }) => !q || r.type.toLowerCase().includes(q) || r.value.toLowerCase().includes(q) || (r.comment || '').toLowerCase().includes(q) || profileNameById(r.policy).toLowerCase().includes(q));
    state.ruleSelectedIdx = remaining.length > 0 ? remaining[Math.min(fPos, remaining.length - 1)].idx : -1;
    renderRules();
  });

  root.querySelectorAll('.rule-row').forEach((row) => {
    const idx = Number(row.dataset.ridx);
    row.addEventListener('click', (e) => {
      if (e.target.closest('input, button')) return;
      state.ruleSelectedIdx = idx;
      root.querySelectorAll('.rule-row').forEach((el) => {
        const isSel = Number(el.dataset.ridx) === idx;
        el.classList.toggle('selected', isSel);
        el.setAttribute('aria-selected', isSel ? 'true' : 'false');
      });
      const delBtn = root.querySelector('#ruleDelSelected');
      if (delBtn) delBtn.disabled = false;
    });
    row.addEventListener('dblclick', (e) => {
      if (e.target.closest('input, button')) return;
      const r = state.config.rules[idx];
      if (!r) return;
      window.getSelection()?.removeAllRanges();
      state.ruleEditIdx = idx;
      state.ruleSelectedIdx = idx;
      state.ruleShowAdd = false;
      state.ruleEditDraft = {
        type: String(r.type || '').toUpperCase(),
        value: r.value || '',
        policy: r.policy || state.config.active_profile_id,
        comment: r.comment || '',
      };
      renderRules();
      const el = document.getElementById('ruleEditValIn');
      if (el) { el.focus(); el.select(); }
    });
    row.querySelector('[data-role="en"]')?.addEventListener('change', (e) => {
      state.config.rules[idx].enabled = e.target.checked;
      row.classList.toggle('disabled', !e.target.checked);
    });
    row.querySelector('[data-role="policy"]')?.addEventListener('click', (e) => {
      const curVal = state.config.rules[idx].policy || state.config.active_profile_id;
      openMenu(e.currentTarget, profileMenuItems, curVal, (val) => {
        state.config.rules[idx].policy = val;
        renderRules();
      });
    });
    row.querySelector('[data-role="refresh"]')?.addEventListener('click', async () => {
      const url = state.config.rules[idx]?.value;
      if (!url) return;
      if (!Object.prototype.hasOwnProperty.call(state.ruleSets, url)) {
        const saved = await saveConfig(state.config, { notice: '' });
        if (!saved) return;
      }
      await refreshRuleSets(url, true);
    });
    row.querySelector('[data-role="del"]')?.addEventListener('click', () => {
      state.ruleEditIdx = -1;
      if (idx === state.ruleSelectedIdx) state.ruleSelectedIdx = -1;
      else if (idx < state.ruleSelectedIdx) state.ruleSelectedIdx -= 1;
      state.config.rules.splice(idx, 1);
      renderRules();
    });
  });

  root.querySelector('#ruleRefreshAll')?.addEventListener('click', async () => {
    const unsaved = (state.config.rules || []).some(
      (r) => String(r.type || '').toUpperCase() === 'RULE-SET' && !Object.prototype.hasOwnProperty.call(state.ruleSets, r.value)
    );
    if (unsaved) {
      const saved = await saveConfig(state.config, { notice: '' });
      if (!saved) return;
    }
    await refreshRuleSets('', true);
  });

  root.querySelector('#defaultProfPick')?.addEventListener('click', (e) => {
    openMenu(e.currentTarget, profileMenuItems, state.config.active_profile_id, (val) => {
      state.config.active_profile_id = val;
      renderRules();
    });
  });

  root.querySelector('#directIfPick')?.addEventListener('click', (e) => {
    const opts = [{ value: '', label: '自动（系统默认路由）' }, ...state.interfaces.map((i) => ({ value: i.name, label: ifaceFullLabel(i) }))];
    openMenu(e.currentTarget, opts, state.config.direct_interface || '', (val) => {
      state.config.direct_interface = val;
      renderRules();
    });
  });

  root.querySelector('#rulesSaveBtn')?.addEventListener('click', async () => {
    const ok = await saveConfig(state.config, { notice: '规则已保存并热生效' });
    if (!ok) return;
    await refreshRuleSetStatuses();
    const hasMissingRS = (state.config.rules || []).some((r) => {
      if (!r.enabled || String(r.type || '').toUpperCase() !== 'RULE-SET') return false;
      const st = state.ruleSets[r.value];
      return !st || !st.updated_at;
    });
    if (hasMissingRS) {
      await refreshRuleSets('', false);
    } else {
      renderRules();
    }
  });
  bindSegs(root, { 'rules-mode': (v) => setRoutingMode(v) });
}

function renderRulesHeaderProbe() {
  const badgeSlot = document.getElementById('rulesSysBadge');
  if (badgeSlot) {
    const st = state.status;
    const html = st.system_proxy_active
      ? '<span class="badge green">系统代理已接管</span>'
      : st.system_proxy_error
      ? `<span class="badge red" title="${esc(st.system_proxy_error)}">系统代理异常</span>`
      : '';
    if (badgeSlot.innerHTML !== html) badgeSlot.innerHTML = html;
  }
  const slot = document.getElementById('rulesProbeSlot');
  if (!slot) return;
  const tsr = state.status.server_tsr || [];
  const subs = state.status.server_subnets || [];
  const doms = (state.status.server_dns_domains || []).filter(Boolean);
  const probeKey = JSON.stringify({ state: state.status.state, tsr, subs, doms });
  if (slot.dataset.probeKey === probeKey) return;
  slot.dataset.probeKey = probeKey;
  if (state.status.state !== 'connected') {
    slot.innerHTML = '';
    return;
  }
  const cidrs = [...new Set([...subs, ...tsr].filter((x) => x && x.includes('/') && x !== '0.0.0.0/0' && x !== '::/0'))];

  slot.innerHTML = `
    <section class="list">
      <div class="probe-row">
        <div>
          <div class="mode-box-title">服务端下发路由探测</div>
          <div class="probe-badges mono">
            <span><b>TSr</b>${esc(tsr.length ? tsr.join(', ') : '无')}</span>
            <span><b>SUBNET</b>${esc(subs.length ? subs.join(', ') : '未下发')}</span>
            <span><b>Split-DNS</b>${esc(doms.length ? doms.join(', ') : '未下发')}</span>
          </div>
        </div>
        ${cidrs.length || doms.length ? `<button type="button" class="text soft-accent" id="importRoutesBtn">一键导入为规则</button>` : ''}
      </div>
    </section>
  `;
  slot.querySelector('#importRoutesBtn')?.addEventListener('click', () => {
    let added = 0;
    for (const d of doms) {
      if (!state.config.rules.some((r) => r.type === 'DOMAIN-SUFFIX' && r.value.toLowerCase() === d.toLowerCase())) {
        state.config.rules.push({ type: 'DOMAIN-SUFFIX', value: d, comment: '服务端下发 Split-DNS', enabled: true });
        added++;
      }
    }
    for (const c of cidrs) {
      if (!state.config.rules.some((r) => r.type === 'IP-CIDR' && r.value === c)) {
        state.config.rules.push({ type: 'IP-CIDR', value: c, comment: '服务端下发路由', enabled: true });
        added++;
      }
    }
    renderRules();
    showToast(added > 0 ? `已导入 ${added} 条路由，请点击「保存并应用规则」` : '服务端路由均已在列表中', 'ok');
  });
}

// 4. Proxy Snippet View
function renderProxy() {
  const root = document.getElementById('view-proxy');
  if (!root || !state.config) return;
  const addr = state.status.proxy?.listen_addr || state.config.listen_addr;
  const curlCmd = `curl -Ik --socks5-hostname ${addr} https://your-internal.corp`;

  root.innerHTML = `
    <p class="page-desc">复制下方本地代理片段到你的上游代理客户端，即可与虚拟网卡（VIF）及企业组网工具无缝共存。</p>

    <section class="list">
      <div class="code-head">
        <code style="font-size:11.5px;color:var(--muted)">ini</code>
        <div class="form-inline" style="gap:6px">
          <button type="button" class="icon" id="snipRefresh" title="刷新配置片段">${ICONS.refresh}</button>
          <button type="button" class="text action sm" id="snipCopy">${ICONS.copy}<span>复制</span></button>
        </div>
      </div>
      <div class="code-body">${highlightINI(state.proxySnippet)}</div>
    </section>

    <section class="guide-grid">
      <div class="guide-card">
        <div class="guide-card-head"><span class="ic-tile green" style="width:24px;height:24px;border-radius:6px">${ICONS.shieldCheck}</span>零路由冲突</div>
        <p>纯用户态运行，不创建虚拟网卡、不改系统路由表或 DNS，可与其他本地代理及企业组网工具同时常驻。</p>
      </div>
      <div class="guide-card">
        <div class="guide-card-head"><span class="ic-tile" style="width:24px;height:24px;border-radius:6px;color:var(--c5)">${ICONS.globe}</span>自动走隧道内网 DNS</div>
        <p>通过本地 SOCKS5 节点接入后，内网域名直接在当前 VPN 隧道内由服务端下发的 DNS 解析，无需额外维护静态 Host。</p>
      </div>
      <div class="guide-card">
        <div class="guide-card-head"><span class="ic-tile accent" style="width:24px;height:24px;border-radius:6px">${ICONS.network}</span>Wi-Fi 公网 + 以太网 VPN</div>
        <p>将系统网络服务顺序设为 Wi-Fi 优先，在「连接」页把隧道出口网卡固定为以太网即可实现物理双线路隔离。</p>
      </div>
      <div class="guide-card">
        <div class="guide-card-head"><span class="ic-tile amber" style="width:24px;height:24px;border-radius:6px">${ICONS.terminal}</span>终端快速验证</div>
        <p>连接隧道后，可在终端用以下命令直接验证内网域名解析与连通性：</p>
        <div class="curl-cmd">
          <code>${esc(curlCmd)}</code>
          <button type="button" class="icon" id="copyCurl" title="复制命令" style="width:20px;height:20px">${ICONS.copy}</button>
        </div>
      </div>
    </section>
  `;

  root.querySelector('#snipRefresh')?.addEventListener('click', async () => {
    await refreshProxySnippet();
    renderProxy();
    showToast('已刷新代理配置片段', 'ok');
  });
  root.querySelector('#snipCopy')?.addEventListener('click', async () => {
    if (await copyText(state.proxySnippet)) showToast('已复制代理配置片段到剪贴板', 'ok');
  });
  root.querySelector('#copyCurl')?.addEventListener('click', async () => {
    if (await copyText(curlCmd)) showToast('已复制验证命令', 'ok');
  });
}

// 5. Logs View
function filteredLogs() {
  const lvl = state.logLevel;
  const q = state.logFilter.trim().toLowerCase();
  return state.logs.filter((l) => {
    if (lvl !== 'ALL' && String(l.level || '').toUpperCase() !== lvl) return false;
    if (!q) return true;
    return String(l.message || '').toLowerCase().includes(q) || String(l.level || '').toLowerCase().includes(q);
  });
}

function renderLogs() {
  const root = document.getElementById('view-logs');
  if (!root) return;

  let box = root.querySelector('#logBox');
  if (!box) {
    root.innerHTML = `
      <p class="page-desc">实时查看 VPN 握手、服务端下发属性、内网 DNS 解析与代理转发记录。</p>

      <section class="list" style="flex:1;display:flex;flex-direction:column;min-height:0">
        <div class="log-toolbar">
          ${renderSegsHTML('log-level', [
            { value: 'ALL', label: '全部' },
            { value: 'DEBUG', label: 'DEBUG' },
            { value: 'INFO', label: 'INFO' },
            { value: 'WARN', label: 'WARN' },
            { value: 'ERROR', label: 'ERROR' },
          ], state.logLevel)}
          <div class="log-toolbar-acts">
            <input type="search" class="sess-filter" id="logFilterIn" placeholder="过滤关键字..." value="${esc(state.logFilter)}">
            <label style="display:inline-flex;align-items:center;gap:5px;font-size:12px;color:var(--fg-2)">
              <input type="checkbox" id="logAutoChk" style="accent-color:var(--accent)" ${state.logAutoScroll ? 'checked' : ''}> 自动滚动
            </label>
            <button type="button" class="text action" id="logCopy">复制</button>
            <button type="button" class="text action" id="logClear">清空</button>
          </div>
        </div>
        <div class="log-box" id="logBox"></div>
      </section>
    `;
    box = root.querySelector('#logBox');
    bindSegs(root, {
      'log-level': (v) => {
        state.logLevel = v;
        renderLogs();
      },
    });
    root.querySelector('#logFilterIn')?.addEventListener('input', (e) => { state.logFilter = e.target.value; renderLogs(); });
    root.querySelector('#logAutoChk')?.addEventListener('change', (e) => { state.logAutoScroll = e.target.checked; });
    root.querySelector('#logCopy')?.addEventListener('click', async () => {
      const txt = filteredLogs().map((e) => `[${e.timestamp}] [${e.level}] ${e.message}`).join('\n');
      if (await copyText(txt)) showToast('已复制日志到剪贴板', 'ok');
    });
    root.querySelector('#logClear')?.addEventListener('click', async () => {
      await api('POST', '/api/logs/clear');
      state.logs = [];
      renderLogs();
      showToast('已清空日志', 'ok');
    });
  }

  root.querySelectorAll('.segs[data-seg="log-level"] .opt').forEach((btn) => {
    const on = btn.dataset.segVal === state.logLevel;
    btn.classList.toggle('on', on);
    btn.setAttribute('aria-checked', on ? 'true' : 'false');
  });

  const filterEl = root.querySelector('#logFilterIn');
  if (filterEl && document.activeElement !== filterEl && filterEl.value !== state.logFilter) {
    filterEl.value = state.logFilter;
  }
  const autoChk = root.querySelector('#logAutoChk');
  if (autoChk && autoChk.checked !== state.logAutoScroll) {
    autoChk.checked = state.logAutoScroll;
  }

  const verbose = state.config?.verbose_log ? '1' : '0';
  const logKey = `${state.logLevel}\n${state.logFilter}\n${state.logs.length}\n${state.lastLogId}\n${verbose}`;
  if (box.dataset.logKey === logKey) return;
  box.dataset.logKey = logKey;

  const rows = filteredLogs();
  const emptyMsg =
    state.logs.length === 0
      ? '暂无日志记录'
      : state.logLevel === 'DEBUG' && !state.config?.verbose_log
      ? '当前未开启「详细调试日志」，可在「设置」中开启以记录 DEBUG 日志。'
      : '没有匹配的日志记录';
  box.innerHTML =
    rows.length === 0
      ? `<div class="empty-state">${emptyMsg}</div>`
      : rows
          .map(
            (e) => `<div class="log-line">
              <span class="log-ts">${esc(e.timestamp)}</span>
              <span class="log-lvl ${esc(e.level.toUpperCase())}">${esc(e.level.toUpperCase())}</span>
              <span class="log-msg">${esc(e.message)}</span>
            </div>`
          )
          .join('');
  if (state.logAutoScroll) box.scrollTop = box.scrollHeight;
}

// 6. Settings View (General grouped cards + Advanced + About + top-bar live search)
function prefRow(id, searchText, title, subHTML, controlHTML, { cls = '', extra = '' } = {}) {
  return `<div class="row pref${cls ? ' ' + cls : ''}"${id ? ` id="${id}"` : ''} data-search="${esc(searchText)}"${extra}>
    <div class="who">
      <div class="name">${esc(title)}</div>
      ${subHTML ? subHTML : ''}
    </div>
    ${controlHTML}
  </div>`;
}

function openLicenseModal() {
  const libs = [
    { name: 'Wails v3', license: 'MIT', desc: 'Cross-platform desktop webview shell' },
    { name: 'go-ipsec', license: 'MIT', desc: 'Pure-Go IKEv2 / IPsec protocol engine' },
    { name: 'go-tun2net', license: 'MIT', desc: 'Userspace TUN / gVisor netstack bridge' },
    { name: 'gVisor', license: 'Apache-2.0', desc: 'Userspace TCP/IP network stack' },
    { name: 'golang.org/x', license: 'BSD-3-Clause', desc: 'Go supplementary networking & crypto libraries' },
  ];
  openModal(`
    <div class="ehead">
      <div>
        <h2>${esc(t('Vane 开源许可说明'))}</h2>
        <p>${esc(t('本软件使用 MIT 许可证发布，以下为主要第三方组件：'))}</p>
      </div>
      <button type="button" class="icon" id="licClose">${ICONS.close}</button>
    </div>
    <div class="ebody">
      <section class="list">
        ${libs
          .map(
            (l) => `<div class="row" style="min-height:42px;padding:8px 14px">
              <div class="who">
                <div class="name">${esc(l.name)}</div>
                <div class="sub">${esc(l.desc)}</div>
              </div>
              <span class="badge sq mono">${esc(l.license)}</span>
            </div>`
          )
          .join('')}
      </section>
    </div>
    <div class="ebar">
      <button type="button" class="text primary" id="licDone">${esc(t('确定'))}</button>
    </div>
  `, {
    narrow: true,
    onMount: (dlg) => {
      dlg.querySelector('#licClose')?.addEventListener('click', closeModal);
      dlg.querySelector('#licDone')?.addEventListener('click', closeModal);
    },
  });
}

function renderSettings() {
  const root = document.getElementById('view-settings');
  if (!root || !state.config) return;
  const c = state.config;
  const isMac = state.meta.os === 'darwin';
  const isWeb = state.meta.mode === 'web';
  const isDark = (c.theme === 'dark') || (c.theme !== 'light' && window.matchMedia('(prefers-color-scheme: dark)').matches);
  const query = state.settingsQuery.trim().toLowerCase();
  const isSearching = query.length > 0;

  const langLabel = c.lang === 'zh' ? '简体中文' : c.lang === 'en' ? 'English' : t('跟随系统');
  const fontChoice = c.ui_font || null;
  const fontFamilyLabel = fontChoice?.family || t('系统默认');
  const fontStyleLabel = fontChoice?.name || t('系统默认');
  const matchedFamily = fontChoice ? state.fonts.families.find((f) => f.name === fontChoice.family) : null;
  const styleDisabled = !fontChoice || !matchedFamily || matchedFamily.styles.length <= 1;

  const autoSupported = state.autostart.supported;
  const autoOn = state.autostart.state === 'on' || state.autostart.state === 'allow';
  const autoNeedsAllow = state.autostart.state === 'allow';

  const ab = state.about || {
    version: state.meta.version,
    os: state.meta.os,
    arch: '',
    go_version: '',
    config_dir: '',
    config_dir_display: '~/.config/Vane',
    listen_addr: state.status.proxy?.listen_addr || c.listen_addr || '127.0.0.1:10808',
    memory_bytes: 0,
    log_count: state.logs.length,
    repo_url: 'https://github.com/vvard3n/Vane',
    license: 'MIT',
  };

  let versionSub = `${ab.os}${ab.arch ? ' / ' + ab.arch : ''}${ab.go_version ? ' · ' + ab.go_version : ''}`;
  if (state.updateCheck.checking) {
    versionSub = t('检查中...');
  } else if (state.updateCheck.error) {
    versionSub = t('检查更新失败：{err}', { err: state.updateCheck.error });
  } else if (state.updateCheck.status === 'up_to_date') {
    versionSub = t('已是最新');
  } else if (state.updateCheck.status === 'update_available') {
    versionSub = t('发现新版本 {v}', { v: state.updateCheck.latest });
  } else if (state.updateCheck.status === 'no_release') {
    versionSub = t('暂无已发布的 Release');
  }

  const memText = ab.memory_bytes > 0 ? formatBytes(ab.memory_bytes) : '--';
  const proxyURL = `http://${ab.listen_addr || c.listen_addr || '127.0.0.1:10808'}`;

  // Group 1: Appearance & typography
  const g1Rows = [
    prefRow('', '外观 appearance theme dark light system 浅色 深色 跟随系统', t('外观'), '',
      renderSegsHTML('set-theme', [
        { value: 'system', label: t('跟随系统') },
        { value: 'light', label: t('浅色') },
        { value: 'dark', label: t('深色') },
      ], c.theme || 'system')),
    prefRow('', '增加对比度 contrast high contrast 对比度', t('增加对比度'), '',
      renderSegsHTML('set-contrast', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], c.high_contrast ? '1' : '0')),
    prefRow('', '强调色 accent color 主题色 配色', t('强调色'), '',
      `<div class="accent-pick" role="radiogroup" aria-label="${esc(t('强调色'))}">
        ${ACCENTS.map((a) => {
          const on = (c.accent || '') === a.id;
          const col = isDark ? a.dark : a.light;
          return `<button type="button" class="swatch${on ? ' on' : ''}" data-accent="${esc(a.id)}" title="${esc(a.name)}" aria-checked="${on}" style="background:${col}"></button>`;
        }).join('')}
      </div>`),
    prefRow('', '减弱动态效果 reduce motion animation 动画', t('减弱动态效果'), '',
      renderSegsHTML('set-motion', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], c.reduce_motion ? '1' : '0')),
    prefRow('', '文字大小 text size zoom scale 字号 缩放', t('文字大小'), '',
      renderSegsHTML('set-zoom', [
        { value: '100', label: '100%' },
        { value: '110', label: '110%' },
        { value: '115', label: '115%' },
        { value: '120', label: '120%' },
        { value: '125', label: '125%' },
        { value: '150', label: '150%' },
      ], String(c.text_size || 100)), { cls: 'app-only' }),
    prefRow('uiFontRow', '界面字体 interface font ui font 字体 样式 weight', t('界面字体'),
      !state.fonts.available && state.fonts.loaded ? `<div class="sub">${esc(t('当前环境不支持枚举系统字体'))}</div>` : '',
      `<div class="font-controls">
        <button type="button" class="pick-btn" id="uiFontFamilyPick" ${!state.fonts.available ? 'disabled' : ''} aria-haspopup="menu" aria-expanded="false">
          <span>${esc(fontFamilyLabel)}</span>${ICONS.chevDown}
        </button>
        <button type="button" class="pick-btn" id="uiFontStylePick" ${styleDisabled ? 'disabled' : ''} aria-haspopup="menu" aria-expanded="false">
          <span>${esc(fontStyleLabel)}</span>${ICONS.chevDown}
        </button>
        <div class="font-preview">Aa 0123 · 中文</div>
      </div>`, { cls: 'font-row' }),
  ];

  // Group 2: Language & system behavior
  const g2Rows = [
    prefRow('', '语言 language locale 中文 英文 english system', t('语言'), '',
      `<button type="button" class="pick-btn" id="setLangPick" style="min-width:140px" aria-haspopup="menu" aria-expanded="false">
        <span>${esc(langLabel)}</span>${ICONS.chevDown}
      </button>`),
    !isWeb ? prefRow('', '点击托盘图标 tray click icon panel window 托盘 菜单栏 快捷面板 主窗口', t('点击托盘图标'), '',
      renderSegsHTML('set-tray', [
        { value: 'panel', label: t('打开快捷面板') },
        { value: 'window', label: t('打开主窗口') },
      ], c.tray_click || 'panel'), { cls: 'app-only' }) : '',
    isMac && !isWeb ? prefRow('', '菜单栏实时网速 menu bar speed rate 网速 速率 托盘', t('菜单栏实时网速'),
      `<div class="sub">${esc(t('在菜单栏图标右侧显示双行上传/下载速率；图标角标始终显示当前模式（E / R / G）。'))}</div>`,
      renderSegsHTML('set-tray-rate', [
        { value: 'off', label: t('关闭') },
        { value: 'connected', label: t('仅连接时') },
        { value: 'always', label: t('始终') },
      ], c.tray_rate_mode || 'connected'), { cls: 'app-only' }) : '',
    !isWeb ? prefRow('', '开机自启 launch at login autostart startup 登录 启动', t('开机自启'),
      autoNeedsAllow
        ? `<div class="sub pref-warn">${esc(t('已在系统登录项中被禁用，需前往系统设置允许后台运行。'))} ${isMac ? `<button type="button" class="text set-link-btn" id="openLoginItemsBtn">${esc(t('前往系统设置'))}</button>` : ''}</div>`
        : `<div class="sub">${esc(t('登录系统后自动在托盘/菜单栏静默启动 Vane，不弹出主窗口。'))}</div>`,
      renderSegsHTML('set-autostart', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], autoOn ? '1' : '0'), { cls: 'app-only' }) : '',
    !isWeb ? prefRow('', '退出前询问 confirm quit exit prompt 确认 退出', t('退出前询问'),
      `<div class="sub">${esc(t('退出应用前弹出确认提示，防止误触中断活动隧道。'))}</div>`,
      renderSegsHTML('set-confirm-quit', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], c.confirm_quit === false ? '0' : '1'), { cls: 'app-only' }) : '',
    isMac && !isWeb ? prefRow('', '显示程序坞 dock icon 隐藏 跟随窗口 显示', t('显示程序坞'), '',
      renderSegsHTML('set-dock', [
        { value: 'never', label: t('隐藏') },
        { value: 'when_open', label: t('跟随窗口') },
        { value: 'always', label: t('显示') },
      ], c.show_in_dock || 'when_open'), { cls: 'app-only' }) : '',
    !isWeb ? prefRow('', '轻量模式 lightweight mode memory webview 内存', t('轻量模式'),
      `<div class="sub">${esc(t('关闭窗口约 1 分钟后释放 WebView 内存（约 100 MB）；隧道与本地代理持续在线，再次打开时重新加载页面。'))}</div>`,
      renderSegsHTML('set-lightweight', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], c.lightweight_mode === false ? '0' : '1'), { cls: 'app-only' }) : '',
    prefRow('', '本地混合代理 local proxy listen port socks5 http 端口 地址', t('本地混合代理'),
      `<div class="sub">${esc(t('所有连接配置共享同一 SOCKS5 / HTTP 监听端口，切换 VPN 时无需改上游代理配置。'))}</div>`,
      `<div class="form-inline" style="gap:6px;flex:none">
        <input type="text" class="field-in mono" id="setListenAddr" style="width:176px" value="${esc(c.listen_addr || '127.0.0.1:10808')}">
        <button type="button" class="text action" id="setListenSave">${esc(t('应用'))}</button>
      </div>`),
  ].filter(Boolean);

  // Group 3: Advanced collapsible section
  const advRows = [
    !isWeb ? prefRow('', '打开 vane 时显示窗口 show window on start launch startup 启动 窗口', t('打开 Vane 时显示窗口'),
      `<div class="sub">${esc(t('关闭后正常打开 Vane 时仅驻留托盘/菜单栏，需要时点击图标打开。'))}</div>`,
      renderSegsHTML('set-show-window', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], c.show_window_on_start === false ? '0' : '1'), { cls: 'app-only' }) : '',
    prefRow('', '详细调试日志 verbose debug log 调试 日志', t('详细调试日志'),
      `<div class="sub">${esc(t('记录完整 VPN 协商报文与服务端属性，便于排障。'))}</div>`,
      renderSegsHTML('set-verbose', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], c.verbose_log ? '1' : '0')),
  ].filter(Boolean);

  // About Group 1: Version & Updates
  const aboutG1Rows = [
    prefRow('', '版本 version update check restart relaunch 更新 重启', t('版本'),
      `<div class="sub">${esc(versionSub)}</div>`,
      `<div class="pref-val">
        <code class="val-txt">${esc(ab.version)}</code>
        ${
          state.updateCheck.status === 'update_available'
            ? `<button type="button" class="text soft-accent sm" id="aboutDownloadBtn">${esc(t('前往下载'))}</button>`
            : `<button type="button" class="text action sm" id="aboutCheckUpdate" ${state.updateCheck.checking ? 'disabled' : ''}>${esc(state.updateCheck.checking ? t('检查中...') : t('检查'))}</button>`
        }
        ${!isWeb ? `<button type="button" class="text action sm app-only" id="aboutRestartBtn">${esc(t('仅重启'))}</button>` : ''}
      </div>`),
  ];

  // About Group 2: Paths, runtime diagnostics & links
  const aboutG2Rows = [
    prefRow('', '配置目录 config folder path directory 配置 路径', t('配置目录'), '',
      `<div class="pref-val">
        <code class="val-txt" title="${esc(ab.config_dir || ab.config_dir_display)}">${esc(ab.config_dir_display)}</code>
        <button type="button" class="icon" id="aboutCopyDir" title="${esc(t('复制'))}" style="width:24px;height:24px">${ICONS.copy}</button>
        ${!isWeb ? `<button type="button" class="text action sm app-only" id="aboutOpenDir">${esc(t('打开'))}</button>` : ''}
      </div>`),
    prefRow('', '日志 logs diagnostic 日志', t('日志'), '',
      `<div class="pref-val">
        <span class="val-txt">${esc(t('已记录 {n} 条', { n: ab.log_count }))}</span>
        <button type="button" class="text action sm" id="aboutViewLogs">${esc(t('查看'))}</button>
        <button type="button" class="text action sm" id="aboutCopyLogs">${esc(t('复制'))}</button>
      </div>`),
    prefRow('', '内存占用 memory usage rss 内存', t('内存占用'), '',
      `<div class="pref-val">
        <code class="val-txt" id="aboutMemVal">${esc(memText)}</code>
        <button type="button" class="text action sm" id="aboutRefreshMem">${esc(t('刷新'))}</button>
      </div>`),
    prefRow('', '本地代理地址 proxy address gateway 地址 端口', t('本地代理地址'), '',
      `<div class="pref-val">
        <code class="val-txt">${esc(proxyURL)}</code>
        <button type="button" class="icon" id="aboutCopyProxy" title="${esc(t('复制'))}" style="width:24px;height:24px">${ICONS.copy}</button>
      </div>`),
    prefRow('', '项目主页 website github repo 源码 官网', t('项目主页'), '',
      `<div class="pref-val">
        <span class="val-txt">github.com/vvard3n/Vane</span>
        <button type="button" class="text action sm" id="aboutOpenRepo">${esc(t('打开'))}</button>
      </div>`),
    prefRow('', '开源许可 license open source mit 协议', t('开源许可'), '',
      `<div class="pref-val">
        <span class="val-txt">${esc(ab.license || 'MIT')}</span>
        <button type="button" class="text action sm" id="aboutOpenLicense">${esc(t('查看'))}</button>
      </div>`),
    prefRow('', '反馈问题 issue bug feedback 反馈', t('反馈问题'), '',
      `<button type="button" class="text action sm" id="aboutOpenIssues">${esc(t('打开'))}</button>`),
    !isWeb ? prefRow('', '退出 vane quit exit 关闭 退出', t('退出 Vane'),
      `<div class="sub">${esc(t('关闭当前应用并停止本地混合代理，同时还原已接管的系统代理。'))}</div>`,
      `<button type="button" class="text danger sm app-only" id="setQuitBtn">${ICONS.power}<span>${esc(t('退出'))}</span></button>`, { cls: 'app-only' }) : '',
  ].filter(Boolean);

  const generalHTML = `
    <div class="set-part" data-part="general">
      <div class="set-search-part" ${isSearching ? '' : 'hidden'}>${esc(t('常规'))}</div>
      <section class="list prefs">${g1Rows.join('')}</section>
      <section class="list prefs">${g2Rows.join('')}</section>
      <details class="set-adv" id="setAdvDetails"${state.settingsAdvOpen || isSearching ? ' open' : ''}>
        <summary class="set-adv-head">
          <span>${esc(t('高级'))}</span>
          <span class="adv-chev" style="display:inline-flex">${ICONS.chevDown}</span>
        </summary>
        <section class="list prefs">${advRows.join('')}</section>
      </details>
    </div>
  `;

  const aboutHTML = `
    <div class="set-part" data-part="about">
      <div class="set-search-part" ${isSearching ? '' : 'hidden'}>${esc(t('关于'))}</div>
      <section class="list prefs">${aboutG1Rows.join('')}</section>
      <section class="list prefs">${aboutG2Rows.join('')}</section>
    </div>
  `;

  const parts = [];
  if (isSearching || state.settingsTab === 'general') parts.push(generalHTML);
  if (isSearching || state.settingsTab === 'about') parts.push(aboutHTML);
  parts.push(`<div class="set-none" id="setNone" hidden>${esc(t('未找到匹配的设置'))}</div>`);

  root.innerHTML = parts.join('');

  // Keep consistent spacing between stacked groups inside .set-part
  root.querySelectorAll('.set-part').forEach((part) => {
    part.style.display = 'flex';
    part.style.flexDirection = 'column';
    part.style.gap = '12px';
  });

  // Live filter when searching
  if (isSearching) {
    let totalVisible = 0;
    root.querySelectorAll('.set-part').forEach((part) => {
      let partVisible = 0;
      part.querySelectorAll('.row.pref').forEach((row) => {
        const hay = (row.dataset.search || '') + ' ' + row.textContent;
        const match = hay.toLowerCase().includes(query);
        row.hidden = !match;
        if (match) partVisible++;
      });
      part.querySelectorAll('.list.prefs').forEach((list) => {
        const anyRow = Array.from(list.querySelectorAll('.row.pref')).some((r) => !r.hidden);
        list.hidden = !anyRow;
      });
      const adv = part.querySelector('#setAdvDetails');
      if (adv) {
        const anyAdv = Array.from(adv.querySelectorAll('.row.pref')).some((r) => !r.hidden);
        adv.hidden = !anyAdv;
        if (anyAdv) adv.open = true;
      }
      part.hidden = partVisible === 0;
      totalVisible += partVisible;
    });
    const none = root.querySelector('#setNone');
    if (none) none.hidden = totalVisible > 0;
  }

  // Persist user's manual toggle of Advanced section
  const advEl = root.querySelector('#setAdvDetails');
  advEl?.addEventListener('toggle', () => {
    if (!state.settingsQuery.trim()) state.settingsAdvOpen = advEl.open;
  });

  // Bind segmented controls
  bindSegs(root, {
    'set-theme': (v) => { state.config.theme = v; saveConfig(state.config, { notice: '' }); },
    'set-contrast': (v) => { state.config.high_contrast = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-motion': (v) => { state.config.reduce_motion = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-zoom': (v) => { state.config.text_size = Number(v); saveConfig(state.config, { notice: '' }); },
    'set-tray': (v) => { state.config.tray_click = v; saveConfig(state.config, { notice: '' }); },
    'set-tray-rate': (v) => { state.config.tray_rate_mode = v; saveConfig(state.config, { notice: '' }); },
    'set-confirm-quit': (v) => { state.config.confirm_quit = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-show-window': (v) => { state.config.show_window_on_start = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-dock': (v) => { state.config.show_in_dock = v; saveConfig(state.config, { notice: '' }); },
    'set-lightweight': (v) => { state.config.lightweight_mode = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-verbose': (v) => { state.config.verbose_log = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-autostart': async (v) => {
      if (state.autostart.busy) return;
      state.autostart.busy = true;
      try {
        const res = await api('POST', '/api/ui/autostart', { enabled: v === '1' });
        state.autostart.state = res.state || 'off';
        state.autostart.supported = !!res.supported;
      } catch (err) {
        showToast(t('设置开机自启失败：{err}', { err: err.message }), 'err', 4200);
      } finally {
        state.autostart.busy = false;
        renderSettings();
      }
    },
  });

  // Accent swatches
  root.querySelectorAll('.swatch').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.config.accent = btn.dataset.accent;
      saveConfig(state.config, { notice: '' });
    });
  });

  // Language dropdown
  root.querySelector('#setLangPick')?.addEventListener('click', (e) => {
    const items = [
      { value: 'system', label: t('跟随系统') },
      { value: 'zh', label: '简体中文' },
      { value: 'en', label: 'English' },
    ];
    openMenu(e.currentTarget, items, c.lang || 'system', (val) => {
      state.config.lang = val;
      saveConfig(state.config, { notice: '' });
    });
  });

  // Font family & style dropdowns
  root.querySelector('#uiFontFamilyPick')?.addEventListener('click', (e) => {
    if (!state.fonts.available) return;
    const items = [
      { value: '', label: t('系统默认') },
      ...state.fonts.families.map((f) => ({ value: f.name, label: f.name, styles: f.styles })),
    ];
    openMenu(e.currentTarget, items, fontChoice?.family || '', (val, item) => {
      if (!val) {
        state.config.ui_font = null;
      } else {
        const styles = item.styles || [];
        const picked =
          styles.find((s) => s.weight === 400 && s.style === 'normal') ||
          styles.find((s) => s.style === 'normal') ||
          styles[0];
        state.config.ui_font = picked || null;
      }
      saveConfig(state.config, { notice: '' });
    }, {
      searchable: true,
      className: 'font-menu',
      searchPlaceholder: t('搜索字体…'),
      emptyText: t('无匹配字体'),
      renderLabel: (it) =>
        it.value
          ? `<span style="font-family:${esc('"' + it.value.replace(/"/g, '\\"') + '", var(--font)')}">${esc(it.label)}</span>`
          : esc(it.label),
    });
  });

  root.querySelector('#uiFontStylePick')?.addEventListener('click', (e) => {
    if (!matchedFamily || matchedFamily.styles.length <= 1) return;
    const items = matchedFamily.styles.map((s) => ({
      value: `${s.name}|${s.weight}|${s.style}|${s.stretch}`,
      label: s.name,
      face: s,
    }));
    const curKey = `${fontChoice.name}|${fontChoice.weight}|${fontChoice.style}|${fontChoice.stretch}`;
    openMenu(e.currentTarget, items, curKey, (_v, item) => {
      if (item?.face) {
        state.config.ui_font = item.face;
        saveConfig(state.config, { notice: '' });
      }
    });
  });

  // Login Items link (macOS)
  root.querySelector('#openLoginItemsBtn')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-url', { target: 'login_items' }).catch(() => {});
  });

  // Listen address apply
  root.querySelector('#setListenSave')?.addEventListener('click', () => {
    const val = (document.getElementById('setListenAddr')?.value || '').trim();
    if (!val) return showToast(t('监听地址不能为空'), 'warn');
    state.config.listen_addr = val;
    saveConfig(state.config, { notice: t('代理监听已更新为 {addr}', { addr: val }) });
  });

  // About actions
  root.querySelector('#aboutCheckUpdate')?.addEventListener('click', async () => {
    state.updateCheck = { checking: true, status: '', latest: '', url: '', error: '' };
    renderSettings();
    try {
      const res = await api('POST', '/api/ui/check-update');
      state.updateCheck = {
        checking: false,
        status: res.status || 'up_to_date',
        latest: res.latest || '',
        url: res.url || '',
        error: '',
      };
    } catch (err) {
      state.updateCheck = { checking: false, status: '', latest: '', url: '', error: err.message };
    }
    renderSettings();
  });

  root.querySelector('#aboutDownloadBtn')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-url', { target: 'releases' }).catch(() => {});
  });

  root.querySelector('#aboutRestartBtn')?.addEventListener('click', async () => {
    try {
      showToast(t('正在重启 Vane...'), 'ok');
      await api('POST', '/api/ui/restart');
    } catch (err) {
      showToast(t('重启失败：{err}', { err: err.message }), 'err', 4000);
    }
  });

  root.querySelector('#aboutCopyDir')?.addEventListener('click', async () => {
    if (await copyText(ab.config_dir || ab.config_dir_display)) {
      showToast(t('已复制配置目录路径'), 'ok');
    }
  });

  root.querySelector('#aboutOpenDir')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-path', { target: 'config_dir' }).catch((err) => showToast(err.message, 'err'));
  });

  root.querySelector('#aboutViewLogs')?.addEventListener('click', () => navigate('logs'));

  root.querySelector('#aboutCopyLogs')?.addEventListener('click', async () => {
    const entries = await api('GET', '/api/logs?since=0').catch(() => state.logs);
    const txt = (entries || []).map((e) => `[${e.timestamp}] [${e.level}] ${e.message}`).join('\n');
    if (await copyText(txt)) showToast(t('已复制全部日志'), 'ok');
  });

  root.querySelector('#aboutRefreshMem')?.addEventListener('click', async () => {
    try {
      const res = await api('GET', '/api/ui/memory');
      if (state.about) state.about.memory_bytes = res.memory_bytes;
      const el = root.querySelector('#aboutMemVal');
      if (el && res.memory_bytes > 0) el.textContent = formatBytes(res.memory_bytes);
      showToast(t('已刷新内存占用'), 'ok');
    } catch {}
  });

  root.querySelector('#aboutCopyProxy')?.addEventListener('click', async () => {
    if (await copyText(proxyURL)) showToast(t('已复制代理地址'), 'ok');
  });

  root.querySelector('#aboutOpenRepo')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-url', { target: 'repo' }).catch(() => {});
  });

  root.querySelector('#aboutOpenIssues')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-url', { target: 'issues' }).catch(() => {});
  });

  root.querySelector('#aboutOpenLicense')?.addEventListener('click', openLicenseModal);

  root.querySelector('#setQuitBtn')?.addEventListener('click', () => api('POST', '/api/ui/quit'));
}

// ---- Tray Quick Panel View (body.panel) ----

function fitPanelSoon() {
  if (!isPanel) return;
  requestAnimationFrame(() => {
    const root = document.getElementById('panelRoot');
    if (!root) return;
    const h = Math.ceil(root.scrollHeight);
    if (h > 100) {
      api('POST', '/api/ui/fit-panel', { height: h }).catch(() => {});
    }
  });
}

function patchPanelLive(root) {
  const st = state.status;
  const connected = st.state === 'connected';
  const onlineCount = onlineConnectionCount();
  const subEl = root.querySelector('#panelStateSub');
  if (subEl) {
    const nextSub = onlineCount > 1
      ? `${t('{n} 个连接在线', { n: onlineCount })} · ${formatUptime(st.connected_at)}`
      : connected
      ? `${t(statusText(st.state))} · ${formatUptime(st.connected_at)}`
      : t(statusText(st.state));
    if (subEl.textContent !== nextSub) subEl.textContent = nextSub;
  }
  const [upVal, upUnit] = splitRate(state.upRate);
  const upEl = root.querySelector('#panelUpRate');
  if (upEl) {
    const html = `${esc(upVal)}<span>${esc(upUnit)}</span>`;
    if (upEl.dataset.html !== html) {
      upEl.innerHTML = html;
      upEl.dataset.html = html;
    }
  }
  const [dnVal, dnUnit] = splitRate(state.downRate);
  const dnEl = root.querySelector('#panelDnRate');
  if (dnEl) {
    const html = `${esc(dnVal)}<span>${esc(dnUnit)}</span>`;
    if (dnEl.dataset.html !== html) {
      dnEl.innerHTML = html;
      dnEl.dataset.html = html;
    }
  }
}

function renderPanel(force = false) {
  const root = document.getElementById('panelRoot');
  if (!root || !state.config) return;

  const st = state.status;
  const active = isTunnelActive();
  const listenAddr = st.proxy?.listen_addr || state.config.listen_addr;
  const profiles = state.config.profiles || [];
  const multi = profiles.length > 1;
  const onlineCount = onlineConnectionCount();
  const { extra: panelExtra, visible: panelVisible } = partitionProfiles(state.panelConnsExpanded);
  const p = activeProfile();
  const canPwd = profileSupportsPassword(p);
  const fresh = passwordFreshness(p?.password_updated_at);
  const hasRowErr = multi && panelVisible.some((x) => connStatus(x.id).state === 'error' && connStatus(x.id).last_error);
  const structKey = JSON.stringify({
    state: st.state,
    err: hasRowErr ? '' : (st.last_error || ''),
    onlineCount,
    listenAddr,
    activeId: state.config.active_profile_id,
    profileName: activeProfileName(),
    panelExpanded: state.panelConnsExpanded,
    profiles: profiles.map((x) => {
      const cs = connStatus(x.id);
      return [x.id, x.name, cs.protocol || x.protocol, x.server, cs.state || 'disconnected', cs.local_ip || '', cs.last_error || ''];
    }),
    canPwd,
    iface: ifaceLabel(state.config.outbound_interface),
    localIp: st.local_ip || '',
    dns: st.tunnel_dns || [],
    fresh: fresh.label,
    mode: state.config.routing_mode,
    sysProxyActive: !!st.system_proxy_active,
    sysProxyErr: st.system_proxy_error || '',
    showPwd: state.panelShowPwd,
    pwdPlain: state.panelPwdPlain,
    busy: state.busy,
  });

  if (!force && root.childElementCount > 0 && root.dataset.structKey === structKey) {
    patchPanelLive(root);
    return;
  }
  root.dataset.structKey = structKey;

  const pwdFocused = document.activeElement?.id === 'panelPwdInput';
  const selStart = pwdFocused ? document.activeElement.selectionStart : 0;
  const headTitle = onlineCount > 1 ? 'VPN 网关' : activeProfileName();
  const connBtnLabel = active ? (multi ? t('全部断开') : t('断开')) : t('立即连接');

  const panelConnsHTML = multi
    ? `<section class="list">
        ${panelVisible.map((x) => {
          const cs = connStatus(x.id);
          const liveConn = cs.state === 'connected';
          const liveDial = cs.state === 'connecting';
          const liveErr = cs.state === 'error';
          const swOn = liveConn || liveDial || liveErr;
          const proto = normalizeProtocol(cs.protocol || x.protocol);
          const subTxt = liveErr && cs.last_error
            ? cs.last_error
            : liveConn && cs.local_ip
            ? `${t('已连接')} · ${cs.local_ip}`
            : t(statusText(cs.state));
          return `<div class="panel-conn-row" data-pid="${esc(x.id)}">
            <i class="gw-dot sm ${esc(cs.state)}" aria-hidden="true"></i>
            <div class="who">
              <div class="name">
                <span>${esc(x.name)}</span>
                <span class="badge sq mono">${esc(protocolLabel(proto))}</span>
              </div>
              <div class="sub${liveErr ? ' err' : ''}">${esc(subTxt)}</div>
            </div>
            <button type="button" class="lib-switch sm${swOn ? ' on' : ''}" data-act="switch" role="switch" aria-checked="${swOn}" aria-label="${esc(x.name)}" ${state.busy ? 'disabled' : ''}><i></i></button>
          </div>`;
        }).join('')}
        <div class="gw-fold panel-fold">
          <span></span>
          <div class="gw-fold-mid">
            ${
              panelExtra.length > 0
                ? `<button type="button" class="text sm gw-fold-btn${state.panelConnsExpanded ? ' open' : ''}" id="panelToggleMore" aria-expanded="${state.panelConnsExpanded}">
                    <span>${esc(state.panelConnsExpanded ? t('收起') : t('显示其余 {n} 个', { n: panelExtra.length }))}</span>
                    ${ICONS.chevDown}
                  </button>`
                : ''
            }
          </div>
          <div class="gw-fold-right">
            <button type="button" class="text sm gw-manage-btn" id="panelManageConns" title="${esc(t('管理连接'))}">
              ${ICONS.listManage}<span>${esc(t('管理'))}</span>
            </button>
          </div>
        </div>
      </section>`
    : '';

  root.innerHTML = `
    <div class="panel-head">
      <div class="panel-dot-box ${esc(st.state)}"><i></i></div>
      <div class="who">
        <div class="title">${esc(headTitle)}</div>
        <div class="sub ${esc(st.state)}" id="panelStateSub"></div>
      </div>
      <button type="button" class="text ${state.panelShowPwd ? 'soft-accent' : 'action'} sm icon-only" id="panelPwdToggle" title="${esc(t('快速更新今日密码'))}" ${!canPwd || state.busy ? 'disabled' : ''}>${ICONS.key}</button>
      <button type="button" class="text ${active ? 'danger' : 'primary'} sm" id="panelConnBtn" ${state.busy ? 'disabled' : ''}>${esc(connBtnLabel)}</button>
    </div>

    ${
      state.panelShowPwd
        ? `<section class="list panel-pwd">
            <div class="panel-pwd-head">
              <span>更新「${esc(activeProfileName())}」密码</span>
              <button type="button" class="text soft-accent sm" id="panelPwdPaste" style="height:20px;padding:0 7px;font-size:11px">粘贴</button>
            </div>
            <div class="panel-pwd-row">
              <input type="${state.panelPwdPlain ? 'text' : 'password'}" class="field-in" id="panelPwdInput" placeholder="输入或粘贴新密码" value="${esc(state.panelPwdVal)}" style="height:26px;font-size:12px">
              <button type="button" class="text action sm icon-only" id="panelPwdEye" title="${state.panelPwdPlain ? '隐藏' : '显示'}">${state.panelPwdPlain ? ICONS.eyeOff : ICONS.eye}</button>
            </div>
            <div class="panel-pwd-acts">
              <button type="button" class="text action sm" id="panelPwdSaveOnly" ${!state.panelPwdVal || state.busy ? 'disabled' : ''}>仅保存</button>
              <button type="button" class="text primary sm" id="panelPwdSaveConn" ${!state.panelPwdVal || state.busy ? 'disabled' : ''}>保存并重连</button>
              <span style="flex:1"></span>
              <button type="button" class="text sm" id="panelPwdCancel">取消</button>
            </div>
          </section>`
        : ''
    }

    ${st.last_error && !hasRowErr ? `<div class="panel-err">${esc(st.last_error)}</div>` : ''}

    <section class="list panel-rates">
      <div class="panel-rate">
        <span class="k"><i class="chart-dot" style="background:var(--accent)"></i>${esc(t('上传'))}</span>
        <span class="v" id="panelUpRate"></span>
      </div>
      <div class="panel-rate">
        <span class="k"><i class="chart-dot" style="background:var(--c5)"></i>${esc(t('下载'))}</span>
        <span class="v" id="panelDnRate"></span>
      </div>
    </section>

    ${panelConnsHTML}

    <section class="list">
      <div class="panel-kv">
        <span class="k">${esc(t('本地代理'))}</span>
        <span class="v" style="display:inline-flex;align-items:center;gap:6px">
          ${st.system_proxy_active ? `<span class="badge green">${esc(t('已接管'))}</span>` : st.system_proxy_error ? `<span class="badge red" title="${esc(st.system_proxy_error)}">${esc(t('异常'))}</span>` : ''}
          <code id="panelCopyAddr" title="${esc(t('点击复制'))}" style="cursor:pointer">${esc(listenAddr)}</code>
        </span>
      </div>
      ${
        !multi
          ? `<div class="panel-kv">
              <span class="k">${esc(t('出口网卡'))}</span>
              <span class="v">${esc(ifaceLabel(state.config.outbound_interface))}</span>
            </div>
            ${st.local_ip ? `<div class="panel-kv"><span class="k">${esc(t('隧道 IP'))}</span><code class="v">${esc(st.local_ip)}</code></div>` : ''}
            ${st.tunnel_dns?.length ? `<div class="panel-kv"><span class="k">${esc(t('隧道 DNS'))}</span><code class="v">${esc(st.tunnel_dns.join(', '))}</code></div>` : ''}`
          : ''
      }
      <div class="panel-kv">
        <span class="k">${esc(t('密码状态'))}</span>
        <span class="v" style="color:${fresh.isToday ? 'var(--green)' : 'var(--amber)'};font-weight:500">${esc(fresh.label)}</span>
      </div>
    </section>

    <div>
      <div class="panel-mode">
        <span style="font-size:11.5px;font-weight:500;color:var(--fg-2)">${esc(t('分流模式'))}</span>
        ${renderSegsHTML('panel-mode', [
          { value: 'vpn_only', label: t('外部') },
          { value: 'split_rules', label: t('规则') },
          { value: 'global', label: t('全局') },
        ], state.config.routing_mode)}
      </div>
      <p class="panel-mode-hint">${
        state.config.routing_mode === 'global'
          ? '连接后自动接管系统代理，全部流量走 VPN（断开自动还原）'
          : state.config.routing_mode === 'split_rules'
          ? '连接后自动接管系统代理，命中规则走 VPN，其余直连'
          : '不修改系统代理，进入端口流量直进 VPN（供上游分流）'
      }</p>
    </div>

    <div class="panel-foot">
      <button type="button" class="text sm" id="panelCopySnip">${ICONS.copy}<span>${esc(t('代理配置'))}</span></button>
      <button type="button" class="text sm" id="panelOpenMain">${ICONS.openExt}<span>${esc(t('控制台'))}</span></button>
      <span class="grow"></span>
      <button type="button" class="text sm" id="panelQuit" style="color:var(--red)">${ICONS.power}<span>${esc(t('退出'))}</span></button>
    </div>
  `;

  patchPanelLive(root);

  root.querySelector('#panelConnBtn')?.addEventListener('click', toggleConnection);
  root.querySelector('#panelPwdToggle')?.addEventListener('click', () => {
    state.panelShowPwd = !state.panelShowPwd;
    if (state.panelShowPwd) state.panelPwdVal = '';
    renderPanel();
    if (state.panelShowPwd) document.getElementById('panelPwdInput')?.focus();
  });

  if (state.panelShowPwd) {
    const inp = root.querySelector('#panelPwdInput');
    if (pwdFocused && inp) { inp.focus(); inp.setSelectionRange(selStart, selStart); }
    inp?.addEventListener('input', (e) => {
      state.panelPwdVal = e.target.value;
      const disabled = !state.panelPwdVal || state.busy;
      const b1 = document.getElementById('panelPwdSaveOnly');
      const b2 = document.getElementById('panelPwdSaveConn');
      if (b1) b1.disabled = disabled;
      if (b2) b2.disabled = disabled;
    });
    const submitInline = async (reconnect) => {
      if (!state.panelPwdVal) return;
      const ok = await updatePassword(state.config.active_profile_id, state.panelPwdVal, reconnect);
      if (ok) {
        state.panelPwdVal = '';
        state.panelShowPwd = false;
        renderPanel();
      }
    };
    inp?.addEventListener('keydown', (e) => { if (e.key === 'Enter') submitInline(true); });
    root.querySelector('#panelPwdPaste')?.addEventListener('click', async () => {
      const txt = (await pasteText()).replace(/[\r\n]+/g, '');
      if (txt) {
        state.panelPwdVal = txt;
        renderPanel(true);
        document.getElementById('panelPwdInput')?.focus();
      }
    });
    root.querySelector('#panelPwdEye')?.addEventListener('click', () => {
      state.panelPwdPlain = !state.panelPwdPlain;
      renderPanel();
      document.getElementById('panelPwdInput')?.focus();
    });
    root.querySelector('#panelPwdSaveOnly')?.addEventListener('click', () => submitInline(false));
    root.querySelector('#panelPwdSaveConn')?.addEventListener('click', () => submitInline(true));
    root.querySelector('#panelPwdCancel')?.addEventListener('click', () => {
      state.panelShowPwd = false;
      state.panelPwdVal = '';
      renderPanel();
    });
  }

  root.querySelectorAll('.panel-conn-row[data-pid]').forEach((row) => {
    const pid = row.dataset.pid;
    row.querySelector('[data-act="switch"]')?.addEventListener('click', () => {
      const on = isProfileLive(pid);
      setProfileConnected(pid, !on);
    });
  });
  root.querySelector('#panelToggleMore')?.addEventListener('click', () => {
    state.panelConnsExpanded = !state.panelConnsExpanded;
    renderPanel(true);
  });
  root.querySelector('#panelManageConns')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-main', { view: 'connection' });
  });
  root.querySelector('#panelCopyAddr')?.addEventListener('click', async () => {
    if (await copyText(listenAddr)) showToast(`已复制 ${listenAddr}`, 'ok');
  });
  root.querySelector('#panelCopySnip')?.addEventListener('click', async () => {
    await refreshProxySnippet();
    if (await copyText(state.proxySnippet)) showToast('已复制代理配置片段', 'ok');
  });
  root.querySelector('#panelOpenMain')?.addEventListener('click', () => api('POST', '/api/ui/open-main', { view: '' }));
  root.querySelector('#panelQuit')?.addEventListener('click', () => api('POST', '/api/ui/quit', { force: true }));

  bindSegs(root, { 'panel-mode': (v) => setRoutingMode(v) });
  fitPanelSoon();
}

// ---- Modals: Quick Password & Profile Editor ----

function openQuickPasswordModal(initialProfileID) {
  const profiles = state.config?.profiles || [];
  let selectedID = initialProfileID || state.config?.active_profile_id || profiles[0]?.id || '';
  let showPwd = false;
  let reconnect = true;
  let pwdVal = '';

  const renderBody = (dlg) => {
    const target = profiles.find((p) => p.id === selectedID) || activeProfile();
    const isAct = !target || target.id === state.config.active_profile_id;
    const fresh = passwordFreshness(target?.password_updated_at);

    dlg.innerHTML = `
      <div class="ehead">
        <div>
          <h2>快速更新 VPN 密码</h2>
          <p>适用于每日轮换 / 动态口令，保存后可实时刷新连接</p>
        </div>
        <button type="button" class="icon" id="qpClose">${ICONS.close}</button>
      </div>
      <div class="ebody">
        <div class="list" style="padding:11px 13px;display:flex;flex-direction:column;gap:8px">
          ${
            profiles.length > 1
              ? `<div style="display:flex;align-items:center;justify-content:space-between;gap:10px">
                  <span style="font-size:12px;color:var(--muted)">目标配置</span>
                  <button type="button" class="pick-btn" id="qpProfPick" style="min-width:200px">
                    <span>${esc(target?.name || '')}${isAct ? '（当前启用）' : ''}</span>${ICONS.chevDown}
                  </button>
                </div>`
              : ''
          }
          <div style="display:flex;align-items:center;gap:8px">
            <b style="font-size:13px">${esc(target?.name || '')}</b>
            ${isAct ? '<span class="badge green">当前启用</span>' : ''}
            <span style="margin-left:auto;font-size:11px;color:${fresh.isToday ? 'var(--green)' : 'var(--amber)'}">${esc(fresh.label)}</span>
          </div>
          <div class="mono" style="font-size:11.5px;color:var(--muted)">
            ${esc(target?.server || '未填服务器')}${target?.username ? ` · ${esc(target.username)}` : ''}
          </div>
        </div>

        <div style="display:flex;flex-direction:column;gap:7px">
          <div style="display:flex;align-items:center;justify-content:space-between">
            <span style="font-size:12px;font-weight:500;color:var(--fg-2)">新密码</span>
            <button type="button" class="text action sm" id="qpPaste">${ICONS.clipboard}<span>从剪贴板粘贴</span></button>
          </div>
          <div class="form-inline">
            <input type="${showPwd ? 'text' : 'password'}" class="field-in" id="qpInput" placeholder="输入或粘贴今日新密码（回车立即提交）" value="${esc(pwdVal)}">
            <button type="button" class="text action icon-only" id="qpEye" title="${showPwd ? '隐藏' : '显示'}">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
          </div>
          <div class="form-err" id="qpErr"></div>
        </div>

        ${
          isAct
            ? `<label style="display:inline-flex;align-items:center;gap:7px;font-size:12px;color:var(--fg-2)">
                <input type="checkbox" id="qpReconn" style="accent-color:var(--accent)" ${reconnect ? 'checked' : ''}>
                保存后立即连接 / 重连隧道（实时刷新）
              </label>`
            : `<p class="page-desc">提示：该配置当前未启用，更新后仅保存密码，不影响当前隧道。</p>`
        }
      </div>
      <div class="ebar">
        <button type="button" class="text action" id="qpCancel">取消</button>
        <button type="button" class="text primary" id="qpSubmit">${isAct && reconnect ? '保存并立即重连' : '保存密码'}</button>
      </div>
    `;

    const submit = async () => {
      const val = document.getElementById('qpInput')?.value || '';
      if (!val) {
        dlg.querySelector('#qpErr').textContent = '请输入新密码';
        return;
      }
      const ok = await updatePassword(selectedID, val, isAct && reconnect);
      if (ok) closeModal();
    };

    dlg.querySelector('#qpClose')?.addEventListener('click', closeModal);
    dlg.querySelector('#qpCancel')?.addEventListener('click', closeModal);
    dlg.querySelector('#qpSubmit')?.addEventListener('click', submit);
    dlg.querySelector('#qpProfPick')?.addEventListener('click', (e) => {
      const opts = profiles.map((p) => ({
        value: p.id,
        label: p.id === state.config.active_profile_id ? `${p.name}（当前启用）` : p.name,
      }));
      openMenu(e.currentTarget, opts, selectedID, (v) => { selectedID = v; renderBody(dlg); });
    });
    dlg.querySelector('#qpPaste')?.addEventListener('click', async () => {
      const txt = (await pasteText()).replace(/[\r\n]+/g, '');
      if (txt) {
        pwdVal = txt;
        const el = dlg.querySelector('#qpInput');
        if (el) { el.value = txt; el.focus(); }
      }
    });
    dlg.querySelector('#qpEye')?.addEventListener('click', () => {
      pwdVal = dlg.querySelector('#qpInput')?.value || '';
      showPwd = !showPwd;
      renderBody(dlg);
    });
    dlg.querySelector('#qpReconn')?.addEventListener('change', (e) => {
      pwdVal = dlg.querySelector('#qpInput')?.value || '';
      reconnect = e.target.checked;
      renderBody(dlg);
    });
    const inp = dlg.querySelector('#qpInput');
    inp?.addEventListener('input', (e) => { pwdVal = e.target.value; });
    inp?.addEventListener('keydown', (e) => { if (e.key === 'Enter') submit(); });
    inp?.focus();
  };

  openModal('', { narrow: true, onMount: renderBody });
}

function openProfileEditorModal(draft, isNew) {
  let showPwd = false;
  draft.protocol = normalizeProtocol(draft.protocol);
  let acAuthMode = String(draft.cookie || '').trim() ? 'cookie' : 'creds';

  const renderBody = (dlg) => {
    const isAC = draft.protocol === 'anyconnect';
    const isPSK = !isAC && draft.auth_mode === 'psk';
    const isCookie = isAC && acAuthMode === 'cookie';
    const authOpts = isAC
      ? [
          { value: 'creds', label: '账号密码' },
          { value: 'cookie', label: 'Cookie 直连' },
        ]
      : [
          { value: 'eap', label: 'EAP（用户名 + 密码）' },
          { value: 'psk', label: 'PSK（预共享密钥）' },
        ];
    const curAuth = isAC ? acAuthMode : (draft.auth_mode || 'eap');
    const authLabel = (authOpts.find((o) => o.value === curAuth) || authOpts[0]).label;
    dlg.innerHTML = `
      <div class="ehead">
        <div>
          <h2>${isNew ? '新建连接配置' : '编辑连接配置'}</h2>
          <p>配置独立的 VPN 协议、服务器凭据与双线路出口网卡</p>
        </div>
        <button type="button" class="icon" id="peClose">${ICONS.close}</button>
      </div>
      <div class="ebody">
        <div class="row-head">
          <span class="label">协议</span>
          <div class="form-inline" style="gap:8px;flex:none">
            ${renderSegsHTML('pe-proto', [
              { value: 'ikev2', label: 'IKEv2' },
              { value: 'anyconnect', label: 'AnyConnect' },
            ], draft.protocol)}
          </div>
        </div>

        <div class="form-grid">
          <label for="peName">配置名称</label>
          <input type="text" class="field-in" id="peName" placeholder="例如：公司主线 / 备用网关" value="${esc(draft.name)}">

          <label for="peServer">服务器地址</label>
          <input type="text" class="field-in mono" id="peServer" placeholder="${isAC ? 'vpn.example.com 或 vpn.example.com:443' : 'vpn.example.com 或 IP（默认端口 500）'}" value="${esc(draft.server)}">

          <label>认证方式</label>
          <button type="button" class="pick-btn" id="peAuthPick">
            <span>${esc(authLabel)}</span>${ICONS.chevDown}
          </button>

          ${
            isAC
              ? `<label for="peGroup">连接组</label>
                 <input type="text" class="field-in" id="peGroup" placeholder="留空使用服务端默认组（可选）" value="${esc(draft.auth_group || '')}">
                 ${
                   isCookie
                     ? `<label for="peCookie">Session Cookie</label>
                        <div style="display:flex;flex-direction:column;gap:5px">
                          <div class="form-inline">
                            <input type="${showPwd ? 'text' : 'password'}" class="field-in mono" id="peCookie" placeholder="粘贴 webvpn Cookie 值" value="${esc(draft.cookie || '')}">
                            <button type="button" class="text action icon-only" id="peEye">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
                          </div>
                          <span class="page-desc">适用于企业 SSO / SAML / 2FA 登录后提取的 webvpn Cookie。</span>
                        </div>`
                     : `<label for="peUser">用户名</label>
                        <input type="text" class="field-in" id="peUser" placeholder="AnyConnect 账号" value="${esc(draft.username || '')}">
                        <label for="pePwd">密码</label>
                        <div class="form-inline">
                          <input type="${showPwd ? 'text' : 'password'}" class="field-in" id="pePwd" placeholder="AnyConnect 密码" value="${esc(draft.password || '')}">
                          <button type="button" class="text action icon-only" id="peEye">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
                        </div>`
                 }`
              : `<label for="peRemote">远程 ID</label>
                 <input type="text" class="field-in mono" id="peRemote" placeholder="通常为服务器域名" value="${esc(draft.remote_id)}">

                 <label for="peLocal">本地 ID</label>
                 <input type="text" class="field-in mono" id="peLocal" placeholder="${isPSK ? 'PSK 模式必填' : '留空自动使用用户名'}" value="${esc(draft.local_id)}">

                 ${
                   !isPSK
                     ? `<label for="peUser">用户名</label>
                        <input type="text" class="field-in" id="peUser" placeholder="IKEv2 账号" value="${esc(draft.username)}">
                        <label for="pePwd">密码</label>
                        <div class="form-inline">
                          <input type="${showPwd ? 'text' : 'password'}" class="field-in" id="pePwd" placeholder="IKEv2 密码" value="${esc(draft.password)}">
                          <button type="button" class="text action icon-only" id="peEye">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
                        </div>`
                     : `<label for="pePsk">共享密钥</label>
                        <input type="password" class="field-in" id="pePsk" placeholder="Pre-Shared Key" value="${esc(draft.psk)}">`
                 }`
          }

          <label for="peCA">CA 证书</label>
          <div class="form-inline">
            <input type="text" class="field-in mono" id="peCA" placeholder="留空使用系统根证书" value="${esc(draft.ca_cert_path)}">
            <button type="button" class="text action app-only" id="pePickCA">选择...</button>
          </div>
        </div>

        <div class="row-head" style="margin-top:6px">
          <span class="label">线路网卡与隧道参数</span>
          <button type="button" class="text action sm" id="peRefreshIf">${ICONS.refresh}<span>刷新网卡</span></button>
        </div>

        <div class="form-grid">
          <label>出口网卡</label>
          <button type="button" class="pick-btn" id="peIfPick">
            <span>${esc(draft.outbound_interface ? ifaceLabel(draft.outbound_interface) : '自动（跟随系统默认路由）')}</span>${ICONS.chevDown}
          </button>

          <label for="peDNS">隧道 DNS</label>
          <input type="text" class="field-in mono" id="peDNS" placeholder="留空自动使用 VPN 下发 DNS" value="${esc(draft.dns_override)}">

          <label for="peMTU">MTU</label>
          <input type="number" class="field-in mono" id="peMTU" style="width:110px" min="1200" max="1500" value="${esc(draft.mtu || 1400)}">

          <label>高级选项</label>
          <div style="display:flex;align-items:center;gap:18px;flex-wrap:wrap;font-size:12px;color:var(--fg-2)">
            <label style="display:inline-flex;align-items:center;gap:6px;text-align:left">
              <button type="button" class="lib-switch${draft.auto_reconnect ? ' on' : ''}" id="peAutoRec" role="switch" aria-checked="${draft.auto_reconnect}"><i></i></button>
              断线自动重连
            </label>
            <label style="display:inline-flex;align-items:center;gap:6px;text-align:left">
              <button type="button" class="lib-switch${draft.request_ipv6 ? ' on' : ''}" id="peIPv6" role="switch" aria-checked="${draft.request_ipv6}"><i></i></button>
              请求 IPv6
            </label>
            ${
              isAC
                ? `<label style="display:inline-flex;align-items:center;gap:6px;text-align:left">
                    <button type="button" class="lib-switch${draft.insecure_skip_verify ? ' on' : ''}" id="peSkipTLS" role="switch" aria-checked="${!!draft.insecure_skip_verify}"><i></i></button>
                    跳过证书校验
                  </label>`
                : ''
            }
          </div>
        </div>
        <div class="form-err" id="peErr"></div>
      </div>
      <div class="ebar">
        <button type="button" class="text action" id="peCancel">取消</button>
        <button type="button" class="text action" id="peSave">保存</button>
        <button type="button" class="text primary" id="peSaveConn">保存并启用连接</button>
      </div>
    `;

    const syncInputs = () => {
      draft.name = dlg.querySelector('#peName')?.value ?? draft.name;
      draft.server = dlg.querySelector('#peServer')?.value ?? draft.server;
      if (draft.protocol === 'anyconnect') {
        draft.auth_group = dlg.querySelector('#peGroup')?.value ?? draft.auth_group;
        if (acAuthMode === 'cookie') {
          draft.cookie = dlg.querySelector('#peCookie')?.value ?? draft.cookie;
        } else {
          draft.username = dlg.querySelector('#peUser')?.value ?? draft.username;
          draft.password = dlg.querySelector('#pePwd')?.value ?? draft.password;
        }
      } else {
        draft.remote_id = dlg.querySelector('#peRemote')?.value ?? draft.remote_id;
        draft.local_id = dlg.querySelector('#peLocal')?.value ?? draft.local_id;
        if (draft.auth_mode !== 'psk') {
          draft.username = dlg.querySelector('#peUser')?.value ?? draft.username;
          draft.password = dlg.querySelector('#pePwd')?.value ?? draft.password;
        } else {
          draft.psk = dlg.querySelector('#pePsk')?.value ?? draft.psk;
        }
      }
      draft.ca_cert_path = dlg.querySelector('#peCA')?.value ?? draft.ca_cert_path;
      draft.dns_override = dlg.querySelector('#peDNS')?.value ?? draft.dns_override;
      draft.mtu = Number(dlg.querySelector('#peMTU')?.value) || 1400;
    };

    const persist = async (connectNow) => {
      syncInputs();
      if (!draft.server.trim()) {
        dlg.querySelector('#peErr').textContent = '请填写服务器地址';
        return;
      }
      if (draft.protocol === 'anyconnect') {
        if (acAuthMode === 'cookie') {
          if (!String(draft.cookie || '').trim()) {
            dlg.querySelector('#peErr').textContent = '请填写 webvpn Session Cookie';
            return;
          }
        } else {
          draft.cookie = '';
          if (connectNow && (!String(draft.username || '').trim() || !draft.password)) {
            dlg.querySelector('#peErr').textContent = '请填写用户名和密码';
            return;
          }
        }
      } else if (connectNow) {
        if (draft.auth_mode === 'psk') {
          if (!draft.psk || !String(draft.local_id || '').trim()) {
            dlg.querySelector('#peErr').textContent = 'PSK 模式需填写共享密钥与本地 ID';
            return;
          }
        } else if (!String(draft.username || '').trim() || !draft.password) {
          dlg.querySelector('#peErr').textContent = '请填写用户名和密码';
          return;
        }
      }
      if (!draft.name.trim()) draft.name = draft.server.trim();

      const next = structuredClone(state.config);
      const idx = next.profiles.findIndex((p) => p.id === draft.id);
      if (idx >= 0) {
        if (next.profiles[idx].password !== draft.password && draft.password) {
          draft.password_updated_at = new Date().toISOString();
        }
        next.profiles[idx] = draft;
      } else {
        if (draft.password) draft.password_updated_at = new Date().toISOString();
        next.profiles.push(draft);
      }
      if (next.profiles.length === 1) {
        next.active_profile_id = draft.id;
      }
      const ok = await saveConfig(next, { notice: connectNow ? '' : '配置已保存' });
      if (!ok) return;
      closeModal();
      if (connectNow) await setProfileConnected(draft.id, true, { reconnect: true });
    };

    dlg.querySelector('#peClose')?.addEventListener('click', closeModal);
    dlg.querySelector('#peCancel')?.addEventListener('click', closeModal);
    dlg.querySelector('#peSave')?.addEventListener('click', () => persist(false));
    dlg.querySelector('#peSaveConn')?.addEventListener('click', () => persist(true));

    bindSegs(dlg, {
      'pe-proto': (v) => { syncInputs(); draft.protocol = v; renderBody(dlg); },
    });

    dlg.querySelector('#peAuthPick')?.addEventListener('click', (e) => {
      syncInputs();
      openMenu(e.currentTarget, authOpts, curAuth, (val) => {
        if (isAC) acAuthMode = val; else draft.auth_mode = val;
        renderBody(dlg);
      });
    });

    dlg.querySelector('#peEye')?.addEventListener('click', () => {
      syncInputs(); showPwd = !showPwd; renderBody(dlg);
    });
    dlg.querySelector('#pePickCA')?.addEventListener('click', async () => {
      try {
        const res = await api('POST', '/api/ui/pick-cert');
        if (res.path) {
          syncInputs();
          draft.ca_cert_path = res.path;
          renderBody(dlg);
        }
      } catch (err) {
        showToast(err.message, 'warn');
      }
    });
    dlg.querySelector('#peRefreshIf')?.addEventListener('click', async () => {
      syncInputs();
      await refreshInterfaces();
      showToast(`已刷新 ${state.interfaces.length} 个网络接口`, 'ok');
      renderBody(dlg);
    });
    dlg.querySelector('#peIfPick')?.addEventListener('click', (e) => {
      syncInputs();
      const opts = [
        { value: '', label: '自动（跟随系统默认路由）' },
        ...state.interfaces.map((i) => ({ value: i.name, label: ifaceFullLabel(i) })),
      ];
      openMenu(e.currentTarget, opts, draft.outbound_interface || '', (val) => {
        draft.outbound_interface = val;
        renderBody(dlg);
      });
    });
    dlg.querySelector('#peAutoRec')?.addEventListener('click', () => {
      syncInputs(); draft.auto_reconnect = !draft.auto_reconnect; renderBody(dlg);
    });
    dlg.querySelector('#peIPv6')?.addEventListener('click', () => {
      syncInputs(); draft.request_ipv6 = !draft.request_ipv6; renderBody(dlg);
    });
    dlg.querySelector('#peSkipTLS')?.addEventListener('click', () => {
      syncInputs(); draft.insecure_skip_verify = !draft.insecure_skip_verify; renderBody(dlg);
    });
  };

  openModal('', { onMount: renderBody });
}

// ---- Helper: Bind Segmented Controls ----

function bindSegs(container, handlers) {
  container.querySelectorAll('.segs .opt').forEach((btn) => {
    btn.addEventListener('click', () => {
      const name = btn.dataset.segName;
      const val = btn.dataset.segVal;
      if (handlers[name]) handlers[name](val);
    });
  });
}

// ---- Shell Chrome Events (Sidebar Toggle, Resize, Top Actions, Shortcuts) ----

function initChrome() {
  if (isPanel) {
    document.body.classList.remove('window', 'side-nav');
    document.body.classList.add('panel');
    document.getElementById('panelRoot').hidden = false;
    return;
  }

  // Navigation buttons
  document.querySelectorAll('#nav button[data-view]').forEach((btn) => {
    btn.addEventListener('click', () => navigate(btn.dataset.view));
  });
  document.getElementById('prefs')?.addEventListener('click', () => {
    if (state.view !== 'settings') {
      navigate('settings');
      return;
    }
    state.settingsMenuOpen = !state.settingsMenuOpen;
    syncSettingsSubUI();
  });
  document.querySelectorAll('#settingsSub button[data-set-tab]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const tab = btn.dataset.setTab;
      state.settingsTab = tab;
      state.settingsMenuOpen = true;
      if (state.settingsQuery) {
        state.settingsQuery = '';
        const findEl = document.getElementById('setFind');
        if (findEl) findEl.value = '';
      }
      if (state.view !== 'settings') {
        navigate('settings');
        return;
      }
      syncSettingsSubUI();
      updateCrumb();
      if (tab === 'about') {
        loadAbout().then(() => { if (state.view === 'settings') renderSettings(); });
      }
      renderSettings();
    });
  });

  const setFindEl = document.getElementById('setFind');
  setFindEl?.addEventListener('input', (e) => {
    state.settingsQuery = e.target.value;
    if (state.view === 'settings') renderSettings();
  });
  setFindEl?.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && setFindEl.value) {
      e.preventDefault();
      e.stopPropagation();
      setFindEl.value = '';
      state.settingsQuery = '';
      renderSettings();
    }
  });
  document.getElementById('sideGw')?.addEventListener('click', () => navigate('activity'));

  // Sidebar collapse/expand toggle (Magpie .side-toggle)
  const toggleSide = () => {
    document.body.classList.toggle('side-nav');
    localStorage.setItem('ikev2.sideNav', document.body.classList.contains('side-nav') ? '1' : '0');
  };
  document.getElementById('sideToggle')?.addEventListener('click', toggleSide);
  document.getElementById('topSideToggle')?.addEventListener('click', toggleSide);
  if (localStorage.getItem('ikev2.sideNav') === '0') {
    document.body.classList.remove('side-nav');
  }

  // Sidebar edge resize drag
  const edge = document.getElementById('sideEdge');
  const savedW = Number(localStorage.getItem('ikev2.sideW'));
  if (savedW >= 172 && savedW <= 280) {
    document.documentElement.style.setProperty('--side-w', `${savedW}px`);
  }
  edge?.addEventListener('mousedown', (e) => {
    e.preventDefault();
    document.body.classList.add('side-drag');
    const onMove = (ev) => {
      const w = Math.max(172, Math.min(280, Math.round(ev.clientX)));
      document.documentElement.style.setProperty('--side-w', `${w}px`);
      localStorage.setItem('ikev2.sideW', String(w));
    };
    const onUp = () => {
      document.body.classList.remove('side-drag');
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  });

  // Top bar actions
  document.getElementById('refreshBtn')?.addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    btn.classList.add('spin');
    await Promise.all([loadConfig(), refreshStatus(), refreshInterfaces(), refreshProxySnippet(), refreshRuleSetStatuses()]);
    if (state.view === 'logs') await refreshLogs();
    render();
    setTimeout(() => btn.classList.remove('spin'), 400);
  });

  document.getElementById('pinBtn')?.addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    const next = !state.meta.on_top;
    try {
      const res = await api('POST', '/api/ui/pin', { on: next });
      state.meta.on_top = !!res.on;
      btn.classList.toggle('on', state.meta.on_top);
      btn.setAttribute('aria-pressed', String(state.meta.on_top));
    } catch {}
  });

  document.getElementById('winclose')?.addEventListener('click', () => api('POST', '/api/ui/window-action', { action: 'close' }));
  document.querySelectorAll('#wincap button').forEach((btn) => {
    btn.addEventListener('click', () => api('POST', '/api/ui/window-action', { action: btn.dataset.cap }));
  });

  // Keyboard shortcuts
  window.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === ',') {
      e.preventDefault();
      navigate('settings');
    } else if (!isPanel && state.view === 'settings' && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
      e.preventDefault();
      const el = document.getElementById('setFind');
      if (el) {
        el.focus();
        el.select();
      }
    } else if (
      !isPanel &&
      state.meta.mode === 'desktop' &&
      state.meta.os === 'darwin' &&
      e.metaKey &&
      !e.ctrlKey &&
      !e.altKey &&
      !e.shiftKey &&
      e.key.toLowerCase() === 'q'
    ) {
      e.preventDefault();
      api('POST', '/api/ui/quit');
    }
  });
}

// ---- Bootstrap ----

async function boot() {
  initChrome();
  try {
    state.meta = await api('GET', '/api/ui/meta');
  } catch {}

  const os = state.meta.os;
  if (os === 'darwin') document.body.classList.add('mac');
  else if (os === 'windows') document.documentElement.classList.add('win');
  else if (os === 'linux') document.body.classList.add('linux');
  if (state.meta.mode === 'web') document.body.classList.add('web');

  const pinBtn = document.getElementById('pinBtn');
  if (pinBtn && state.meta.on_top) {
    pinBtn.classList.add('on');
    pinBtn.setAttribute('aria-pressed', 'true');
  }

  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    if (state.config) applyThemeAndPrefs(state.config);
  });

  await Promise.all([loadConfig(), refreshInterfaces(), refreshStatus(), refreshProxySnippet(), refreshRuleSetStatuses()]);
  if (!isPanel) {
    applyStaticI18n();
    navigate(state.view);
  } else {
    renderPanel();
  }
  schedulePoll();
}

boot();
