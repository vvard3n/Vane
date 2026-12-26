import {
  ACCENTS,
  ICONS,
  applyThemeAndPrefs,
  bindHelpPopover,
  buildTerminalProxyCommand,
  closeHelpPopover,
  closeMenus,
  closeModal,
  collectConfiguredAccounts,
  copyText,
  esc,
  formatBytes,
  formatUptime,
  highlightINI,
  highlightYAML,
  openMenu,
  openModal,
  pasteText,
  redactAccountsText,
  renderMaskedAccountHTML,
  renderSegsHTML,
  renderTextWithMaskedAccounts,
  showToast,
  splitBytes,
  splitRate,
} from './ui.js';
import { currentLang, setLang, t } from './i18n.js';
import { openWhatsNewModal, openUpdateConfirmModal } from './whatsnew.js';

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
  meta: { version: '1.2.0', os: 'darwin', mode: 'desktop', on_top: false },
  view: params.get('view') || 'activity',
  visible: true,
  busy: false,
  config: null,
  status: { state: 'disconnected', proxy: { active_conns: 0, vpn_conns: 0, direct_conns: 0, bytes_up: 0, bytes_down: 0, listen_addr: '127.0.0.1:10808' } },
  interfaces: [],
  logs: [],
  lastLogId: 0,
  proxySnippet: '',
  proxySnippetYAML: '',
  proxyFormat: 'ini',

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
  profileDetailCrumb: '',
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

  // Tray panel inline quick password & tab state
  panelTab: 'connection',
  panelUsageMetric: 'down',
  panelLogLevel: 'ALL',
  panelPwdProfileID: '',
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
  update: null,
};

let pollTimer = null;
let updatePollTimer = null;
let updateBgTimer = null;
let activeProfileDetailSync = null;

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

function isMaskAccounts() {
  return !!state.config?.mask_accounts;
}

function configuredAccounts() {
  return collectConfiguredAccounts(state.config?.profiles);
}

function renderMaskAccountsBtnHTML({ sm = false } = {}) {
  const on = isMaskAccounts();
  const label = t(on ? '账号已打码' : '账号打码');
  const cls = ['text', sm ? 'sm' : '', 'mask-acct-btn', on ? 'on' : ''].filter(Boolean).join(' ');
  return `<button type="button" class="${cls}" data-act="toggle-mask-acct" aria-pressed="${on}" title="${esc(label)}">${on ? ICONS.eyeOff : ICONS.eye}<span>${esc(label)}</span></button>`;
}

function syncMaskAccountsButtons(root = document) {
  const on = isMaskAccounts();
  const label = t(on ? '账号已打码' : '账号打码');
  const inner = `${on ? ICONS.eyeOff : ICONS.eye}<span>${esc(label)}</span>`;
  root.querySelectorAll('[data-act="toggle-mask-acct"]').forEach((btn) => {
    btn.classList.toggle('on', on);
    btn.setAttribute('aria-pressed', String(on));
    btn.title = label;
    btn.innerHTML = inner;
  });
}

async function toggleMaskAccounts() {
  if (!state.config) return;
  const prev = !!state.config.mask_accounts;
  const next = !prev;
  state.config.mask_accounts = next;
  syncMaskAccountsButtons(document);
  render();
  try {
    await api('POST', '/api/ui/mask-accounts', { on: next });
  } catch (err) {
    if (state.config) state.config.mask_accounts = prev;
    syncMaskAccountsButtons(document);
    render();
    showToast(t('保存失败：{err}', { err: err.message }), 'err', 4000);
  }
}

function formatLogLineForCopy(e, accounts, masked) {
  const msg = redactAccountsText(e?.message || '', accounts, masked);
  return `[${e?.timestamp || ''}] [${e?.level || ''}] ${msg}`;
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

function renderRoutingModeHelpHTML() {
  const cur = state.config?.routing_mode || 'vpn_only';
  const items = [
    {
      value: 'vpn_only',
      key: 'E',
      name: t('外部代理分流'),
      desc: t('不修改系统代理；进入本地端口的流量命中规则走对应连接，其余走默认连接，适合配合上游本地代理客户端分流。'),
    },
    {
      value: 'split_rules',
      key: 'R',
      name: t('内置规则分流'),
      desc: t('连接隧道后自动接管系统代理；命中规则走对应连接，其余直连；断开、切回外部分流或退出时自动还原。'),
    },
    {
      value: 'global',
      key: 'G',
      name: t('全局模式'),
      desc: t('连接隧道后自动接管系统代理；命中规则走对应连接，其余全部走默认连接；断开、切回外部分流或退出时自动还原。'),
    },
  ];
  return items
    .map((item) => {
      const isCur = item.value === cur;
      return `<div class="help-mode-item${isCur ? ' cur' : ''}">
        <div class="help-mode-head">
          <span class="help-mode-name">${esc(item.name)}</span>
          <span class="help-mode-key">${esc(item.key)}</span>
          ${isCur ? `<span class="help-mode-cur">${esc(t('当前'))}</span>` : ''}
        </div>
        <p class="help-mode-desc">${esc(item.desc)}</p>
      </div>`;
    })
    .join('');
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
    state.proxySnippetYAML = resp.yaml_snippet || '';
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
  setTitle('updateHideBtn', '暂隐 3 天');
  document.getElementById('updateHideBtn')?.setAttribute('aria-label', t('暂隐 3 天'));
  renderUpdateBadge();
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
  if (state.view === 'connection' && state.profileDetailCrumb) {
    crumb.innerHTML = `<span>${esc(t(meta.group))}</span><i>/</i><span>${esc(t(meta.title))}</span><i>/</i><b>${esc(state.profileDetailCrumb)}</b>`;
    return;
  }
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
  closeModal();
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
      if (state.panelTab === 'logs') await refreshLogs();
      renderPanel();
    } else {
      updateSidebarGateway();
      if (state.view === 'activity') renderActivity();
      else if (state.view === 'connection') renderConnection();
      else if (state.view === 'rules') renderRulesHeaderProbe();
      if (activeProfileDetailSync) activeProfileDetailSync();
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
    if ((!isPanel && state.view === 'logs') || (isPanel && state.panelTab === 'logs')) await refreshLogs();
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
  if (activeProfileDetailSync) activeProfileDetailSync();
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
                const isFallback = !isVPN && String(r.reason || '').startsWith('fallback:direct');
                const badgeCls = isVPN ? 'accent' : isFallback ? 'amber' : '';
                const badgeText = isVPN ? (r.via || r.route) : isFallback ? t('降级直连') : r.route;
                const badgeTitle = r.reason ? `${badgeText} · ${r.reason}` : badgeText;
                const tot = (r.bytes_up || 0) + (r.bytes_down || 0);
                return `<div class="req-row">
                  <code class="req-time">${esc(r.timestamp)}</code>
                  <span class="badge sq mono req-via ${badgeCls}" title="${esc(badgeTitle)}">${esc(badgeText)}</span>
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
  const masked = isMaskAccounts();
  const accounts = configuredAccounts();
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
    masked,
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
          ? `<div class="sub gw-conn-err">${renderTextWithMaskedAccounts(cs.last_error, accounts, masked, t('账号已打码'))}${p.server ? ` · ${esc(p.server)}` : ''}</div>`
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
            ${canPwd ? `<button type="button" class="text sm icon-only" data-act="pwd" title="${esc(t('改密码'))}" ${state.busy ? 'disabled' : ''}>${ICONS.key}</button>` : ''}
            <button type="button" class="lib-switch${swOn ? ' on' : ''}" data-act="switch" role="switch" aria-checked="${swOn}" aria-label="${esc(p.name)}" ${state.busy ? 'disabled' : ''}><i></i></button>
          </div>
        </div>`;
      }).join('');

  root.innerHTML = `
    ${st.last_error && !hasRowError ? `<div class="panel-err">${renderTextWithMaskedAccounts(st.last_error, accounts, masked, t('账号已打码'))}</div>` : ''}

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
    const btn = e.currentTarget;
    if (await copyText(listenAddr)) {
      if (btn?.isConnected) {
        btn.innerHTML = ICONS.check;
        btn.style.color = 'var(--green)';
        setTimeout(() => {
          if (btn.isConnected) {
            btn.innerHTML = ICONS.copy;
            btn.style.color = '';
          }
        }, 1400);
      }
      showToast(t('已复制 {addr}', { addr: listenAddr }), 'ok');
    } else {
      showToast(t('复制失败'), 'err');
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
  const masked = isMaskAccounts();
  const renderKey = JSON.stringify({
    activeId: state.config.active_profile_id,
    busy: state.busy,
    masked,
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
        fallback_direct: !!p.fallback_direct,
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
      <div class="row-head-acts">
        ${renderMaskAccountsBtnHTML()}
        <button type="button" class="text primary" id="connAdd">${ICONS.plus}<span>${esc(t('新建配置'))}</span></button>
      </div>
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
                const subPartsHTML = [esc(p.server || '未配置服务器')];
                if (isAC && p.auth_group) subPartsHTML.push(esc(`组 ${p.auth_group}`));
                if (supportsPwd && p.username) {
                  subPartsHTML.push(masked ? renderMaskedAccountHTML(p.username, t('账号已打码')) : esc(p.username));
                }
                subPartsHTML.push(esc(ifaceLabel(p.outbound_interface)));
                if (liveConn && cs.local_ip) subPartsHTML.push(esc(cs.local_ip));
                const tileCls = liveConn ? 'green' : liveDial ? 'amber' : liveErr ? 'red' : '';
                return `<div class="row conn-row" data-pid="${esc(p.id)}" tabindex="0">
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
                          ? `<span class="badge red" title="${esc(redactAccountsText(cs.last_error || '', configuredAccounts(), masked))}">连接失败</span>`
                          : ''
                      }
                      <span class="badge sq mono">${esc(protocolLabel(proto))}</span>
                      <span class="badge sq mono">${esc(authBadge)}</span>
                      ${p.fallback_direct ? `<span class="badge sq">${esc(t('断开直连'))}</span>` : ''}
                    </div>
                    <div class="sub mono">${subPartsHTML.join(' · ')}</div>
                  </div>
                  <div class="profile-acts">
                    ${
                      supportsPwd
                        ? `<button type="button" class="text icon-only" data-act="pwd" title="${esc(t('快速更新此配置密码'))}">${ICONS.key}</button>`
                        : ''
                    }
                    <button type="button" class="lib-switch${swOn ? ' on' : ''}" data-act="switch" role="switch" aria-checked="${swOn}" aria-label="${esc(t('连接开关'))}" ${state.busy ? 'disabled' : ''}><i></i></button>
                    <span class="row-chev" aria-hidden="true">${ICONS.chevRight}</span>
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
      fallback_direct: false,
    }, true);
  });

  root.querySelectorAll('.row[data-pid]').forEach((row) => {
    const pid = row.dataset.pid;
    const p = profiles.find((x) => x.id === pid);
    if (!p) return;
    const openDetail = () => openProfileEditorModal({ ...p }, false);
    row.querySelector('[data-act="switch"]')?.addEventListener('click', (e) => {
      e.stopPropagation();
      const on = isProfileLive(pid);
      setProfileConnected(pid, !on);
    });
    row.querySelector('[data-act="pwd"]')?.addEventListener('click', (e) => {
      e.stopPropagation();
      openQuickPasswordModal(pid);
    });
    row.addEventListener('click', (e) => {
      if (e.target.closest('button, a, input')) return;
      if (window.getSelection?.().toString().trim()) return;
      openDetail();
    });
    row.addEventListener('keydown', (e) => {
      if (e.target !== row) return;
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        openDetail();
      }
    });
  });
}

// 3. Rules View
let ruleSaveChain = Promise.resolve();

function persistRules(notice, { syncRuleSets = false } = {}) {
  const run = async () => {
    const ok = await saveConfig(state.config, { notice });
    if (!ok) {
      await loadConfig();
      if (state.view === 'rules') renderRules();
      return false;
    }
    if (syncRuleSets) {
      await refreshRuleSetStatuses();
      const hasMissingRS = (state.config.rules || []).some((r) => {
        if (!r.enabled || String(r.type || '').toUpperCase() !== 'RULE-SET') return false;
        const st = state.ruleSets[r.value];
        return !st || !st.updated_at;
      });
      if (hasMissingRS) {
        await refreshRuleSets('', false);
      } else if (state.view === 'rules') {
        renderRules();
      }
    }
    return true;
  };
  ruleSaveChain = ruleSaveChain.then(run, run);
  return ruleSaveChain;
}

