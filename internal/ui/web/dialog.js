'use strict';
const q = new URLSearchParams(location.search), id = q.get('id'), view = q.get('view'), win = document.getElementById('win');
const err = el('div.error', { role: 'alert', hidden: true });
const fail = e => { err.textContent = e.message; err.hidden = false; };
const act = f => async () => { err.hidden = true; try { await f(); } catch (e) { fail(e); } };
const btn = (text, f, cls = '') => el('button' + cls, { type: 'button', onclick: act(f) }, text);
const title = t => window.nativeTitle?.(t);
const fileHead = v => { const h = el('h1', {}, v.fileName), s = el('div.dim.clip', { title: v.url }, v.url); const n = el('div.file', {}, icon(v.category), el('div', { style: 'min-width:0' }, h, s)); n.h = h; return n; };
/** Polls until the item or the app is gone. */
function poll(f) { let bad = 0; const go = async () => { try { f(await api('item', { id })); bad = 0; } catch { if (++bad > 4) return closeWindow(); } setTimeout(go, 400); }; go(); }

const views = {
  async capture() {
    let v = await api('item', { id });
    const set = await api('settings');
    const queues = (await api('state')).queues;
    const name = el('input', { value: v.fileName, spellcheck: false }), dir = folderRow(v.dir), desc = el('input', { value: v.description });
    const cat = select(set.categories.map(c => [c.name, c.name]), v.category), sizeText = el('span.num', {}, v.size > 0 ? size(v.size) : 'Checking...');
    const quality = el('select'), qrow = field('Quality', quality), que = select(queues.map(x => [x.id, x.name]), v.queue || queues[0].id);
    qrow.hidden = true;
    let touched = false, dirTouched = false, variants = [];
    name.addEventListener('input', () => { touched = true; });
    dir.input.addEventListener('input', () => { dirTouched = true; });
    dir.input.addEventListener('change', () => { dirTouched = true; });
    cat.addEventListener('change', () => { dir.input.value = set.categories.find(c => c.name === cat.value).dir; dirTouched = true; });
    const main = btn('Start download', () => save('start'), '.primary');
    const save = async mode => {
      const p = { id, description: desc.value };
      if (touched) p.fileName = name.value;
      if (dirTouched) { p.category = cat.value; p.dir = dir.input.value; }
      if (mode === 'queue') p.queue = que.value;
      const pick = variants[quality.value];
      if (pick) { p.url = pick.url; p.audioUrl = pick.audio; }
      await api('update', p);
      await api('confirm', { id, mode });
      closeWindow();
    };
    const head = fileHead(v), crow = field('Category', cat), form = [field('Save as', name), crow, field('Folder', dir), qrow, field('Description', desc), el('div.field', {}, el('span', {}, 'Size'), sizeText)];
    const later = btn('Add to queue', () => save('queue')), pickQueue = queues.length > 1 ? [que] : [];
    win.append(el('div.body', {}, head, ...form, err),
      el('div.foot', {}, btn('Cancel', async () => { await api('discard', { id }); closeWindow(); }, '.left'), later, ...pickQueue, main));
    que.style.width = 'auto';
    main.focus();
    addEventListener('keydown', e => { if (e.key === 'Escape') closeWindow(); if (e.key === 'Enter' && e.target.matches('input')) act(() => save('start'))(); });
    try {
      if (v.kind === 'hls') {
        sizeText.textContent = 'Known when the download is complete';
        variants = await api('variants', { id }) || [];
        quality.append(...variants.map((x, i) => el('option', { value: i }, x.label)));
        qrow.hidden = !variants.length;
      } else {
        v = await api('probe', { id });
        sizeText.textContent = size(v.size) + (v.resumable === 'no' ? ' (this server does not support resuming)' : '');
        if (!touched) name.value = v.fileName;
        if (!dirTouched) { cat.value = v.category; dir.input.value = v.dir; }
      }
    } catch (e) { sizeText.textContent = v.size > 0 ? size(v.size) : 'Unknown'; fail(e); }
  },

  async progress() {
    const v = await api('item', { id });
    const head = fileHead(v), pc = el('div.big.num'), segs = el('div.segs'), fact = l => { const b = el('b.num'); return [el('div', {}, el('span', {}, l), b), b]; };
    const [f1, done] = fact('Downloaded'), [f2, speed] = fact('Speed'), [f3, eta] = fact('Time left'), [f4, res] = fact('Can be resumed');
    const tbody = el('tbody'), details = el('div.conns', {}, el('table', {}, el('thead', {}, el('tr', {}, ['Connection', 'Received', 'State'].map(t => el('th', {}, t)))), tbody));
    const lim = check('Limit speed to', v.speedLimit > 0), kb = el('input.short', { type: 'number', min: 1, value: v.speedLimit ? Math.round(v.speedLimit / 1024) : 500, 'aria-label': 'KB per second' });
    const apply = act(() => api('update', { id, speedLimit: lim.input.checked ? kb.value * 1024 : 0 }));
    lim.input.addEventListener('change', apply); kb.addEventListener('change', apply);
    let running = true;
    const toggle = btn('Pause', () => api(running ? 'stop' : 'start', { ids: [id] }), '.primary');
    win.append(el('div.body', {}, head, pc, segs, el('div.facts', {}, f1, f2, f3, f4), el('div.row', {}, lim, kb, 'KB per second'), details, err),
      el('div.foot', {}, btn('Hide', closeWindow, '.left'), btn('Cancel download', async () => { await api('delete', { ids: [id] }); closeWindow(); }), toggle));
    poll(v => {
      if (v.status === 'complete') return closeWindow();
      const p = percent(v);
      running = v.status === 'downloading' || v.status === 'queued';
      const label = v.status === 'downloading' ? (p == null ? 'Downloading' : p.toFixed(1) + '%') : { paused: 'Paused', queued: 'Waiting', error: 'Failed' }[v.status];
      pc.textContent = label; title(`${label} ${v.fileName}`);
      head.h.textContent = v.fileName;
      done.textContent = size(v.done) + (v.size > 0 ? ' of ' + size(v.size) : '');
      speed.textContent = rate(v.speed) || 'None'; eta.textContent = span(v.eta) || 'Unknown';
      res.textContent = { yes: 'Yes', no: 'No' }[v.resumable] || 'Unknown';
      toggle.textContent = running ? 'Pause' : v.status === 'error' ? 'Try again' : 'Resume';
      if (v.status === 'error') fail(new Error(v.error)); else err.hidden = true;
      const c = v.conns || [];
      if (v.size > 0 && c.length) segs.replaceChildren(...c.flatMap(s => [el('b', { style: `left:${s.start / v.size * 100}%;width:${s.done / v.size * 100}%` }), el('i', { style: `left:${s.start / v.size * 100}%` })]));
      else segs.replaceChildren(el('b', { style: `left:0;width:${p || 0}%` }));
      details.hidden = !c.length;
      const live = c.filter(s => s.state && s.state !== 'Finished');
      tbody.replaceChildren(...live.map((s, i) => el('tr', {}, el('td.num', {}, String(i + 1)), el('td.num', {}, size(s.done)), el('td', {}, s.state))));
    });
  },

  async complete() {
    const v = await api('item', { id });
    const again = check('Do not show this window again', false);
    const finish = async () => { if (again.input.checked) await api('saveSettings', { ...await api('settings'), showComplete: false }); closeWindow(); };
    win.append(el('div.body', {}, el('h2', { style: 'font-size:17px' }, 'Download complete'), fileHead(v), el('div.field', {}, el('span', {}, 'Size'), el('span', {}, size(v.size))),
      el('div.field', {}, el('span', {}, 'Saved in'), el('span.selectable', { style: 'overflow-wrap:anywhere' }, v.dir)), v.error && el('p', {}, v.error), again, err),
    el('div.foot', {}, btn('Close', finish, '.left'), btn('Show in folder', async () => { await api('reveal', { id }); await finish(); }), btn('Open', async () => { await api('open', { id }); await finish(); }, '.primary')));
    win.querySelector('.primary').focus();
    addEventListener('keydown', e => { if (e.key === 'Escape') finish(); });
  },

  async links() {
    const d = await api('links', { id }), set = await api('settings'), st = await api('state');
    const ext = u => { try { const m = new URL(u).pathname.match(/\.([a-z0-9]{1,8})$/i); return m ? m[1].toLowerCase() : ''; } catch { return ''; } };
    const rows = d.links.map(l => ({ ...l, ext: ext(l.url), on: set.captureExts.includes(ext(l.url)) }));
    const kinds = [...new Set(rows.map(r => r.ext).filter(Boolean))].sort();
    const type = select([['*', 'All links'], ['!', 'Files the app takes over'], ...kinds.map(k => [k, k.toUpperCase() + ' files'])], rows.some(r => r.on) ? '!' : '*');
    const find = el('input', { type: 'search', placeholder: 'Filter by text', 'aria-label': 'Filter by text' }), body = el('tbody'), all = el('input', { type: 'checkbox', 'aria-label': 'Select all shown' }), count = el('span.dim.left');
    const cat = select([['', 'Choose by file type'], ...set.categories.map(c => [c.name, c.name])], ''), que = select(st.queues.map(x => [x.id, x.name]), st.queues[0].id);
    let shown = [];
    const tally = () => { const n = rows.filter(r => r.on).length; count.textContent = `${n} selected`; all.checked = shown.length > 0 && shown.every(r => r.on); };
    const draw = () => {
      const t = find.value.toLowerCase();
      shown = rows.filter(r => (type.value === '*' || (type.value === '!' ? set.captureExts.includes(r.ext) : r.ext === type.value)) && (r.url + r.text).toLowerCase().includes(t));
      body.replaceChildren(...shown.map(r => { const c = el('input', { type: 'checkbox', checked: r.on, 'aria-label': r.url, onchange: () => { r.on = c.checked; tally(); } }); return el('tr', {}, el('td', {}, c), el('td', { title: r.url }, r.url), el('td', { title: r.text }, r.text)); }));
      tally();
    };
    type.addEventListener('change', draw); find.addEventListener('input', draw);
    all.addEventListener('change', () => { shown.forEach(r => { r.on = all.checked; }); draw(); });
    const send = start => async () => {
      const picked = rows.flatMap((r, i) => r.on ? [i] : []);
      if (!picked.length) throw new Error('Select at least one link.');
      await api('addLinks', { id, picked, queue: que.value, category: cat.value, start }); closeWindow();
    };
    win.append(el('div.body', { style: 'display:flex;flex-direction:column;overflow:hidden' }, el('div.row', {}, type, find),
      el('div.links', {}, el('table', {}, el('thead', {}, el('tr', {}, el('th', {}, all), el('th', {}, 'Address'), el('th', { style: 'width:30%' }, 'Text on the page'))), body)),
      field('Category', cat), field('Queue', que), err),
    el('div.foot', {}, count, btn('Cancel', closeWindow), btn('Add to queue', send(false)), btn('Download now', send(true), '.primary')));
    draw();
  },

  async power() {
    const t = el('div.big.num'), what = el('p');
    win.append(el('div.body', {}, el('h2', { style: 'font-size:17px' }, 'The queue is done'), what, t, err), el('div.foot', {}, btn('Cancel', async () => { await api('cancelPower'); closeWindow(); }, '.primary')));
    const go = async () => {
      const p = await api('power');
      if (!p.action) return closeWindow();
      what.textContent = { shutdown: 'The computer will shut down in', sleep: 'The computer will go to sleep in', exit: 'The app will close in' }[p.action];
      t.textContent = Math.max(0, p.seconds) + ' seconds';
      setTimeout(go, 500);
    };
    await go();
  },
};
(async () => {
  try { setTheme((await api('state')).theme); await views[view](); } catch (e) { win.append(el('div.body', {}, err), el('div.foot', {}, btn('Close', closeWindow, '.primary'))); fail(e); }
})();
