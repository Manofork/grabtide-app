// End to end: a real Chromium with the extension, the real link program and
// the real app. Usage: node tests/e2e.js <folder with the built app> <screenshots>
const { chromium } = require('playwright');
const http = require('http'), fs = require('fs'), path = require('path'), os = require('os'), crypto = require('crypto'), { spawn } = require('child_process');
const [dir, shots] = process.argv.slice(2);
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'gt-')), data = path.join(tmp, 'data'), profile = path.join(tmp, 'profile'), dl = path.join(tmp, 'dl');
fs.mkdirSync(shots, { recursive: true });
const brand = JSON.parse(fs.readFileSync(path.join(__dirname, '../internal/brand/brand.json')));
const blob = crypto.randomBytes(6 << 20), big = crypto.randomBytes(40 << 20);
let n = 0, bad = 0;
const ok = (c, t) => { n++; if (!c) bad++; console.log((c ? 'ok   ' : 'FAIL ') + t); };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const until = async (f, t = 15000) => { for (const e = Date.now() + t; Date.now() < e; await sleep(100)) { const v = await f(); if (v) return v; } };

const site = http.createServer(async (q, r) => {
  const u = new URL(q.url, 'http://x'), cookie = q.headers.cookie || '';
  const send = (b, type, extra = {}, slow) => {
    const m = /bytes=(\d+)-(\d*)/.exec(q.headers.range || ''), a = m ? +m[1] : 0, z = m && m[2] ? +m[2] : b.length - 1;
    r.writeHead(m ? 206 : 200, { 'Content-Type': type, 'Accept-Ranges': 'bytes', ETag: '"e"', 'Content-Length': z - a + 1, ...(m && { 'Content-Range': `bytes ${a}-${z}/${b.length}` }), ...extra });
    if (!slow) return r.end(b.subarray(a, z + 1));
    let p = a; const t = setInterval(() => { if (p > z || r.destroyed) { clearInterval(t); return r.end(); } r.write(b.subarray(p, Math.min(z + 1, p += 16384))); }, 60);
  };
  if (u.pathname === '/') {
    r.writeHead(200, { 'Content-Type': 'text/html', 'Set-Cookie': 'session=abc; HttpOnly' });
    return r.end(`<title>Holiday clip</title><h1>Files</h1><a id=zip href=/private/report.zip>zip</a> <a id=xyz href=/file.xyz>odd type</a> <a id=img href=/a.pdf>pdf</a>
      <form method=post action=/post.zip><button id=post>post</button></form><video id=v src=/clip.mp4 width=640 height=360 controls preload=auto></video>`);
  }
  if (u.pathname === '/private/report.zip') return cookie.includes('session=abc') ? send(blob, 'application/zip', { 'Content-Disposition': 'attachment; filename="Report 2026.zip"' }) : (r.writeHead(403), r.end());
  if (u.pathname === '/post.zip') return q.method === 'POST' ? send(blob, 'application/zip', { 'Content-Disposition': 'attachment' }) : (r.writeHead(405), r.end());
  if (u.pathname === '/file.xyz') return send(blob, 'application/octet-stream');
  if (u.pathname === '/clip.mp4') return send(blob, 'video/mp4');
  if (u.pathname.startsWith('/big')) return send(big, 'application/zip', {}, true);
  if (u.pathname === '/a.pdf') return send(blob, 'application/pdf', { 'Content-Disposition': 'attachment' });
  r.writeHead(404); r.end();
});