function renderRulesHits() {
  const root = document.getElementById('view-rules');
  if (!root) return;
  const hits = state.status?.rule_hits || [];
  root.querySelectorAll('.rule-row').forEach((row) => {
    const idx = Number(row.dataset.ridx);
    const el = row.querySelector('[data-role="hits"]');
    if (!el) return;
    const count = Number(hits[idx] || 0);
    const txt = String(count);
    if (el.textContent !== txt) el.textContent = txt;
    el.classList.toggle('nonzero', count > 0);
  });
}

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
  const st = state.status;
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

  closeHelpPopover();
  root.innerHTML = `
    <div class="row-head">
      <span class="page-desc">${esc(t('规则按从上至下顺序匹配，修改后即时热生效，无需重连隧道。'))}</span>
      <div class="form-inline" style="gap:8px">
        <input type="search" class="sess-filter" id="ruleSearch" placeholder="搜索规则..." value="${esc(state.ruleSearch)}">
      </div>
    </div>

    <section class="list">
      <div class="mode-box">
        <div class="mode-box-head">
          <div class="form-inline" style="gap:8px">
            <span class="mode-title-group">
              <span class="mode-box-title">${esc(t('分流工作模式'))}</span>
              <button type="button" class="help-btn" id="rulesModeHelp" aria-label="${esc(t('查看分流模式说明'))}" aria-expanded="false">${ICONS.helpCircle}</button>
            </span>
            <span id="rulesSysBadge">${sysBadge}</span>
          </div>
          ${renderSegsHTML('rules-mode', [
            { value: 'vpn_only', label: t('外部代理分流') },
            { value: 'split_rules', label: t('内置规则分流') },
            { value: 'global', label: t('全局模式') },
          ], state.config.routing_mode)}
        </div>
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
        <span class="rule-col-hits">${esc(t('使用计数'))}</span>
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
                    <input type="text" class="field-in" id="ruleEditValIn" style="flex:1;min-width:180px" placeholder="${esc(editValPlaceholder)}" value="${esc(d.value)}">
                    <button type="button" class="pick-btn" id="ruleEditPolicyPick" style="width:140px;flex:none"><span>${esc(profileNameById(d.policy || state.config.active_profile_id))}</span>${ICONS.chevDown}</button>
                    <input type="text" class="field-in" id="ruleEditCommentIn" style="width:130px" placeholder="${esc(editIsRS ? '规则集名称（可选）' : '注释（可选）')}" value="${esc(d.comment)}">
                    <button type="button" class="text primary" id="ruleEditCommit">确定</button>
                    <button type="button" class="text" id="ruleEditCancel">取消</button>
                  </div>`;
                }
                const isRS = String(r.type || '').toUpperCase() === 'RULE-SET';
                const isRefreshing = state.ruleSetsRefreshing.has(r.value);
                const hitCount = Number(state.status?.rule_hits?.[idx] || 0);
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
                  <code class="rule-col-hits${hitCount > 0 ? ' nonzero' : ''}" data-role="hits">${hitCount}</code>
                  <span class="rule-col-comment" style="color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(r.comment || '')}</span>
                  <div class="rule-acts">
                    ${
                      isRS
                        ? `<button type="button" class="icon rule-refresh${isRefreshing ? ' spin' : ''}" data-role="refresh" title="${esc(t('刷新此规则集'))}" aria-label="${esc(t('刷新此规则集'))}" ${isRefreshing ? 'disabled' : ''}>${ICONS.refresh}</button>`
                        : ''
                    }
                  </div>
                </div>`;
              })
              .join('')
      }

      ${
        state.ruleShowAdd
          ? `<div class="rule-add-bar">
              <code style="color:var(--muted);width:28px;text-align:right">${rules.length + 1}</code>
              <button type="button" class="pick-btn" id="ruleTypePick" style="width:146px;flex:none">
                <span>${esc(state.ruleDraftType)}</span>${ICONS.chevDown}
              </button>
              <input type="text" class="field-in" id="ruleValIn" style="flex:1;min-width:180px" placeholder="${esc(valPlaceholder)}" value="${esc(state.ruleDraftVal)}">
              <button type="button" class="pick-btn" id="rulePolicyPick" style="width:140px;flex:none">
                <span>${esc(profileNameById(draftPolicyId))}</span>${ICONS.chevDown}
              </button>
              <input type="text" class="field-in" id="ruleCommentIn" style="width:130px" placeholder="${esc(state.ruleDraftType === 'RULE-SET' ? '规则集名称（可选）' : '注释（可选）')}" value="${esc(state.ruleDraftComment)}">
              <button type="button" class="text primary" id="ruleAddCommit">确定</button>
              <button type="button" class="text" id="ruleAddCancel">取消</button>
            </div>`
          : ''
      }

      <div class="rule-tbl-foot">
        <button type="button" class="text sm rule-tbl-btn" id="ruleAddToggle" title="添加规则" aria-label="添加规则">${ICONS.plus}</button>
        <button type="button" class="text sm rule-tbl-btn del" id="ruleDelSelected" title="删除选中规则" aria-label="删除选中规则" ${selectedVisible ? '' : 'disabled'}>${ICONS.minus}</button>
        <span class="grow"></span>
        ${
          hasRuleSets
            ? `<button type="button" class="text sm" id="ruleRefreshAll" ${state.ruleSetsBusy ? 'disabled' : ''}>${ICONS.refresh}<span>${esc(t(state.ruleSetsBusy ? '正在同步规则集...' : '刷新规则集'))}</span></button>`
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
      <button type="button" class="text" id="rulesResetHitsBtn" ${state.busy ? 'disabled' : ''}>${esc(t('重置计数器'))}</button>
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
    const commitAdd = async () => {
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
      await persistRules('规则已添加并热生效', { syncRuleSets: parsed.type === 'RULE-SET' });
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
    const commitEdit = async () => {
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
      await persistRules('规则已更新并热生效', { syncRuleSets: parsed.type === 'RULE-SET' });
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

  root.querySelector('#ruleDelSelected')?.addEventListener('click', async () => {
    const fPos = filtered.findIndex(({ idx }) => idx === state.ruleSelectedIdx);
    if (fPos < 0) return;
    state.ruleEditIdx = -1;
    state.config.rules.splice(state.ruleSelectedIdx, 1);
    const remaining = state.config.rules
      .map((r, idx) => ({ r, idx }))
      .filter(({ r }) => !q || r.type.toLowerCase().includes(q) || r.value.toLowerCase().includes(q) || (r.comment || '').toLowerCase().includes(q) || profileNameById(r.policy).toLowerCase().includes(q));
    state.ruleSelectedIdx = remaining.length > 0 ? remaining[Math.min(fPos, remaining.length - 1)].idx : -1;
    renderRules();
    await persistRules('规则已删除并热生效');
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
    row.querySelector('[data-role="en"]')?.addEventListener('change', async (e) => {
      const enabled = e.target.checked;
      const rule = state.config.rules[idx];
      if (!rule) return;
      rule.enabled = enabled;
      row.classList.toggle('disabled', !enabled);
      const isRS = String(rule.type || '').toUpperCase() === 'RULE-SET';
      await persistRules(enabled ? '规则已启用并热生效' : '规则已停用并热生效', { syncRuleSets: enabled && isRS });
    });
    row.querySelector('[data-role="policy"]')?.addEventListener('click', (e) => {
      const curVal = state.config.rules[idx].policy || state.config.active_profile_id;
      openMenu(e.currentTarget, profileMenuItems, curVal, async (val) => {
        state.config.rules[idx].policy = val;
        renderRules();
        await persistRules('规则连接已更新并热生效');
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
    openMenu(e.currentTarget, profileMenuItems, state.config.active_profile_id, async (val) => {
      state.config.active_profile_id = val;
      renderRules();
      await persistRules('默认连接已更新');
    });
  });

  root.querySelector('#directIfPick')?.addEventListener('click', (e) => {
    const opts = [{ value: '', label: '自动（系统默认路由）' }, ...state.interfaces.map((i) => ({ value: i.name, label: ifaceFullLabel(i) }))];
    openMenu(e.currentTarget, opts, state.config.direct_interface || '', async (val) => {
      state.config.direct_interface = val;
      renderRules();
      await persistRules('直连网卡已更新');
    });
  });

  root.querySelector('#rulesResetHitsBtn')?.addEventListener('click', async () => {
    try {
      state.status = await api('POST', '/api/rules/hits/reset');
      renderRulesHits();
      showToast(t('规则使用计数已重置'), 'ok');
    } catch (err) {
      showToast(err.message, 'err');
    }
  });
  bindSegs(root, { 'rules-mode': (v) => setRoutingMode(v) });
  bindHelpPopover(root.querySelector('#rulesModeHelp'), renderRoutingModeHelpHTML);
}

function renderRulesHeaderProbe() {
  renderRulesHits();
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
  slot.querySelector('#importRoutesBtn')?.addEventListener('click', async () => {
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
    if (added > 0) {
      renderRules();
      await persistRules(`已导入 ${added} 条路由并热生效`);
    } else {
      showToast('服务端路由均已在列表中', 'ok');
    }
  });
}

// 4. Proxy Snippet View
function renderProxy() {
  const root = document.getElementById('view-proxy');
  if (!root || !state.config) return;
  const addr = state.status.proxy?.listen_addr || state.config.listen_addr;
  const curlCmd = `curl -Ik --socks5-hostname ${addr} https://your-internal.corp`;
  const isYAML = state.proxyFormat === 'yaml';
  const currentSnippet = isYAML ? state.proxySnippetYAML : state.proxySnippet;

  root.innerHTML = `
    <p class="page-desc">${esc(t('复制下方本地代理片段到你的上游代理客户端，可通过策略组在 Vane 隧道与直连（DIRECT）间即时切换，并与虚拟网卡（VIF）及企业组网工具无缝共存。'))}</p>

    <section class="list">
      <div class="code-head">
        <div class="segs" role="tablist" aria-label="${esc(t('代理配置格式'))}">
          <button type="button" class="opt ${isYAML ? '' : 'on'}" role="tab" aria-selected="${!isYAML}" data-proxy-fmt="ini">INI</button>
          <button type="button" class="opt ${isYAML ? 'on' : ''}" role="tab" aria-selected="${isYAML}" data-proxy-fmt="yaml">YAML</button>
        </div>
        <div class="form-inline" style="gap:6px">
          <button type="button" class="icon" id="snipRefresh" title="刷新配置片段">${ICONS.refresh}</button>
          <button type="button" class="text sm" id="snipCopy">${ICONS.copy}<span>复制</span></button>
        </div>
      </div>
      <div class="code-body" id="snipCodeBody">${isYAML ? highlightYAML(currentSnippet) : highlightINI(currentSnippet)}</div>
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

  root.querySelectorAll('[data-proxy-fmt]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const fmt = btn.dataset.proxyFmt === 'yaml' ? 'yaml' : 'ini';
      if (state.proxyFormat === fmt) return;
      state.proxyFormat = fmt;
      const yamlNow = fmt === 'yaml';
      root.querySelectorAll('[data-proxy-fmt]').forEach((b) => {
        const active = b.dataset.proxyFmt === fmt;
        b.classList.toggle('on', active);
        b.setAttribute('aria-selected', String(active));
      });
      const bodyEl = root.querySelector('#snipCodeBody');
      if (bodyEl) {
        const text = yamlNow ? state.proxySnippetYAML : state.proxySnippet;
        bodyEl.innerHTML = yamlNow ? highlightYAML(text) : highlightINI(text);
      }
    });
  });

  root.querySelector('#snipRefresh')?.addEventListener('click', async () => {
    await refreshProxySnippet();
    renderProxy();
    showToast('已刷新代理配置片段', 'ok');
  });
  root.querySelector('#snipCopy')?.addEventListener('click', async () => {
    const text = state.proxyFormat === 'yaml' ? state.proxySnippetYAML : state.proxySnippet;
    if (await copyText(text)) showToast('已复制代理配置片段到剪贴板', 'ok');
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
            ${renderMaskAccountsBtnHTML()}
            <button type="button" class="text" id="logCopy">复制</button>
            <button type="button" class="text" id="logClear">清空</button>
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
      const accts = configuredAccounts();
      const masked = isMaskAccounts();
      const txt = filteredLogs().map((e) => formatLogLineForCopy(e, accts, masked)).join('\n');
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

  syncMaskAccountsButtons(root);

  const verbose = state.config?.verbose_log ? '1' : '0';
  const masked = isMaskAccounts();
  const accounts = configuredAccounts();
  const logKey = `${state.logLevel}\n${state.logFilter}\n${state.logs.length}\n${state.lastLogId}\n${verbose}\n${masked ? '1' : '0'}\n${accounts.join('\x00')}`;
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
              <span class="log-msg">${renderTextWithMaskedAccounts(e.message, accounts, masked, t('账号已打码'))}</span>
            </div>`
          )
          .join('');
  if (state.logAutoScroll) box.scrollTop = box.scrollHeight;
}

// 6. Settings View (General grouped cards + Advanced + About + top-bar live search)
function prefRow(id, searchText, title, subHTML, controlHTML, { cls = '', extra = '', titleHTML = '' } = {}) {
  return `<div class="row pref${cls ? ' ' + cls : ''}"${id ? ` id="${id}"` : ''} data-search="${esc(searchText)}"${extra}>
    <div class="who">
      <div class="name">${titleHTML || esc(title)}</div>
      ${subHTML ? subHTML : ''}
    </div>
    ${controlHTML}
  </div>`;
}

function confirmModalDialog(title, message, okLabel, danger = true) {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (val) => {
      if (settled) return;
      settled = true;
      closeModal();
      resolve(val);
    };
    openModal(
      `<div class="ehead">
        <div><h2>${esc(title)}</h2></div>
        <button type="button" class="icon" id="cfmClose" title="${esc(t('关闭'))}">${ICONS.close}</button>
      </div>
      <div class="ebody">
        <p style="margin:0;font-size:13px;line-height:1.55;color:var(--fg-2)">${esc(message)}</p>
      </div>
      <div class="ebar">
        <div class="ebar-left"></div>
        <div class="ebar-right">
          <button type="button" class="text" id="cfmCancel">${esc(t('取消'))}</button>
          <button type="button" class="text ${danger ? 'danger-fill' : 'primary'}" id="cfmOk">${esc(okLabel)}</button>
        </div>
      </div>`,
      {
        narrow: true,
        onMount: (dlg) => {
          dlg.querySelector('#cfmClose')?.addEventListener('click', () => finish(false));
          dlg.querySelector('#cfmCancel')?.addEventListener('click', () => finish(false));
          dlg.querySelector('#cfmOk')?.addEventListener('click', () => finish(true));
          dlg.querySelector('#cfmCancel')?.focus();
        },
        onClose: () => {
          if (!settled) {
            settled = true;
            resolve(false);
          }
        },
      }
    );
  });
}

