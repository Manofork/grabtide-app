import { HOST, NAME } from './brand.js';

/* ---------- link to the app ---------- */

let port = null, nextId = 1;
const waiting = new Map();

function connect() {
  if (port) return port;
  const p = chrome.runtime.connectNative(HOST);
  port = p;
  p.onMessage.addListener(m => { waiting.get(m.id)?.(m); });
  p.onDisconnect.addListener(() => {
    const why = chrome.runtime.lastError?.message || 'The link to the app was closed.';
    if (port === p) port = null;
    for (const done of [...waiting.values()]) done({ ok: false, error: why });
  });
  return p;
}

function app(method, params = {}, timeout = 15000) {
  return new Promise((resolve, reject) => {
    const id = nextId++;
    const finish = m => {
      clearTimeout(timer);
      waiting.delete(id);
      m.ok ? resolve(m.data) : reject(new Error(m.error || 'No answer from the app.'));
    };
    const timer = setTimeout(() => finish({ ok: false, error: `${NAME} did not answer.` }), timeout);
    waiting.set(id, finish);
    try { connect().postMessage({ id, method, params }); } catch (e) { finish({ ok: false, error: e.message }); }
  });
}

/* ---------- settings, kept in the app and cached here ---------- */

const fallback = {
  capture: true, videoPanel: true, minKB: 0, excluded: [],
  exts: '7z apk avi bz2 dmg doc docx epub exe flac gz iso m4a mkv mov mp3 mp4 msi pdf ppt pptx rar tar tgz wav webm xls xlsx xz zip zst'.split(' '),
};
async function config() {
  try {
    const c = await app('ext.config', {}, 3000);
    await chrome.storage.local.set({ config: c });
    keepUp(c.version);
    return { ...c, connected: true };
  } catch {
    const { config: c } = await chrome.storage.local.get('config');
    return { ...fallback, ...c, connected: false };
  }
}

// The app's installer replaces the files of this extension. Load them once.
async function keepUp(version) {
  if (!version || version === chrome.runtime.getManifest().version) return;
  const { tried } = await chrome.storage.local.get('tried');
  if (tried === version) return;
  await chrome.storage.local.set({ tried: version });
  chrome.runtime.reload();
}

const hostOf = u => { try { return new URL(u).hostname.toLowerCase(); } catch { return ''; } };
const excluded = (c, ...urls) => urls.some(u => { const h = hostOf(u); return h && (c.excluded || []).some(x => h === x || h.endsWith('.' + x)); });
const extOf = s => (/\.([a-z0-9]{1,8})$/i.exec(s || '')?.[1] || '').toLowerCase();
const pathOf = u => { try { return new URL(u).pathname; } catch { return ''; } };

async function cookieFor(url) {
  try {
    const all = await chrome.cookies.getAll({ url });
    return all.sort((a, b) => b.path.length - a.path.length).map(c => `${c.name}=${c.value}`).join('; ');
  } catch { return ''; }
}

async function send(d) {
  return app('ext.capture', { userAgent: navigator.userAgent, cookie: await cookieFor(d.url), ...d });
}

/* ---------- taking over downloads ---------- */

let bypassUntil = 0;
const posts = new Map(); // addresses that were requested with POST cannot be fetched again

chrome.webRequest.onBeforeRequest.addListener(d => {
  if (d.method === 'POST') {
    posts.set(d.url, Date.now());
    if (posts.size > 200) for (const [u, t] of posts) if (Date.now() - t > 60000) posts.delete(u);
  } else posts.delete(d.url);
}, { urls: ['http://*/*', 'https://*/*'], types: ['main_frame', 'sub_frame', 'other'] });

async function wanted(item, url) {
  if (item.byExtensionId || item.incognito || !/^https?:/.test(url)) return false;
  if (Date.now() < bypassUntil || posts.has(url)) return false;
  const c = await config();
  if (!c.capture || excluded(c, url, item.referrer)) return false;
  if (!c.exts.includes(extOf(item.filename)) && !c.exts.includes(extOf(pathOf(url)))) return false;
  const bytes = item.fileSize > 0 ? item.fileSize : item.totalBytes;
  return !(c.minKB > 0 && bytes > 0 && bytes < c.minKB * 1024);
}

