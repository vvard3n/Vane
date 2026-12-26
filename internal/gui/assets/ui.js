// Reusable Magpie-style UI primitives, formatters, accent presets, and SVG icons.

export const ACCENTS = [
  { id: '',         name: '靛蓝（默认）', light: '#4f46e5', lightSoft: '#eeedfd', dark: '#a5b4fc', darkSoft: '#2b2c47', darkFg: '#14142a' },
  { id: 'blue',     name: '钴蓝',       light: '#2563eb', lightSoft: '#e8f0fe', dark: '#60a5fa', darkSoft: '#1e2f4d', darkFg: '#0f172a' },
  { id: 'emerald',  name: '翠绿',       light: '#059669', lightSoft: '#e4f6ec', dark: '#34d399', darkSoft: '#1a382c', darkFg: '#06281c' },
  { id: 'teal',     name: '青碧',       light: '#0891b2', lightSoft: '#e3f5f8', dark: '#22d3ee', darkSoft: '#19353e', darkFg: '#08262e' },
  { id: 'amber',    name: '琥珀',       light: '#d97706', lightSoft: '#fbf0df', dark: '#fbbf24', darkSoft: '#3f3220', darkFg: '#281c08' },
  { id: 'coral',    name: '珊瑚',       light: '#dc2626', lightSoft: '#fbe9e9', dark: '#f87171', darkSoft: '#452427', darkFg: '#2b0f12' },
  { id: 'rose',     name: '玫红',       light: '#db2777', lightSoft: '#fce7f3', dark: '#f472b6', darkSoft: '#422035', darkFg: '#2b0d1f' },
  { id: 'graphite', name: '石墨',       light: '#3f3f46', lightSoft: '#ececf0', dark: '#d4d4d8', darkSoft: '#333339', darkFg: '#18181b' },
];