async function uninstallVane(btn) {
  const confirmed = await confirmModalDialog(
    t('卸载 Vane？'),
    t('将断开当前 VPN 隧道并还原系统代理、移除开机自启项；随后退出 Vane 并删除配置目录（~/.config/vane）、日志文件与缓存。应用本体将保留在原位置，可手动移入废纸篓。'),
    t('卸载'),
    true
  );
  if (!confirmed) return;
  if (btn) btn.disabled = true;
  try {
    const r = await api('POST', '/api/ui/uninstall', {});
    if (r?.failed) {
      const left = (r.says || [])
        .filter((l) => l.startsWith('!'))
        .map((l) => l.slice(2))
        .join('; ');
      const retry = await confirmModalDialog(
        t('部分卸载步骤未能完成'),
        t('尚未删除数据文件，Vane 仍在运行。未完成项：{left}', { left: left || t('未知错误') }),
        t('重试'),
        true
      );
      if (retry) return uninstallVane(btn);
      return;
    }
    await api('POST', '/api/ui/uninstall/finish', {});
  } catch (err) {
    showToast(err.message, 'err', 4200);
  } finally {
    if (btn?.isConnected) btn.disabled = false;
  }
}

async function openWhatsNewFromSettings(btn, last = '') {
  if (btn) btn.disabled = true;
  let w = null;
  try {
    w = await api('GET', '/api/ui/whatsnew?all=1' + (last ? '&last=' + encodeURIComponent(last) : ''));
  } catch {
    w = null;
  } finally {
    if (btn?.isConnected) btn.disabled = false;
  }
  const list = w?.releases || [];
  const failed = !w || !!w.error;
  if (!list.length && !w?.current) {
    showToast(t('未能加载更新说明'), 'err');
    return;
  }
  openWhatsNewModal({
    releases: list,
    auto: false,
    failed,
    current: w?.current || state.meta.version,
    url: w?.url || '',
    last,
    total: w?.total || 0,
    isWeb: state.meta.mode === 'web',
    onRangeChange: (nextLast) => openWhatsNewFromSettings(null, nextLast),
    onRetry: () => openWhatsNewFromSettings(null, last),
  });
}

async function openUpdateWithNotes(u) {
  if (!u) return;
  const when = state.config?.whats_new_when || 'before';
  if (when !== 'before' || (u.state !== 'ready' && u.state !== 'found')) {
    openUpdateModal(u);
    return;
  }
  let notesData = null;
  try {
    notesData = await Promise.race([
      api('GET', '/api/ui/update/notes'),
      new Promise((r) => setTimeout(() => r(null), 6000)),
    ]);
  } catch {
    notesData = null;
  }
  const hasNotes = (notesData?.releases?.length > 0) || !!(u.notes || '').trim();
  if (!hasNotes) {
    openUpdateModal(u);
    return;
  }
  openUpdateConfirmModal(u, notesData, {
    isWeb: state.meta.mode === 'web',
    onOpenBasic: () => openUpdateModal(u),
    onConfirm: () => {
      if (u.state === 'ready') triggerInstallUpdate(u);
      else if (u.can_replace || u.can_open_pkg) startUpdateDownload();
      else openUpdateModal(u);
    },
  });
}

