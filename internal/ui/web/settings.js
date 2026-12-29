'use strict';
function tabbed(pages) {
  const names = Object.keys(pages);
  const bar = el('div.tabs', { role: 'tablist' });
  const show = n => {
    for (const k of names) pages[k].hidden = k !== n;
    for (const b of bar.children) b.setAttribute('aria-selected', b.textContent === n);
  };
  bar.append(...names.map(n => el('button', { type: 'button', role: 'tab', onclick: () => show(n) }, n)));
  show(names[0]);
  return [bar, names.map(n => pages[n])];
}
const page = (...k) => el('div', { style: 'display:grid;gap:12px' }, ...k);
const list = s => s.toLowerCase().split(/[\s,;]+/).map(x => x.replace(/^\*?\./, '')).filter(Boolean);

const copyButton = (t, label = 'Copy') => el('button', { type: 'button', onclick: e => { navigator.clipboard.writeText(t); e.target.textContent = 'Copied'; } }, label);

async function optionsDialog() {
  const s = await api('settings'), meta = await api('meta');
  s.logins ||= [];
  const theme = select([['system', 'Same as Windows'], ['light', 'Light'], ['dark', 'Dark']], s.theme);
  const auto = check('Start with Windows', s.autostart), clip = check('Watch the clipboard for download links', s.clipboardMonitor);
  const ask = check('Ask where to save before a download starts', s.showCapture), prog = check('Show a progress window', s.showProgress), comp = check('Tell me when a download is complete', s.showComplete);

  const cap = check('Take over downloads from the browser', s.capture), vid = check('Show a download button on videos', s.videoPanel);
  const exts = el('textarea', { value: s.captureExts.join(' '), spellcheck: false }), minKB = el('input.short', { type: 'number', min: 0, value: s.captureMinKB });
  const sites = el('textarea', { value: (s.excludedSites || []).join('\n'), spellcheck: false, style: 'min-height:60px' });

  const conns = select(connChoices.slice(1), s.maxConns), retries = el('input.short', { type: 'number', min: 0, max: 1000, value: s.retries }), tmo = el('input.short', { type: 'number', min: 5, max: 600, value: s.timeoutSec });
  const lon = check('Limit the total speed to', s.limitOn), lkb = el('input.short', { type: 'number', min: 1, value: s.limitKB });
  const pm = select([['system', 'Use the Windows proxy'], ['none', 'No proxy'], ['manual', 'Use this proxy']], s.proxyMode), pu = el('input', { value: s.proxyUrl, placeholder: 'http://server:8080 or socks5://server:1080', spellcheck: false });
  const ua = el('input', { value: s.userAgent, spellcheck: false });

  const catBody = el('tbody');
  const catRow = c => {
    const n = el('input', { value: c.name, readOnly: c.name === 'General', 'aria-label': 'Name' }), x = el('input', { value: (c.exts || []).join(' '), disabled: c.name === 'General', placeholder: c.name === 'General' ? 'Everything else' : 'zip rar', 'aria-label': 'File types' }), d = folderRow(c.dir);
    const tr = el('tr', {}, el('td', {}, n), el('td', {}, x), el('td', {}, d), el('td', {}, c.name !== 'General' && el('button', { type: 'button', onclick: () => tr.remove(), 'aria-label': 'Remove' }, icon('del'))));
    tr.read = () => ({ name: n.value.trim(), exts: list(x.value), dir: d.input.value.trim() });
    catBody.append(tr);
  };
  s.categories.forEach(catRow);
  const logBody = el('tbody');
  const logRow = l => {
    const h = el('input', { value: l.host, placeholder: 'example.com', 'aria-label': 'Site' }), u = el('input', { value: l.username, 'aria-label': 'User name' }), p = el('input', { type: 'password', value: l.password, 'aria-label': 'Password' });
    const tr = el('tr', {}, el('td', {}, h), el('td', {}, u), el('td', {}, p), el('td', {}, el('button', { type: 'button', onclick: () => tr.remove(), 'aria-label': 'Remove' }, icon('del'))));
    tr.read = () => ({ host: h.value.trim(), username: u.value, password: p.value });
    logBody.append(tr);
  };
  s.logins.forEach(logRow);
  const grid = (heads, body) => el('table.grid', {}, el('thead', {}, el('tr', {}, heads.map(([t, w]) => el('th', { style: 'width:' + w }, t)))), body);

  const [bar, pages] = tabbed({
    General: page(field('Appearance', theme), ask, prog, comp, auto, clip),
    Browser: page(cap, vid, field('File types', exts, 'Only these file types are taken from the browser.'), field('Smallest size', el('div.row', {}, minKB, 'KB, 0 for any size')),
      field('Leave these sites alone', sites, 'One site per line. Hold Alt while you click a link to keep a single download in the browser.'),
      el('div', {}, el('button', { type: 'button', onclick: () => browserDialog(meta) }, 'Set up the browser extension'))),
    Connection: page(field('Connections per file', conns, 'More connections are often faster. Some servers allow only a few, and the app adapts to that.'), field('Tries after an error', retries), field('Give up waiting after', el('div.row', {}, tmo, 'seconds')),
      el('div.row', {}, lon, lkb, 'KB per second'), field('Proxy', pm), field('Proxy address', pu), field('Browser identity', ua)),
    Folders: page(grid([['Category', '22%'], ['File types', '30%'], ['Folder', ''], ['', '58px']], catBody), el('div', {}, el('button', { type: 'button', onclick: () => catRow({ name: '', exts: [], dir: s.categories[0].dir }) }, 'Add category'))),
    'Site logins': page(el('p.dim', {}, 'Used when a server asks for a user name and password. They are stored encrypted for your Windows account.'), grid([['Site', ''], ['User name', '28%'], ['Password', '28%'], ['', '58px']], logBody), el('div', {}, el('button', { type: 'button', onclick: () => logRow({ host: '', username: '', password: '' }) }, 'Add login'))),
    Help: page(field('Version', el('span', {}, `${meta.name} ${meta.version}`)), field('Contact', el('span.selectable', {}, meta.contact)),
      el('p.dim', {}, 'Questions or problems? Send an email and mention the version above.'),
      el('div.row', {}, el('button', { type: 'button', onclick: () => api('writeMail').catch(e => alertBox(e.message)) }, 'Write an email'), copyButton(meta.contact, 'Copy address'))),
  });
  const d = modal('Options', pages, [{ text: 'Cancel' }, { text: 'Save', primary: true, run: async () => {
    const cats = [...catBody.children].map(r => r.read());
    await api('saveSettings', { ...s, theme: theme.value, autostart: auto.input.checked, clipboardMonitor: clip.input.checked, showCapture: ask.input.checked, showProgress: prog.input.checked, showComplete: comp.input.checked,
      capture: cap.input.checked, videoPanel: vid.input.checked, captureExts: list(exts.value), captureMinKB: +minKB.value, excludedSites: sites.value.toLowerCase().split(/[\s,;]+/).filter(Boolean),
      maxConns: +conns.value, retries: +retries.value, timeoutSec: +tmo.value, limitOn: lon.input.checked, limitKB: +lkb.value, proxyMode: pm.value, proxyUrl: pu.value.trim(), userAgent: ua.value.trim(),
      categories: cats, logins: [...logBody.children].map(r => r.read()).filter(l => l.host) });
    categories = cats.map(c => c.name);
  } }], bar);
  d.style.width = 'min(820px, 94vw)';
  d.style.height = 'min(600px, 92vh)';
  d.querySelector('.body').style.flex = '1';
}