// Chrome waits for suggest() before it saves anything, so if the app cannot
// take the download it simply continues in the browser.
chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
  (async () => {
    const url = item.finalUrl || item.url;
    try {
      if (!await wanted(item, url)) return suggest();
      await send({ url, fileName: item.filename, mime: item.mime, size: Math.max(0, item.fileSize, item.totalBytes), referer: item.referrer, pageUrl: item.referrer });
    } catch (e) {
      console.warn('Kept in the browser:', e.message);
      return suggest();
    }
    try { await chrome.downloads.cancel(item.id); } catch { /* already finished */ }
    suggest();
    chrome.downloads.erase({ id: item.id }).catch(() => {});
  })();
  return true;
});

/* ---------- finding videos ---------- */

const tabs = new Map(); // tab id -> media the page loaded, each with the time it was seen
const restored = chrome.storage.session.get('tabs').then(s => { for (const [k, v] of Object.entries(s.tabs || {})) if (!tabs.has(+k)) tabs.set(+k, v); });
const remember = () => chrome.storage.session.set({ tabs: Object.fromEntries(tabs) }).catch(() => {});
// YouTube does not allow downloads, so nothing is offered for its videos.
const noVideo = /(^|\.)(youtube\.com|youtu\.be|youtube-nocookie\.com|googlevideo\.com)$/;