// Lightweight hover hint card for Settings › About (Magpie .set-hint)
let aboutHintInited = false;
function initAboutHoverHints() {
  if (aboutHintInited) return;
  aboutHintInited = true;

  const card = document.createElement('div');
  card.className = 'set-hint';
  card.setAttribute('aria-hidden', 'true');
  card.hidden = true;
  document.body.appendChild(card);

  let activeRow = null;
  let waitTimer = 0;

  const hide = () => {
    clearTimeout(waitTimer);
    activeRow = null;
    card.classList.remove('on');
    card.hidden = true;
  };

  const hintSubs = (row) =>
    [...row.querySelectorAll(':scope > .who > .sub')]
      .filter((s) => !s.hidden && getComputedStyle(s).getPropertyValue('--hint').trim() === '1' && s.textContent.trim());

  const showFor = (row) => {
    const subs = row?.isConnected ? hintSubs(row) : [];
    if (!subs.length) return hide();
    card.replaceChildren(
      ...subs.map((s) => {
        const p = document.createElement('p');
        p.textContent = s.textContent.trim();
        return p;
      })
    );
    card.hidden = false;
    const box = row.getBoundingClientRect();
    const who = (row.querySelector(':scope > .who') || row).getBoundingClientRect();
    const pad = parseFloat(getComputedStyle(card).paddingLeft) || 0;
    const w = card.offsetWidth;
    const h = card.offsetHeight;
    const left = Math.max(16, Math.min(who.left - pad, window.innerWidth - 16 - w));
    const under = window.innerHeight - 8 - (box.bottom + 4);
    const above = box.top - 52;
    const below = h <= under || under >= above;
    const top = Math.max(52, below ? Math.min(box.bottom + 4, window.innerHeight - 8 - h) : box.top - 4 - h);
    card.style.left = `${left}px`;
    card.style.top = `${top}px`;
    requestAnimationFrame(() => {
      if (activeRow === row) card.classList.add('on');
    });
  };

  const rowOf = (el) => (el instanceof Element ? el.closest('#view-settings .set-part[data-part="about"] .row.pref') : null);

  document.addEventListener('pointerover', (e) => {
    if (e.pointerType === 'touch') return;
    const r = rowOf(e.target);
    if (r === activeRow) return;
    hide();
    if (!r) return;
    activeRow = r;
    waitTimer = setTimeout(() => showFor(r), 400);
  }, { passive: true });

  document.addEventListener('pointerout', (e) => {
    if (!e.relatedTarget) hide();
  });
  document.addEventListener('pointerdown', hide, true);
  document.addEventListener('scroll', hide, { passive: true, capture: true });
  document.addEventListener('focusin', (e) => {
    let key = true;
    try { key = e.target.matches(':focus-visible'); } catch {}
    if (!key) return;
    const r = rowOf(e.target);
    if (r === activeRow) return;
    hide();
    if (!r) return;
    activeRow = r;
    showFor(r);
  });
  document.addEventListener('focusout', (e) => {
    if (rowOf(e.relatedTarget) !== activeRow) hide();
  });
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
    config_dir_display: '~/.config/vane',
    log_path: '',
    log_path_display: '',
    log_active: false,
    listen_addr: state.status.proxy?.listen_addr || c.listen_addr || '127.0.0.1:10808',
    memory_bytes: 0,
    log_count: state.logs.length,
    repo_url: 'https://github.com/vvard3n/Vane',
    license: 'MIT',
  };

  const u = state.update;
  let versionSub = `${ab.os}${ab.arch ? ' / ' + ab.arch : ''}${ab.go_version ? ' · ' + ab.go_version : ''}`;
  if (state.updateCheck.checking || u?.state === 'checking') {
    versionSub = t('检查中...');
  } else if (state.updateCheck.error) {
    versionSub = t('检查更新失败：{err}', { err: state.updateCheck.error });
  } else if (u?.state === 'downloading') {
    versionSub = formatUpdateProgress(u);
  } else if (u?.state === 'ready') {
    versionSub = t('{v} 已下载', { v: u.latest }) + (u.error ? ` · ${u.error}` : '');
    if (u.waiting) {
      versionSub += ' · ' + (u.using ? t('正在使用 Vane，稍后再重启') : t('连接空闲后自动重启'));
    } else if (u.gave_up) {
      versionSub += ' · ' + t('连接持续繁忙，Vane 未自动重启；重启或退出时完成更新');
    }
  } else if (u?.state === 'error' && u.retry) {
    versionSub = t('更新失败：{err}（点击重试）', { err: u.error || '' });
  } else if (u?.state === 'error' && u.error) {
    versionSub = t('检查更新失败：{err}', { err: u.error });
  } else if (u?.state === 'found' || u?.state === 'available' || state.updateCheck.status === 'update_available') {
    const sizeNote = u?.size > 0 ? ` · ${formatBytes(u.size)}` : '';
    versionSub = t('发现新版本 {v}', { v: u?.latest || state.updateCheck.latest }) + sizeNote;
  } else if (u?.state === 'latest' || state.updateCheck.status === 'up_to_date') {
    versionSub = t('已是最新');
  } else if (u?.state === 'no_release' || state.updateCheck.status === 'no_release') {
    versionSub = t('暂无已发布的 Release');
  } else if (c.update_auto === false) {
    versionSub = t('自动更新已关闭');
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
        ? `<div class="sub pref-warn">${esc(t('已在系统登录项中被禁用，需前往系统设置允许后台运行。'))} ${(isMac || state.meta.os === 'windows') ? `<button type="button" class="text set-link-btn" id="openLoginItemsBtn">${esc(t('前往系统设置'))}</button>` : ''}</div>`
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
        <button type="button" class="text" id="setListenSave">${esc(t('应用'))}</button>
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

  // About Group 1: Version & Updates (aligned with Magpie)
  const updateAutoOn = c.update_auto !== false;
  const updateAutoDL = c.update_auto_download !== false;
  const updateShowPill = c.update_show_pill !== false;
  const wnWhen = c.whats_new_when || 'before';
  const wnWhenLabels = { off: t('不显示'), before: t('更新前'), after: t('更新后') };
  const hasPendingUpdate = !!u?.has_update || ['ready', 'found', 'available'].includes(u?.state || '');
  const pillQuiet = updateShowPill && hasPendingUpdate && (!!u?.quiet || updatePillHidden(u?.latest));

  const aboutG1Rows = [
    prefRow('', '版本 version update check restart relaunch 更新 重启', t('版本'),
      `<div class="sub say">${esc(versionSub)}</div>`,
      `<div class="pref-val">
        <code class="val-txt">${esc(ab.version)}</code>
        ${(() => {
          const us = state.update?.state;
          if (us === 'downloading') {
            return `<button type="button" class="text sm" disabled>${esc(formatUpdateProgress(state.update))}</button>`;
          }
          if (us === 'ready' && state.update?.waiting) {
            return `<button type="button" class="text sm" id="aboutInstallNowBtn">${esc(t('立即重启'))}</button>
              <button type="button" class="text sm" id="aboutCancelWaitBtn">${esc(t('取消'))}</button>`;
          }
          if (us === 'ready') {
            return `<button type="button" class="text sm" id="aboutInstallUpdate">${esc(state.update.can_replace ? t('重启以更新') : t('打开安装包'))}</button>`;
          }
          if (us === 'found') {
            return `<button type="button" class="text sm" id="aboutDownloadBtn">${esc(t('下载更新'))}</button>`;
          }
          if (us === 'available' || state.updateCheck.status === 'update_available') {
            return `<button type="button" class="text sm" id="aboutDownloadBtn">${esc(state.update?.can_open_pkg ? t('下载安装包') : t('下载'))}</button>`;
          }
          if (us === 'error' && state.update?.retry) {
            return `<button type="button" class="text sm" id="aboutDownloadBtn">${esc(t('重试下载'))}</button>`;
          }
          const checking = state.updateCheck.checking || us === 'checking';
          return `<button type="button" class="text sm" id="aboutCheckUpdate" ${checking ? 'disabled' : ''}>${esc(checking ? t('检查中...') : t('检查'))}</button>`;
        })()}
        ${!isWeb && !['ready', 'downloading', 'found', 'available'].includes(state.update?.state || '')
          ? `<button type="button" class="text sm app-only" id="aboutRestartBtn">${esc(t('仅重启'))}</button>`
          : ''}
      </div>`),
    prefRow('', '更新内容 whats new changelog release notes 版本说明', t('更新内容'),
      `<div class="sub">${esc(t('自上次更新以来的版本说明'))}</div>`,
      `<button type="button" class="text sm" id="aboutWhatsNewBtn">${esc(t('打开'))}</button>`),
    prefRow('', '何时显示更新内容 when to show whats new 更新前 更新后 不显示', t('何时显示更新内容'),
      `<div class="sub">${esc(t('选择在更新前确认或更新后自动展示版本说明。'))}</div>`,
      `<button type="button" class="pick-btn" id="aboutWhatsNewWhenPick" aria-haspopup="menu" aria-expanded="false">
        <span>${esc(wnWhenLabels[wnWhen] || wnWhenLabels.before)}</span>${ICONS.chevDown}
      </button>`),
    prefRow('', '更新按钮 update button pill 顶栏 提示', t('更新按钮'),
      pillQuiet
        ? `<div class="sub say">${esc(t('已暂隐 3 天'))}</div>`
        : `<div class="sub">${esc(t('有新版本时在顶栏显示更新按钮'))}</div>`,
      `<div class="pref-val">
        ${pillQuiet ? `<button type="button" class="text sm" id="aboutShowPillAgain">${esc(t('重新显示'))}</button>` : ''}
        ${renderSegsHTML('set-update-pill', [
          { value: '0', label: t('关闭') },
          { value: '1', label: t('开启') },
        ], updateShowPill ? '1' : '0')}
      </div>`),
    prefRow('', '自动更新 automatic updates sha256 verify 校验', t('自动更新'),
      `<div class="sub">${esc(t('自动在后台检查 Vane 新版本。'))}</div>
       <div class="sub">${esc(t('每次更新均校验 GitHub Release 发布的 SHA-256 摘要，校验不通过不会安装。'))}</div>`,
      renderSegsHTML('set-update-auto', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], updateAutoOn ? '1' : '0'),
      {
        cls: 'update-auto-row',
        titleHTML: `${esc(t('自动更新'))}<span class="as-tip" aria-hidden="true">${ICONS.info}</span>`,
      }),
    prefRow('', '检查更新间隔 update check interval 30分钟 1小时 6小时 24小时', t('检查更新间隔'),
      `<div class="sub">${esc(updateAutoOn ? t('Vane 检查新版本的频率') : t('开启自动更新时生效'))}</div>`,
      renderSegsHTML('set-update-interval', [
        { value: '30', label: t('30 分钟') },
        { value: '60', label: t('1 小时') },
        { value: '360', label: t('6 小时') },
        { value: '1440', label: t('24 小时') },
      ], String(c.update_interval_min || 360)),
      { cls: updateAutoOn ? '' : 'off' }),
    prefRow('', '自动下载更新 download updates automatically 流量', t('自动下载更新'),
      `<div class="sub">${esc(updateAutoDL
        ? t('发现新版本后自动在后台下载并校验，仅在重启时切换。按流量计费网络建议关闭。')
        : t('仅显示新版本与文件大小，点击下载按钮后才开始下载。'))}</div>`,
      renderSegsHTML('set-update-auto-dl', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], updateAutoDL ? '1' : '0')),
    prefRow('', '自动重启更新 restart automatically idle 空闲', t('自动重启更新'),
      `<div class="sub">${esc(updateAutoOn ? t('下载完成后，在代理连接空闲且未操作窗口时自动重启完成更新') : t('开启自动更新时生效'))}</div>`,
      renderSegsHTML('set-update-auto-restart', [
        { value: '0', label: t('关闭') },
        { value: '1', label: t('开启') },
      ], c.update_auto_restart ? '1' : '0'),
      { cls: updateAutoOn ? '' : 'off' }),
  ];

  // About Group 2: Paths, runtime diagnostics, links & uninstall
  const aboutG2Rows = [
    prefRow('', '配置目录 config folder path directory 配置 路径', t('配置目录'),
      `<div class="sub">${esc(t('连接配置、分流规则与这些设置'))}</div>`,
      `<div class="pref-val">
        <code class="val-txt" title="${esc(ab.config_dir || ab.config_dir_display)}">${esc(ab.config_dir_display)}</code>
        <button type="button" class="icon" id="aboutCopyDir" title="${esc(t('复制'))}" style="width:24px;height:24px">${ICONS.copy}</button>
        ${!isWeb ? `<button type="button" class="text sm app-only" id="aboutOpenDir">${esc(t('打开'))}</button>` : ''}
      </div>`),
    prefRow('', '日志 logs diagnostic app.log 日志 文件', t('日志'),
      `<div class="sub">${esc(t('Vane 运行与排障日志，反馈问题时可附上'))}</div>`,
      ab.log_path
        ? `<div class="pref-val">
            <code class="val-txt" title="${esc(ab.log_path)}">${esc(ab.log_path_display || ab.log_path)}</code>
            <button type="button" class="icon" id="aboutCopyLogPath" title="${esc(t('复制'))}" style="width:24px;height:24px">${ICONS.copy}</button>
            ${!isWeb ? `<button type="button" class="text sm app-only" id="aboutOpenLogDir">${esc(t('打开'))}</button>` : ''}
          </div>`
        : `<div class="pref-val">
            <span class="val-txt">${esc(t('已记录 {n} 条', { n: ab.log_count }))}</span>
            <button type="button" class="text sm" id="aboutViewLogs">${esc(t('查看'))}</button>
            <button type="button" class="text sm" id="aboutCopyLogs">${esc(t('复制'))}</button>
          </div>`),
    prefRow('', '内存占用 memory usage rss 内存', t('内存占用'), '',
      `<div class="pref-val">
        <code class="val-txt" id="aboutMemVal">${esc(memText)}</code>
        <button type="button" class="text sm" id="aboutRefreshMem">${esc(t('刷新'))}</button>
      </div>`),
    prefRow('', '本地代理地址 proxy address gateway 地址 端口', t('本地代理地址'),
      `<div class="sub">${esc(t('供终端或上游代理工具接入的地址'))}</div>`,
      `<div class="pref-val">
        <code class="val-txt">${esc(proxyURL)}</code>
        <button type="button" class="icon" id="aboutCopyProxy" title="${esc(t('复制'))}" style="width:24px;height:24px">${ICONS.copy}</button>
      </div>`),
    prefRow('', '开源许可 license open source mit 协议', t('开源许可'),
      `<div class="sub">${esc(t('Vane 所用代码和组件的许可声明'))}</div>`,
      `<div class="pref-val">
        <span class="val-txt">${esc(ab.license || 'MIT')}</span>
        <button type="button" class="text sm" id="aboutOpenLicense">${esc(t('查看'))}</button>
      </div>`),
    !isWeb ? prefRow('', '退出 vane quit exit 关闭 退出', t('退出 Vane'),
      `<div class="sub">${esc(t('关闭当前应用并停止本地混合代理，同时还原已接管的系统代理。'))}</div>`,
      `<button type="button" class="text danger sm app-only" id="setQuitBtn">${ICONS.power}<span>${esc(t('退出'))}</span></button>`, { cls: 'app-only' }) : '',
    !isWeb ? prefRow('', '卸载 vane uninstall remove 卸载 清理', t('卸载 Vane'),
      `<div class="sub">${esc(t('断开隧道并还原系统代理、移除开机自启，退出后清理配置、日志与缓存文件'))}</div>`,
      `<button type="button" class="text danger sm app-only" id="setUninstallBtn">${esc(t('卸载…'))}</button>`, { cls: 'app-only' }) : '',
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
    'set-update-pill': (v) => { state.config.update_show_pill = v === '1'; saveConfig(state.config, { notice: '' }).then(renderUpdateBadge); },
    'set-update-auto': (v) => { state.config.update_auto = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-update-interval': (v) => { state.config.update_interval_min = Number(v); saveConfig(state.config, { notice: '' }); },
    'set-update-auto-dl': (v) => { state.config.update_auto_download = v === '1'; saveConfig(state.config, { notice: '' }); },
    'set-update-auto-restart': (v) => { state.config.update_auto_restart = v === '1'; saveConfig(state.config, { notice: '' }); },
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

  // Login Items / Startup Apps link (macOS / Windows)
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
      applyUpdateSnapshot(res);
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
    if (state.update && (state.update.state === 'found' || state.update.state === 'available' || state.update.retry)) {
      openUpdateWithNotes(state.update);
    } else {
      api('POST', '/api/ui/open-url', { target: 'releases' }).catch(() => {});
    }
  });

  root.querySelector('#aboutInstallUpdate')?.addEventListener('click', () => {
    if (state.update?.state === 'ready') openUpdateWithNotes(state.update);
  });

  root.querySelector('#aboutInstallNowBtn')?.addEventListener('click', () => {
    if (state.update?.state === 'ready') triggerInstallUpdate(state.update, 'now');
  });

  root.querySelector('#aboutCancelWaitBtn')?.addEventListener('click', async () => {
    try {
      await api('POST', '/api/ui/update/install', { when: 'cancel' });
      refreshUpdate();
    } catch (err) {
      showToast(err.message, 'err');
    }
  });

  root.querySelector('#aboutWhatsNewBtn')?.addEventListener('click', (e) => {
    openWhatsNewFromSettings(e.currentTarget);
  });

  root.querySelector('#aboutWhatsNewWhenPick')?.addEventListener('click', (e) => {
    const items = [
      { value: 'off', label: t('不显示') },
      { value: 'before', label: t('更新前') },
      { value: 'after', label: t('更新后') },
    ];
    openMenu(e.currentTarget, items, wnWhen, (val) => {
      if (val === wnWhen) return;
      state.config.whats_new_when = val;
      saveConfig(state.config, { notice: '' });
    });
  });

  root.querySelector('#aboutShowPillAgain')?.addEventListener('click', () => {
    skipUpdateVersion('');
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

  root.querySelector('#aboutCopyLogPath')?.addEventListener('click', async () => {
    if (await copyText(ab.log_path || ab.log_path_display)) {
      showToast(t('已复制日志路径'), 'ok');
    }
  });

  root.querySelector('#aboutOpenLogDir')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-path', { target: 'log_dir' }).catch((err) => showToast(err.message, 'err'));
  });

  root.querySelector('#aboutViewLogs')?.addEventListener('click', () => navigate('logs'));

  root.querySelector('#aboutCopyLogs')?.addEventListener('click', async () => {
    const entries = await api('GET', '/api/logs?since=0').catch(() => state.logs);
    const accts = configuredAccounts();
    const masked = isMaskAccounts();
    const txt = (entries || []).map((e) => formatLogLineForCopy(e, accts, masked)).join('\n');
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

  root.querySelector('#aboutOpenLicense')?.addEventListener('click', openLicenseModal);

  root.querySelector('#setQuitBtn')?.addEventListener('click', () => api('POST', '/api/ui/quit'));
  root.querySelector('#setUninstallBtn')?.addEventListener('click', (e) => uninstallVane(e.currentTarget));
  initAboutHoverHints();
}

// ---- Tray Quick Panel View (body.panel) ----

let panelScrollTimer = null;
function syncPanelScrollClass() {
  if (!isPanel) return;
  const body = document.getElementById('panelBody');
  if (!body) return;
  body.classList.toggle('has-scroll', body.scrollHeight > body.clientHeight + 1);
}

function fitPanelSoon() {
  if (!isPanel) return;
  requestAnimationFrame(() => {
    const root = document.getElementById('panelRoot');
    if (!root) return;
    const head = root.querySelector('.panel-head');
    const tabs = root.querySelector('.panel-tabs');
    const bodyInner = root.querySelector('.panel-body-inner');
    const foot = root.querySelector('.panel-foot');
    let h = 0;
    for (const el of [head, tabs, bodyInner, foot]) {
      if (el) h += el.getBoundingClientRect().height;
    }
    syncPanelScrollClass();
    const targetH = Math.ceil(h);
    if (targetH > 100) {
      api('POST', '/api/ui/fit-panel', { height: targetH }).catch(() => {});
    }
    if (panelScrollTimer) clearTimeout(panelScrollTimer);
    panelScrollTimer = setTimeout(syncPanelScrollClass, 220);
  });
}

function panelFilteredLogs() {
  const lvl = state.panelLogLevel;
  const rows = [];
  for (let i = state.logs.length - 1; i >= 0; i--) {
    const entry = state.logs[i];
    if (lvl !== 'ALL' && String(entry.level || '').toUpperCase() !== lvl) continue;
    rows.push(entry);
    if (rows.length >= 80) break;
  }
  return rows;
}

function patchPanelLive(root) {
  const st = state.status;
  const connected = st.state === 'connected';
  const onlineCount = onlineConnectionCount();

  // Connection tab live row subtitles
  const masked = isMaskAccounts();
  const accounts = configuredAccounts();
  root.querySelectorAll('[data-panel-conn-sub]').forEach((el) => {
    const pid = el.dataset.panelConnSub;
    const cs = connStatus(pid);
    const liveConn = cs.state === 'connected';
    const liveErr = cs.state === 'error';
    const nextHTML = liveErr && cs.last_error
      ? renderTextWithMaskedAccounts(cs.last_error, accounts, masked, t('账号已打码'))
      : esc(
          liveConn
            ? [t('已连接'), cs.local_ip || '', formatUptime(cs.connected_at)].filter(Boolean).join(' · ')
            : t(statusText(cs.state))
        );
    if (el.dataset.subHtml !== nextHTML) {
      el.dataset.subHtml = nextHTML;
      el.innerHTML = nextHTML;
    }
  });

  // Usage tab live stats, chart, and domain breakdown
  if (state.panelTab === 'usage') {
    const up = Number(st.proxy?.bytes_up) || 0;
    const down = Number(st.proxy?.bytes_down) || 0;
    const [totVal, totUnit] = splitBytes(up + down);
    const isUp = state.panelUsageMetric === 'up';
    const curRate = isUp ? state.upRate : state.downRate;
    const [rateVal, rateUnit] = splitRate(curRate);
    const hist = isUp ? state.upHistory : state.downHistory;
    const maxRate = Math.max(1024, ...hist);
    const barColor = isUp ? 'var(--accent)' : 'var(--c5)';

    const setText = (sel, txt) => {
      const el = root.querySelector(sel);
      if (el && el.textContent !== txt) el.textContent = txt;
    };
    const setHTML = (sel, html) => {
      const el = root.querySelector(sel);
      if (el && el.dataset.html !== html) {
        el.innerHTML = html;
        el.dataset.html = html;
      }
    };

    setHTML('#panelUseTotal', `${esc(totVal)}<em class="u">${esc(totUnit)}</em>`);
    setText('#panelUseTotalSub', `↑ ${formatBytes(up)} · ↓ ${formatBytes(down)}`);
    setHTML('#panelUseRate', `${esc(rateVal)}<em class="u">${esc(rateUnit)}</em>`);
    setText('#panelUseRateSub', `${t('上传')} ${splitRate(state.upRate).join(' ')} · ${t('下载')} ${splitRate(state.downRate).join(' ')}`);
    setText('#panelUseConns', String(st.proxy?.active_conns || 0));
    setText('#panelUseConnsSub', `VPN ${st.proxy?.vpn_conns || 0} · ${t('直连')} ${st.proxy?.direct_conns || 0}`);
    setText('#panelUseUptime', connected ? formatUptime(st.connected_at) : '--');
    setText('#panelUseUptimeSub', connected ? (onlineCount > 1 ? t('{n} 个连接在线', { n: onlineCount }) : t('隧道保持在线')) : t('等待建立连接'));
    setText('#panelUsePeak', t('峰值 {v}', { v: splitRate(maxRate).join(' ') }));
    patchActivityBars(root.querySelector('#panelUseBars'), hist, maxRate, barColor);

    const domBox = root.querySelector('#panelUseDomains');
    if (domBox) {
      const domains = (st.proxy?.top_domains || []).slice(0, 8);
      const protoLbl = activeProtocolLabel();
      const domKey = JSON.stringify({ protoLbl, domains });
      if (domBox.dataset.domainsKey !== domKey) {
        const prevCount = Number(domBox.dataset.count || 0);
        domBox.dataset.domainsKey = domKey;
        domBox.dataset.count = String(domains.length);
        if (domains.length === 0) {
          domBox.innerHTML = `<div class="panel-empty">${esc(t('暂无代理流量'))}</div>`;
        } else {
          const maxTot = Math.max(1, ...domains.map((d) => (d.bytes_up || 0) + (d.bytes_down || 0)));
          domBox.innerHTML = domains
            .map((d) => {
              const tot = (d.bytes_up || 0) + (d.bytes_down || 0);
              const pct = Math.max(3, Math.round((tot / maxTot) * 100));
              const isVPN = d.route === 'VPN';
              return `<div class="panel-domain">
                <div class="panel-domain-top">
                  <i class="panel-domain-dot${isVPN ? '' : ' direct'}" aria-hidden="true"></i>
                  <code class="panel-domain-host">${esc(d.host)}</code>
                  <span class="panel-domain-total">${esc(formatBytes(tot))}</span>
                </div>
                <div class="panel-domain-bar${isVPN ? '' : ' direct'}"><i style="width:${pct}%"></i></div>
                <div class="panel-domain-sub">${d.hits} 次请求 · ${esc(isVPN ? (d.via || protoLbl) : t('直连'))} · ↑ ${esc(formatBytes(d.bytes_up))} · ↓ ${esc(formatBytes(d.bytes_down))}</div>
              </div>`;
            })
            .join('');
        }
        if (prevCount !== domains.length) fitPanelSoon();
        else syncPanelScrollClass();
      }
    }
  }

  // Logs tab live entries
  if (state.panelTab === 'logs') {
    const countEl = root.querySelector('#panelLogCount');
    if (countEl) {
      const nextCount = t('已记录 {n} 条', { n: state.logs.length });
      if (countEl.textContent !== nextCount) countEl.textContent = nextCount;
    }
    const listEl = root.querySelector('#panelLogList');
    if (listEl) {
      const rows = panelFilteredLogs();
      const verbose = state.config?.verbose_log ? '1' : '0';
      const logKey = `${state.panelLogLevel}\n${state.logs.length}\n${state.lastLogId}\n${verbose}\n${masked ? '1' : '0'}\n${accounts.join('\x00')}`;
      if (listEl.dataset.logKey !== logKey) {
        const prevCount = Number(listEl.dataset.count || 0);
        listEl.dataset.logKey = logKey;
        listEl.dataset.count = String(rows.length);
        if (rows.length === 0) {
          const msg = state.logs.length === 0
            ? t('暂无日志记录')
            : state.panelLogLevel === 'DEBUG' && !state.config?.verbose_log
            ? t('当前未开启「详细调试日志」，可在「设置」中开启以记录 DEBUG 日志。')
            : t('没有匹配的日志记录');
          listEl.innerHTML = `<div class="panel-empty">${esc(msg)}</div>`;
        } else {
          listEl.innerHTML = rows
            .map((e) => {
              const lvl = String(e.level || 'INFO').toUpperCase();
              return `<div class="panel-log-item">
                <div class="panel-log-top">
                  <span class="log-lvl ${esc(lvl)}">${esc(lvl)}</span>
                  <span class="panel-log-ts">${esc(e.timestamp)}</span>
                </div>
                <div class="panel-log-msg">${renderTextWithMaskedAccounts(e.message, accounts, masked, t('账号已打码'))}</div>
              </div>`;
            })
            .join('');
        }
        if (prevCount !== rows.length) fitPanelSoon();
        else syncPanelScrollClass();
      }
    }
  }
}

function renderPanel(force = false) {
  const root = document.getElementById('panelRoot');
  if (!root || !state.config) return;

  const st = state.status;
  const active = isTunnelActive();
  const listenAddr = st.proxy?.listen_addr || state.config.listen_addr || '127.0.0.1:10808';
  const profiles = state.config.profiles || [];
  const multi = profiles.length > 1;
  const onlineCount = onlineConnectionCount();
  const { extra: panelExtra, visible: panelVisible } = partitionProfiles(state.panelConnsExpanded);
  const activeId = state.config.active_profile_id || '';
  const hasRowErr = panelVisible.some((x) => connStatus(x.id).state === 'error' && connStatus(x.id).last_error);
  const pwdTarget = state.panelTab === 'connection' && state.panelPwdProfileID
    ? panelVisible.find((x) => x.id === state.panelPwdProfileID && profileSupportsPassword(x))
    : null;
  if (state.panelPwdProfileID && state.panelTab === 'connection' && !pwdTarget) {
    state.panelPwdProfileID = '';
    state.panelPwdVal = '';
  }

  const structKey = JSON.stringify({
    tab: state.panelTab,
    usageMetric: state.panelUsageMetric,
    logLevel: state.panelLogLevel,
    lang: state.config.lang || 'auto',
    state: st.state,
    err: hasRowErr ? '' : (st.last_error || ''),
    onlineCount,
    active,
    listenAddr,
    activeId,
    panelExpanded: state.panelConnsExpanded,
    profiles: profiles.map((x) => {
      const cs = connStatus(x.id);
      return [
        x.id,
        x.name,
        cs.protocol || x.protocol,
        x.server,
        cs.state || 'disconnected',
        cs.local_ip || '',
        cs.last_error || '',
        profileSupportsPassword(x),
      ];
    }),
    mode: state.config.routing_mode,
    sysProxyActive: !!st.system_proxy_active,
    sysProxyErr: st.system_proxy_error || '',
    pwdProfileID: pwdTarget ? pwdTarget.id : '',
    pwdPlain: state.panelPwdPlain,
    busy: state.busy,
    masked: isMaskAccounts(),
  });

  if (!force && root.childElementCount > 0 && root.dataset.structKey === structKey) {
    patchPanelLive(root);
    return;
  }
  closeHelpPopover();
  const prevBodyScroll = root.dataset.renderedTab === state.panelTab
    ? (root.querySelector('#panelBody')?.scrollTop || 0)
    : 0;
  root.dataset.structKey = structKey;
  root.dataset.renderedTab = state.panelTab;

  const pwdFocused = document.activeElement?.id === 'panelPwdInput';
  const selStart = pwdFocused ? document.activeElement.selectionStart : 0;

  let bodyHTML = '';
  if (state.panelTab === 'connection') {
    const connRowsHTML = profiles.length === 0
      ? `<div class="panel-conn-empty">${esc(t('暂无连接配置'))}</div>`
      : panelVisible.map((x) => {
          const cs = connStatus(x.id);
          const liveConn = cs.state === 'connected';
          const liveDial = cs.state === 'connecting';
          const liveErr = cs.state === 'error';
          const swOn = liveConn || liveDial || liveErr;
          const proto = normalizeProtocol(cs.protocol || x.protocol);
          const isDef = x.id === activeId;
          const canPwd = profileSupportsPassword(x);
          const pwdOpen = pwdTarget?.id === x.id;
          const pwdTitle = canPwd ? t('改密码') : '';
          const subCls = liveErr ? ' err' : liveConn ? ' connected' : liveDial ? ' connecting' : '';
          const inlinePwdHTML = pwdOpen
            ? `<div class="panel-pwd" data-pwd-pid="${esc(x.id)}">
                <div class="panel-pwd-head">
                  <span>${esc(t('更新 {name} 密码', { name: x.name }))}</span>
                  <button type="button" class="text soft-accent sm" id="panelPwdPaste" style="height:20px;padding:0 7px;font-size:11px">${esc(t('粘贴'))}</button>
                </div>
                <div class="panel-pwd-row">
                  <input type="${state.panelPwdPlain ? 'text' : 'password'}" class="field-in" id="panelPwdInput" placeholder="${esc(t('输入或粘贴新密码'))}" value="${esc(state.panelPwdVal)}" style="height:26px;font-size:12px">
                  <button type="button" class="text sm icon-only" id="panelPwdEye" title="${state.panelPwdPlain ? '隐藏' : '显示'}">${state.panelPwdPlain ? ICONS.eyeOff : ICONS.eye}</button>
                </div>
                <div class="panel-pwd-acts">
                  ${
                    swOn
                      ? `<button type="button" class="text sm" id="panelPwdSaveOnly" ${!state.panelPwdVal || state.busy ? 'disabled' : ''}>${esc(t('仅保存'))}</button>
                         <button type="button" class="text primary sm" id="panelPwdSaveConn" ${!state.panelPwdVal || state.busy ? 'disabled' : ''}>${esc(t('保存并重连'))}</button>`
                      : `<button type="button" class="text primary sm" id="panelPwdSaveOnly" ${!state.panelPwdVal || state.busy ? 'disabled' : ''}>${esc(t('保存'))}</button>`
                  }
                  <span style="flex:1"></span>
                  <button type="button" class="text sm" id="panelPwdCancel">${esc(t('取消'))}</button>
                </div>
              </div>`
            : '';
          return `<div class="panel-conn-row" data-pid="${esc(x.id)}">
            <i class="gw-dot sm ${esc(cs.state)}" aria-hidden="true"></i>
            <div class="who">
              <div class="name">
                <span>${esc(x.name)}</span>
                ${multi && isDef ? `<span class="badge accent">${esc(t('默认'))}</span>` : ''}
                <span class="badge sq mono">${esc(protocolLabel(proto))}</span>
              </div>
              <div class="sub${subCls}" data-panel-conn-sub="${esc(x.id)}"></div>
            </div>
            <div class="panel-conn-acts">
              ${
                canPwd
                  ? `<button type="button" class="text sm icon-only${pwdOpen ? ' on' : ''}" data-act="pwd" title="${esc(pwdTitle)}" aria-label="${esc(pwdTitle)}" aria-expanded="${pwdOpen}" ${state.busy ? 'disabled' : ''}>${ICONS.key}</button>`
                  : ''
              }
              <button type="button" class="lib-switch sm${swOn ? ' on' : ''}" data-act="switch" role="switch" aria-checked="${swOn}" aria-label="${esc(x.name)}" ${state.busy ? 'disabled' : ''}><i></i></button>
            </div>
          </div>${inlinePwdHTML}`;
        }).join('');

    const showFold = profiles.length === 0 || panelExtra.length > 0 || multi;
    const foldHTML = showFold
      ? `<div class="panel-fold">
          <div class="panel-fold-left">
            ${
              panelExtra.length > 0
                ? `<button type="button" class="text sm gw-fold-btn${state.panelConnsExpanded ? ' open' : ''}" id="panelToggleMore" aria-expanded="${state.panelConnsExpanded}">
                    <span>${esc(state.panelConnsExpanded ? t('收起') : t('显示其余 {n} 个', { n: panelExtra.length }))}</span>
                    ${ICONS.chevDown}
                  </button>`
                : ''
            }
          </div>
          <div class="panel-fold-right">
            ${
              multi && active
                ? `<button type="button" class="text sm panel-disconnect-all" id="panelDisconnectAll" ${state.busy ? 'disabled' : ''}>${esc(t('全部断开'))}</button>`
                : ''
            }
            <button type="button" class="text sm gw-manage-btn" id="panelManageConns" title="${esc(t('管理连接'))}">
              ${ICONS.listManage}<span>${esc(t('管理'))}</span>
            </button>
          </div>
        </div>`
      : '';

    bodyHTML = `
      ${st.last_error && !hasRowErr ? `<div class="panel-err">${renderTextWithMaskedAccounts(st.last_error, configuredAccounts(), isMaskAccounts(), t('账号已打码'))}</div>` : ''}
      <section class="list">
        ${connRowsHTML}
        ${foldHTML}
      </section>
      <section class="list">
        <div class="panel-kv">
          <span class="k">
            <span>${esc(t('分流模式'))}</span>
            <button type="button" class="help-btn" id="panelModeHelp" aria-label="${esc(t('查看分流模式说明'))}" aria-expanded="false">${ICONS.helpCircle}</button>
          </span>
          ${renderSegsHTML('panel-mode', [
            { value: 'vpn_only', label: t('外部') },
            { value: 'split_rules', label: t('规则') },
            { value: 'global', label: t('全局') },
          ], state.config.routing_mode)}
        </div>
        <div class="panel-kv">
          <span class="k">${esc(t('本地代理'))}</span>
          <span class="v" style="display:inline-flex;align-items:center;gap:6px">
            ${st.system_proxy_active ? `<span class="badge green">${esc(t('已接管'))}</span>` : st.system_proxy_error ? `<span class="badge red" title="${esc(st.system_proxy_error)}">${esc(t('异常'))}</span>` : ''}
            <code id="panelCopyAddr" title="${esc(t('点击复制'))}" style="cursor:pointer">${esc(listenAddr)}</code>
          </span>
        </div>
      </section>
    `;
  } else if (state.panelTab === 'usage') {
    bodyHTML = `
      <div class="panel-subbar">
        <div class="panel-subbar-left">
          <i class="gw-dot sm ${esc(st.state)}" aria-hidden="true"></i>
          <span>${esc(t(statusText(st.state)))} · ${esc(t(state.config.routing_mode === 'split_rules' ? '内置规则' : state.config.routing_mode === 'global' ? '全局' : '外部分流'))}</span>
        </div>
        <div class="panel-subbar-acts">
          <button type="button" class="panel-link" id="panelResetStats">${esc(t('重置'))}</button>
          <button type="button" class="panel-link" id="panelOpenActivity">${esc(t('打开活动'))}</button>
        </div>
      </div>

      <section class="list panel-stats">
        <div class="panel-kpi">
          <span class="k">${esc(t('总计流量'))}</span>
          <span class="v" id="panelUseTotal"></span>
          <span class="s" id="panelUseTotalSub"></span>
        </div>
        <div class="panel-kpi">
          <span class="k">${esc(t('实时速率'))}</span>
          <span class="v" id="panelUseRate"></span>
          <span class="s" id="panelUseRateSub"></span>
        </div>
        <div class="panel-kpi">
          <span class="k">${esc(t('活动连接'))}</span>
          <span class="v" id="panelUseConns"></span>
          <span class="s" id="panelUseConnsSub"></span>
        </div>
        <div class="panel-kpi">
          <span class="k">${esc(t('持续运行'))}</span>
          <span class="v" id="panelUseUptime"></span>
          <span class="s" id="panelUseUptimeSub"></span>
        </div>
      </section>

      <section class="list">
        <div class="panel-chart-card">
          <div class="panel-chart-head">
            ${renderSegsHTML('panel-usage-metric', [
              { value: 'down', label: t('下载') },
              { value: 'up', label: t('上传') },
            ], state.panelUsageMetric)}
            <span class="panel-chart-peak" id="panelUsePeak"></span>
          </div>
          <div class="chart-bars panel-chart-bars" id="panelUseBars">${buildActivityBarsHTML(28)}</div>
          <div class="panel-chart-foot"><span>${esc(t('28s 前'))}</span><span>${esc(t('现在'))}</span></div>
        </div>
        <div class="panel-domains" id="panelUseDomains"></div>
      </section>
    `;
  } else {
    bodyHTML = `
      <div class="panel-subbar">
        <div class="panel-subbar-left">
          <i class="gw-dot sm ${esc(st.state)}" aria-hidden="true"></i>
          <span id="panelLogCount"></span>
        </div>
        <div class="panel-subbar-acts">
          <button type="button" class="panel-link" id="panelLogClear">${esc(t('清空'))}</button>
          <button type="button" class="panel-link" id="panelOpenLogs">${esc(t('打开日志'))}</button>
        </div>
      </div>

      <div class="panel-log-bar">
        ${renderSegsHTML('panel-log-level', [
          { value: 'ALL', label: t('全部') },
          { value: 'DEBUG', label: 'DEBUG' },
          { value: 'INFO', label: 'INFO' },
          { value: 'WARN', label: 'WARN' },
          { value: 'ERROR', label: 'ERROR' },
        ], state.panelLogLevel)}
        <button type="button" class="icon" id="panelLogCopy" title="${esc(t('复制日志'))}">${ICONS.copy}</button>
      </div>

      <section class="list panel-log-list" id="panelLogList"></section>
    `;
  }

  root.innerHTML = `
    <div class="panel-head">
      <div class="panel-brand">${ICONS.vaneLogo}<span>Vane</span></div>
      <div class="panel-head-acts">
        <button type="button" class="icon" id="panelCopyCmd" title="${esc(t('复制终端代理命令'))}">${ICONS.terminal}</button>
        <button type="button" class="icon" id="panelOpenMain" title="${esc(t('打开控制台'))}" aria-label="${esc(t('打开控制台'))}">${ICONS.openExt}</button>
      </div>
    </div>

    <div class="panel-tabs" role="tablist">
      <button type="button" class="panel-tab${state.panelTab === 'connection' ? ' on' : ''}" role="tab" aria-selected="${state.panelTab === 'connection'}" data-panel-tab="connection">
        <span>${esc(t('连接'))}</span>${profiles.length > 0 ? `<span class="cnt">${profiles.length}</span>` : ''}
      </button>
      <button type="button" class="panel-tab${state.panelTab === 'usage' ? ' on' : ''}" role="tab" aria-selected="${state.panelTab === 'usage'}" data-panel-tab="usage">
        <span>${esc(t('用量'))}</span>
      </button>
      <button type="button" class="panel-tab${state.panelTab === 'logs' ? ' on' : ''}" role="tab" aria-selected="${state.panelTab === 'logs'}" data-panel-tab="logs">
        <span>${esc(t('日志'))}</span>
      </button>
    </div>

    <div class="panel-body" id="panelBody">
      <div class="panel-body-inner">${bodyHTML}</div>
    </div>

    <div class="panel-foot">
      <button type="button" class="panel-quit" id="panelQuit">${esc(t('退出'))}</button>
    </div>
  `;

  patchPanelLive(root);
  const bodyEl = root.querySelector('#panelBody');
  if (bodyEl && prevBodyScroll > 0) bodyEl.scrollTop = prevBodyScroll;

  // Header actions
  root.querySelector('#panelCopyCmd')?.addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    const cmd = buildTerminalProxyCommand(listenAddr, state.meta.os);
    if (await copyText(cmd)) {
      if (btn?.isConnected) {
        btn.innerHTML = ICONS.check;
        btn.classList.add('copied');
        setTimeout(() => {
          if (btn.isConnected) {
            btn.innerHTML = ICONS.terminal;
            btn.classList.remove('copied');
          }
        }, 1600);
      }
      showToast(t('已复制终端代理命令'), 'ok');
    } else {
      showToast(t('复制失败'), 'err');
    }
  });
  root.querySelector('#panelOpenMain')?.addEventListener('click', () => api('POST', '/api/ui/open-main', { view: '' }));

  // Tab switcher
  root.querySelectorAll('[data-panel-tab]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const nextTab = btn.dataset.panelTab;
      if (nextTab === state.panelTab) return;
      state.panelTab = nextTab;
      if (nextTab !== 'connection') {
        state.panelPwdProfileID = '';
        state.panelPwdVal = '';
      }
      renderPanel(true);
      const b = root.querySelector('#panelBody');
      if (b) b.scrollTop = 0;
      if (nextTab === 'logs') {
        refreshLogs().then(() => {
          if (state.panelTab === 'logs') renderPanel();
        });
      }
      fitPanelSoon();
    });
  });

  // Inline quick password card bindings
  if (pwdTarget) {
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
      const ok = await updatePassword(pwdTarget.id, state.panelPwdVal, reconnect);
      if (ok) {
        state.panelPwdVal = '';
        state.panelPwdProfileID = '';
        renderPanel(true);
      }
    };
    inp?.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        submitInline(isProfileLive(pwdTarget.id));
      } else if (e.key === 'Escape') {
        e.stopPropagation();
        state.panelPwdProfileID = '';
        state.panelPwdVal = '';
        renderPanel(true);
      }
    });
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
      renderPanel(true);
      document.getElementById('panelPwdInput')?.focus();
    });
    root.querySelector('#panelPwdSaveOnly')?.addEventListener('click', () => submitInline(false));
    root.querySelector('#panelPwdSaveConn')?.addEventListener('click', () => submitInline(true));
    root.querySelector('#panelPwdCancel')?.addEventListener('click', () => {
      state.panelPwdProfileID = '';
      state.panelPwdVal = '';
      renderPanel(true);
    });
  }

  // Connection tab bindings
  root.querySelectorAll('.panel-conn-row[data-pid]').forEach((row) => {
    const pid = row.dataset.pid;
    row.querySelector('[data-act="pwd"]')?.addEventListener('click', () => {
      if (state.panelPwdProfileID === pid) {
        state.panelPwdProfileID = '';
        state.panelPwdVal = '';
      } else {
        state.panelPwdProfileID = pid;
        state.panelPwdVal = '';
        state.panelPwdPlain = false;
      }
      renderPanel(true);
      if (state.panelPwdProfileID === pid) {
        document.getElementById('panelPwdInput')?.focus();
      }
    });
    row.querySelector('[data-act="switch"]')?.addEventListener('click', () => {
      const on = isProfileLive(pid);
      setProfileConnected(pid, !on);
    });
  });
  root.querySelector('#panelToggleMore')?.addEventListener('click', () => {
    state.panelConnsExpanded = !state.panelConnsExpanded;
    renderPanel(true);
  });
  root.querySelector('#panelDisconnectAll')?.addEventListener('click', async () => {
    if (state.busy) return;
    state.busy = true;
    renderPanel();
    try {
      await api('POST', '/api/disconnect');
      await refreshStatus();
      showToast(t('已断开全部隧道'), 'ok');
    } catch (err) {
      showToast(err.message, 'err', 4000);
    } finally {
      state.busy = false;
      renderPanel(true);
    }
  });
  root.querySelector('#panelManageConns')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-main', { view: 'connection' });
  });
  root.querySelector('#panelCopyAddr')?.addEventListener('click', async () => {
    if (await copyText(listenAddr)) showToast(t('已复制 {addr}', { addr: listenAddr }), 'ok');
  });

  // Usage tab bindings
  root.querySelector('#panelResetStats')?.addEventListener('click', resetStats);
  root.querySelector('#panelOpenActivity')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-main', { view: 'activity' });
  });

  // Logs tab bindings
  root.querySelector('#panelOpenLogs')?.addEventListener('click', () => {
    api('POST', '/api/ui/open-main', { view: 'logs' });
  });
  root.querySelector('#panelLogCopy')?.addEventListener('click', async () => {
    const rows = panelFilteredLogs();
    if (rows.length === 0) {
      showToast(t('暂无可复制的日志'), 'warn');
      return;
    }
    const accts = configuredAccounts();
    const masked = isMaskAccounts();
    const txt = rows.map((e) => formatLogLineForCopy(e, accts, masked)).join('\n');
    if (await copyText(txt)) showToast(t('已复制日志到剪贴板'), 'ok');
  });
  root.querySelector('#panelLogClear')?.addEventListener('click', async () => {
    await api('POST', '/api/logs/clear');
    state.logs = [];
    renderPanel();
    showToast(t('已清空日志'), 'ok');
  });

  // Footer quit button
  root.querySelector('#panelQuit')?.addEventListener('click', () => api('POST', '/api/ui/quit', { force: true }));

  bindSegs(root, {
    'panel-mode': (v) => setRoutingMode(v),
    'panel-usage-metric': (v) => { state.panelUsageMetric = v; renderPanel(true); },
    'panel-log-level': (v) => { state.panelLogLevel = v; renderPanel(true); },
  });
  bindHelpPopover(root.querySelector('#panelModeHelp'), renderRoutingModeHelpHTML);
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
    const targetName = String(target?.name || '').trim();
    const title = targetName
      ? t('更新 {name} 密码', { name: targetName })
      : t('更新 VPN 密码');

    dlg.innerHTML = `
      <div class="ehead qp-head">
        <h2 title="${esc(title)}">${esc(title)}</h2>
        <button type="button" class="icon" id="qpClose">${ICONS.close}</button>
      </div>
      <div class="ebody qp-body">
        <div class="qp-field">
          <div class="qp-tools">
            <button type="button" class="text sm" id="qpPaste">${ICONS.clipboard}<span>从剪贴板粘贴</span></button>
          </div>
          <div class="form-inline">
            <input type="${showPwd ? 'text' : 'password'}" class="field-in" id="qpInput" placeholder="输入或粘贴今日新密码（回车立即提交）" value="${esc(pwdVal)}">
            <button type="button" class="text icon-only" id="qpEye" title="${showPwd ? '隐藏' : '显示'}">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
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
        <button type="button" class="text" id="qpCancel">取消</button>
        <button type="button" class="text primary" id="qpSubmit">${isAct && reconnect ? '保存并立即重连' : '保存密码'}</button>
      </div>
    `;

    const clearErr = () => {
      const errEl = dlg.querySelector('#qpErr');
      if (errEl) errEl.textContent = '';
    };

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
    dlg.querySelector('#qpPaste')?.addEventListener('click', async () => {
      const txt = (await pasteText()).replace(/[\r\n]+/g, '');
      if (txt) {
        pwdVal = txt;
        clearErr();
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
    inp?.addEventListener('input', (e) => {
      pwdVal = e.target.value;
      clearErr();
    });
    inp?.addEventListener('keydown', (e) => { if (e.key === 'Enter') submit(); });
    inp?.focus();
  };

  openModal('', { narrow: true, onMount: renderBody });
}

function openProfileEditorModal(draft, isNew) {
  let showPwd = false;
  let connectOnSave = false;
  draft.protocol = normalizeProtocol(draft.protocol);
  let acAuthMode = String(draft.cookie || '').trim() ? 'cookie' : 'creds';

  const closeLabel = currentLang() === 'en' ? 'Close' : '关闭';

  const updateCrumbName = () => {
    state.profileDetailCrumb = isNew
      ? (draft.name.trim() || t('新建配置'))
      : (draft.name.trim() || t('未命名配置'));
    updateCrumb();
  };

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
    const protoSub = isAC ? 'Cisco AnyConnect' : 'IKEv2 VPN';
    const profiles = state.config?.profiles || [];
    const canDelete = profiles.length > 1;
    const headTitle = draft.name.trim() || (isNew ? t('新建配置') : t('未命名配置'));

    const syncUserMask = () => {
      const userEl = dlg.querySelector('#peUser');
      if (userEl) {
        userEl.classList.toggle('acct-input-masked', isMaskAccounts() && String(userEl.value || '').trim().length > 0);
      }
      syncMaskAccountsButtons(dlg);
    };

    const syncLive = () => {
      syncUserMask();
      const tileEl = dlg.querySelector('#peHeadTile');
      const metaEl = dlg.querySelector('#peLiveMeta');
      const swEl = dlg.querySelector('#peSwitch');
      const errEl = dlg.querySelector('#peConnErr');
      if (!tileEl || !metaEl || !swEl || !errEl) return;

      if (isNew) {
        tileEl.className = `ic-tile sm${connectOnSave ? ' accent' : ''}`;
        tileEl.innerHTML = ICONS.shield;
        metaEl.className = 'profile-live-meta';
        metaEl.textContent = connectOnSave ? t('保存后立即连接') : '';
        metaEl.title = metaEl.textContent;
        swEl.classList.toggle('on', connectOnSave);
        swEl.setAttribute('aria-checked', String(connectOnSave));
        swEl.disabled = false;
        errEl.hidden = true;
        errEl.textContent = '';
        return;
      }

      const cs = connStatus(draft.id);
      const liveConn = cs.state === 'connected';
      const liveDial = cs.state === 'connecting';
      const liveErr = cs.state === 'error';
      const swOn = liveConn || liveDial || liveErr;
      const masked = isMaskAccounts();
      const accounts = collectConfiguredAccounts([...profiles, draft]);

      tileEl.className = `ic-tile sm${liveConn ? ' green' : liveDial ? ' amber' : liveErr ? ' red' : ''}`;
      tileEl.innerHTML = liveConn ? ICONS.shieldCheck : ICONS.shield;

      if (liveConn) {
        metaEl.className = 'profile-live-meta connected';
        metaEl.textContent = cs.local_ip ? `${t('已连接')} · ${cs.local_ip}` : t('已连接');
      } else if (liveDial) {
        metaEl.className = 'profile-live-meta connecting';
        metaEl.textContent = t('连接中...');
      } else if (liveErr) {
        metaEl.className = 'profile-live-meta error';
        metaEl.textContent = t('连接失败');
      } else {
        metaEl.className = 'profile-live-meta';
        metaEl.textContent = draft.server || '';
      }
      metaEl.title = liveErr
        ? redactAccountsText(cs.last_error || metaEl.textContent, accounts, masked)
        : metaEl.textContent;

      swEl.classList.toggle('on', swOn);
      swEl.setAttribute('aria-checked', String(swOn));
      swEl.disabled = !!state.busy;

      if (liveErr && cs.last_error) {
        errEl.hidden = false;
        errEl.innerHTML = renderTextWithMaskedAccounts(cs.last_error, accounts, masked, t('账号已打码'));
      } else {
        errEl.hidden = true;
        errEl.textContent = '';
      }
    };

    dlg.innerHTML = `
      <div class="ehead profile-head">
        <div class="profile-head-left">
          <button type="button" class="text sm profile-back" id="peBack">${ICONS.chevLeft}<span>${esc(t('连接'))}</span></button>
          <div class="ic-tile sm" id="peHeadTile">${ICONS.shield}</div>
          <div class="profile-head-title">
            <span class="profile-title" id="peHeadName">${esc(headTitle)}</span>
            <span class="profile-sub" id="peHeadSub">${esc(protoSub)}</span>
          </div>
        </div>
        <div class="profile-head-right">
          ${renderMaskAccountsBtnHTML({ sm: true })}
          <span class="profile-live-meta" id="peLiveMeta"></span>
          <button type="button" class="lib-switch" id="peSwitch" role="switch" aria-checked="false" aria-label="${esc(t(isNew ? '保存后自动连接' : '连接或断开此隧道'))}" title="${esc(t(isNew ? '保存后自动连接' : '连接或断开此隧道'))}"><i></i></button>
        </div>
      </div>

      <div class="ebody profile-body">
        <div class="profile-err-banner" id="peConnErr" hidden></div>

        <div class="detail-form">
          <label for="peName">名称</label>
          <div class="detail-field">
            <input type="text" class="field-in" id="peName" placeholder="例如：公司主线 / 备用网关" value="${esc(draft.name)}">
          </div>

          <label class="detail-label-seg">协议</label>
          <div class="detail-field">
            ${renderSegsHTML('pe-proto', [
              { value: 'ikev2', label: 'IKEv2' },
              { value: 'anyconnect', label: 'AnyConnect' },
            ], draft.protocol)}
          </div>

          <label for="peServer">服务器</label>
          <div class="detail-field">
            <input type="text" class="field-in mono" id="peServer" placeholder="${isAC ? 'vpn.example.com 或 vpn.example.com:443' : 'vpn.example.com 或 IP（默认端口 500）'}" value="${esc(draft.server)}">
            <span class="detail-hint">${isAC ? '默认使用 HTTPS 443 端口；自定义端口请写成 host:port。' : '默认端口 500 / NAT-T 4500，支持域名或 IP。'}</span>
          </div>

          <label>认证方式</label>
          <div class="detail-field">
            <button type="button" class="pick-btn" id="peAuthPick">
              <span>${esc(authLabel)}</span>${ICONS.chevDown}
            </button>
          </div>

          ${
            isAC
              ? `<label for="peGroup">连接组</label>
                 <div class="detail-field">
                   <input type="text" class="field-in" id="peGroup" placeholder="留空使用服务端默认组（可选）" value="${esc(draft.auth_group || '')}">
                 </div>
                 ${
                   isCookie
                     ? `<label for="peCookie">Session Cookie</label>
                        <div class="detail-field">
                          <div class="form-inline">
                            <input type="${showPwd ? 'text' : 'password'}" class="field-in mono" id="peCookie" placeholder="粘贴 webvpn Cookie 值" value="${esc(draft.cookie || '')}">
                            <button type="button" class="text icon-only" id="peEye" title="${showPwd ? '隐藏内容' : '显示内容'}">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
                          </div>
                          <span class="detail-hint">适用于企业 SSO / SAML / 2FA 登录后提取的 webvpn Cookie。</span>
                        </div>`
                     : `<label for="peUser">用户名</label>
                        <div class="detail-field">
                          <input type="text" class="field-in${isMaskAccounts() && String(draft.username || '').trim() ? ' acct-input-masked' : ''}" id="peUser" placeholder="AnyConnect 账号" value="${esc(draft.username || '')}">
                        </div>
                        <label for="pePwd">密码</label>
                        <div class="detail-field">
                          <div class="form-inline">
                            <input type="${showPwd ? 'text' : 'password'}" class="field-in" id="pePwd" placeholder="AnyConnect 密码" value="${esc(draft.password || '')}">
                            <button type="button" class="text icon-only" id="peEye" title="${showPwd ? '隐藏密码' : '显示密码'}">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
                          </div>
                        </div>`
                 }`
              : `<label for="peRemote">远程 ID</label>
                 <div class="detail-field">
                   <input type="text" class="field-in mono" id="peRemote" placeholder="通常为服务器域名" value="${esc(draft.remote_id)}">
                 </div>

                 <label for="peLocal">本地 ID</label>
                 <div class="detail-field">
                   <input type="text" class="field-in mono" id="peLocal" placeholder="${isPSK ? 'PSK 模式必填' : '留空自动使用用户名'}" value="${esc(draft.local_id)}">
                 </div>

                 ${
                   !isPSK
                     ? `<label for="peUser">用户名</label>
                        <div class="detail-field">
                          <input type="text" class="field-in${isMaskAccounts() && String(draft.username || '').trim() ? ' acct-input-masked' : ''}" id="peUser" placeholder="IKEv2 账号" value="${esc(draft.username)}">
                        </div>
                        <label for="pePwd">密码</label>
                        <div class="detail-field">
                          <div class="form-inline">
                            <input type="${showPwd ? 'text' : 'password'}" class="field-in" id="pePwd" placeholder="IKEv2 密码" value="${esc(draft.password)}">
                            <button type="button" class="text icon-only" id="peEye" title="${showPwd ? '隐藏密码' : '显示密码'}">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
                          </div>
                        </div>`
                     : `<label for="pePsk">共享密钥</label>
                        <div class="detail-field">
                          <div class="form-inline">
                            <input type="${showPwd ? 'text' : 'password'}" class="field-in" id="pePsk" placeholder="Pre-Shared Key" value="${esc(draft.psk)}">
                            <button type="button" class="text icon-only" id="peEye" title="${showPwd ? '隐藏密钥' : '显示密钥'}">${showPwd ? ICONS.eyeOff : ICONS.eye}</button>
                          </div>
                        </div>`
                 }`
          }

          <label for="peCA">CA 证书</label>
          <div class="detail-field">
            <div class="form-inline">
              <input type="text" class="field-in mono" id="peCA" placeholder="留空使用系统根证书" value="${esc(draft.ca_cert_path)}">
              <button type="button" class="text app-only" id="pePickCA">选择...</button>
            </div>
          </div>

          <div class="detail-sep" aria-hidden="true"></div>

          <label>出口网卡</label>
          <div class="detail-field">
            <div class="form-inline">
              <button type="button" class="pick-btn" id="peIfPick">
                <span>${esc(draft.outbound_interface ? ifaceLabel(draft.outbound_interface) : '自动（跟随系统默认路由）')}</span>${ICONS.chevDown}
              </button>
              <button type="button" class="text icon-only" id="peRefreshIf" title="刷新网卡">${ICONS.refresh}</button>
            </div>
          </div>

          <label for="peDNS">隧道 DNS</label>
          <div class="detail-field">
            <input type="text" class="field-in mono" id="peDNS" placeholder="留空自动使用 VPN 下发 DNS" value="${esc(draft.dns_override)}">
          </div>

          <label for="peMTU">MTU</label>
          <div class="detail-field">
            <div class="detail-mtu-row">
              <input type="number" class="field-in mono" id="peMTU" min="1200" max="1500" value="${esc(draft.mtu || 1400)}">
              <span class="detail-hint">建议 1200–1500（默认 1400）</span>
            </div>
          </div>

          <label>高级选项</label>
          <div class="detail-checks">
            <div class="detail-check">
              <button type="button" class="lib-switch sm${draft.auto_reconnect ? ' on' : ''}" id="peAutoRec" role="switch" aria-checked="${!!draft.auto_reconnect}" aria-label="断线自动重连"><i></i></button>
              <span>断线自动重连</span>
            </div>
            <div class="detail-check">
              <button type="button" class="lib-switch sm${draft.fallback_direct ? ' on' : ''}" id="peFallbackDirect" role="switch" aria-checked="${!!draft.fallback_direct}" aria-label="${esc(t('未连接时降级直连'))}"><i></i></button>
              <span>${esc(t('未连接时降级直连'))}</span>
            </div>
            <span class="detail-hint">${esc(t('仅此连接未连接时将命中流量降级为直连；已连接后请求失败不会降级。'))}</span>
            <div class="detail-check">
              <button type="button" class="lib-switch sm${draft.request_ipv6 ? ' on' : ''}" id="peIPv6" role="switch" aria-checked="${!!draft.request_ipv6}" aria-label="请求 IPv6"><i></i></button>
              <span>请求 IPv6</span>
            </div>
            ${
              isAC
                ? `<div class="detail-check">
                    <button type="button" class="lib-switch sm${draft.insecure_skip_verify ? ' on' : ''}" id="peSkipTLS" role="switch" aria-checked="${!!draft.insecure_skip_verify}" aria-label="跳过证书校验"><i></i></button>
                    <span>跳过证书校验</span>
                  </div>`
                : ''
            }
          </div>
        </div>

        <div class="form-err" id="peErr"></div>
      </div>

      <div class="ebar profile-foot">
        <div class="ebar-left">
          ${
            isNew
              ? ''
              : `<button type="button" class="text danger-text" id="peDelete" ${canDelete ? '' : `disabled title="${esc(t('至少保留一个配置'))}"`}>${esc(t('移除'))}</button>
                 <button type="button" class="text" id="peDuplicate">${esc(t('复制'))}</button>`
          }
        </div>
        <div class="ebar-right">
          <button type="button" class="text" id="peCancel">${esc(closeLabel)}</button>
          <button type="button" class="text primary" id="peSave">${esc(t('保存'))}</button>
        </div>
      </div>
    `;

    activeProfileDetailSync = syncLive;
    syncLive();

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

    dlg.querySelector('#peName')?.addEventListener('input', (e) => {
      draft.name = e.target.value;
      const headName = dlg.querySelector('#peHeadName');
      if (headName) headName.textContent = draft.name.trim() || (isNew ? t('新建配置') : t('未命名配置'));
      updateCrumbName();
    });
    dlg.querySelector('#peUser')?.addEventListener('input', (e) => {
      draft.username = e.target.value;
      syncUserMask();
    });

    dlg.querySelector('#peSwitch')?.addEventListener('click', () => {
      if (isNew) {
        connectOnSave = !connectOnSave;
        syncLive();
        return;
      }
      const on = isProfileLive(draft.id);
      setProfileConnected(draft.id, !on);
    });

    dlg.querySelector('#peBack')?.addEventListener('click', closeModal);
    dlg.querySelector('#peCancel')?.addEventListener('click', closeModal);
    dlg.querySelector('#peSave')?.addEventListener('click', () => persist(isNew && connectOnSave));

    dlg.querySelector('#peDelete')?.addEventListener('click', async () => {
      if (isNew || (state.config?.profiles || []).length <= 1) return;
      const next = structuredClone(state.config);
      const target = next.profiles.find((x) => x.id === draft.id);
      const wasActive = next.active_profile_id === draft.id;
      next.profiles = next.profiles.filter((x) => x.id !== draft.id);
      if (wasActive) {
        next.active_profile_id = next.profiles[0]?.id || '';
      }
      const ok = await saveConfig(next, { notice: `已移除配置「${target?.name || draft.name}」` });
      if (ok) closeModal();
    });

    dlg.querySelector('#peDuplicate')?.addEventListener('click', async () => {
      if (isNew) return;
      const next = structuredClone(state.config);
      const orig = next.profiles.find((x) => x.id === draft.id) || draft;
      const copyName = `${orig.name || t('未命名配置')} 副本`;
      next.profiles.push({
        ...orig,
        id: `p-${Math.random().toString(16).slice(2, 10)}`,
        name: copyName,
        enabled: false,
      });
      const ok = await saveConfig(next, { notice: `已复制配置「${copyName}」` });
      if (ok) closeModal();
    });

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
    dlg.querySelector('#peFallbackDirect')?.addEventListener('click', () => {
      syncInputs(); draft.fallback_direct = !draft.fallback_direct; renderBody(dlg);
    });
    dlg.querySelector('#peIPv6')?.addEventListener('click', () => {
      syncInputs(); draft.request_ipv6 = !draft.request_ipv6; renderBody(dlg);
    });
    dlg.querySelector('#peSkipTLS')?.addEventListener('click', () => {
      syncInputs(); draft.insecure_skip_verify = !draft.insecure_skip_verify; renderBody(dlg);
    });
  };

  updateCrumbName();
  openModal('', {
    modalClass: 'detail-modal',
    dialogClass: 'profile-dialog',
    onMount: renderBody,
    onClose: () => {
      activeProfileDetailSync = null;
      state.profileDetailCrumb = '';
      updateCrumb();
    },
  });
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
  document.addEventListener('click', (e) => {
    const btn = e.target.closest?.('[data-act="toggle-mask-acct"]');
    if (!btn) return;
    e.preventDefault();
    e.stopPropagation();
    toggleMaskAccounts();
  });

  if (isPanel) {
    document.body.classList.remove('window', 'side-nav');
    document.body.classList.add('panel');
    document.getElementById('panelRoot').hidden = false;
    window.addEventListener('resize', syncPanelScrollClass);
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
      !e.altKey &&
      !e.shiftKey &&
      e.key.toLowerCase() === 'q' &&
      (state.meta.os === 'darwin' ? (e.metaKey && !e.ctrlKey) : (e.ctrlKey && !e.metaKey))
    ) {
      e.preventDefault();
      api('POST', '/api/ui/quit');
    }
  });
}