export const ICONS = {
  vaneLogo: `<svg viewBox="0 0 20 20" width="17" height="17" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"><path d="M4.6 5 10 14.8"/><path d="M15.4 5 10 14.8" opacity=".68"/></g></svg>`,
  shield: `<svg viewBox="0 0 16 16" width="15" height="15" aria-hidden="true"><path d="M8 1.8 13 3.7v4.1c0 3-2.1 5.4-5 6.4-2.9-1-5-3.4-5-6.4V3.7Z" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linejoin="round"/></svg>`,
  shieldCheck: `<svg viewBox="0 0 16 16" width="15" height="15" aria-hidden="true"><path d="M8 1.8 13 3.7v4.1c0 3-2.1 5.4-5 6.4-2.9-1-5-3.4-5-6.4V3.7Z" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linejoin="round"/><path d="M5.8 8.1 7.3 9.6 10.4 6.4" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  key: `<svg viewBox="0 0 16 16" width="13.5" height="13.5" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"><circle cx="5.5" cy="8" r="2.5"/><path d="M8 8h6M11.5 8v2.3M13.5 8v1.6"/></g></svg>`,
  copy: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><rect x="5.5" y="5.5" width="8" height="8" rx="1.5"/><path d="M10.5 5.5V3.8A1.3 1.3 0 0 0 9.2 2.5H3.8A1.3 1.3 0 0 0 2.5 3.8v5.4a1.3 1.3 0 0 0 1.3 1.3h1.7"/></g></svg>`,
  check: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M3.5 8.5 6.5 11.5 12.5 4.8" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  plus: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M8 3.2v9.6M3.2 8h9.6" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round"/></svg>`,
  minus: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M3.2 8h9.6" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round"/></svg>`,
  edit: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M11.3 2.7a1.5 1.5 0 0 1 2.1 2.1L6 12.2 3 13l.8-3Z" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linejoin="round"/></svg>`,
  trash: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M3 4.5h10M6 4.5V3.2a.7.7 0 0 1 .7-.7h2.6a.7.7 0 0 1 .7.7v1.3M4.5 4.5l.6 8.3a1 1 0 0 0 1 .9h3.8a1 1 0 0 0 1-.9l.6-8.3" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  eye: `<svg viewBox="0 0 16 16" width="13.5" height="13.5" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"><path d="M1.8 8s2.3-4.2 6.2-4.2S14.2 8 14.2 8s-2.3 4.2-6.2 4.2S1.8 8 1.8 8Z"/><circle cx="8" cy="8" r="1.8"/></g></svg>`,
  eyeOff: `<svg viewBox="0 0 16 16" width="13.5" height="13.5" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 2.5l11 11M6.6 6.6A1.9 1.9 0 0 0 9.4 9.4M4.3 4.6C2.8 5.7 1.8 8 1.8 8s2.3 4.2 6.2 4.2c1.2 0 2.3-.3 3.2-.9M12.2 10.7C13.4 9.6 14.2 8 14.2 8s-2.3-4.2-6.2-4.2c-.5 0-1 .1-1.5.2"/></g></svg>`,
  chevDown: `<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4.2 6.2 8 10l3.8-3.8" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  close: `<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>`,
  refresh: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M13.5 8a5.5 5.5 0 1 1-1.6-3.9M13.5 2v3h-3" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  openExt: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M6 3H3.5A1.5 1.5 0 0 0 2 4.5v8A1.5 1.5 0 0 0 3.5 14h8a1.5 1.5 0 0 0 1.5-1.5V10M9 2h5v5M14 2 8 8" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  power: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M8 2.2v5.3M4.7 4.2a5 5 0 1 0 6.6 0" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`,
  globe: `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.35"><circle cx="8" cy="8" r="5.8"/><path d="M2.4 8h11.2M8 2.2c1.7 1.6 2.5 3.6 2.5 5.8S9.7 12.2 8 13.8C6.3 12.2 5.5 10.2 5.5 8S6.3 3.8 8 2.2Z"/></g></svg>`,
  arrowUpRight: `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M4.5 11.5 11.5 4.5M6 4.5h5.5V10" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  network: `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="2" width="4" height="3.2" rx=".8"/><rect x="2" y="10.8" width="4" height="3.2" rx=".8"/><rect x="10" y="10.8" width="4" height="3.2" rx=".8"/><path d="M8 5.2V8M4 10.8V8h8v2.8"/></g></svg>`,
  terminal: `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="2.8" width="12" height="10.4" rx="2"/><path d="M4.8 6.4 7 8.2 4.8 10M8.4 10h2.8"/></g></svg>`,
  clipboard: `<svg viewBox="0 0 16 16" width="12.5" height="12.5" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="3.5" width="9" height="10.5" rx="1.5"/><path d="M6 3.5V2.8a.8.8 0 0 1 .8-.8h2.4a.8.8 0 0 1 .8.8v.7"/></g></svg>`,
  sliders: `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"><path d="M2.5 5h7.2M12.5 5h1M2.5 11h1.5M6.8 11h6.7"/><circle cx="11.1" cy="5" r="1.4"/><circle cx="5.4" cy="11" r="1.4"/></g></svg>`,
  info: `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="5.8"/><path d="M8 7.5v3.5M8 5.2h.01"/></g></svg>`,
  helpCircle: `<svg viewBox="0 0 16 16" width="13.5" height="13.5" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="5.8"/><path d="M6.2 6.3a1.9 1.9 0 0 1 3.6.7c0 1.2-1.8 1.4-1.8 2.5"/><path d="M8 11.7h.01"/></g></svg>`,
  chevLeft: `<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M10 4 6 8l4 4" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  chevRight: `<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M6 4l4 4-4 4" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  rotateCw: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M13.5 8a5.5 5.5 0 1 1-1.6-3.9M13.5 2v3h-3" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
  listManage: `<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"><path d="M6.2 4h7.3M6.2 8h7.3M6.2 12h7.3"/><path d="M2.6 4h.6M2.6 8h.6M2.6 12h.6"/></g></svg>`,
};

