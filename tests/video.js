// The video button on different kinds of players, and downloads of HLS streams.
// Usage: node tests/video.js <folder with the built app> <screenshots>. Needs ffmpeg on the PATH to make the test videos.
const { chromium } = require('playwright');
const http = require('http'), fs = require('fs'), path = require('path'), os = require('os'), { spawn, execFileSync } = require('child_process');
const [dir, shots] = process.argv.slice(2);
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'gv-')), data = path.join(tmp, 'data'), profile = path.join(tmp, 'profile'), dl = path.join(tmp, 'dl'), web = path.join(tmp, 'web');
for (const d of [shots, web, data, path.join(profile, 'NativeMessagingHosts')]) fs.mkdirSync(d, { recursive: true });
const brand = JSON.parse(fs.readFileSync(path.join(__dirname, '../internal/brand/brand.json')));
let n = 0, bad = 0;
const ok = (c, t) => { n++; if (!c) bad++; console.log((c ? 'ok   ' : 'FAIL ') + t); return c; };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const until = async (f, t = 12000) => { for (const e = Date.now() + t; Date.now() < e; await sleep(100)) { const v = await f(); if (v) return v; } };
const ff = (...a) => execFileSync('ffmpeg', ['-y', '-loglevel', 'error', ...a], { cwd: web });
ff('-f', 'lavfi', '-i', 'testsrc=s=640x360:r=15:d=8', '-f', 'lavfi', '-i', 'sine=d=8', '-c:v', 'libvpx', '-b:v', '2M', '-deadline', 'realtime', '-cpu-used', '8', '-c:a', 'libopus', '-shortest', 'clip.webm');
ff('-i', 'clip.webm', '-map', '0:v', '-map', '0:a', '-c:v', 'libvpx-vp9', '-deadline', 'realtime', '-cpu-used', '8', '-g', '15', '-c:a', 'copy', '-f', 'dash', '-dash_segment_type', 'mp4', '-seg_duration', '2', '-init_seg_name', 'i$RepresentationID$.m4s', '-media_seg_name', 's$RepresentationID$-$Number$.m4s', 'v.mpd');

const css = '<style>body{margin:0;background:#eee}video{width:640px;height:360px;display:block}</style>';
// A player that puts the video together from pieces, after reading the given list of them.
const pieces = list => `<title>Streamed in pieces</title>${css}<video autoplay muted loop></video><script>
    (async()=>{const v=document.querySelector('video'),m=new MediaSource();v.src=URL.createObjectURL(m);await new Promise(r=>m.onsourceopen=r);
    await (await fetch('/${list}')).text();const b=m.addSourceBuffer('video/mp4; codecs="vp09.00.21.08"');
    for(const f of ['i0.m4s','s0-1.m4s','s0-2.m4s','s0-3.m4s','s0-4.m4s']){b.appendBuffer(await (await fetch('/'+f)).arrayBuffer());await new Promise(r=>b.onupdateend=r)}m.endOfStream()})()</script>`;