// ---- App Self-Update (aligned with Magpie) ----

function formatSpeed(bps) {
  if (!bps || bps <= 0) return '';
  if (bps >= 1e6) return `${(bps / 1e6).toFixed(1)} MB/s`;
  return `${Math.max(1, Math.round(bps / 1e3))} KB/s`;
}

function formatUpdateProgress(u) {
  if (!u) return t('正在下载...');
  if (u.step === 'verify') return t('校验中...');
  if (u.step === 'unpack') return t('解压中...');
  const pct = u.total > 0 ? Math.min(100, Math.max(0, Math.floor(((u.done || 0) / u.total) * 100))) : null;
  const base = pct !== null ? t('正在下载... {p}%', { p: pct }) : t('正在下载...');
  const spd = formatSpeed(u.speed);
  return spd ? `${base} · ${spd}` : base;
}

function updatePillHidden(ver) {
  if (!ver || !state.config) return false;
  const skipUntil = state.config.update_skip_until || '';
  if (!skipUntil) return false;
  const exp = Date.parse(skipUntil);
  return Number.isFinite(exp) && Date.now() < exp;
}

function updateStuckReason(stuck) {
  switch (stuck) {
    case 'dmg': return t('磁盘镜像只读环境');
    case 'translocated': return t('系统临时隔离目录');
    case 'not-writable': return t('安装目录不可写');
    default: return t('开发或非 App Bundle 运行');
  }
}