export function esc(s) {
  return String(s ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

export function splitBytes(bytes) {
  const b = Number(bytes) || 0;
  if (b < 1024) return [Math.round(b).toString(), 'B'];
  if (b < 1024 * 1024) return [(b / 1024).toFixed(1), 'KB'];
  if (b < 1024 * 1024 * 1024) return [(b / (1024 * 1024)).toFixed(2), 'MB'];
  return [(b / (1024 * 1024 * 1024)).toFixed(2), 'GB'];
}

export function formatBytes(bytes) {
  const [v, u] = splitBytes(bytes);
  return `${v} ${u}`;
}

export function buildTerminalProxyCommand(listenAddr, osName = 'darwin') {
  const raw = String(listenAddr || '').trim() || '127.0.0.1:10808';
  let addr = raw;
  if (raw.startsWith(':')) {
    addr = `127.0.0.1${raw}`;
  } else if (raw.startsWith('0.0.0.0:')) {
    addr = `127.0.0.1:${raw.slice('0.0.0.0:'.length)}`;
  } else if (raw.startsWith('[::]:')) {
    addr = `127.0.0.1:${raw.slice('[::]:'.length)}`;
  } else if (raw.startsWith('::')) {
    const rest = raw.slice(2);
    addr = rest.startsWith(':') ? `127.0.0.1${rest}` : '127.0.0.1:10808';
  }
  if (osName === 'windows') {
    return `$env:HTTP_PROXY="http://${addr}"; $env:HTTPS_PROXY="http://${addr}"; $env:ALL_PROXY="socks5://${addr}"`;
  }
  return `export https_proxy=http://${addr} http_proxy=http://${addr} all_proxy=socks5://${addr}`;
}

export function splitRate(bps) {
  const r = Number(bps) || 0;
  if (r < 1024) return [Math.round(r).toString(), 'B/s'];
  if (r < 1024 * 1024) return [Math.round(r / 1024).toString(), 'KB/s'];
  return [(r / (1024 * 1024)).toFixed(2), 'MB/s'];
}

export function formatUptime(iso) {
  if (!iso) return '--';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '--';
  const secs = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000));
  const h = Math.floor(secs / 3600);
  const m = Math.floor((secs % 3600) / 60);
  const s = secs % 60;
  if (h > 0) return `${h}h ${String(m).padStart(2, '0')}m`;
  if (m > 0) return `${m}m ${String(s).padStart(2, '0')}s`;
  return `${s}s`;
}

function isAsciiAlnum(ch) {
  if (!ch) return false;
  const c = ch.charCodeAt(0);
  return (c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122);
}

export function scrambleAccountText(raw) {
  const s = String(raw ?? '');
  const alphaLow = 'xkmpqwtvbnzr';
  const alphaUp = 'XKMPQWTVBNZR';
  const digits = '8394726510';
  let out = '';
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    const h = (code * 7 + i * 13) >>> 0;
    if (code >= 48 && code <= 57) out += digits[h % digits.length];
    else if (code >= 65 && code <= 90) out += alphaUp[h % alphaUp.length];
    else out += alphaLow[h % alphaLow.length];
  }
  return out;
}

export function renderMaskedAccountHTML(raw, ariaLabel = '账号已打码') {
  const s = String(raw ?? '');
  if (!s) return '';
  return `<span class="acct-blur" aria-label="${esc(ariaLabel)}">${esc(scrambleAccountText(s))}</span>`;
}

export function collectConfiguredAccounts(profiles) {
  if (!Array.isArray(profiles)) return [];
  const seen = new Set();
  for (const p of profiles) {
    const u = String(p?.username || '').trim();
    if (u.length >= 2) seen.add(u);
  }
  return Array.from(seen).sort((a, b) => b.length - a.length);
}

function findNextAccountMatch(text, accounts, fromIdx) {
  let best = null;
  for (const acct of accounts) {
    let pos = fromIdx;
    while (pos <= text.length - acct.length) {
      const idx = text.indexOf(acct, pos);
      if (idx < 0) break;
      const prevChar = idx > 0 ? text[idx - 1] : '';
      const nextChar = idx + acct.length < text.length ? text[idx + acct.length] : '';
      const leftOk = !isAsciiAlnum(acct[0]) || !isAsciiAlnum(prevChar);
      const rightOk = !isAsciiAlnum(acct[acct.length - 1]) || !isAsciiAlnum(nextChar);
      if (leftOk && rightOk) {
        if (!best || idx < best.idx || (idx === best.idx && acct.length > best.acct.length)) {
          best = { idx, acct };
        }
        break;
      }
      pos = idx + 1;
    }
  }
  return best;
}