const playlist = key => '#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:2\n' + key + '#EXT-X-MAP:URI="i0.m4s"\n' + [1, 2, 3, 4].map(i => `#EXTINF:2,\ns0-${i}.m4s\n`).join('') + '#EXT-X-ENDLIST\n';
fs.writeFileSync(path.join(web, 'v.m3u8'), playlist(''));
fs.writeFileSync(path.join(web, 'locked.m3u8'), playlist('#EXT-X-KEY:METHOD=AES-128,URI="key"\n'));
const pages = {
  '/plain': `<title>Plain clip</title>${css}<video src=/clip.webm autoplay muted loop></video>`,
  '/pieces': pieces('v.mpd'), '/stream': pieces('v.m3u8'), '/locked': pieces('locked.m3u8'),
  '/embed': `<title>Article</title>${css}<p>An embedded player</p><iframe src="http://localhost:PORT/player" width=660 height=380 allow="autoplay; fullscreen" allowfullscreen></iframe>`,
  '/player': `<title>Player</title>${css}<x-player></x-player><script>customElements.define('x-player',class extends HTMLElement{connectedCallback(){const s=this.attachShadow({mode:'closed'});
    s.innerHTML='<style>video{width:640px;height:360px}</style><video src=/clip.webm autoplay muted loop></video>'}})</script>`,
  '/idle': `<title>Idle</title>${css}<video src=/clip.webm muted></video>`,
};
const site = http.createServer((q, r) => {
  const p = q.url.split('?')[0];
  if (pages[p]) return r.writeHead(200, { 'Content-Type': 'text/html' }), r.end(pages[p].replace('PORT', site.address().port));
  const f = path.join(web, path.basename(p));
  if (!fs.existsSync(f)) return r.writeHead(404), r.end();
  const b = fs.readFileSync(f), m = /bytes=(\d+)-(\d*)/.exec(q.headers.range || ''), a = m ? +m[1] : 0, z = m && m[2] ? Math.min(+m[2], b.length - 1) : b.length - 1;
  r.writeHead(m ? 206 : 200, { 'Content-Type': { '.webm': 'video/webm', '.mpd': 'application/dash+xml', '.m3u8': 'application/vnd.apple.mpegurl' }[path.extname(f)] || 'video/iso.segment', 'Accept-Ranges': 'bytes', 'Content-Length': z - a + 1, ...(m && { 'Content-Range': `bytes ${a}-${z}/${b.length}` }) });
  r.end(q.method === 'HEAD' ? '' : b.subarray(a, z + 1));
});