chrome.webRequest.onResponseStarted.addListener(d => {
  if (d.tabId < 0 || d.statusCode >= 400 || noVideo.test(hostOf(d.url)) || noVideo.test(hostOf(d.initiator))) return;
  const h = Object.fromEntries((d.responseHeaders || []).map(x => [x.name.toLowerCase(), x.value || '']));
  const type = (h['content-type'] || '').split(';')[0].trim().toLowerCase(), ext = extOf(pathOf(d.url));
  if (ext === 'm3u8' || /mpegurl/.test(type)) return void addStream(d);
  if (!/^(video|audio)\//.test(type) || type === 'video/mp2t' || ['ts', 'm4s', 'aac'].includes(ext)) return;
  const total = +(/\/(\d+)$/.exec(h['content-range'] || '')?.[1] || h['content-length'] || 0);
  // Requests made by scripts are mostly small pieces of a stream.
  if (total && total < (d.type === 'media' ? 100e3 : 2e6)) return;
  if (d.type !== 'media' && !total) return;
  addMedia(d, { kind: 'file', mime: type, size: total, label: (type.split('/')[1] || ext).replace('x-', '').toUpperCase() });
}, { urls: ['http://*/*', 'https://*/*'], types: ['media', 'xmlhttprequest', 'other', 'object'] }, ['responseHeaders']);

async function addStream(d) {
  const m = { kind: 'hls', mime: 'application/vnd.apple.mpegurl', size: 0, label: 'Video stream' };
  await restored;
  if (tabs.get(d.tabId)?.some(x => x.url === d.url || x.children?.includes(d.url))) return;
  try {
    const r = await fetch(d.url, { credentials: 'include' });
    const text = await r.text();
    if (r.ok) {
      if (/#EXT-X-STREAM-INF/.test(text)) {
        m.children = [...text.split('\n').map(l => l.trim()).filter(l => l && l[0] !== '#'), ...[...text.matchAll(/URI="([^"]+)"/g)].map(x => x[1])].map(u => new URL(u, r.url).href);
        m.label = 'Video, all qualities';
      } else if (!/#EXT-X-ENDLIST/.test(text) || /#EXT-X-KEY:(?!METHOD=NONE)/.test(text)) return; // live or encrypted
    }
  } catch { /* offered anyway, the app reports the problem */ }
  const list = tabs.get(d.tabId) || [];
  if (list.some(x => x.children?.includes(d.url))) return;
  if (m.children) tabs.set(d.tabId, list.filter(x => !m.children.includes(x.url)));
  addMedia(d, m);
}

async function addMedia(d, m) {
  await restored;
  const list = tabs.get(d.tabId) || [];
  if (list.some(x => x.url === d.url)) return;
  list.push({ ...m, url: d.url, page: d.initiator || '', frame: d.frameId, time: d.timeStamp });
  tabs.set(d.tabId, list.slice(-20));
  remember();
  badge(d.tabId);
}

function badge(tabId) {
  const n = tabs.get(tabId)?.length;
  chrome.action.setBadgeBackgroundColor({ color: '#0b7a72' });
  chrome.action.setBadgeText({ tabId, text: n ? String(n) : '' }).catch(() => {});
}
/** Drops what belonged to the page that was shown before the given time. */
async function forget(tabId, before) {
  await restored;
  const list = (tabs.get(tabId) || []).filter(x => x.time >= before);
  list.length ? tabs.set(tabId, list) : tabs.delete(tabId);
  remember();
  badge(tabId);
}
// Sites that swap videos without loading a new page.
chrome.tabs.onUpdated.addListener((id, c) => { if (c.url) forget(id, Date.now() - 3000); });
chrome.tabs.onRemoved.addListener(id => { if (tabs.delete(id)) remember(); });

/** What the button on a playing video can offer, best choice first. */
async function choices(tab, frameId, v) {
  await restored;
  if (noVideo.test(hostOf(v.page)) || noVideo.test(hostOf(v.src))) return [];
  const list = tabs.get(tab.id) || [], here = list.filter(m => m.frame === frameId), out = [];
  const exact = list.find(m => m.url === v.src);
  if (exact) out.push(exact);
  else if (/^https?:/.test(v.src || '')) out.push({ url: v.src, kind: 'file', mime: 'video/mp4', size: 0, label: 'Video file', page: v.page });
  else out.push(...(here.length ? here : list).filter(m => !m.mime.startsWith('audio/')).reverse());
  return out;
}

/** Page titles carry a count of new messages and the name of the site. */
function cleanTitle(title, page) {
  const t = (title || '').trim().replace(/^\(\d[\d.,]*\+?\)\s*/, '');
  const cut = /^(.+)\s[-|\u2013\u2014\u00b7]\s([^|]+)$/.exec(t), flat = s => s.toLowerCase().replace(/[^a-z0-9]/g, '');
  const site = cut && flat(cut[2]);
  return (site && flat(hostOf(page)).includes(site) ? cut[1] : t).trim() || 'Video';
}

async function sendMedia(m, tab, title) {
  const page = tab?.url || m.page;
  title = cleanTitle(title || tab?.title, page);
  const ext = m.kind !== 'file' ? '.mp4' : '.' + (extOf(pathOf(m.url)) || { 'video/webm': 'webm', 'audio/mpeg': 'mp3', 'audio/mp4': 'm4a', 'audio/ogg': 'ogg' }[m.mime] || 'mp4');
  const d = { url: m.url, kind: m.kind, fileName: title.replace(/[\\/]/g, ' ') + ext, mime: m.mime, size: m.size, referer: m.url === page ? '' : page, pageUrl: page };
  await send(d);
}

/* ---------- right click menu ---------- */

chrome.runtime.onInstalled.addListener(async () => {
  for (const t of await chrome.tabs.query({ url: ['http://*/*', 'https://*/*'] })) // pages that were already open
    chrome.scripting.executeScript({ target: { tabId: t.id, allFrames: true }, files: ['content.js'] }).catch(() => {});
});
chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.removeAll(() => {
    const add = (id, title, contexts) => chrome.contextMenus.create({ id, title, contexts });
    add('link', `Download link with ${NAME}`, ['link']);
    add('media', `Download with ${NAME}`, ['image', 'video', 'audio']);
    add('selection', `Download selected links with ${NAME}`, ['selection']);
    add('all', `Download all links with ${NAME}`, ['page', 'link']);
  });
});

function collect(onlySelected) { // runs inside the page
  const sel = getSelection(), out = [];
  for (const a of document.querySelectorAll('a[href]')) {
    if (/^https?:/.test(a.href) && (!onlySelected || sel.containsNode(a, true))) out.push({ url: a.href, text: (a.textContent || a.title || '').trim().replace(/\s+/g, ' ').slice(0, 200) });
  }
  return out;
}

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  try {
    const page = info.frameUrl || info.pageUrl || tab?.url || '';
    if (info.menuItemId === 'link') return await send({ url: info.linkUrl, referer: page, pageUrl: page });
    if (info.menuItemId === 'media') {
      if (/^https?:/.test(info.srcUrl || '')) return await send({ url: info.srcUrl, referer: page, pageUrl: page });
      await restored;
      const m = (await choices(tab, info.frameId, { src: '', page }))[0];
      if (!m) throw new Error('This video cannot be downloaded.');
      return await sendMedia(m, tab);
    }
    await sendLinks(tab, info.menuItemId === 'selection', info.frameId);
  } catch (e) { complain(tab?.id, e); }
});