function applyUpdateSnapshot(snap) {
  if (!snap) return;
  state.update = snap;
  if (snap.state === 'latest') {
    state.updateCheck = { checking: false, status: 'up_to_date', latest: snap.latest || '', url: snap.url || '', error: '' };
  } else if (snap.state === 'found' || snap.state === 'available' || snap.state === 'downloading' || snap.state === 'ready') {
    state.updateCheck = { checking: false, status: 'update_available', latest: snap.latest || '', url: snap.url || '', error: '' };
  } else if (snap.state === 'no_release') {
    state.updateCheck = { checking: false, status: 'no_release', latest: '', url: snap.url || '', error: '' };
  }

  renderUpdateBadge();
  if (!isPanel && state.view === 'settings' && state.settingsTab === 'about') {
    renderSettings();
  }

  scheduleUpdatePoll();
}

function scheduleUpdatePoll() {
  clearTimeout(updatePollTimer);
  const st = state.update?.state;
  if (st === 'downloading' || st === 'checking') {
    updatePollTimer = setTimeout(() => refreshUpdate(), 700);
  }
}

async function refreshUpdate() {
  if (isPanel) return;
  try {
    const snap = await api('GET', '/api/ui/update');
    applyUpdateSnapshot(snap);
  } catch {}
}

async function skipUpdateVersion(ver) {
  const btn = document.getElementById('updateBtn');
  if (btn && ver) btn.hidden = true;
  try {
    const res = await api('POST', '/api/ui/update/skip', { version: ver });
    if (state.config) {
      state.config.update_skip_version = res.update_skip_version || '';
      state.config.update_skip_until = res.update_skip_until || '';
    }
    if (state.update) {
      state.update.quiet = !!res.update_skip_until || state.config?.update_show_pill === false;
    }
    if (ver) showToast(t('更新提示已暂隐 3 天，仍可在「设置 → 关于」中查看'), 'ok', 3200);
  } catch (err) {
    showToast(err.message, 'err');
  }
  renderUpdateBadge();
  if (!isPanel && state.view === 'settings' && state.settingsTab === 'about') {
    renderSettings();
  }
}

