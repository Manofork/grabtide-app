'use strict';
const $ = s => document.querySelector(s);
let state = { items: [], queues: [] }, meta = {}, filter = 'all', sort = ['added', -1], picked = new Set(), anchor = null;
const rows = new Map();

const statusText = v => ({
  paused: 'Paused', queued: 'Waiting in queue', complete: 'Complete', error: 'Failed',
  downloading: percent(v) == null ? 'Downloading' : Math.floor(percent(v)) + '%',
}[v.status] || v.status);

const columns = [
  ['fileName', 'File name', '30%'], ['size', 'Size', '10%'], ['status', 'Status', '19%'],
  ['eta', 'Time left', '11%'], ['speed', 'Speed', '11%'], ['added', 'Added', '19%'],
];

/* toolbar */
const tools = {};
function tool(key, ic, label, run, cls = '') {
  tools[key] = el('button' + cls, { type: 'button', title: label, onclick: () => attempt(run) }, icon(ic), el('span', {}, label));
  return tools[key];
}
async function attempt(f) { try { await f(); await refresh(); } catch (e) { alertBox(e.message); } }
const ids = () => [...picked];
const chosen = () => state.items.filter(v => picked.has(v.id));
const mainQueue = () => filter.startsWith('queue:') ? filter.slice(6) : state.queues[0].id;

$('#bar').append(
  tool('add', 'add', 'Add download', () => addDialog(), '.primary'),
  tool('resume', 'play', 'Resume', () => api('start', { ids: ids() })),
  tool('pause', 'pause', 'Pause', () => api('stop', { ids: ids() })),
  tool('del', 'del', 'Delete', () => deleteDialog(chosen())), el('i'),
  tool('qstart', 'queue', 'Start queue', toggleQueue),
  tool('sched', 'clock', 'Scheduler', () => schedulerDialog(state.queues, mainQueue())), el('i'),
  tool('limit', 'speed', 'Speed limit', () => api('limit', { on: !state.limitOn })),
  tool('opts', 'gear', 'Options', () => optionsDialog()),
  el('input', { type: 'search', id: 'find', placeholder: 'Search', 'aria-label': 'Search downloads', oninput: () => render() }));

function toggleQueue() {
  const q = state.queues.find(x => x.id === mainQueue());
  return api('runQueue', { id: q.id, on: !q.running });
}

$('#list thead tr').append(...columns.map(([k, t, w]) => {
  const th = el('th', { style: 'width:' + w }, el('button', { type: 'button', onclick: () => { sort = [k, sort[0] === k ? -sort[1] : 1]; render(); } }, t));
  th.dataset.k = k;
  return th;
}));

/* filters */
const matches = {
  all: () => true, unfinished: v => v.status !== 'complete', finished: v => v.status === 'complete', failed: v => v.status === 'error',
};
function test(v, f) {
  if (f.startsWith('cat:')) return v.category === f.slice(4);
  if (f.startsWith('queue:')) return v.queue === f.slice(6) && v.status !== 'complete';
  return matches[f](v);
}
let sideKey = '', categories = [];
function side() {
  const list = [['h', 'Downloads'], ['all', 'All downloads', 'all'], ['unfinished', 'Unfinished', 'wait'], ['finished', 'Finished', 'done'], ['failed', 'Failed', 'fail'],
    ['h', 'Categories'], ...categories.map(c => ['cat:' + c, c, c]), ['h', 'Queues'], ...state.queues.map(q => ['queue:' + q.id, q.name + (q.running ? ' (running)' : ''), 'queue'])];
  const key = JSON.stringify([list, filter]);
  if (key !== sideKey) {
    sideKey = key;
    $('#side').replaceChildren(...list.map(([f, t, i]) => {
      if (f === 'h') return el('h2', {}, t);
      const b = el('button', { type: 'button', 'aria-current': String(f === filter), onclick: () => { filter = f; picked.clear(); render(); } }, icon(i), el('span.clip', {}, t), el('span.dim.num'));
      b.dataset.f = f;
      return b;
    }));
  }
  for (const b of $('#side').querySelectorAll('button')) {
    const n = state.items.filter(v => test(v, b.dataset.f)).length;
    const t = n ? String(n) : '';
    if (b.lastChild.textContent !== t) b.lastChild.textContent = t;
  }
}

