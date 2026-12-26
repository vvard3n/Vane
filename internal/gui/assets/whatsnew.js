// Release notes ("What's new") and pre-update changelog confirmation dialogs,
// adapted from Magpie's quiet-surface whatsnew.js using Vane's native DOM primitives.
import { esc, ICONS, openMenu, openModal, closeModal } from './ui.js';
import { t } from './i18n.js';

const ISSUES_BASE = 'https://github.com/vvard3n/Vane/issues/';
const NOTE_ORDER = ['Features', 'Improvements', 'Performance Improvements', 'Bug Fixes', 'Security', 'Changes', 'Documentation'];
const NOTE_HEADINGS = {
  Features: '新功能',
  'New features': '新功能',
  Improvements: '改进',
  'Performance Improvements': '性能改进',
  'Bug Fixes': '错误修复',
  Security: '安全',
  Changes: '变更',
  Documentation: '文档',
  Routing: '路由',
  Tunnel: '隧道',
  Proxy: '代理',
  Rules: '规则',
  Settings: '设置',
  Interface: '界面',
  UI: '界面',
  GUI: '界面',
  Tray: '托盘',
  Updates: '更新',
};

function el(tag, cls, text) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined) n.textContent = text;
  return n;
}

function tHeading(raw) {
  const s = String(raw || '').trim();
  const mapped = NOTE_HEADINGS[s];
  return mapped ? t(mapped) : t(s);
}

function openExternalURL(url, isWeb) {
  if (!url) return;
  if (isWeb) {
    window.open(url, '_blank', 'noopener');
  } else {
    fetch('/api/ui/open-url', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target: url }),
    }).catch(() => {});
  }
}

function noteLink(text, url, isWeb) {
  const a = el('a', 'wn-link', text);
  a.href = url;
  a.target = '_blank';
  a.rel = 'noopener';
  a.addEventListener('click', (e) => {
    e.preventDefault();
    e.stopPropagation();
    openExternalURL(url, isWeb);
  });
  return a;
}

// inlineMD safely renders **bold**, `code`, [label](https://...), bare URLs, and #123 issues via DOM nodes.
function inlineMD(node, s, isWeb) {
  const re = /\*\*(.+?)\*\*|`([^`]+)`|\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)|(https?:\/\/[^\s<>)]+)|(^|[\s(\[])#(\d+)\b/g;
  let at = 0;
  let m;
  while ((m = re.exec(s))) {
    if (m.index > at) node.append(s.slice(at, m.index));
    if (m[1] !== undefined) node.append(inlineMD(el('b'), m[1], isWeb));
    else if (m[2] !== undefined) node.append(el('code', '', m[2]));
    else if (m[3] !== undefined) node.append(noteLink(m[3], m[4], isWeb));
    else if (m[5] !== undefined) node.append(noteLink(m[5], m[5], isWeb));
    else node.append(m[6], noteLink('#' + m[7], ISSUES_BASE + m[7], isWeb));
    at = re.lastIndex;
  }
  if (at < s.length) node.append(s.slice(at));
  return node;
}

function tableCells(line) {
  const s = line.trim();
  const cells = [];
  let c = '';
  for (let k = 0; k < s.length; k++) {
    if (s[k] === '\\' && s[k + 1] === '|') c += s[++k];
    else if (s[k] !== '|') c += s[k];
    else if (k > 0) {
      cells.push(c.trim());
      c = '';
    }
  }
  if (c.trim() || !s.endsWith('|') || s.endsWith('\\|')) cells.push(c.trim());
  return cells;
}

function tableAt(lines, i) {
  const head = lines[i];
  const delim = lines[i + 1];
  if (delim === undefined || !head.includes('|') || !delim.includes('|')) return null;
  const cols = tableCells(head);
  const marks = tableCells(delim);
  if (cols.length !== marks.length || !marks.every((c) => /^:?-+:?$/.test(c))) return null;
  const align = marks.map((c) => (c.endsWith(':') ? (c.startsWith(':') ? 'center' : 'right') : c.startsWith(':') ? 'left' : ''));
  const rows = [];
  let end = i + 2;
  for (; end < lines.length; end++) {
    const l = lines[end];
    if (!l.trim() || /^\s{0,3}(#{1,6}\s|[-*+]\s|>|```|~~~)/.test(l)) break;
    const cells = tableCells(l).slice(0, cols.length);
    while (cells.length < cols.length) cells.push('');
    rows.push(cells);
  }
  return { cols, align, rows, end };
}