async function startUpdateDownload() {
  try {
    const snap = await api('POST', '/api/ui/update/download');
    applyUpdateSnapshot(snap);
  } catch (err) {
    showToast(t('下载更新失败：{err}', { err: err.message }), 'err', 4200);
    refreshUpdate();
  }
}

async function waitForNewRun(prevRunID) {
  for (let i = 0; i < 60; i++) {
    await new Promise((r) => setTimeout(r, 1000));
    try {
      const res = await fetch('/api/ui/update');
      if (!res.ok) continue;
      const snap = await res.json();
      if (snap?.run_id && snap.run_id !== prevRunID) {
        location.reload();
        return;
      }
    } catch {}
  }
}

async function triggerInstallUpdate(u, when = '') {
  const prevRunID = u?.run_id || '';
  const isWeb = state.meta.mode === 'web';
  try {
    showToast(
      u?.can_replace ? t('正在应用更新并重启...') : t('打开安装包'),
      'ok',
      3500
    );
    await api('POST', '/api/ui/update/install', when ? { when } : {});
    if (u?.can_replace && isWeb) {
      showToast(t('正在重启并等待新版本上线...'), 'ok', 6000);
      waitForNewRun(prevRunID);
    }
  } catch (err) {
    showToast(t('应用更新失败：{err}', { err: err.message }), 'err', 4500);
  }
}