/* list */
function makeRow(v) {
  const c = columns.map(() => el('td'));
  const name = el('span.clip'), bar = el('b'), meter = el('div.meter', {}, bar), st = el('span.clip');
  const holder = el('div.name', {}, icon(v.category), name);
  c[0].append(holder);
  c[2].append(el('div.status', {}, meter, st));
  const tr = el('tr', { onmousedown: e => pick(e, v.id), ondblclick: () => attempt(() => openItem(v.id)), oncontextmenu: e => { e.preventDefault(); itemMenu(e); } }, c);
  tr.parts = { c, name, bar, meter, st, holder, cat: v.category };
  return tr;
}
const put = (n, t) => { if (n.textContent !== t) n.textContent = t; };
function fill(tr, v) {
  const p = tr.parts, pc = percent(v);
  if (p.cat !== v.category) { p.cat = v.category; p.holder.replaceChild(icon(v.category), p.holder.firstChild); }
  put(p.name, v.fileName); tr.title = v.error ? v.fileName + '\n' + v.error : v.fileName;
  put(p.c[1], v.size < 0 && v.done ? size(v.done) + ' so far' : size(v.size));
  p.meter.hidden = v.status === 'complete' || (v.status !== 'downloading' && !v.done);
  p.meter.classList.toggle('busy', v.status === 'downloading' && pc == null);
  p.bar.style.width = pc == null ? '' : pc + '%';
  put(p.st, v.status === 'error' ? 'Failed: ' + v.error : statusText(v));
  p.st.classList.toggle('bad', v.status === 'error');
  put(p.c[3], v.status === 'downloading' ? span(v.eta) : '');
  put(p.c[4], v.status === 'downloading' ? rate(v.speed) : '');
  put(p.c[5], when(v.added));
  tr.classList.toggle('sel', picked.has(v.id));
  tr.setAttribute('aria-selected', picked.has(v.id));
}
let shown = [];
function render() {
  const q = $('#find').value.trim().toLowerCase();
  shown = state.items.filter(v => test(v, filter) && (!q || (v.fileName + ' ' + v.url + ' ' + v.description).toLowerCase().includes(q)));
  const [k, dir] = sort;
  shown.sort((a, b) => {
    if (filter.startsWith('queue:') && k === 'added' && dir === -1) return a.order - b.order;
    const x = a[k], y = b[k];
    return (typeof x === 'string' ? x.localeCompare(y, undefined, { numeric: true }) : x - y) * dir;
  });
  const alive = new Set(state.items.map(v => v.id));
  for (const id of picked) if (!alive.has(id)) picked.delete(id);
  for (const [id, tr] of rows) if (!alive.has(id)) { tr.remove(); rows.delete(id); }
  const body = $('#list tbody');
  const want = shown.map(v => { let tr = rows.get(v.id); if (!tr) rows.set(v.id, tr = makeRow(v)); fill(tr, v); return tr; });
  if (want.length !== body.children.length || want.some((tr, i) => body.children[i] !== tr)) body.replaceChildren(...want);
  for (const th of document.querySelectorAll('#list th')) {
    const on = th.dataset.k === k;
    th.setAttribute('aria-sort', on ? (dir > 0 ? 'ascending' : 'descending') : 'none');
    put(th.firstChild, columns.find(c => c[0] === th.dataset.k)[1] + (on ? (dir > 0 ? ' ↑' : ' ↓') : ''));
  }
  const none = !shown.length, blank = !state.items.length;
  if ($('#empty').hidden === none) $('#empty').hidden = !none;
  if (none && $('#empty').dataset.k !== String(blank)) {
    $('#empty').dataset.k = String(blank);
    $('#empty').replaceChildren(...(blank
      ? [el('h2', {}, 'No downloads yet'), el('p.dim', {}, 'Click a download in your browser, or paste an address here with Ctrl+V.'), el('button.primary', { type: 'button', onclick: () => addDialog() }, 'Add download')]
      : [el('p.dim', {}, 'Nothing here matches.')]));
  }
  side();
  const sel = chosen();
  tools.resume.disabled = !sel.some(v => ['paused', 'error', 'queued'].includes(v.status));
  tools.pause.disabled = !sel.some(v => ['downloading', 'queued'].includes(v.status));
  tools.del.disabled = !sel.length;
  const mq = state.queues.find(x => x.id === mainQueue());
  if (mq) put(tools.qstart.lastChild, mq.running ? 'Stop queue' : 'Start queue');
  tools.limit.setAttribute('aria-pressed', !!state.limitOn);
  tools.limit.title = `Speed limit: ${state.limitOn ? size(state.limitKB * 1024) + '/s' : 'off'}`;
  const act = state.items.filter(v => v.status === 'downloading');
  const f = $('#foot').children;
  put(f[0], act.length ? `${act.length} downloading` : 'Nothing is downloading');
  put(f[1], rate(act.reduce((n, v) => n + v.speed, 0)));
  put(f[2], state.linked ? 'Browser extension connected' : 'Browser extension not connected');
}