function noteTable(tb, isWeb) {
  const wrap = el('div', 'wn-tbl');
  const table = el('table');
  const makeRow = (cells, tag) => {
    const tr = el('tr');
    cells.forEach((c, k) => {
      const td = inlineMD(el(tag), c, isWeb);
      if (tb.align[k]) td.classList.add('wn-al-' + tb.align[k]);
      tr.append(td);
    });
    return tr;
  };
  const thead = el('thead');
  const tbody = el('tbody');
  thead.append(makeRow(tb.cols, 'th'));
  tbody.append(...tb.rows.map((r) => makeRow(r, 'td')));
  table.append(thead, tbody);
  wrap.append(table);
  return wrap;
}

function noteBlocks(md, isWeb) {
  const box = el('div', 'wn-notes');
  const lines = String(md || '').split(/\r?\n/);
  let list = null;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const h = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line);
    const li = /^\s*[-*+]\s+(.*)$/.exec(line);
    let tb;
    if (h) {
      list = null;
      box.append(inlineMD(el('div', 'wn-h wn-h' + Math.min(h[1].length, 4)), tHeading(h[2]), isWeb));
    } else if (li) {
      if (!list) box.append((list = el('ul')));
      list.append(inlineMD(el('li'), li[1], isWeb));
    } else if (!line.trim()) {
      list = null;
    } else if (list && /^\s{2,}\S/.test(line)) {
      inlineMD(list.lastElementChild, ' ' + line.trim(), isWeb);
    } else if ((tb = tableAt(lines, i))) {
      list = null;
      box.append(noteTable(tb, isWeb));
      i = tb.end - 1;
    } else {
      list = null;
      box.append(inlineMD(el('p'), line.trim(), isWeb));
    }
  }
  const children = [...box.children];
  for (let i = 0; i < children.length; i++) {
    const h = children[i];
    if (!h.classList.contains('wn-h1') && !h.classList.contains('wn-h2')) continue;
    let count = 0;
    for (let j = i + 1; j < children.length; j++) {
      const n = children[j];
      if (n.classList.contains('wn-h1') || n.classList.contains('wn-h2')) break;
      if (n.tagName === 'UL') count += n.querySelectorAll(':scope > li').length;
    }
    if (count > 0) h.append(el('span', 'wn-n', String(count)));
  }
  return box;
}

export function groupMergedReleases(releases) {
  const kinds = new Map();
  const getKind = (name) => {
    if (!kinds.has(name)) kinds.set(name, { direct: [], areas: new Map() });
    return kinds.get(name);
  };
  const getArea = (kindObj, name) => {
    if (!kindObj.areas.has(name)) kindObj.areas.set(name, []);
    return kindObj.areas.get(name);
  };

  for (const r of releases || []) {
    let kind = null;
    let area = null;
    let li = null;
    let lead = null;
    const put = (text) => {
      kind ??= getKind(t('变更'));
      const bucket = area ? getArea(kind, area) : kind.direct;
      li = bucket.some((b) => b.text === text) ? null : { text, v: r.version };
      if (li) bucket.push(li);
    };
    const lines = String(r.notes || '').split(/\r?\n/);
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const h = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line);
      const b = /^\s*[-*+]\s+(.*)$/.exec(line);
      let tb;
      if (h) {
        const level = h[1].length;
        const name = tHeading(h[2]);
        if (level <= 2 || !kind) {
          kind = getKind(name);
          area = null;
        } else {
          area = name;
        }
        li = lead = null;
      } else if (b) {
        put(b[1]);
        lead = null;
      } else if (!line.trim()) {
        li = null;
      } else if (li && /^\s{2,}\S/.test(line)) {
        li.text += ' ' + line.trim();
      } else if ((tb = tableAt(lines, i))) {
        if (lead && !lead.table) lead.table = tb;
        else {
          put(lines.slice(i, tb.end).join('\n'));
          if (li) {
            li.table = tb;
            li.alone = true;
          }
        }
        li = lead = null;
        i = tb.end - 1;
      } else {
        put(line.trim());
        lead = li;
      }
    }
  }

  const rank = (k) => {
    const i = NOTE_ORDER.findIndex((o) => tHeading(o) === k);
    return i < 0 ? NOTE_ORDER.length : i;
  };

  return [...kinds]
    .map(([name, data]) => {
      const areas = [...data.areas]
        .filter(([, items]) => items.length > 0)
        .map(([areaName, items]) => ({ name: areaName, items }));
      const count = data.direct.length + areas.reduce((sum, a) => sum + a.items.length, 0);
      return { name, count, direct: data.direct, areas };
    })
    .filter((g) => g.count > 0)
    .sort((a, b) => rank(a.name) - rank(b.name));
}