export function renderTextWithMaskedAccounts(text, accounts, masked, ariaLabel = '账号已打码') {
  const s = String(text ?? '');
  if (!masked || !s || !Array.isArray(accounts) || accounts.length === 0) {
    return esc(s);
  }
  let out = '';
  let cursor = 0;
  while (cursor < s.length) {
    const m = findNextAccountMatch(s, accounts, cursor);
    if (!m) {
      out += esc(s.slice(cursor));
      break;
    }
    if (m.idx > cursor) out += esc(s.slice(cursor, m.idx));
    out += renderMaskedAccountHTML(m.acct, ariaLabel);
    cursor = m.idx + m.acct.length;
  }
  return out;
}

export function redactAccountsText(text, accounts, masked) {
  const s = String(text ?? '');
  if (!masked || !s || !Array.isArray(accounts) || accounts.length === 0) {
    return s;
  }
  let out = '';
  let cursor = 0;
  while (cursor < s.length) {
    const m = findNextAccountMatch(s, accounts, cursor);
    if (!m) {
      out += s.slice(cursor);
      break;
    }
    if (m.idx > cursor) out += s.slice(cursor, m.idx);
    out += '***';
    cursor = m.idx + m.acct.length;
  }
  return out;
}

export function highlightINI(text) {
  return String(text || '# 正在加载...')
    .split('\n')
    .map((line) => {
      const t = line.trim();
      if (t.startsWith('[') && t.endsWith(']')) return `<span class="tk-sec">${esc(line)}</span>`;
      if (t.startsWith('#')) return `<span class="tk-com">${esc(line)}</span>`;
      const eq = line.indexOf('=');
      if (eq > 0) {
        return `<span class="tk-key">${esc(line.slice(0, eq))}</span><span class="tk-com">=</span><span class="tk-val">${esc(line.slice(eq + 1))}</span>`;
      }
      return esc(line);
    })
    .join('\n');
}

export function highlightYAML(text) {
  return String(text || '# 正在加载...')
    .split('\n')
    .map((line) => {
      const trimmed = line.trim();
      if (!trimmed) return '';
      if (trimmed.startsWith('#')) return `<span class="tk-com">${esc(line)}</span>`;
      if (!/^\s/.test(line) && /^[^:\s][^:]*:$/.test(line)) {
        return `<span class="tk-sec">${esc(line)}</span>`;
      }
      const kv = line.match(/^(\s*)(-\s+)?([^:\s][^:]*)(:)(\s.*)?$/);
      if (kv) {
        const [, indent, dash, key, colon, val = ''] = kv;
        const dashHTML = dash ? `<span class="tk-com">${esc(dash)}</span>` : '';
        return `${esc(indent)}${dashHTML}<span class="tk-key">${esc(key)}</span><span class="tk-com">${esc(colon)}</span><span class="tk-val">${esc(val)}</span>`;
      }
      const item = line.match(/^(\s*)(-\s+)(.+)$/);
      if (item) {
        const [, indent, dash, val] = item;
        return `${esc(indent)}<span class="tk-com">${esc(dash)}</span><span class="tk-val">${esc(val)}</span>`;
      }
      return esc(line);
    })
    .join('\n');
}