(async () => {
  await new Promise(r => site.listen(0, r));
  const base = 'http://127.0.0.1:' + site.address().port;
  fs.writeFileSync(path.join(profile, 'NativeMessagingHosts', brand.host + '.json'), JSON.stringify({ name: brand.host, description: 'x', path: path.join(dir, 'grabtide-host'), type: 'stdio', allowed_origins: [`chrome-extension://${brand.extensionId}/`] }));
  const env = { ...process.env, GRABTIDE_DATA: data, GRABTIDE_DEV: '1', HOME: tmp, NO_PROXY: '*', no_proxy: '*' };
  const opened = [];
  const app = spawn(path.join(dir, 'Grabtide'), ['--background'], { env });
  let log = '', main;
  app.stderr.on('data', d => { log += d; });
  app.stdout.on('data', d => { for (const l of String(d).split('\n').filter(Boolean)) { if (l.startsWith('window')) { const [, view, id] = l.split(' '); opened.push({ view, id, url: l.split(' ').at(-1) }); } else main = l; } });
  await until(() => main);
  const token = main.split('t=')[1], root = main.split('#')[0];
  const api = async (m, b = {}) => { const d = await (await fetch(root + 'api/' + m, { method: 'POST', headers: { 'X-Token': token }, body: JSON.stringify(b) })).json(); if (!d.ok) throw new Error(d.error); return d.data; };
  const set = await api('settings');
  for (const c of set.categories) c.dir = path.join(dl, c.name);
  await api('saveSettings', { ...set, proxyMode: 'none' });
  const ctx = await chromium.launchPersistentContext(profile, { channel: 'chromium', headless: true, env, viewport: { width: 900, height: 560 },
    args: [`--disable-extensions-except=${dir}/extension`, `--load-extension=${dir}/extension`, '--no-sandbox', '--no-proxy-server', '--autoplay-policy=no-user-gesture-required'] });
  ctx.setDefaultTimeout(8000);
  ctx.serviceWorkers()[0] || await ctx.waitForEvent('serviceworker');
  const page = await ctx.newPage();
  page.on('pageerror', e => console.log('page error', e.message));

  /** Finds the button in any frame and returns its place on the page. */
  const button = (t = 9000) => until(async () => {
    for (const f of page.frames()) {
      const r = await f.evaluate(() => { const h = document.querySelector('[popover=manual]'); if (!h || !h.matches(':popover-open')) return; const b = h.getBoundingClientRect(); return { x: b.right, y: b.y }; }).catch(() => null);
      if (!r) continue;
      const o = f === page.mainFrame() ? { x: 0, y: 0 } : await (await f.frameElement()).boundingBox();
      return { x: r.x + o.x, y: r.y + o.y };
    }
  }, t);
  const press = async (b, row = 0) => { const k = opened.length; await page.mouse.click(b.x - 70, b.y + 16 + (row ? row * 32 + 4 : 0)); return k; };
  const window = async k => { const w = await until(() => opened.length > k && opened[k], 8000); return w && { ...w, item: await api('item', { id: w.id }) }; };

  await page.goto(base + '/plain');
  let b = await button();
  if (ok(b, 'plain video: the button appears')) {
    await sleep(300); await page.screenshot({ path: shots + '/v-plain.png' });
    let k = await press(b);
    const w = await window(k);
    ok(w?.item.kind === 'file' && w.item.fileName === 'Plain clip.webm', 'plain video: the file itself is sent to the app');
    await page.evaluate(() => document.querySelector('video').requestFullscreen()); await sleep(900);
    await page.screenshot({ path: shots + '/v-full.png' });
    b = await button(); k = opened.length;
    ok(b && b.x > 850, 'full screen: the button stays on top'); await page.keyboard.press('Escape');
  }

  await page.goto(base + '/idle'); ok(!await button(3000), 'a video that never played shows no button');
  await page.evaluate(() => document.querySelector('video').play()); ok(await button(4000), 'it appears once the video plays');

  await page.goto(base + '/embed'); b = await button();
  if (ok(b, 'embedded player inside a closed web component: the button appears')) { await sleep(300); await page.screenshot({ path: shots + '/v-embed.png' }); }

  await page.goto(base + '/stream'); b = await button();
  if (ok(b, 'HLS stream: the button appears')) {
    const w = await window(await press(b));
    ok(w?.item.kind === 'hls' && w.item.url.endsWith('/v.m3u8'), 'the stream is sent to the app');
    const c = await ctx.newPage(); await c.setViewportSize({ width: 580, height: 440 }); await c.goto(w.url); await sleep(600);
    await c.screenshot({ path: shots + '/v-capture.png' });
    await c.click('button:text-is("Start download")'); await c.waitForEvent('close', { timeout: 3000 }).catch(() => {}); await c.close().catch(() => {});
    const v = await until(async () => { const i = await api('item', { id: w.id }); return ['complete', 'error'].includes(i.status) && i; }, 25000);
    ok(v?.status === 'complete' && /^8|^7\.9/.test(execFileSync('ffprobe', ['-v', 'error', '-show_entries', 'format=duration', '-of', 'csv=p=0', v.path]).toString()), 'it downloads in full ' + (v?.error || v?.path));
  }

  const none = async (address, why) => { await page.goto(address); await page.waitForFunction(() => document.querySelector('video').currentTime > 0.5); ok(!await button(5000), 'no button: ' + why); };
  await none(base + '/pieces', 'video sent in pieces without a playlist');
  await none(base + '/locked', 'encrypted stream');
  await ctx.route('https://www.youtube.com/**', r => r.fulfill(r.request().url().endsWith('.webm') ? { path: path.join(web, 'clip.webm'), contentType: 'video/webm' } : { body: pages['/plain'], contentType: 'text/html' }));
  await none('https://www.youtube.com/watch?v=1', 'YouTube');
  const refused = await api('add', { url: 'https://www.youtube.com/watch?v=1', kind: 'site', mode: 'start' }).catch(e => e.message);
  ok(/not supported/.test(refused), 'a request to read a video page is refused');
  await api('saveSettings', { ...await api('settings'), videoPanel: false });
  await page.goto(base + '/plain'); ok(!await button(3500), 'turning the option off hides the button');
  ok(!/DATA RACE|panic/.test(log), 'no races or crashes in the app log'); if (/DATA RACE|panic/.test(log)) console.log(log.slice(0, 3000));
  await api('quit'); await ctx.close(); site.close(); fs.rmSync(tmp, { recursive: true, force: true });
  console.log(`${n - bad} of ${n} checks passed`); process.exit(bad ? 1 : 0);
})().catch(e => { console.error(e); process.exit(1); });