function renderMergedList(items, isWeb) {
  const list = el('ul');
  for (const it of items) {
    const e = it.alone ? el('li', 'wn-tli') : inlineMD(el('li'), it.text, isWeb);
    if (!it.alone) e.append(el('span', 'wn-v', 'v' + it.v));
    if (it.table) e.append(noteTable(it.table, isWeb));
    if (it.alone) e.append(el('span', 'wn-v', 'v' + it.v));
    list.append(e);
  }
  return list;
}

function mergedNotes(releases, total, isWeb) {
  const groups = groupMergedReleases(releases);
  const box = el('div', 'wn-notes wn-merged');
  const vs = releases.map((r) => r.version);
  const span =
    total > vs.length
      ? t('共 {n} 个版本 · 展示最新 {m} 个，v{from} – v{to}', { n: total, m: vs.length, from: vs.at(-1), to: vs[0] })
      : t('共 {n} 个版本 · v{from} – v{to}', { n: vs.length, from: vs.at(-1), to: vs[0] });
  box.append(el('div', 'wn-span', span));
  for (const g of groups) {
    const h = el('div', 'wn-h wn-h2');
    h.append(g.name, el('span', 'wn-n', String(g.count)));
    box.append(h);
    if (g.direct.length) box.append(renderMergedList(g.direct, isWeb));
    for (const a of g.areas) {
      box.append(el('div', 'wn-h wn-h3', a.name));
      box.append(renderMergedList(a.items, isWeb));
    }
  }
  return box;
}

const WN_LONG = { groups: 2, lines: 6 };
function attachOutline(dialog) {
  const ed = dialog.querySelector('.whatsnew');
  const body = ed?.querySelector(':scope > .ebody');
  if (!ed || !body) return;
  const hs = [...ed.querySelectorAll('.wn-rel > .wn-notes > .wn-h')];
  if (hs.length < WN_LONG.groups || ed.querySelectorAll('.wn-rel > .wn-notes > ul > li, .wn-rel > .wn-notes > p').length < WN_LONG.lines) {
    return;
  }
  dialog.classList.add('wn-outlined');
  ed.classList.add('wn-outlined');

  const nameOf = (h) =>
    [...h.childNodes]
      .filter((c) => !c.classList?.contains('wn-n'))
      .map((c) => c.textContent)
      .join('')
      .trim();

  let kind = null;
  const groups = hs.map((h) => {
    const under = /\bwn-h[34]\b/.test(h.className) && kind;
    const g = { h, kind: under || null, name: nameOf(h) };
    if (!under) kind = g;
    return g;
  });

  const nav = el('nav', 'wn-toc');
  let aim = null;
  let at = null;
  let raf = 0;

  const mark = (g) => {
    if (g === at) return;
    at = g;
    for (const x of groups) {
      x.b.classList.toggle('on', x === g);
      x.b.classList.toggle('wn-in', x === g.kind);
      if (x === g) x.b.setAttribute('aria-current', 'location');
      else x.b.removeAttribute('aria-current');
    }
    pinIn.replaceChildren(el('span', 'wn-pin-k', (g.kind || g).name), ...(g.kind ? [el('span', 'wn-pin-a', g.name)] : []));
    const b = g.b;
    if (b.offsetTop < nav.scrollTop) nav.scrollTop = b.offsetTop - 8;
    else if (b.offsetTop + b.offsetHeight > nav.scrollTop + nav.clientHeight) {
      nav.scrollTop = b.offsetTop + b.offsetHeight - nav.clientHeight + 8;
    }
  };

  for (const g of groups) {
    const b = (g.b = el('button', 'wn-toc-i' + (g.kind ? ' wn-toc-sub' : '')));
    b.type = 'button';
    b.append(el('span', 'wn-toc-t', g.name));
    const n = g.h.querySelector('.wn-n');
    if (n) b.append(el('span', 'wn-n', n.textContent));
    b.addEventListener('click', () => {
      aim = g;
      mark(g);
      const reduce = document.documentElement.getAttribute('data-motion') === 'reduce' || window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      body.scrollTo({
        top: body.scrollTop + g.h.getBoundingClientRect().top - body.getBoundingClientRect().top - 8,
        behavior: reduce ? 'auto' : 'smooth',
      });
    });
    nav.append(b);
  }

  const pin = el('div', 'wn-pin');
  const pinIn = el('div');
  pin.setAttribute('aria-hidden', 'true');
  pin.append(pinIn);
  body.prepend(pin);
  body.before(nav);

  const read = () => {
    raf = 0;
    if (!body.isConnected) return;
    const r = body.getBoundingClientRect();
    const line = r.top + 32;
    const end = body.scrollTop > 0 && body.scrollTop + body.clientHeight >= body.scrollHeight - 2;
    let cur = groups[0];
    for (const g of groups) {
      const y = g.h.getBoundingClientRect().top;
      if (y <= line || (end && y < r.bottom)) cur = g;
      else if (!end) break;
    }
    const k = (cur.kind || cur).h.getBoundingClientRect();
    const on = k.bottom <= r.top + 1;
    if (on && !pin.classList.contains('on')) {
      const cs = getComputedStyle(body);
      Object.assign(pinIn.style, {
        top: '-' + cs.paddingTop,
        left: '-' + cs.paddingLeft,
        right: '-' + cs.paddingRight,
        paddingLeft: cs.paddingLeft,
        paddingRight: cs.paddingRight,
      });
    }
    pin.classList.toggle('on', on);
    mark(aim || cur);
  };

  body.addEventListener('scroll', () => {
    raf ||= requestAnimationFrame(read);
  }, { passive: true });
  for (const ev of ['wheel', 'touchstart', 'pointerdown', 'keydown']) {
    body.addEventListener(ev, () => {
      aim = null;
    }, { passive: true });
  }
  read();
}