function openUpdateModal(u) {
  if (!u) return;
  const canReplace = !!u.can_replace;
  const canOpenPkg = !!u.can_open_pkg;
  const isReady = u.state === 'ready';
  const isRetry = u.state === 'error' && !!u.retry;
  const sizeText = u.size > 0 ? t('大小 {s}', { s: formatBytes(u.size) }) : '';
  const notesText = (u.notes || '').trim() || t('暂无发布说明。');

  let warnHTML = '';
  if (isReady && canReplace) {
    warnHTML = `<div class="upd-modal-warn">${esc(t('重启完成更新时会短暂中断当前 VPN 隧道，更新完成后自动恢复启动。'))}</div>`;
  } else if (isReady && !canReplace) {
    warnHTML = `<div class="upd-modal-warn">${esc(t('安装包已校验完成，点击打开以完成更新。'))}</div>`;
  } else if (canReplace) {
    warnHTML = `<div class="upd-modal-warn">${esc(t('重启完成更新时会短暂中断当前 VPN 隧道，更新完成后自动恢复启动。'))}</div>`;
  } else if (canOpenPkg) {
    warnHTML = `<div class="upd-modal-warn">${esc(t('当前为安装包模式，下载完成后将自动打开安装包。'))}</div>`;
  } else {
    warnHTML = `<div class="upd-modal-warn">${esc(t('当前运行环境无法自动替换（{reason}），下载完成后将打开安装包或前往发布页手动更新。', { reason: updateStuckReason(u.stuck) }))}</div>`;
  }

  let primaryLabel = t('下载更新');
  if (isReady) primaryLabel = canReplace ? t('重启以更新') : t('打开安装包');
  else if (isRetry) primaryLabel = t('重试下载');
  else if (!canReplace && canOpenPkg) primaryLabel = t('下载安装包');
  else if (!canReplace) primaryLabel = t('打开发布页');

  const html = `
    <div class="dialog-head">
      <h3>${esc(t('更新至 {v}', { v: u.latest || '' }))}</h3>
    </div>
    <div class="dialog-body">
      <div class="upd-modal-meta">
        <span class="upd-modal-ver">${esc(u.current || '')} → ${esc(u.latest || '')}</span>
        ${sizeText ? `<span>${esc(sizeText)}</span>` : ''}
      </div>
      ${warnHTML}
      <div class="label" style="margin:0 0 6px">${esc(t('发布说明'))}</div>
      <div class="upd-notes">${esc(notesText)}</div>
    </div>
    <div class="dialog-foot">
      <button type="button" class="text" data-upd-cancel>${esc(t('稍后'))}</button>
      <button type="button" class="text primary" data-upd-go>${esc(primaryLabel)}</button>
    </div>
  `;

  openModal(html, {
    onMount: (dialog) => {
      dialog.querySelector('[data-upd-cancel]')?.addEventListener('click', closeModal);
      dialog.querySelector('[data-upd-go]')?.addEventListener('click', () => {
        closeModal();
        if (isReady) {
          triggerInstallUpdate(u);
        } else if (canReplace || canOpenPkg) {
          startUpdateDownload();
        } else {
          const target = u.url || 'releases';
          if (state.meta.mode === 'web') {
            window.open(target, '_blank', 'noopener');
          } else {
            api('POST', '/api/ui/open-url', { target }).catch(() => {});
          }
        }
      });
    },
  });
}

function renderUpdateBadge() {
  if (isPanel) return;
  const btn = document.getElementById('updateBtn');
  const label = document.getElementById('updateLabel');
  const hideBtn = document.getElementById('updateHideBtn');
  if (!btn || !label) return;

  const u = state.update;
  const st = u?.state;
  const pillEnabled = state.config?.update_show_pill !== false;
  const pillHidden = !!u?.quiet || updatePillHidden(u?.latest);
  const waitingRestart = st === 'ready' && !!u?.waiting;
  const active =
    st === 'downloading' ||
    waitingRestart ||
    (pillEnabled &&
      !!u &&
      !pillHidden &&
      (st === 'ready' || st === 'found' || st === 'available' || (st === 'error' && !!u.retry)));

  btn.hidden = !active;
  if (!active) return;

  btn.classList.toggle('busy', st === 'downloading');

  if (hideBtn) {
    hideBtn.hidden = st === 'downloading' || waitingRestart;
    hideBtn.title = t('暂隐 3 天');
    hideBtn.setAttribute('aria-label', t('暂隐 3 天'));
    hideBtn.onclick = (e) => {
      e.stopPropagation();
      skipUpdateVersion(u.latest || '');
    };
  }
  btn.oncontextmenu = (e) => {
    if (st === 'downloading' || waitingRestart) return;
    e.preventDefault();
    skipUpdateVersion(u.latest || '');
  };

  if (st === 'downloading') {
    const txt = formatUpdateProgress(u);
    label.textContent = txt;
    btn.title = txt;
    btn.onclick = null;
    return;
  }

  if (st === 'ready' && u.waiting) {
    label.textContent = t('等待更新');
    btn.title = t('重启以更新到 {v}', { v: u.latest });
    btn.onclick = () => triggerInstallUpdate(u, 'now');
    return;
  }

  if (st === 'ready') {
    label.textContent = u.error ? t('更新失败') : t('更新');
    btn.title =
      (u.can_replace ? t('重启以更新到 {v}', { v: u.latest }) : t('{v} 已下载', { v: u.latest })) +
      (u.error ? '\n' + u.error : '');
    btn.onclick = () => openUpdateWithNotes(u);
    return;
  }

  if (st === 'error' && u.retry) {
    label.textContent = t('更新失败');
    btn.title = t('更新失败：{err}（点击重试）', { err: u.error || '' });
    btn.onclick = () => openUpdateModal(u);
    return;
  }

  label.textContent = t('更新');
  btn.title = u.can_replace
    ? t('发现新版本 {v}，点击下载并更新', { v: u.latest })
    : t('发现新版本 {v}，点击打开更新详情', { v: u.latest });
  btn.onclick = () => openUpdateWithNotes(u);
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
    refreshUpdate();
    clearInterval(updateBgTimer);
    updateBgTimer = setInterval(refreshUpdate, 5 * 60 * 1000);

    // Report window activity (throttled to 20s) so auto-restart avoids interrupting edits.
    let lastUsePing = 0;
    const pingUse = () => {
      const now = Date.now();
      if (now - lastUsePing < 20000) return;
      lastUsePing = now;
      const modalOpen = !document.getElementById('modal')?.hidden;
      api('POST', '/api/ui/update/using', { open: modalOpen }).catch(() => {});
    };
    for (const ev of ['pointerdown', 'keydown', 'wheel']) {
      window.addEventListener(ev, pingUse, { passive: true });
    }

    // Auto-show release notes after an upgrade when configured.
    api('GET', '/api/ui/whatsnew')
      .then((wn) => {
        if (wn?.show && wn.releases?.length) {
          api('POST', '/api/ui/whatsnew/seen').catch(() => {});
          if (document.getElementById('modal')?.hidden) {
            openWhatsNewModal({
              releases: wn.releases,
              auto: true,
              current: wn.current || state.meta.version,
              url: wn.url || '',
              isWeb: state.meta.mode === 'web',
              onTodayChange: (on) => api('POST', '/api/ui/whatsnew/today', { on }).catch(() => {}),
            });
          }
        }
      })
      .catch(() => {});
  } else {
    renderPanel();
  }
  schedulePoll();
}

boot();