function quoteFontFamily(name) {
  return '"' + String(name).replace(/[\\"\x00-\x1f\x7f]/g, (c) => '\\' + c.charCodeAt(0).toString(16) + ' ') + '"';
}

export function applyThemeAndPrefs(cfg) {
  const root = document.documentElement;
  const theme = cfg.theme || 'system';
  if (theme === 'light' || theme === 'dark') {
    root.setAttribute('data-theme', theme);
  } else {
    root.removeAttribute('data-theme');
  }
  root.setAttribute('data-contrast', cfg.high_contrast ? '1' : '0');
  root.setAttribute('data-motion', cfg.reduce_motion ? 'reduce' : 'normal');

  const f = cfg.ui_font;
  const validFont =
    f &&
    typeof f.family === 'string' &&
    f.family.trim() &&
    ['normal', 'italic', 'oblique'].includes(f.style) &&
    Number.isFinite(f.weight) &&
    f.weight >= 1 &&
    f.weight <= 1000 &&
    Number.isFinite(f.stretch) &&
    f.stretch >= 0;
  if (validFont) {
    root.style.setProperty('--ui-font', `${quoteFontFamily(f.family)}, var(--font)`);
    root.style.setProperty('--ui-weight', String(f.weight));
    root.style.setProperty('--ui-style', f.style);
    root.style.setProperty('--ui-stretch', `${f.stretch}%`);
    root.style.setProperty('--ui-shift', String(f.weight - 400));
  } else {
    for (const k of ['--ui-font', '--ui-weight', '--ui-style', '--ui-stretch', '--ui-shift']) {
      root.style.removeProperty(k);
    }
  }

  const isDark = theme === 'dark' || (theme === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches);
  const preset = ACCENTS.find((a) => a.id === (cfg.accent || '')) || ACCENTS[0];
  if (preset.id) {
    root.style.setProperty('--accent', isDark ? preset.dark : preset.light);
    root.style.setProperty('--accent-soft', isDark ? preset.darkSoft : preset.lightSoft);
    root.style.setProperty('--accent-fg', isDark ? preset.darkFg : '#ffffff');
    root.style.setProperty('--mark', isDark ? preset.dark : preset.light);
  } else {
    root.style.removeProperty('--accent');
    root.style.removeProperty('--accent-soft');
    root.style.removeProperty('--accent-fg');
    root.style.removeProperty('--mark');
  }
}

export function renderSegsHTML(name, options, current) {
  return `<div class="segs" data-seg="${esc(name)}" role="radiogroup">${options
    .map(
      (o) =>
        `<button type="button" class="opt${o.value === current ? ' on' : ''}" role="radio" aria-checked="${
          o.value === current ? 'true' : 'false'
        }" data-seg-name="${esc(name)}" data-seg-val="${esc(o.value)}">${esc(o.label)}</button>`
    )
    .join('')}</div>`;
}

// Toast status bar
let toastTimer = null;
export function showToast(message, kind = 'ok', durationMs = 2400) {
  const el = document.getElementById('statusToast');
  if (!el) return;
  if (toastTimer) clearTimeout(toastTimer);
  el.className = `status ${kind}`;
  el.textContent = message || '';
  if (message && durationMs > 0) {
    toastTimer = setTimeout(() => {
      if (el.textContent === message) {
        el.textContent = '';
        el.className = 'status';
      }
    }, durationMs);
  }
}

// Native clipboard helpers with browser fallback
export async function copyText(text) {
  try {
    const res = await fetch('/api/ui/copy', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    });
    if (res.ok) {
      const data = await res.json();
      if (data.ok) return true;
    }
  } catch {}
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export async function pasteText() {
  try {
    const res = await fetch('/api/ui/paste', { method: 'POST' });
    if (res.ok) {
      const data = await res.json();
      if (data.ok && typeof data.text === 'string') return data.text;
    }
  } catch {}
  try {
    return await navigator.clipboard.readText();
  } catch {
    return '';
  }
}

// Custom Help Popover (hover / focus / click)
let activeHelp = null;
let helpCloseTimer = null;

function cancelHelpClose() {
  if (helpCloseTimer) {
    clearTimeout(helpCloseTimer);
    helpCloseTimer = null;
  }
}

function scheduleHelpClose(delayMs = 140) {
  cancelHelpClose();
  helpCloseTimer = setTimeout(() => {
    helpCloseTimer = null;
    closeHelpPopover();
  }, delayMs);
}

export function closeHelpPopover() {
  cancelHelpClose();
  if (!activeHelp) return;
  const { el, anchor, cleanup } = activeHelp;
  cleanup();
  el.remove();
  if (anchor) {
    anchor.classList.remove('open');
    anchor.setAttribute('aria-expanded', 'false');
  }
  activeHelp = null;
}

function openHelpPopover(anchor, getHTML) {
  cancelHelpClose();
  if (activeHelp && activeHelp.anchor === anchor) return;
  closeHelpPopover();

  const layer = document.getElementById('popLayer');
  if (!layer || !anchor) return;

  const pop = document.createElement('div');
  pop.className = 'help-pop';
  pop.setAttribute('role', 'tooltip');
  pop.innerHTML = typeof getHTML === 'function' ? getHTML() : String(getHTML || '');
  layer.appendChild(pop);

  anchor.classList.add('open');
  anchor.setAttribute('aria-expanded', 'true');

  const margin = 8;
  const gap = 6;
  const ar = anchor.getBoundingClientRect();
  const pr = pop.getBoundingClientRect();
  const left = Math.max(margin, Math.min(ar.left, window.innerWidth - pr.width - margin));
  const spaceBelow = window.innerHeight - ar.bottom - margin;
  const spaceAbove = ar.top - margin;

  let top = ar.bottom + gap;
  if (spaceBelow >= pr.height + gap) {
    pop.dataset.pos = 'bottom';
  } else if (spaceAbove >= pr.height + gap || spaceAbove > spaceBelow) {
    if (pr.height > spaceAbove - gap) {
      pop.style.maxHeight = `${Math.max(120, spaceAbove - gap)}px`;
    }
    const finalH = pop.getBoundingClientRect().height;
    top = Math.max(margin, ar.top - finalH - gap);
    pop.dataset.pos = 'top';
  } else {
    pop.style.maxHeight = `${Math.max(120, spaceBelow - gap)}px`;
    top = ar.bottom + gap;
    pop.dataset.pos = 'bottom';
  }
  pop.style.left = `${left}px`;
  pop.style.top = `${top}px`;

  const onEnter = () => cancelHelpClose();
  const onLeave = () => scheduleHelpClose(140);
  const onKey = (e) => {
    if (e.key === 'Escape') {
      const focusInside = pop.contains(document.activeElement);
      closeHelpPopover();
      if (focusInside) anchor.focus();
    }
  };
  const onDown = (e) => {
    if (!pop.contains(e.target) && !anchor.contains(e.target)) closeHelpPopover();
  };
  const onResize = () => closeHelpPopover();
  const onScroll = (e) => {
    if (!pop.contains(e.target)) closeHelpPopover();
  };

  pop.addEventListener('mouseenter', onEnter);
  pop.addEventListener('mouseleave', onLeave);
  window.addEventListener('keydown', onKey, true);
  window.addEventListener('mousedown', onDown, true);
  window.addEventListener('resize', onResize);
  window.addEventListener('scroll', onScroll, true);

  activeHelp = {
    el: pop,
    anchor,
    cleanup: () => {
      pop.removeEventListener('mouseenter', onEnter);
      pop.removeEventListener('mouseleave', onLeave);
      window.removeEventListener('keydown', onKey, true);
      window.removeEventListener('mousedown', onDown, true);
      window.removeEventListener('resize', onResize);
      window.removeEventListener('scroll', onScroll, true);
    },
  };
}

export function bindHelpPopover(anchor, getHTML) {
  if (!anchor) return;
  anchor.addEventListener('mouseenter', () => openHelpPopover(anchor, getHTML));
  anchor.addEventListener('mouseleave', () => scheduleHelpClose(140));
  anchor.addEventListener('focus', () => openHelpPopover(anchor, getHTML));
  anchor.addEventListener('blur', (e) => {
    if (activeHelp && activeHelp.anchor === anchor && activeHelp.el.contains(e.relatedTarget)) return;
    if (activeHelp && activeHelp.anchor === anchor && activeHelp.el.matches(':hover')) return;
    closeHelpPopover();
  });
  anchor.addEventListener('click', (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (activeHelp && activeHelp.anchor === anchor) {
      closeHelpPopover();
    } else {
      openHelpPopover(anchor, getHTML);
    }
  });
}

// Custom Popover Menu (Magpie rule: NO native <select>)
let activeMenu = null;

export function closeMenus() {
  closeHelpPopover();
  if (!activeMenu) return;
  const { el, anchor, cleanup } = activeMenu;
  cleanup();
  el.remove();
  if (anchor) {
    anchor.classList.remove('open');
    anchor.setAttribute('aria-expanded', 'false');
  }
  activeMenu = null;
}

export function openMenu(anchor, items, currentVal, onSelect, opts = {}) {
  if (activeMenu && activeMenu.anchor === anchor) {
    closeMenus();
    return;
  }
  closeMenus();

  const layer = document.getElementById('popLayer');
  const pop = document.createElement('div');
  pop.className = `pop${opts.className ? ' ' + opts.className : ''}`;
  pop.setAttribute('role', 'menu');

  let visibleItems = items.slice();
  let selIdx = Math.max(0, visibleItems.findIndex((it) => it.value === currentVal));
  const listEl = document.createElement('div');
  listEl.className = 'pop-list';

  let searchIn = null;
  if (opts.searchable) {
    const sw = document.createElement('div');
    sw.className = 'pop-search-wrap';
    searchIn = document.createElement('input');
    searchIn.type = 'search';
    searchIn.className = 'pop-search';
    searchIn.spellcheck = false;
    searchIn.autocomplete = 'off';
    searchIn.placeholder = opts.searchPlaceholder || '搜索…';
    sw.appendChild(searchIn);
    pop.appendChild(sw);
  }

  const renderItems = () => {
    listEl.replaceChildren();
    if (visibleItems.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'pop-empty';
      empty.textContent = opts.emptyText || '无匹配项';
      listEl.appendChild(empty);
      return;
    }
    if (selIdx >= visibleItems.length) selIdx = 0;
    visibleItems.forEach((it, idx) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `pop-item${idx === selIdx ? ' sel' : ''}`;
      btn.setAttribute('role', 'menuitem');
      const labelHTML = opts.renderLabel ? opts.renderLabel(it) : esc(it.label);
      btn.innerHTML = `<span class="pop-chk">${it.value === currentVal ? ICONS.check : ''}</span><span class="pop-lbl">${labelHTML}</span>${
        it.sub ? `<span class="pop-sub">${esc(it.sub)}</span>` : ''
      }`;
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        closeMenus();
        onSelect(it.value, it);
      });
      btn.addEventListener('mouseenter', () => {
        selIdx = idx;
        listEl.querySelectorAll('.pop-item').forEach((n, i) => n.classList.toggle('sel', i === selIdx));
      });
      listEl.appendChild(btn);
    });
  };

  pop.appendChild(listEl);
  renderItems();

  if (searchIn) {
    searchIn.addEventListener('input', () => {
      const q = searchIn.value.trim().toLowerCase();
      visibleItems = q
        ? items.filter((it) => String(it.label || '').toLowerCase().includes(q) || String(it.sub || '').toLowerCase().includes(q))
        : items.slice();
      selIdx = visibleItems.length > 0 ? Math.max(0, visibleItems.findIndex((it) => it.value === currentVal)) : 0;
      renderItems();
    });
  }

  layer.appendChild(pop);
  anchor.classList.add('open');
  anchor.setAttribute('aria-expanded', 'true');

  // Position menu intelligently within viewport
  const ar = anchor.getBoundingClientRect();
  const pr = pop.getBoundingClientRect();
  const margin = 8;
  const minW = Math.max(ar.width, opts.searchable ? 240 : 176);
  pop.style.minWidth = `${Math.min(minW, window.innerWidth - margin * 2)}px`;
  const finalW = pop.getBoundingClientRect().width;
  const left = Math.max(margin, Math.min(ar.left, window.innerWidth - finalW - margin));

  const spaceBelow = window.innerHeight - ar.bottom - margin;
  const spaceAbove = ar.top - margin;
  let top = ar.bottom + 4;
  if (spaceBelow < pr.height && spaceAbove > spaceBelow) {
    const h = Math.min(Math.max(pr.height, opts.searchable ? 240 : 0), spaceAbove - 4);
    pop.style.maxHeight = `${Math.max(120, h)}px`;
    top = ar.top - Math.min(pr.height, pop.getBoundingClientRect().height) - 4;
  } else {
    pop.style.maxHeight = `${Math.max(140, Math.min(340, spaceBelow - 4))}px`;
  }
  pop.style.left = `${left}px`;
  pop.style.top = `${Math.max(margin, top)}px`;

  if (searchIn) {
    requestAnimationFrame(() => searchIn.focus());
  }

  const keepSelVisible = () => {
    const nodes = listEl.querySelectorAll('.pop-item');
    nodes.forEach((n, i) => n.classList.toggle('sel', i === selIdx));
    nodes[selIdx]?.scrollIntoView({ block: 'nearest' });
  };

  const onDown = (e) => {
    if (!pop.contains(e.target) && !anchor.contains(e.target)) closeMenus();
  };
  const onKey = (e) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      closeMenus();
      anchor.focus();
    } else if (e.key === 'ArrowDown' && visibleItems.length > 0) {
      e.preventDefault();
      selIdx = (selIdx + 1) % visibleItems.length;
      keepSelVisible();
    } else if (e.key === 'ArrowUp' && visibleItems.length > 0) {
      e.preventDefault();
      selIdx = (selIdx - 1 + visibleItems.length) % visibleItems.length;
      keepSelVisible();
    } else if (e.key === 'Enter' && visibleItems.length > 0) {
      e.preventDefault();
      const picked = visibleItems[selIdx];
      closeMenus();
      if (picked) onSelect(picked.value, picked);
    }
  };
  const onResize = () => closeMenus();

  setTimeout(() => {
    window.addEventListener('mousedown', onDown, true);
    window.addEventListener('keydown', onKey, true);
    window.addEventListener('resize', onResize);
  }, 0);

  activeMenu = {
    el: pop,
    anchor,
    cleanup: () => {
      window.removeEventListener('mousedown', onDown, true);
      window.removeEventListener('keydown', onKey, true);
      window.removeEventListener('resize', onResize);
    },
  };
}

// Modal manager
let modalEscHandler = null;
let modalOnClose = null;
export function openModal(html, { narrow = false, modalClass = '', dialogClass = '', onMount = null, onClose = null } = {}) {
  closeMenus();
  if (modalEscHandler) {
    window.removeEventListener('keydown', modalEscHandler);
    modalEscHandler = null;
  }
  if (modalOnClose) {
    const prevClose = modalOnClose;
    modalOnClose = null;
    prevClose();
  }
  const modal = document.getElementById('modal');
  modal.className = modalClass ? `modal ${modalClass}` : 'modal';
  const dlgCls = ['dialog', narrow ? 'narrow' : '', dialogClass].filter(Boolean).join(' ');
  modal.innerHTML = `<div class="${dlgCls}" role="dialog" aria-modal="true">${html}</div>`;
  modal.hidden = false;
  modalOnClose = typeof onClose === 'function' ? onClose : null;

  const onBackdrop = (e) => {
    if (e.target === modal) closeModal();
  };
  modal.onclick = onBackdrop;

  modalEscHandler = (e) => {
    if (e.key === 'Escape' && !activeMenu) {
      e.preventDefault();
      closeModal();
    }
  };
  window.addEventListener('keydown', modalEscHandler);
  if (onMount) onMount(modal.querySelector('.dialog'));
}

export function closeModal() {
  closeMenus();
  const modal = document.getElementById('modal');
  if (!modal) return;
  modal.hidden = true;
  modal.className = 'modal';
  modal.innerHTML = '';
  modal.onclick = null;
  if (modalEscHandler) {
    window.removeEventListener('keydown', modalEscHandler);
    modalEscHandler = null;
  }
  if (modalOnClose) {
    const fn = modalOnClose;
    modalOnClose = null;
    fn();
  }
}