export function openWhatsNewModal({ releases = [], auto = false, failed = false, current = '', url = '', last = '', total = 0, isWeb = false, onRangeChange = null, onRetry = null, onTodayChange = null }) {
  const ver = releases[0]?.version || current || '';
  const rangeLabel = (v) => (v ? t('本版本及前 {n} 个', { n: v }) : t('自上次更新以来'));

  openModal(`<div class="editor framed whatsnew" id="wnEditor">
    <div class="ehead">
      <div>
        <h2>${esc(t('v{v} 更新内容', { v: ver.replace(/^v/i, '') }))}</h2>
      </div>
      <div class="wn-head-right" style="display:flex;align-items:center;gap:6px">
        ${!auto ? `<button type="button" class="pick-btn wn-range" id="wnRangeBtn" aria-haspopup="menu" aria-expanded="false"><span>${esc(rangeLabel(last))}</span>${ICONS.chevDown}</button>` : ''}
        <button type="button" class="icon" id="wnCloseBtn" title="${esc(t('关闭'))}">${ICONS.close}</button>
      </div>
    </div>
    <div class="ebody" id="wnBody"></div>
    <div class="ebar" id="wnBar">
      <div class="ebar-left" id="wnBarLeft"></div>
      <div class="ebar-right">
        <button type="button" class="text primary" id="wnOkBtn">${esc(t('关闭'))}</button>
      </div>
    </div>
  </div>`, {
    onMount: (dialog) => {
      const body = dialog.querySelector('#wnBody');
      if (releases.length > 1) {
        const sec = el('section', 'wn-rel');
        const wait = releases.filter((r) => r.pending);
        if (wait.length) {
          const h = el('div', 'wn-ver');
          h.append(
            el('b', '', 'v' + wait.at(-1).version + (wait.length > 1 ? ' – v' + wait[0].version : '')),
            el('span', 'badge', t('尚未安装'))
          );
          sec.append(h);
        }
        sec.append(mergedNotes(releases, total, isWeb));
        body.append(sec);
      } else {
        for (const r of releases) {
          const sec = el('section', 'wn-rel');
          const h = el('div', 'wn-ver');
          h.append(el('b', '', 'v' + String(r.version || '').replace(/^v/i, '')));
          if (r.pending) h.append(el('span', 'badge', t('尚未安装')));
          sec.append(h, noteBlocks(r.notes, isWeb));
          body.append(sec);
        }
      }

      if (failed || !releases.length) {
        const sec = el('section', 'wn-rel wn-none' + (failed ? ' wn-failed' : ''));
        if (current) {
          const h = el('div', 'wn-ver');
          h.append(el('b', '', 'v' + String(current).replace(/^v/i, '')));
          sec.append(h);
        }
        sec.append(el('p', 'wn-msg', failed ? t('未能加载更新说明') : t('暂无更新说明。')));
        const acts = el('div', 'wn-acts');
        if (failed && onRetry) {
          const again = el('button', 'text sm', t('重试'));
          again.addEventListener('click', () => {
            again.disabled = true;
            onRetry();
          });
          acts.append(again);
        }
        if (url) acts.append(noteLink(t('打开发布页'), url, isWeb));
        sec.append(acts);
        body.prepend(sec);
      }

      if (auto && onTodayChange) {
        const lbl = document.createElement('label');
        lbl.className = 'wn-quiet';
        const cb = document.createElement('input');
        cb.type = 'checkbox';
        cb.addEventListener('change', () => onTodayChange(cb.checked));
        lbl.append(cb, el('span', '', t('今天不再显示')));
        dialog.querySelector('#wnBarLeft')?.append(lbl);
      }

      const rangeBtn = dialog.querySelector('#wnRangeBtn');
      rangeBtn?.addEventListener('click', (e) => {
        e.stopPropagation();
        const items = ['', '10', '20', '50', '100'].map((v) => ({ value: v, label: rangeLabel(v) }));
        openMenu(rangeBtn, items, last, (v) => {
          if (v !== last && onRangeChange) onRangeChange(v);
        });
      });

      dialog.querySelector('#wnCloseBtn')?.addEventListener('click', closeModal);
      dialog.querySelector('#wnOkBtn')?.addEventListener('click', closeModal);

      attachOutline(dialog);
      dialog.querySelector('#wnOkBtn')?.focus();
    },
  });
}

