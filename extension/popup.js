import { NAME } from './brand.js';
const $ = id => document.getElementById(id);
$('name').textContent = NAME;
$('show').textContent = 'Open ' + NAME;
async function ask(m) {
  const r = await chrome.runtime.sendMessage(m);
  if (!r?.ok) throw new Error(r?.error || 'Something went wrong.');
  return r.data;
}
const run = (f, close) => async () => { $('error').hidden = true; try { await f(); close ? window.close() : await draw(); } catch (e) { $('error').textContent = e.message; $('error').hidden = false; } };
let s, site;
async function draw() {
  s = await ask({ type: 'popup' });
  const c = s.config;
  $('state').textContent = !c.connected ? 'The app is not running' : c.active ? `${c.active} downloading` : 'Connected';
  $('capture').checked = c.capture;
  $('capture').disabled = $('site').disabled = !c.connected;
  const web = /^https?:/.test(s.tab.url || '');
  site = web ? new URL(s.tab.url).hostname : '';
  $('siteRow').hidden = $('links').hidden = !web;
  $('siteText').textContent = `Also on ${site}`;
  $('site').checked = !s.excluded;
  const media = s.media;
  $('mediaBox').hidden = !media.length;
  $('media').replaceChildren(...media.map(m => {
    const b = document.createElement('button');
    b.textContent = `${m.label}${m.size ? ', ' + (m.size / 1048576).toFixed(1) + ' MB' : ''}`;
    b.title = m.url;
    b.addEventListener('click', run(() => ask({ type: 'getFor', tabId: s.tab.id, media: m }), true));
    return b;
  }));
}
$('capture').addEventListener('change', run(() => ask({ type: 'set', change: { capture: $('capture').checked } })));
$('site').addEventListener('change', run(() => ask({ type: 'set', change: $('site').checked ? { include: site } : { exclude: site } })));
$('links').addEventListener('click', run(() => ask({ type: 'links', tabId: s.tab.id }), true));
$('show').addEventListener('click', run(() => ask({ type: 'show' }), true));
draw().catch(e => { $('state').textContent = e.message; });
