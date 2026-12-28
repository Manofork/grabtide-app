'use strict';
const token = new URLSearchParams(location.hash.slice(1)).get('t') || sessionStorage.getItem('t');
if (token) sessionStorage.setItem('t', token);
history.replaceState(null, '', location.pathname + location.search);

async function api(method, body = {}) {
  const r = await fetch('/api/' + method, { method: 'POST', headers: { 'X-Token': token }, body: JSON.stringify(body) });
  if (!r.ok) throw new Error('The app did not answer (' + r.status + ').');
  const d = await r.json();
  if (!d.ok) throw new Error(sentence(d.error));
  return d.data;
}
const sentence = s => { s = String(s || 'Something went wrong'); s = s[0].toUpperCase() + s.slice(1); return /[.!?]$/.test(s) ? s : s + '.'; };

/** el('div.cls', {attrs}, ...children). Text is always set as text, never as HTML. */
function el(spec, props = {}, ...kids) {
  const [tag, ...cls] = spec.split('.');
  const n = document.createElement(tag || 'div');
  if (cls.length) n.className = cls.join(' ');
  for (const [k, v] of Object.entries(props || {})) {
    if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (k in n && k !== 'list') n[k] = v;
    else if (v !== false && v != null) n.setAttribute(k, v);
  }
  n.append(...kids.flat().filter(k => k != null && k !== false));
  return n;
}

const paths = {
  add: 'M12 5v14M5 12h14', play: 'M7 5l12 7-12 7z', pause: 'M8 5v14M16 5v14', stop: 'M6 6h12v12H6z',
  del: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13', clock: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7v5l3 2',
  gear: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 7a2 2 0 1 0 0 .01M9 17a2 2 0 1 0 0 .01', speed: 'M4 18a9 9 0 1 1 16 0M12 14l4-5',
  plug: 'M9 3v5M15 3v5M6 8h12v3a6 6 0 0 1-12 0zM12 17v4', all: 'M4 6h16M4 12h16M4 18h16', done: 'M5 12l5 5L20 7',
  wait: 'M12 4v10M7 10l5 5 5-5M5 20h14', fail: 'M12 8v5M12 16.5v.01M12 3l9.5 17h-19z',
  General: 'M6 3h8l4 4v14H6zM14 3v4h4', Compressed: 'M4 8h16v12H4zM4 8l2-4h12l2 4M12 8v6M10 14h4',
  Documents: 'M6 3h8l4 4v14H6zM14 3v4h4M9 12h6M9 16h6', Music: 'M9 18V5l10-2v13M9 18a3 3 0 1 1-.01-1M19 16a3 3 0 1 1-.01-1',
  Programs: 'M4 5h16v14H4zM4 9h16M8 13l2 2-2 2M13 17h3', Video: 'M4 6h16v12H4zM10 9l5 3-5 3z', queue: 'M4 6h10M4 12h10M4 18h6M17 11l4 3-4 3z',
};
function icon(name) {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('class', 'i'); s.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(s.namespaceURI, 'path');
  p.setAttribute('d', paths[name] || paths.General); s.append(p);
  return s;
}

function size(n) {
  if (n == null || n < 0) return 'Unknown';
  const u = ['bytes', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < 4) { n /= 1024; i++; }
  return (i === 0 ? n : n.toFixed(n < 10 ? 2 : n < 100 ? 1 : 0)) + ' ' + u[i];
}
const rate = n => n > 0 ? size(Math.round(n)) + '/s' : '';
function span(s) {
  if (s == null || s < 0) return '';
  const h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60);
  if (h > 99) return 'More than 4 days';
  return h ? `${h} h ${m} min` : m ? `${m} min ${s % 60} s` : `${s} s`;
}
const when = t => !t || t.startsWith('0001') ? '' : new Date(t).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
function percent(v) {
  if (v.status === 'complete') return 100;
  if (v.size > 0) return Math.min(100, v.done / v.size * 100);
  if (v.hlsTotal > 0) return v.hlsDone / v.hlsTotal * 100;
  return null;
}

function setTheme(t) {
  const dark = t === 'dark' || (t !== 'light' && matchMedia('(prefers-color-scheme: dark)').matches);
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
}
setTheme('system');

function closeWindow() { window.nativeClose ? nativeClose() : window.close(); }

let fieldId = 0;
/** A labelled form row. Hints go under the control. */
function field(label, control, hint) {
  const target = control.matches('input,select,textarea') ? control : control.querySelector('input,select,textarea');
  if (target && !target.id) target.id = 'f' + ++fieldId;
  return el('div.field' + (control.matches('textarea') ? '.top' : ''), {}, el('label', { htmlFor: target ? target.id : '' }, label), control, hint && el('div.dim', {}, hint));
}
const check = (label, checked) => { const i = el('input', { type: 'checkbox', checked }); const l = el('label.check', {}, i, label); l.input = i; return l; };
const select = (opts, value) => { const s = el('select', {}, opts.map(o => el('option', { value: o[0] }, o[1]))); s.value = value; return s; };
function folderRow(value) {
  const input = el('input', { value, spellcheck: false });
  const row = el('div.row', {}, input, el('button', { type: 'button', onclick: async () => {
    try { const p = await api('pickFolder', { start: input.value }); if (p) { input.value = p; input.dispatchEvent(new Event('change')); } } catch (e) { alertBox(e.message); }
  } }, 'Browse'));
  row.input = input;
  return row;
}

function modal(title, body, buttons, tabs) {
  const err = el('div.error', { role: 'alert', hidden: true });
  const d = el('dialog', { 'aria-label': title });
  const run = async f => {
    err.hidden = true;
    try { if (await f() !== false) d.close(); } catch (e) { err.textContent = e.message; err.hidden = false; }
  };
  const box = el('div.body', {}, body, err);
  d.append(el('div.head', {}, title), ...(tabs ? [tabs] : []), box, el('div.foot', {}, buttons.map(b =>
    el('button' + (b.primary ? '.primary' : '') + (b.danger ? '.danger' : '') + (b.left ? '.left' : ''), { type: 'button', onclick: () => b.run ? run(b.run) : d.close() }, b.text))));
  d.addEventListener('close', () => d.remove());
  d.addEventListener('keydown', e => {
    const p = buttons.find(b => b.primary);
    if (e.key === 'Enter' && p?.run && e.target.matches('input')) { e.preventDefault(); run(p.run); }
  });
  document.body.append(d);
  d.showModal();
  (box.querySelector('input:not([type=checkbox]),textarea') || d.querySelector('.primary'))?.focus();
  return d;
}
const alertBox = msg => modal('That did not work', el('p', {}, msg), [{ text: 'Close', primary: true }]);

const connChoices = [[0, 'Use the general setting'], ...[1, 2, 4, 8, 16, 24, 32].map(n => [n, String(n)])];