(async () => {
  await new Promise(r => site.listen(0, '127.0.0.1', r));
  const base = 'http://127.0.0.1:' + site.address().port;
  fs.mkdirSync(path.join(profile, 'NativeMessagingHosts'), { recursive: true });
  fs.mkdirSync(data);
  fs.writeFileSync(path.join(profile, 'NativeMessagingHosts', brand.host + '.json'), JSON.stringify({ name: brand.host, description: 'x', path: path.join(dir, 'grabtide-host'), type: 'stdio', allowed_origins: [`chrome-extension://${brand.extensionId}/`] }));
  const env = { ...process.env, GRABTIDE_DATA: data, GRABTIDE_DEV: '1', HOME: tmp };
  const opened = [];
  const app = spawn(path.join(dir, 'Grabtide'), ['--background'], { env });
  let log = '', main;
  app.stderr.on('data', d => { log += d; });
  app.stdout.on('data', d => { for (const l of String(d).split('\n').filter(Boolean)) { if (l.startsWith('window')) { const [, view, id] = l.split(' '); opened.push({ view, id, url: l.split(' ').at(-1) }); } else main = l; } });
  await until(() => main);
  const token = main.split('t=')[1], root = main.split('#')[0];
  const api = async (m, b = {}) => { const d = await (await fetch(root + 'api/' + m, { method: 'POST', headers: { 'X-Token': token }, body: JSON.stringify(b) })).json(); if (!d.ok) throw new Error(d.error); return d.data; };
  ok((await fetch(root + 'api/state', { method: 'POST', body: '{}' })).status === 401, 'the app refuses calls without the token');
  const set = await api('settings');
  for (const c of set.categories) c.dir = path.join(dl, c.name);
  await api('saveSettings', { ...set, proxyMode: 'none' });

  const ctx = await chromium.launchPersistentContext(profile, { channel: 'chromium', headless: true, env, viewport: { width: 1100, height: 660 }, acceptDownloads: true,
    args: [`--disable-extensions-except=${dir}/extension`, `--load-extension=${dir}/extension`, '--no-sandbox', '--no-proxy-server'] });
  ctx.setDefaultTimeout(6000);
  const errors = [];
  const watch = p => { p.on('pageerror', e => errors.push(p.url() + ' ' + e.message)); p.on('console', m => m.type() === 'error' && errors.push(m.text())); };
  const sw = ctx.serviceWorkers()[0] || await ctx.waitForEvent('serviceworker');
  ok(sw.url().includes(brand.extensionId), 'the extension has the expected id');
  ok(await until(async () => (await api('state')).linked), 'the extension connects to the app');
  const page = await ctx.newPage(); watch(page);
  await page.goto(base);
  // Playwright's own download handling skips the step extensions hook into.
  await (await ctx.newCDPSession(page)).send('Browser.setDownloadBehavior', { behavior: 'default' });
  // Waits for a download that the browser itself finishes, then forgets it.
  const kept = () => until(() => sw.evaluate(async () => { const [d] = await chrome.downloads.search({ state: 'complete' }); if (d) await chrome.downloads.erase({ id: d.id }); return d && { size: d.fileSize }; }), 8000);

  // a protected download is taken over with its cookie and name
  await page.click('#zip');
  const cap = await until(() => opened.find(w => w.view === 'capture'));
  ok(cap, 'clicking a zip opens the capture window');
  const w = await ctx.newPage(); watch(w); await w.setViewportSize({ width: 580, height: 440 });
  await w.goto(cap.url); await w.waitForFunction(() => /MB/.test(document.body.innerText));
  ok(await w.inputValue('input') === 'Report 2026.zip', 'the name comes from the server');
  await sleep(300);
  await w.screenshot({ path: shots + '/capture.png' });
  await w.click('text=Start download');
  const done = await until(async () => (await api('state')).items.find(v => v.status === 'complete'));
  ok(done && blob.equals(fs.readFileSync(done.path)) && done.category === 'Compressed', 'the protected file arrives intact in Compressed');
  const left = await sw.evaluate(() => chrome.downloads.search({}));
  ok(!left.length, 'the browser download is gone from its list');
  await until(() => opened.find(x => x.view === 'complete'));
  const c2 = await ctx.newPage(); watch(c2); await c2.setViewportSize({ width: 520, height: 330 });
  await c2.goto(opened.find(x => x.view === 'complete').url); await sleep(300); await c2.screenshot({ path: shots + '/complete.png' }); await c2.close();

  // things that must stay in the browser
  for (const [sel, t] of [['#xyz', 'an unlisted file type'], ['#post', 'a download made with POST']]) {
    const before = opened.length;
    await page.click(sel); const d = await kept();
    ok(d?.size === blob.length && opened.length === before, t + ' stays in the browser');
    await page.goto(base);
  }
  { // Alt + click
    const before = opened.length;
    await page.click('#zip', { modifiers: ['Alt'] }); const d = await kept();
    ok(d && opened.length === before, 'Alt + click stays in the browser');
    await sleep(4200);
  }

  let count = opened.length; // videos are covered by video.js

  // all links, through the popup
  const pop = await ctx.newPage(); watch(pop); await pop.setViewportSize({ width: 310, height: 330 });
  await pop.goto(`chrome-extension://${brand.extensionId}/popup.html`); await sleep(500);
  await pop.screenshot({ path: shots + '/popup.png' });
  count = opened.length;
  await sw.evaluate(b => chrome.tabs.query({}).then(t => t.find(x => x.url?.startsWith(b)).id), base).then(id => pop.evaluate(id => chrome.runtime.sendMessage({ type: 'links', tabId: id }), id)).then(r => r.ok || console.log('links:', r));
  const lw = await until(() => opened.length > count && opened.at(-1));
  await w.close();
  const l = await ctx.newPage(); watch(l); await l.setViewportSize({ width: 860, height: 600 }); await l.goto(lw.url); await sleep(400);
  ok(await l.locator('tbody tr').count() === 2, 'the link window lists the files on the page');
  await l.screenshot({ path: shots + '/links.png' });
  await l.click('text=Download now');
  ok(await until(async () => (await api('state')).items.filter(v => v.status === 'complete').length === 3), 'the chosen links are downloaded through the queue');

  // a stopped app is noticed and the download falls back
  // main window
  const m = await ctx.newPage(); watch(m); await m.setViewportSize({ width: 1100, height: 660 }); await m.goto(main);
  const id = await api('add', { url: base + '/big-archive.zip', mode: 'start' });
  await api('add', { url: base + '/big-video.mp4', mode: 'queue' }); await api('add', { url: base + '/missing.exe', mode: 'start' });
  await sleep(3500);
  await m.screenshot({ path: shots + '/main.png' });
  ok((await m.locator('#list tbody tr').count()) === 6, 'the main window lists everything');
  const p = await ctx.newPage(); watch(p); await p.setViewportSize({ width: 580, height: 520 }); await p.goto(opened.find(x => x.view === 'progress' && x.id === id).url); await sleep(900);
  await p.screenshot({ path: shots + '/progress.png' });
  await p.click('button:text-is("Pause")'); await sleep(500);
  ok((await api('item', { id })).status === 'paused', 'pause works from the progress window');
  await p.click('button:text-is("Resume")'); await sleep(500);
  ok((await api('item', { id })).status === 'downloading', 'resume works too');
  await m.bringToFront();
  for (const [btn, name] of [['Options', 'options'], ['Scheduler', 'scheduler'], ['Add download', 'add']]) {
    await m.click(`#bar >> text=${btn}`); await sleep(300); await m.screenshot({ path: `${shots}/${name}.png` });
    if (name === 'options') for (const t of ['Browser', 'Connection', 'Folders', 'Site logins', 'Help']) { await m.click(`.tabs >> text=${t}`); await m.screenshot({ path: `${shots}/options-${t}.png` }); }
    if (name !== 'add') { if (name === 'options') ok((await m.innerText('dialog')).includes(brand.contact) && (await m.innerText('dialog')).includes(brand.version), 'help shows the version and the contact address'); await m.click('dialog button.primary'); await sleep(300); ok(!await m.locator('dialog').count(), name + ' saves'); } else await m.keyboard.press('Escape');
  }
  await m.click('#list tbody tr >> nth=1', { button: 'right' }); await m.screenshot({ path: shots + '/menu.png' });
  await m.click('.menu >> text=Properties'); await sleep(200); await m.screenshot({ path: shots + '/props.png' }); await m.keyboard.press('Escape');
  await api('saveSettings', { ...await api('settings'), theme: 'dark' }); await sleep(800); await m.screenshot({ path: shots + '/dark.png' });
  await m.click('#list tbody tr >> nth=0'); await m.keyboard.press('Control+a'); await m.keyboard.press('Delete'); await m.click('dialog button.primary'); await sleep(800);
  ok(!(await api('state')).items.length && !fs.readdirSync(path.join(dl, 'Compressed')).some(f => f.endsWith('.part')), 'delete clears the list and partial files');

  // app closed: the link program starts it again on demand
  await api('quit'); await until(() => app.exitCode !== null);
  ok(app.exitCode === 0, 'the app closes cleanly');
  count = opened.length;
  await page.bringToFront(); await page.goto(base); await page.click('#zip');
  ok(await until(() => { try { return fs.existsSync(path.join(data, 'run.json')); } catch { return false; } }), 'a click in the browser starts the app again');
  const run = JSON.parse(fs.readFileSync(path.join(data, 'run.json')));
  await sleep(500);
  await fetch(`http://127.0.0.1:${run.port}/api/quit`, { method: 'POST', headers: { 'X-Token': run.token }, body: '{}' });
  ok(!errors.filter(e => !/405|403|404|Failed to load/.test(e)).length, 'no script errors ' + errors.join(' | '));
  ok(!/DATA RACE|panic/.test(log), 'no races or crashes in the app log');
  if (/DATA RACE|panic/.test(log)) console.log(log.slice(0, 4000));
  await ctx.close(); site.close(); fs.rmSync(tmp, { recursive: true, force: true });
  console.log(`${n - bad} of ${n} checks passed`); process.exit(bad ? 1 : 0);
})().catch(e => { console.error(e); process.exit(1); });