function pick(e, id) {
  if (e.button === 2 && picked.has(id)) return;
  if (e.shiftKey && anchor) {
    const a = shown.findIndex(v => v.id === anchor), b = shown.findIndex(v => v.id === id);
    picked = new Set(shown.slice(Math.min(a, b), Math.max(a, b) + 1).map(v => v.id));
  } else if (e.ctrlKey) { picked.has(id) ? picked.delete(id) : picked.add(id); anchor = id; }
  else { picked = new Set([id]); anchor = id; }
  render();
}

const openItem = id => {
  const v = state.items.find(x => x.id === id);
  return v.status === 'complete' ? api('open', { id }) : api('window', { view: 'progress', id });
};

function closeMenu() { document.querySelector('.menu')?.remove(); }
function itemMenu(e) {
  closeMenu();
  const sel = chosen(), one = sel.length === 1 ? sel[0] : null, done = one?.status === 'complete';
  const list = [
    done && ['Open', () => openItem(one.id)],
    one && !done && ['Show progress', () => api('window', { view: 'progress', id: one.id })],
    one && ['Show in folder', () => api('reveal', { id: one.id })], '-',
    ['Resume', () => api('start', { ids: ids() }), tools.resume.disabled],
    ['Pause', () => api('stop', { ids: ids() }), tools.pause.disabled],
    ['Download again', () => restartDialog(sel)], '-',
    ...state.queues.map(q => ['Add to ' + q.name, () => Promise.all(sel.filter(v => v.status !== 'complete').map(v => api('update', { id: v.id, queue: q.id }))), sel.every(v => v.status === 'complete')]),
    sel.some(v => v.queue) && ['Remove from queue', () => Promise.all(sel.map(v => api('update', { id: v.id, queue: '' })))],
    one?.queue && !done && ['Move up in queue', () => api('move', { id: one.id, delta: -1 })],
    one?.queue && !done && ['Move down in queue', () => api('move', { id: one.id, delta: 1 })], '-',
    one && !done && ['Refresh download address', () => refreshDialog(one)],
    one && ['Properties', () => propsDialog(one)],
    ['Copy address', () => navigator.clipboard.writeText(sel.map(v => v.url).join('\n'))], '-',
    ['Delete', () => deleteDialog(sel)],
  ].filter(Boolean);
  const m = el('div.menu', { role: 'menu' }, list.map(x => x === '-' ? el('hr') : el('button', { role: 'menuitem', disabled: !!x[2], onclick: () => { closeMenu(); attempt(x[1]); } }, x[0])));
  document.body.append(m);
  const r = m.getBoundingClientRect();
  m.style.left = Math.min(e.clientX, innerWidth - r.width - 6) + 'px';
  m.style.top = Math.max(6, Math.min(e.clientY, innerHeight - r.height - 6)) + 'px';
}
addEventListener('mousedown', e => { if (!e.target.closest('.menu')) closeMenu(); });
$('#listbox').addEventListener('mousedown', e => { if (!e.target.closest('tr,button')) { picked.clear(); render(); } });