export function openUpdateConfirmModal(u, notesData, { isWeb = false, onConfirm, onOpenBasic }) {
  const releases = notesData?.releases?.length
    ? notesData.releases
    : u.notes
      ? [{ version: String(u.latest || '').replace(/^v/i, ''), notes: u.notes }]
      : [];
  const latestVer = String(notesData?.latest || u.latest || '').replace(/^v/i, '');
  const curVer = String(u.current || '').replace(/^v/i, '');
  const isReady = u.state === 'ready';
  const primaryLabel = isReady
    ? (u.can_replace ? t('重启以更新') : t('打开安装包'))
    : t('下载更新');

  openModal(`<div class="editor framed whatsnew update-ask">
    <div class="ehead">
      <div>
        <h2>${esc(t('更新到 v{v}', { v: latestVer }))}</h2>
        ${curVer ? `<p>${esc(t('自 v{v} 以来的更新内容', { v: curVer }))}</p>` : ''}
      </div>
      <button type="button" class="icon" id="wnAskClose" title="${esc(t('关闭'))}">${ICONS.close}</button>
    </div>
    <div class="ebody" id="wnAskBody"></div>
    <div class="ebar">
      <div class="ebar-left"></div>
      <div class="ebar-right">
        <button type="button" class="text" id="wnAskLater">${esc(t('稍后'))}</button>
        <button type="button" class="text primary" id="wnAskGo">${esc(primaryLabel)}</button>
      </div>
    </div>
  </div>`, {
    onMount: (dialog) => {
      const body = dialog.querySelector('#wnAskBody');
      if (releases.length > 1) {
        const sec = el('section', 'wn-rel');
        sec.append(mergedNotes(releases, notesData?.total || releases.length, isWeb));
        body.append(sec);
      } else if (releases.length === 1) {
        const r = releases[0];
        const sec = el('section', 'wn-rel');
        const h = el('div', 'wn-ver');
        h.append(el('b', '', 'v' + String(r.version || '').replace(/^v/i, '')));
        sec.append(h, noteBlocks(r.notes, isWeb));
        body.append(sec);
      } else {
        if (onOpenBasic) {
          closeModal();
          onOpenBasic();
          return;
        }
        const sec = el('section', 'wn-rel wn-none');
        sec.append(el('p', 'wn-msg', t('暂无更新说明。')));
        if (u.url) sec.append(noteLink(t('打开发布页'), u.url, isWeb));
        body.append(sec);
      }

      dialog.querySelector('#wnAskClose')?.addEventListener('click', closeModal);
      dialog.querySelector('#wnAskLater')?.addEventListener('click', closeModal);
      dialog.querySelector('#wnAskGo')?.addEventListener('click', () => {
        closeModal();
        if (onConfirm) onConfirm();
      });

      attachOutline(dialog);
      dialog.querySelector('#wnAskGo')?.focus();
    },
  });
}
