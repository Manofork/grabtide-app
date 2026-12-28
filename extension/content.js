'use strict';
(() => {
  if (globalThis.__downloadButton === chrome.runtime.id + chrome.runtime.getManifest().version) return;
  globalThis.__downloadButton = chrome.runtime.id + chrome.runtime.getManifest().version;

  const alive = () => !!chrome.runtime?.id; // false once the extension was updated
  const tell = async m => { try { return await chrome.runtime.sendMessage(m); } catch { return undefined; } };
  if (window === top) tell({ type: 'hello', time: performance.timeOrigin });
  for (const t of ['mousedown', 'click']) addEventListener(t, e => { if (e.altKey && e.isTrusted && alive()) tell({ type: 'bypass' }); }, true);

  let host = null, root, button, menu, notes, target = null, timer = 0;
  const hidden = new WeakSet(), asked = new WeakMap(); // videos the user closed the button on; videos already checked
  const css = `:host{all:initial}*{box-sizing:border-box;font:13px/1.3 "Segoe UI",system-ui,sans-serif}[hidden]{display:none!important}
    .bar{display:flex;box-shadow:0 2px 10px rgba(0,0,0,.35);border-radius:6px;overflow:hidden;width:max-content;margin-left:auto}
    button{border:0;background:#0b7a72;color:#fff;padding:7px 12px;cursor:pointer;text-align:left}button:hover{background:#0d8f86}
    button:focus-visible{outline:2px solid #fff;outline-offset:-3px}button:disabled{opacity:.75;cursor:default}
    .menu{margin:4px 0 0 auto;border-radius:6px;overflow:hidden;box-shadow:0 2px 10px rgba(0,0,0,.35);width:max-content;max-width:320px}.menu button{display:block;width:100%}
    .toast{background:#14211f;color:#fff;padding:10px 14px;border-radius:6px;width:max-content;max-width:320px;margin:4px 0 0 auto}`;

  const make = (tag, cls, text) => { const n = document.createElement(tag); n.className = cls; n.textContent = text; return n; };
  function build() {
    host = document.createElement('div');
    // As a popover it is drawn above full screen players and page dialogs.
    host.popover = 'manual';
    host.style.cssText = 'all:initial;position:fixed;inset:0 auto auto 0;margin:0;border:0;padding:0;background:none;overflow:visible;width:max-content;height:max-content;z-index:2147483647;display:none';
    root = host.attachShadow({ mode: 'closed' });
    const bar = make('div', 'bar', ''), x = make('button', '', '×');
    button = make('button', '', 'Download video');
    x.setAttribute('aria-label', 'Hide this button');
    menu = make('div', 'menu', ''); notes = make('div', '', ''); menu.hidden = true;
    bar.append(button, x); root.append(make('style', '', css), bar, menu, notes);
    // Clicks must not reach the player underneath, which would pause it.
    for (const t of ['click', 'dblclick', 'mousedown', 'mouseup', 'pointerdown', 'pointerup']) host.addEventListener(t, e => e.stopPropagation());
    button.addEventListener('click', e => { if (e.isTrusted) choose(); });
    x.addEventListener('click', e => { if (e.isTrusted && target) { hidden.add(target); menu.hidden = true; place(); } });
  }

  const describe = v => ({ src: v.currentSrc || v.src || '', page: /^https?:/.test(location.href) ? location.href : document.referrer, title: window === top ? document.title : '' });

  const mb = n => n ? ', ' + (n / 1048576).toFixed(1) + ' MB' : '';
  async function choose() {
    if (!menu.hidden) { menu.hidden = true; return place(); }
    const video = describe(target), r = await tell({ type: 'choices', video });
    if (!r?.ok) return toast(r?.error || 'Reload this page to use the button.');
    if (!r.data.length) return toast('This video cannot be downloaded.');
    if (r.data.length === 1) return get(r.data[0], video);
    menu.replaceChildren(...r.data.map(m => {
      const b = make('button', '', m.label + mb(m.size));
      b.addEventListener('click', e => { if (e.isTrusted) { menu.hidden = true; get(m, video); } });
      return b;
    }));
    menu.hidden = false;
    place();
  }
  async function get(m, video) {
    button.disabled = true;
    const r = await tell({ type: 'get', url: m.url, kind: m.kind, video });
    button.disabled = false;
    toast(r?.ok ? 'Sent to the download manager.' : r?.error || 'Reload this page to use the button.');
  }
  function toast(text) {
    if (!host) build();
    const t = make('div', 'toast', text); t.setAttribute('role', 'alert');
    notes.replaceChildren(t);
    show(target);
    setTimeout(() => { t.remove(); place(); }, 5000);
  }

  /* ---- which video is playing ---- */
  const roots = new Set(); // open and closed shadow roots that were found
  const shadow = n => { try { return chrome.dom.openOrClosedShadowRoot(n); } catch { return n.shadowRoot; } };
  function scan(r) {
    for (const n of r.querySelectorAll('*')) {
      if (!n.localName.includes('-') && !n.shadowRoot) continue;
      const s = shadow(n);
      if (s && !roots.has(s)) { roots.add(s); s.addEventListener('playing', onPlay, true); scan(s); }
    }
  }
  const visible = v => { const r = v.getBoundingClientRect(); return r.width >= 160 && r.height >= 90 && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth ? r.width * r.height : 0; };
  function current() {
    let best = null, top = 0;
    for (const r of [document, ...roots]) for (const v of r.querySelectorAll('video')) {
      // Paused players keep their button as long as they have been played.
      if (hidden.has(v) || v.mediaKeys || !(asked.get(v) === true)) continue;
      const score = visible(v) * (v.paused ? 1 : 10);
      if (score > top) { best = v; top = score; }
    }
    return best;
  }
  async function onPlay(e) {
    const v = e.composedPath?.()[0] || e.target;
    if (!(v instanceof HTMLVideoElement) || asked.has(v) || !alive()) return;
    asked.set(v, false);
    const r = await tell({ type: 'playing', video: describe(v) });
    if (!r?.ok || !r.data) { asked.delete(v); return; } // asked again by look(), the video may be found later
    asked.set(v, true);
    if (!timer) {
      timer = setInterval(place, 400);
      addEventListener('scroll', place, { passive: true, capture: true });
      addEventListener('resize', place);
      document.addEventListener('fullscreenchange', () => { if (host?.matches(':popover-open')) host.hidePopover(); place(); });
    }
    place();
  }
  document.addEventListener('playing', onPlay, true);
  function look() { // videos that already play, and players inside web components
    if (!alive()) { clearInterval(looking); clearInterval(timer); host?.remove(); return; }
    if (document.hidden || !document.body) return;
    scan(document);
    for (const r of [document, ...roots]) for (const v of r.querySelectorAll('video')) if (!v.paused && v.readyState > 2 && !asked.has(v)) onPlay({ target: v });
  }
  const looking = setInterval(look, 2000);

  function show(v) {
    if (!host.isConnected) document.documentElement.append(host);
    host.style.display = 'block';
    if (!host.matches(':popover-open')) try { host.showPopover(); } catch { /* the page is being replaced */ }
    const r = v?.isConnected ? v.getBoundingClientRect() : { right: innerWidth, top: 0 };
    const x = Math.max(0, Math.min(innerWidth, r.right) - host.offsetWidth - 10), y = Math.max(0, r.top) + 10;
    host.style.transform = `translate(${x}px,${y}px)`;
  }
  function place() {
    const v = current();
    if (v !== target && menu) menu.hidden = true;
    target = v;
    if (!v) {
      if (host && !notes.firstChild) { if (host.matches(':popover-open')) host.hidePopover(); host.style.display = 'none'; }
      return;
    }
    if (!host) build();
    show(v);
  }

  chrome.runtime.onMessage.addListener(m => { if (m.type === 'error' && window === top) toast(m.text); });
})();