addEventListener('keydown', e => {
  if (document.querySelector('dialog') || e.target.matches('input,textarea')) return;
  if (e.key === 'Escape') closeMenu();
  else if (e.key === 'Delete' && picked.size) deleteDialog(chosen());
  else if (e.key === 'Enter' && picked.size === 1 && !e.target.matches('button')) attempt(() => openItem(ids()[0]));
  else if (e.ctrlKey && e.key === 'a') { e.preventDefault(); picked = new Set(shown.map(v => v.id)); render(); }
  else if (e.ctrlKey && e.key === 'f') { e.preventDefault(); $('#find').focus(); }
  else if (e.ctrlKey && e.key === 'n') { e.preventDefault(); addDialog(); }
  else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && shown.length) {
    e.preventDefault();
    const i = shown.findIndex(v => v.id === anchor) + (e.key === 'ArrowDown' ? 1 : -1);
    const v = shown[Math.max(0, Math.min(shown.length - 1, i))];
    picked = new Set([v.id]); anchor = v.id; render(); rows.get(v.id).scrollIntoView({ block: 'nearest' });
  }
});
const urlsIn = t => (t.match(/(?:https?|ftp):\/\/[^\s"'<>]+/gi) || []);
addEventListener('paste', e => { if (document.querySelector('dialog') || e.target.matches('input,textarea')) return; const u = urlsIn(e.clipboardData.getData('text')); if (u.length) addDialog(u); });
addEventListener('dragover', e => e.preventDefault());
addEventListener('drop', e => { e.preventDefault(); const u = urlsIn(e.dataTransfer.getData('text/uri-list') || e.dataTransfer.getData('text')); if (u.length) addDialog(u); });

/* dialogs of the main window */
async function addDialog(urls = []) {
  const set = await api('settings');
  const box = el('textarea', { placeholder: 'https://example.com/file.zip', value: urls.join('\n'), spellcheck: false });
  const user = el('input', { autocomplete: 'off' }), pass = el('input', { type: 'password', autocomplete: 'off' });
  const cat = select([['', 'Choose by file type'], ...set.categories.map(c => [c.name, c.name])], '');
  const list = async () => {
    let out = [];
    for (const l of box.value.split(/\s+/).filter(Boolean)) out = out.concat(/\[\w+-\w+\]/.test(l) ? await api('batch', { pattern: l }) : [l]);
    if (!out.length) throw new Error('Enter at least one address.');
    return out;
  };
  const send = mode => async () => {
    const all = await list(), extra = { username: user.value, password: pass.value, category: cat.value };
    if (all.length === 1) return void await api('add', { url: all[0], ...extra, mode: mode === 'start' ? 'ask' : mode });
    const q = state.queues[0].id;
    for (const url of all) await api('add', { url, ...extra, mode: 'queue' });
    if (mode === 'start') await api('runQueue', { id: q, on: true });
  };
  modal('Add download', [field('Address', box, 'One address per line. For a numbered series, use a range such as photo[001-120].jpg.'),
    field('Category', cat), el('details', {}, el('summary', {}, 'The site needs a sign in'), el('div', { style: 'display:grid;gap:8px;margin-top:10px' }, field('User name', user), field('Password', pass)))],
  [{ text: 'Add to queue', left: true, run: send('queue') }, { text: 'Cancel' }, { text: 'Download', primary: true, run: send('start') }]);
}

function deleteDialog(sel) {
  if (!sel.length) return;
  const done = sel.some(v => v.status === 'complete');
  const files = check('Also delete the finished files from the disk', false);
  modal(sel.length === 1 ? 'Delete this download?' : `Delete ${sel.length} downloads?`,
    [el('p', { style: 'overflow-wrap:anywhere' }, sel.length === 1 ? sel[0].fileName : 'They will be removed from the list.'), sel.some(v => v.status !== 'complete') && el('p.dim', {}, 'Unfinished data is always removed.'), done && files],
    [{ text: 'Cancel' }, { text: 'Delete', primary: true, run: () => api('delete', { ids: sel.map(v => v.id), files: files.input.checked }) }]);
}

function restartDialog(sel) {
  modal('Download again from the beginning?', el('p', {}, 'Partial data is thrown away. Finished files stay on the disk and the new copy gets a number in its name.'),
    [{ text: 'Cancel' }, { text: 'Download again', primary: true, run: () => api('restart', { ids: sel.map(v => v.id) }) }]);
}

function refreshDialog(v) {
  const url = el('input', { value: v.url, spellcheck: false });
  modal('Refresh download address', [el('p', {}, 'When a link has expired, get a new one from the site and paste it here. The download continues where it stopped if the file is the same size.'), field('New address', url)],
    [v.pageUrl && { text: 'Copy page address', left: true, run: async () => { await navigator.clipboard.writeText(v.pageUrl); return false; } }, { text: 'Cancel' }, { text: 'Save and resume', primary: true, run: async () => {
      await api('stop', { ids: [v.id] }); await api('update', { id: v.id, url: url.value }); await api('start', { ids: [v.id] });
    } }].filter(Boolean));
}

function propsDialog(v) {
  const name = el('input', { value: v.fileName }), dir = folderRow(v.dir), desc = el('input', { value: v.description });
  const conns = select(connChoices, v.maxConns), lim = el('input.short', { type: 'number', min: 0, value: Math.round(v.speedLimit / 1024) });
  const info = (l, t) => t && el('div.field', {}, el('span', {}, l), el('span.selectable', { style: 'overflow-wrap:anywhere' }, t));
  modal('Properties', [field('File name', name), field('Folder', dir), field('Description', desc),
    v.status !== 'complete' && field('Connections', conns, 'Takes effect the next time the download starts.'),
    v.status !== 'complete' && field('Speed limit', el('div.row', {}, lim, 'KB per second, 0 for none')),
    info('Address', v.url), info('Page', v.pageUrl), info('Size', size(v.size)), info('Can be resumed', { yes: 'Yes', no: 'No, the server does not support it' }[v.resumable]), info('Added', when(v.added)), info('Finished', when(v.finished))],
  [{ text: 'Cancel' }, { text: 'Save', primary: true, run: () => {
    const p = { id: v.id, description: desc.value };
    if (name.value !== v.fileName) p.fileName = name.value;
    if (dir.input.value !== v.dir) p.dir = dir.input.value;
    if (v.status !== 'complete') { p.maxConns = +conns.value; p.speedLimit = lim.value * 1024; }
    return api('update', p);
  } }]);
}

/* updates */
let dead = 0;
async function refresh() { state = await api('state'); setTheme(state.theme); render(); }
let bannerOff = localStorage.bannerOff === '1';
function banner() {
  const b = $('#banner');
  b.hidden = bannerOff || state.linked;
  if (!b.hidden && !b.dataset.ok) {
    b.dataset.ok = 1;
    b.firstChild.textContent = 'Add the browser extension so downloads you click in Chrome or Edge come here.';
    b.append(el('button.primary', { type: 'button', onclick: () => browserDialog(meta) }, 'Set up browser'),
      el('button', { type: 'button', onclick: () => { bannerOff = true; localStorage.bannerOff = '1'; banner(); } }, 'Not now'));
  }
}
async function loop() {
  try { if (!document.hidden) { await refresh(); banner(); } dead = 0; } catch { if (++dead > 6) closeWindow(); }
  setTimeout(loop, 500);
}
(async () => {
  meta = await api('meta');
  document.title = meta.name;
  categories = (await api('settings')).categories.map(c => c.name);
  loop();
})();