function schedulerDialog(queues, current) {
  const qs = structuredClone(queues), names = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
  let cur = qs.find(q => q.id === current) || qs[0], read = () => {};
  const chooser = el('select', { 'aria-label': 'Queue' }), form = page();
  const draw = () => {
    chooser.replaceChildren(...qs.map(q => el('option', { value: q.id }, q.name)));
    chooser.value = cur.id;
    const name = el('input', { value: cur.name }), max = el('input.short', { type: 'number', min: 1, max: 50, value: cur.maxActive });
    const on = check('Start this queue automatically', cur.scheduleOn), from = el('input', { type: 'time', value: cur.startAt }), stopOn = check('Stop at', !!cur.stopAt), to = el('input', { type: 'time', value: cur.stopAt || '07:00' });
    const days = names.map((n, i) => check(n, !(cur.days || []).length || cur.days.includes(i)));
    const then = select([['none', 'Do nothing'], ['exit', 'Close the app'], ['sleep', 'Put the computer to sleep'], ['shutdown', 'Shut down the computer']], cur.onDone || 'none');
    form.replaceChildren(field('Name', name), field('Downloads at once', max), on, field('Start at', from), field('', el('div.row', {}, stopOn, to)), el('div.field', {}, el('span', {}, 'Days'), el('div.days', {}, days)), field('When the queue is done', then, then.value === 'none' ? null : ''));
    read = () => {
      const d = days.flatMap((c, i) => c.input.checked ? [i] : []);
      if (on.input.checked && !d.length) throw new Error('Choose at least one day.');
      Object.assign(cur, { name: name.value.trim(), maxActive: +max.value, scheduleOn: on.input.checked, startAt: from.value, stopAt: stopOn.input.checked ? to.value : '', days: d.length === 7 ? [] : d, onDone: then.value });
    };
  };
  const guard = f => () => { try { read(); } catch (e) { chooser.value = cur.id; return alertBox(e.message); } f(); draw(); };
  chooser.addEventListener('change', () => { const id = chooser.value; guard(() => { cur = qs.find(q => q.id === id); })(); });
  draw();
  modal('Scheduler', [el('div.row', {}, chooser, el('button', { type: 'button', onclick: guard(() => { cur = { id: 'q' + Date.now(), name: 'New queue', maxActive: 3, startAt: '23:00', stopAt: '', days: [], onDone: 'none' }; qs.push(cur); }) }, 'New queue'),
    el('button', { type: 'button', onclick: () => { if (qs.length > 1) { qs.splice(qs.indexOf(cur), 1); cur = qs[0]; draw(); } else alertBox('Keep at least one queue.'); } }, 'Remove')), form],
  [{ text: 'Cancel' }, { text: 'Save', primary: true, run: () => { read(); return api('saveQueues', qs); } }]);
}

function browserDialog(meta) {
  modal('Set up the browser extension', [el('p', {}, 'Chrome only installs extensions by itself when they come from its own store, so this takes a minute the first time. It works the same in Edge and Brave.'),
    el('ol.steps', {}, el('li', {}, 'Open this address in your browser: ', el('code', {}, 'chrome://extensions'), ' ', copyButton('chrome://extensions')),
      el('li', {}, 'Turn on Developer mode. In Chrome the switch is at the top right.'),
      el('li', {}, 'Choose Load unpacked and select this folder: ', el('code', {}, meta.extDir), ' ', copyButton(meta.extDir)),
      el('li', {}, `Pin ${meta.name} from the puzzle icon if you want it on the toolbar.`)),
    el('p.dim', {}, 'Keep the folder where it is. The browser loads the extension from there.')],
  [{ text: 'Open folder', left: true, run: async () => { await api('openExtDir'); return false; } }, { text: 'Done', primary: true }]);
}
