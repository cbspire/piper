// Runs at document start in every frame, in the world of the page, because it
// has to wrap the timers the page uses. KEY is replaced with a random name.
(() => {
  const w = window, d = document;
  if (w[KEY]) return;

  const LONG = 1500; // ms; slower timers turn carousels, open pop-ups and poll
  const SHORT = 200; // ms; faster timers are animations and debouncing

  const nativeTimeout = w.setTimeout, nativeFrame = w.requestAnimationFrame;
  const now = performance.now.bind(performance);
  const sleep = (ms) => new Promise((ok) => nativeTimeout.call(w, ok, ms));
  // A page that is not painted gets no frames, hence the time limit.
  const frame = () => Promise.race([new Promise((ok) => nativeFrame.call(w, () => nativeFrame.call(w, ok))), sleep(250)]);

  // The clock of the page starts at START, the same instant on both sites, and
  // stops END ms later, however long the page took to load.
  const END = 60000;
  let stopped = false;
  const elapsed = () => (stopped ? END : now());
  const clock = () => Math.floor(START + elapsed());
  const NativeDate = w.Date;
  NativeDate.now = function now() { return clock(); };
  w.Date = new Proxy(NativeDate, {
    construct: (target, args, as) => Reflect.construct(target, args.length ? args : [clock()], as),
    apply: () => new NativeDate(clock()).toString(),
  });
  NativeDate.prototype.constructor = w.Date;
  performance.now = function now() { return elapsed(); };
  Object.defineProperty(performance, 'timeOrigin', { value: START, configurable: true });

  // Slow timers never fire, so that carousels stay on their first slide. The
  // exception is waiting for a selector, which needs the one-shot ones.
  let frozen = false, patient = false;
  const timers = new Map(); // id to a pending timer
  const wrapTimer = (name, once) => {
    const native = w[name];
    w[name] = { [name](handler, delay, ...args) {
      const fn = typeof handler === 'function' ? handler : () => (0, w.eval)(String(handler));
      const timer = { delay: +delay || 0, once, due: false, run: () => fn.apply(w, args) };
      const id = native.call(w, () => {
        if (frozen) return;
        if (timer.delay >= LONG && !(once && patient)) { timer.due = true; return; }
        if (once) timers.delete(id);
        timer.run();
      }, delay);
      timers.set(id, timer);
      return id;
    } }[name];
  };
  wrapTimer('setTimeout', true);
  wrapTimer('setInterval', false);
  for (const name of ['clearTimeout', 'clearInterval']) {
    const native = w[name];
    w[name] = { [name](id) { timers.delete(id); native.call(w, id); } }[name];
  }
  const runTimers = (match) => {
    for (const [id, timer] of [...timers]) {
      if (!timers.has(id) || !match(timer)) continue;
      if (timer.once) { timers.delete(id); w.clearTimeout(id); }
      try { timer.run(); } catch (e) { console.error(e); }
    }
  };
  w.requestAnimationFrame = function requestAnimationFrame(fn) {
    return nativeFrame.call(w, (t) => { if (!frozen) fn(t); });
  };

  // A service worker could answer for the site. The browser has a setting to go
  // around them, but some versions then load an SVG file again for every icon
  // that uses it, and keep as many documents.
  if (w.ServiceWorkerContainer) {
    ServiceWorkerContainer.prototype.register = function register() {
      return Promise.reject(new DOMException('Service workers are not available.', 'SecurityError'));
    };
  }

  // Once held, a video does not start again.
  let held = false;
  const nativePlay = HTMLMediaElement.prototype.play;
  HTMLMediaElement.prototype.play = function play() { return held ? Promise.resolve() : nativePlay.call(this); };

  // Taking a picture beyond the viewport makes Chromium lay the page out at
  // other sizes for a moment. While the shutter is open the page must not react.
  let shutter = false;
  const block = (e) => { if (shutter) e.stopImmediatePropagation(); };
  for (const type of ['resize', 'orientationchange', 'scroll']) w.addEventListener(type, block, true);
  if (w.visualViewport) for (const type of ['resize', 'scroll']) w.visualViewport.addEventListener(type, block, true);
  const nativeMatch = w.matchMedia;
  w.matchMedia = function matchMedia(query) {
    const m = nativeMatch.call(w, query);
    m.addEventListener('change', block, true); // before any listener of the page
    return m;
  };
  for (const name of ['ResizeObserver', 'IntersectionObserver']) {
    const Native = w[name];
    if (!Native) continue;
    w[name] = { [name]: class extends Native {
      constructor(fn, options) { super((entries, o) => { if (!shutter) fn.call(o, entries, o); }, options); }
    } }[name];
  }

  // The same numbers on both sites and at each visit. Each place in the code
  // has its own sequence, because scripts do not always run in the same order.
  // Finding the place is slow: heavy users go on with a shared sequence.
  const next = (state) => {
    state.seed = (state.seed + 0x6d2b79f5) | 0;
    let t = Math.imul(state.seed ^ (state.seed >>> 15), 1 | state.seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const place = () => {
    const limit = Error.stackTraceLimit, prepare = Error.prepareStackTrace;
    Error.stackTraceLimit = 3;
    Error.prepareStackTrace = undefined;
    const line = String(new Error().stack).split('\n')[3] || '';
    Error.stackTraceLimit = limit;
    Error.prepareStackTrace = prepare;
    return line.replace(/^.*[/(]/, '').replace(/\?[^:]*/, ''); // file:line:column
  };
  const sequences = new Map(), common = { seed: 0x9e3779b9 };
  let calls = 0;
  Math.random = function random() {
    if (++calls > 3000) return next(common);
    const key = place();
    let state = sequences.get(key);
    if (!state) {
      let h = 0x811c9dc5;
      for (let i = 0; i < key.length; i++) h = Math.imul(h ^ key.charCodeAt(i), 0x01000193);
      sequences.set(key, state = { seed: h });
    }
    return next(state);
  };

  const roots = () => {
    const out = [d];
    for (let i = 0; i < out.length; i++) {
      for (const el of out[i].querySelectorAll('*')) if (el.shadowRoot) out.push(el.shadowRoot);
    }
    return out;
  };
  const all = (selector) => roots().flatMap((r) => [...r.querySelectorAll(selector)]);
  const documentOf = (f) => { try { return f.contentDocument; } catch { return null; } };
  const childFrames = () => all('iframe, frame').flatMap((f) => {
    try { return f.contentWindow && f.contentWindow[KEY] ? [f.contentWindow[KEY]] : []; } catch { return []; }
  });

  const finishAnimations = () => {
    let n = 0;
    for (const root of roots()) {
      for (const a of root.getAnimations()) {
        if (a.playState === 'finished' || a.playState === 'paused' || a.playState === 'idle') continue;
        n++;
        try {
          if (a.effect.getComputedTiming().endTime === Infinity) a.cancel(); else a.finish();
        } catch { try { a.cancel(); } catch {} }
      }
    }
    return n;
  };

  // Videos show their poster, or else their first frame.
  const stoppedMedia = new WeakSet();
  const stopMedia = async () => {
    const waits = [];
    const event = (m, name) => new Promise((ok) => m.addEventListener(name, ok, { once: true }));
    for (const m of all('video, audio')) {
      m.pause();
      const first = !stoppedMedia.has(m);
      stoppedMedia.add(m);
      if (m.poster) {
        if (first) { m.autoplay = false; if (m.played.length || m.currentTime > 0) m.load(); }
        continue;
      }
      if (first && m.tagName === 'VIDEO' && m.readyState < 2 && m.currentSrc && !m.error && m.preload !== 'none' && inPage(m)) waits.push(event(m, 'loadeddata'));
      if (m.currentTime > 0) { waits.push(event(m, 'seeked')); m.currentTime = 0; }
    }
    for (const s of all('svg')) if (s.pauseAnimations) { s.pauseAnimations(); s.setCurrentTime(0); }
    for (const m of all('marquee')) m.stop();
    if (waits.length) await Promise.race([Promise.all(waits), sleep(2000)]);
  };

  // Whether some of an element is in the page as the picture shows it, and not
  // in the hidden part of a carousel.
  const inPage = (el) => {
    const r = el.getBoundingClientRect(), html = d.documentElement;
    let x0 = Math.max(r.left, 0), x1 = Math.min(r.right, w.innerWidth);
    let y0 = Math.max(r.top, -w.scrollY), y1 = Math.min(r.bottom, html.scrollHeight - w.scrollY);
    if (r.width <= 1 || r.height <= 1 || w.getComputedStyle(el).visibility !== 'visible') return false;
    for (let p = el.parentElement; p && p !== d.body && p !== html; p = p.parentElement) {
      if (w.getComputedStyle(p).overflowX === 'visible') continue;
      const b = p.getBoundingClientRect();
      x0 = Math.max(x0, b.left); x1 = Math.min(x1, b.right); y0 = Math.max(y0, b.top); y1 = Math.min(y1, b.bottom);
    }
    return x1 - x0 >= 1 && y1 - y0 >= 1;
  };

  const hopeless = new WeakSet();
  const styles = new Map(); // id to the sheet and the roots that adopted it
  const removeStyle = (id) => {
    const s = styles.get(id);
    if (!s) return;
    styles.delete(id);
    for (const r of s.roots) r.adoptedStyleSheets = [...r.adoptedStyleSheets].filter((x) => x !== s.sheet);
  };
  const addStyle = (id, css, where) => {
    removeStyle(id);
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(css);
    // Constructed sheets come after all the others and leave the DOM alone.
    for (const r of where) r.adoptedStyleSheets = [...r.adoptedStyleSheets, sheet];
    styles.set(id, { sheet, roots: where });
    return sheet.cssRules.length;
  };

  // Where the content box of a frame starts, relative to its own viewport.
  const frameOffset = (el) => {
    const r = el.getBoundingClientRect(), s = getComputedStyle(el), n = parseFloat;
    return { x: r.x + n(s.borderLeftWidth) + n(s.paddingLeft), y: r.y + n(s.borderTopWidth) + n(s.paddingTop) };
  };

  // "a >>> b" goes through the open shadow root or the frame of a.
  const find = (selector) => {
    let scopes = [{ root: d, x: 0, y: 0 }], found = [];
    selector.split('>>>').forEach((part, i) => {
      if (i > 0) {
        scopes = found.flatMap(({ el, x, y }) => {
          if (el.shadowRoot) return [{ root: el.shadowRoot, x, y }];
          const doc = documentOf(el);
          if (!doc) return [];
          const o = frameOffset(el);
          return [{ root: doc, x: x + o.x, y: y + o.y }];
        });
      }
      const css = part.trim().replace(/::(before|after)$/, '') || '*';
      found = scopes.flatMap(({ root, x, y }) => [...root.querySelectorAll(css)].map((el) => ({ el, x, y })));
    });
    return found;
  };

  // Elements at a point of the viewport, topmost first, through shadow roots
  // and same-origin frames.
  const stack = (root, x, y, out) => {
    for (const el of root.elementsFromPoint(x, y)) {
      if (el.getRootNode() !== root || out.includes(el)) continue;
      if (el.shadowRoot) stack(el.shadowRoot, x, y, out);
      const doc = documentOf(el);
      if (doc) { const o = frameOffset(el); stack(doc, x - o.x, y - o.y, out); }
      out.push(el);
    }
    return out;
  };
  // Position of an element: child indexes from the root, -1 into a shadow
  // root, -2 into a frame. The Go side walks the snapshot with it.
  const pathOf = (el, cache) => {
    if (cache.has(el)) return cache.get(el);
    const parent = el.parentElement;
    let path;
    if (parent) path = [...pathOf(parent, cache), indexOf(el, cache)];
    else {
      const root = el.getRootNode();
      if (root === d) path = [];
      else if (root.host) path = [...pathOf(root.host, cache), -1, indexOf(el, cache)];
      else path = [...pathOf(root.defaultView.frameElement, cache), -2];
    }
    cache.set(el, path);
    return path;
  };
  const indexOf = (el, cache) => {
    const siblings = el.parentNode.children;
    if (!cache.has(siblings)) cache.set(siblings, new Map([...siblings].map((s, i) => [s, i])));
    return cache.get(siblings).get(el);
  };

  const api = {
    async settle() {
      await stopMedia();
      for (let i = 0; i < 4 && finishAnimations() > 0; i++) await frame();
      await Promise.all(childFrames().map((f) => f.settle()));
      await frame();
    },
    // Lets the slow one-shot timers run, those already due at once.
    patience(on) {
      patient = on;
      if (on) runTimers((t) => t.once && t.due);
      childFrames().forEach((f) => f.patience(on));
    },
    hold() { held = true; api.patience(false); childFrames().forEach((f) => f.hold()); },
    // Stops the clock, lets what shows it catch up, and stops everything.
    async freeze() {
      if (frozen) return;
      stopped = true;
      runTimers((t) => t.delay >= SHORT && t.delay < LONG);
      await Promise.all(childFrames().map((f) => f.freeze()));
      await frame();
      frozen = true;
    },

    fonts(ms) { return Promise.race([d.fonts.ready.then(() => true), sleep(ms).then(() => false)]); },
    present(selector) { return find(selector).length > 0; },

    // Returns the selectors that are not valid.
    hide(selectors) {
      const bad = [], good = [];
      for (const s of selectors) { try { d.querySelector(s); good.push(`:is(${s}), :is(${s}) *`); } catch { bad.push(s); } }
      let css = '* { caret-color: transparent !important; }';
      if (good.length) css += `${good.join(', ')} { visibility: hidden !important; }`;
      addStyle('own', `@supports (--piper-own: 1) { ${css} }`, roots());
      childFrames().forEach((f) => f.hide(selectors));
      return bad;
    },

    // Scrolls to the bottom and back. True when it gave up on a page that grows.
    async scroll(maxSteps, maxMs) {
      const el = d.scrollingElement || d.documentElement;
      const go = (y) => w.scrollTo({ top: y, left: 0, behavior: 'instant' });
      const start = now(), first = el.scrollHeight, view = w.innerHeight;
      const limit = Math.max(first * 2, first + 10 * view);
      let gaveUp = false;
      for (let y = 0, steps = 0; ; steps++) {
        if (y + view >= el.scrollHeight) {
          await sleep(200);
          if (y + view >= el.scrollHeight) break;
        }
        if (steps >= maxSteps || now() - start > maxMs || y > limit) { gaveUp = true; break; }
        y += Math.max(100, Math.floor(view * 0.8));
        go(y);
        await frame();
        await sleep(40);
      }
      go(0);
      await frame();
      return gaveUp;
    },
    resetCarousels() {
      for (const el of all('*')) {
        if (el.scrollLeft !== 0 && el !== d.scrollingElement) el.scrollTo({ left: 0, top: el.scrollTop, behavior: 'instant' });
      }
      w.scrollTo({ top: 0, left: 0, behavior: 'instant' });
      childFrames().forEach((f) => f.resetCarousels());
    },

    // Waits for the images the picture shows and returns how many were still
    // loading at the end. Those are not waited for again.
    async images(ms) {
      const left = new Set();
      const wait = all('img').filter((i) => !hopeless.has(i) && (i.currentSrc || i.src || i.srcset) && inPage(i)).map((i) => {
        if (!i.complete && i.loading === 'lazy') i.loading = 'eager';
        left.add(i);
        const loaded = i.complete ? Promise.resolve() : new Promise((ok) => {
          i.addEventListener('load', ok, { once: true });
          i.addEventListener('error', ok, { once: true });
        });
        return loaded.then(() => i.decode()).catch(() => {}).then(() => { left.delete(i); });
      });
      await Promise.race([Promise.all(wait), sleep(ms)]);
      left.forEach((i) => hopeless.add(i));
      return left.size;
    },

    async openShutter() {
      shutter = true;
      addStyle('shutter', '*, ::before, ::after { transition: none !important; }', roots());
      d.documentElement.getBoundingClientRect(); // applies it
      await Promise.all(childFrames().map((f) => f.openShutter()));
    },
    // Between two pictures: responsive images may have switched source.
    async wind() {
      await frame();
      if (all('img').some((i) => !i.complete)) { await api.images(3000); await frame(); }
    },
    async closeShutter() {
      await api.wind();
      removeStyle('shutter');
      await Promise.all(childFrames().map((f) => f.closeShutter()));
      shutter = false;
    },

    async inject(id, css) { const n = addStyle(id, css, [d]); await api.settle(); return n; },
    async restore(id) { removeStyle(id); await api.settle(); },

    rects(selector) {
      return find(selector).filter((f) => f.el.getClientRects().length).map(({ el, x, y }) => {
        const r = el.getBoundingClientRect();
        return { x: r.x + x + w.scrollX, y: r.y + y + w.scrollY, w: r.width, h: r.height };
      });
    },

    // Synchronous on purpose: the page sees neither the scrolling nor the
    // temporary style, because no event or frame runs before both are undone.
    // Points are x, y pairs sorted by y.
    hits(points, max) {
      const x0 = w.scrollX, y0 = w.scrollY, html = d.documentElement;
      const view = Math.min(w.innerHeight, html.clientHeight || w.innerHeight);
      const cache = new Map(), out = [];
      const go = (y) => w.scrollTo({ top: y, left: 0, behavior: 'instant' });
      addStyle('hits', '* { pointer-events: auto !important; }', roots());
      try {
        go(0);
        const origin = html.getBoundingClientRect();
        let at = origin;
        for (const [x, y] of points) {
          if (y + at.y - origin.y >= view) { go(y); at = html.getBoundingClientRect(); }
          const found = stack(d, x + at.x - origin.x, y + at.y - origin.y, []);
          const seen = new Set();
          for (const el of found) {
            seen.add(pathOf((el.ownerSVGElement && el.closest('svg:not(svg svg)')) || el, cache).join('/'));
            if (seen.size >= max) break;
          }
          out.push([...seen]);
        }
      } finally {
        removeStyle('hits');
        w.scrollTo({ top: y0, left: x0, behavior: 'instant' });
      }
      return out;
    },
    info() {
      const r = d.documentElement.getBoundingClientRect();
      return { width: r.width, url: d.URL, title: d.title };
    },
  };

  Object.defineProperty(w, KEY, { value: Object.freeze(api) });
})();