async function sendLinks(tab, onlySelected, frameId = 0) {
  const target = onlySelected ? { tabId: tab.id, frameIds: [frameId] } : { tabId: tab.id, allFrames: true };
  const res = await chrome.scripting.executeScript({ target, func: collect, args: [onlySelected] });
  const links = res.flatMap(r => r.result || []).slice(0, 5000);
  if (!links.length) throw new Error('No links were found.');
  const jar = new Map();
  for (const l of links) {
    const key = new URL(l.url).host;
    if (!jar.has(key)) jar.set(key, jar.size < 50 ? await cookieFor(l.url) : '');
    l.cookie = jar.get(key);
  }
  await app('ext.links', { links, referer: tab.url, userAgent: navigator.userAgent });
}

function complain(tabId, e) {
  if (tabId >= 0) chrome.tabs.sendMessage(tabId, { type: 'error', text: explain(e) }, { frameId: 0 }).catch(() => {});
}
const explain = e => /host not found|forbidden|not found/i.test(e.message) ? `The ${NAME} app was not found. Install or start it, then try again.` : e.message;

/* ---------- messages from the page and the popup ---------- */

chrome.runtime.onMessage.addListener((m, sender, reply) => {
  const tab = sender.url?.startsWith(chrome.runtime.getURL('')) ? null : sender.tab; // null for the popup
  const answer = p => { p.then(data => reply({ ok: true, data }), e => reply({ ok: false, error: explain(e) })); return true; };
  if (tab) { // from a page
    if (m.type === 'bypass') bypassUntil = Date.now() + 4000;
    if (m.type === 'hello') forget(tab.id, m.time);
    if (m.type === 'playing') return answer(config().then(async c => c.videoPanel && !excluded(c, tab.url, m.video.page) && (await choices(tab, sender.frameId, m.video)).length > 0));
    if (m.type === 'choices') return answer(choices(tab, sender.frameId, m.video));
    if (m.type === 'get') return answer((async () => { // the page can only pick from the list made here
      const found = (await choices(tab, sender.frameId, m.video)).find(x => x.url === m.url && x.kind === m.kind);
      if (!found) throw new Error('This video is no longer available. Reload the page.');
      await sendMedia(found, tab, m.video.title);
    })());
    return;
  }
  if (m.type === 'popup') return answer((async () => {
    await restored;
    const c = await config(), [t] = await chrome.tabs.query({ active: true, currentWindow: true });
    return { config: c, tab: { id: t?.id, url: t?.url }, media: tabs.get(t?.id) || [], excluded: excluded(c, t?.url) };
  })());
  if (m.type === 'set') return answer(app('ext.set', m.change));
  if (m.type === 'show') return answer(app('ext.show'));
  if (m.type === 'links') return answer(chrome.tabs.get(m.tabId).then(t => sendLinks(t, false)));
  if (m.type === 'getFor') return answer(chrome.tabs.get(m.tabId).then(t => sendMedia(m.media, t)));
});

// A regular hello lets the app show whether the extension is connected.
chrome.alarms.create('hello', { periodInMinutes: 1 });
chrome.alarms.onAlarm.addListener(() => config());
config();
