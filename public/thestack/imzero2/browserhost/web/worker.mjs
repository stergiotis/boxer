// The worker behind the viewer page's ?worker= mode (ADR-0263): the Go tab
// host (imzero2tab, GOOS=wasip1 as a reactor) and the Rust browser host as
// two wasm modules on this one thread, joined by the fd 0/1 shim in
// bridge.mjs. The worker owns the cadence: it calls the Go module's frame
// export per tick and yields in between, which is when the page's input
// arrives; each rendered frame's wire messages are posted to the page, which
// paints them with the painter it already has.
//
// What the worker runs with is its boot record: a query, and the bundle —
// the directory that holds the two modules, the fonts and whatever the app
// reads beside the page. Started by URL, the worker takes the query from
// its URL and fetches the bundle's files from its own directory. Started
// from a blob, by a page that carries its bundle (tabhost's `singlefile`,
// ADR-0278 Update 2026-12-11), it waits for one `boot` message with the
// query and the files; the bundle then has the base PACKED_BASE, a name
// that resolves nowhere, and a request the module makes under it is
// answered from those files. Nothing below asks which of the two it is,
// but for one thing: a carried bundle has no server, so no /ch/.
//
// Parameters of the query:
//   app=<id>            the registered app to mount (the module's default otherwise)
//   module=<file>       the Go module (default imzero2tab.wasm); host=<file> the
//                       Rust host (default imzero2_browser.wasm); both in the
//                       bundle, or refused
//   env=NAME=value      the module's environment, repeatable; the module keeps
//                       only what a link may set (ADR-0391, tabhost's
//                       admitLinkEnv). CLICKHOUSE_ENDPOINT defaults to <origin>/ch/,
//                       which `imzero2tab serve` proxies, and to nothing for
//                       a carried bundle; BOXER_TAB_BASE is always the
//                       bundle's base, whatever the link says;
//                       IMZERO2_THEME also reaches the Rust host
//   stage=WxH           the initial viewport in points (the page's resize
//                       takes over)
//   fps=, idle=, cadence=continuous   the cadence, see below
//   <slot>Font=<url>    a font slot (main, mono, phosphor, fallback, bold); default
//                       ./fonts/<slot>.ttf, a missing file leaves egui's face;
//                       a URL outside the bundle is refused and the default used
//   log=1               forward the module's stderr to the server (POST ./log);
//                       nothing for a carried bundle
//
// A module that serves files to its apps (tabhost's Services.Files,
// ADR-0418, proposed) gets a file tree, kept in this origin's IndexedDB and shown by
// the page's file manager; see keepFiles below.
//
// This file is served joined with its shim as one script (web.Worker), which
// runs as a module worker and as a classic one: a page opened from disk may
// start only the latter.
//
// The cadence is reactive (ADR-0077 SD6): after each frame the worker asks
// the host how soon egui wants to run again — now for an animation or a
// repaint request, which is also how the Go side asks for one — and sleeps
// until then, at most `idle` ms (default 1000, the heartbeat) and at least
// 1000/`fps` (default 60, the ceiling); input and session messages wake it
// at once. `cadence=continuous` ticks at `fps` regardless.
import { FONT_SLOTS, loadHost, makeTree, startReactor } from './bridge.mjs';

const log = (line) => self.postMessage({ kind: 'log', line });
const PACKED_BASE = 'http://bundle.invalid/';

// What a boot message carries a file as: gzip in base64, as text. Decoded a
// slice at a time, so the binary string atob returns stays small beside the
// result.
const unpack = async (text) => {
  const step = 1 << 20;
  const packed = new Uint8Array(Math.ceil(text.length / 4) * 3);
  let n = 0;
  for (let i = 0; i < text.length; i += step) {
    const s = atob(text.slice(i, i + step));
    for (let j = 0; j < s.length; j++) packed[n++] = s.charCodeAt(j);
  }
  const plain = new Blob([packed.subarray(0, n)]).stream().pipeThrough(new DecompressionStream('gzip'));
  return new Uint8Array(await new Response(plain).arrayBuffer());
};

// The boot record. The handler is set before the first await, so the
// message a page posts right after starting the worker is not lost. Carried
// files are all unpacked here: the module may ask for one synchronously.
const boot = self.location.protocol !== 'blob:'
  ? { query: self.location.search, base: new URL('./', self.location.href).href, files: null }
  : await new Promise((resolve) => {
    self.onmessage = (e) => { if (e.data && e.data.kind === 'boot') resolve(e.data); };
  }).then(async (m) => ({
    query: m.query,
    base: PACKED_BASE,
    files: new Map(await Promise.all(Object.entries(m.files).map(async ([path, text]) => [path, await unpack(text)]))),
  }));
const q = new URLSearchParams(boot.query);
// A URL of the bundle, or null for one that leaves it. A link decides what
// to show, never where code comes from (ADR-0391): the modules and the
// fonts a link names are resolved against the bundle's base and must stay
// on its origin.
const inBundle = (raw) => {
  let u;
  try { u = new URL(raw, boot.base); } catch { return null; }
  return u.origin === new URL(boot.base).origin ? u.href : null;
};
const carriedPath = (url) => decodeURIComponent(new URL(url).pathname.slice(1));
// read is a bundle file's bytes, null where the bundle has none.
const read = boot.files
  ? async (url) => boot.files.get(carriedPath(url)) || null
  : (url) => fetch(url).then((r) => (r.ok ? r.arrayBuffer() : null)).catch(() => null);
// The origin of the server behind a served bundle; a carried bundle has none.
const server = boot.files ? null : new URL(boot.base).origin;
const stage = (q.get('stage') || '1024x600').split('x').map(Number);
const fps = Number(q.get('fps') || '60');
const idleMs = Number(q.get('idle') || '1000');
const continuous = q.get('cadence') === 'continuous';
// `log=1` also posts every line the module writes to fd 2 — the app's
// structured log included — to the page's server (`imzero2tab serve` logs them),
// since a worker's console is out of reach for a headless capture.
const tee = q.get('log') && server ? (line) => { fetch('./log', { method: 'POST', body: line }).catch(() => {}); } : () => {};
const PREFIX_INPUT = 0x02, PREFIX_SESSION = 0x03, PREFIX_AUDIO = 0x05;

// The tab's files (ADR-0418, proposed). The tree lives in this worker's memory, where
// the module's file calls are answered; keepFiles fills it from IndexedDB
// before the module is set up and writes back what changes, a moment after
// it changed, one record per path: {dir, mtime} or {bytes, mtime}. A tab
// that cannot open the database still has its tree, until it closes.
//
// The database is one per origin, and so is shared by every tab of that
// origin; pages opened from disk are one origin to a browser. A tab tells
// the others which paths it stored, and they read those again: the last
// writer of a path wins.
const FILES_DB = 'imzero2-tab-files', FILES_RECORDS = 'files', FILES_SETTLE_MS = 250;
const settled = (request) => new Promise((resolve, reject) => { request.onsuccess = () => resolve(request.result); request.onerror = () => reject(request.error); });
// onStored is called whenever what a page would list has changed.
const keepFiles = async (tree, onStored) => {
  const state = { kept: false, why: '', pending: 0 };
  let db;
  try {
    db = await new Promise((resolve, reject) => {
      const r = indexedDB.open(FILES_DB, 1);
      r.onupgradeneeded = () => r.result.createObjectStore(FILES_RECORDS);
      r.onsuccess = () => resolve(r.result);
      r.onerror = () => reject(r.error);
      r.onblocked = () => reject(new Error('the database is held by an older page'));
    });
  } catch (err) {
    state.why = String(err && err.message || err);
    tree.onChange(() => onStored());
    return state;
  }
  // Changes this tab did not make: read from the database, not stored again.
  let applying = false;
  const apply = (path, record) => {
    applying = true;
    try {
      if (!record) tree.remove(path);
      else if (record.dir) tree.mkdirs(path);
      else tree.put(path, record.bytes, record.mtime);
    } finally { applying = false; }
  };
  const records = () => db.transaction(FILES_RECORDS).objectStore(FILES_RECORDS);
  {
    const from = records();
    const [paths, values] = await Promise.all([settled(from.getAllKeys()), settled(from.getAll())]);
    paths.forEach((path, i) => apply(path, values[i]));
    // Filling a directory dated it now; it is as old as its record says.
    paths.forEach((path, i) => {
      if (values[i] && values[i].dir && values[i].mtime) {
        const node = tree.find(path);
        if (node) node.mtime = values[i].mtime;
      }
    });
  }
  state.kept = true;
  let others = null;
  try {
    others = new BroadcastChannel(FILES_DB);
    others.onmessage = async (e) => {
      const from = records();
      const values = await Promise.all(e.data.map((path) => settled(from.get(path))));
      e.data.forEach((path, i) => apply(path, values[i]));
      onStored();
    };
  } catch { /* a browser without the channel: other tabs see a change when they next start */ }
  const dirty = new Set();
  let timer = null, storing = Promise.resolve();
  const store = async () => {
    const paths = [...dirty];
    dirty.clear();
    try {
      const tx = db.transaction(FILES_RECORDS, 'readwrite'), to = tx.objectStore(FILES_RECORDS);
      for (const path of paths) {
        const node = tree.find(path);
        if (!node) to.delete(path);
        else if (node.kids) to.put({ dir: true, mtime: node.mtime }, path);
        else to.put({ bytes: node.data.slice(0, node.size), mtime: node.mtime }, path);
      }
      await new Promise((resolve, reject) => { tx.oncomplete = resolve; tx.onerror = tx.onabort = () => reject(tx.error); });
      state.why = '';
      if (others) others.postMessage(paths);
    } catch (err) {
      // Kept for the next attempt, which the next change starts: a full
      // disk does not empty by waiting.
      for (const path of paths) dirty.add(path);
      state.why = String(err && err.message || err);
    }
    state.pending = dirty.size;
    onStored();
  };
  tree.onChange((path) => {
    if (applying) return;
    dirty.add(path);
    state.pending = dirty.size;
    clearTimeout(timer);
    timer = setTimeout(() => { storing = storing.then(store); }, FILES_SETTLE_MS);
  });
  return state;
};
// The audio lane message with which the page's device announces itself.
const AUDIO_KIND_DEVICE = 0x81;

const inBundleOrRefuse = (raw, what) => {
  const href = inBundle(raw);
  if (href === null) throw new Error(`refused: the link names ${what} outside the bundle (${raw}); a tab loads code only from its own origin (ADR-0391)`);
  return href;
};

try {
  const fontURL = (slot) => {
    const named = q.get(`${slot}Font`);
    const href = named ? inBundle(named) : null;
    if (named && href === null) log(`worker — refused: the ${slot} font is outside the bundle (${named}); using ./fonts/${slot}.ttf (ADR-0391)`);
    return href || inBundle(`./fonts/${slot}.ttf`);
  };
  const hostURL = inBundleOrRefuse(q.get('host') || './imzero2_browser.wasm', 'the browser host');
  const moduleURL = inBundleOrRefuse(q.get('module') || './imzero2tab.wasm', 'the Go module');
  const [hostBytes, goBytes, ...fontList] = await Promise.all([read(hostURL), read(moduleURL), ...FONT_SLOTS.map((slot) => read(fontURL(slot)))]);
  if (!hostBytes || !goBytes) throw new Error(`the bundle has no ${hostBytes ? moduleURL : hostURL}`);
  // The two modules are held by their instances from here on.
  if (boot.files) for (const url of [hostURL, moduleURL]) boot.files.delete(carriedPath(url));
  const fonts = Object.fromEntries(FONT_SLOTS.map((slot, i) => [slot, fontList[i]]));
  log('worker — fonts: ' + (FONT_SLOTS.filter((s) => fonts[s]).join(', ') || 'egui defaults'));
  // The colour theme is the module's IMZERO2_THEME; the host is told the same.
  const theme = q.getAll('env').filter((e) => e.startsWith('IMZERO2_THEME=')).map((e) => e.slice('IMZERO2_THEME='.length)).pop();
  const stub = await loadHost(hostBytes, stage[0], stage[1], 1.0,
    (m) => self.postMessage({ kind: 'mesh', bytes: m.buffer }, [m.buffer]), undefined, fonts, theme);
  // The hello the carrier would send: the canvas backing size in pixels and
  // the scale. Sent at start and again whenever the page's resize changed
  // the host's geometry.
  const sendHello = () => {
    const g = stub.geometry();
    self.postMessage({ kind: 'hello', hello: { width: Math.round(g.width * g.ppp), height: Math.round(g.height * g.ppp), ppp: g.ppp, codec: 'mesh', cadence: continuous ? 0 : 1 } });
  };
  // wake is set once the reactor runs: anything from the page earns a frame
  let wake = () => {};
  // The tab's files: `files` is how they are kept once the module asked for
  // them, null before and for a module that does not. The page's manager is
  // told what the tree holds whenever that changed, and changes it through
  // fileOp.
  const tree = makeTree();
  let files = null;
  const tellFiles = () => {
    if (!files) return;
    self.postMessage({ kind: 'files', entries: tree.list(), kept: files.kept, why: files.why, pending: files.pending });
    wake();
  };
  const fileOp = (m) => {
    if (!files) return;
    let done = true;
    if (m.op === 'put') done = tree.put(m.path, new Uint8Array(m.bytes), m.mtime);
    else if (m.op === 'mkdir') done = tree.mkdirs(m.path) !== null;
    else if (m.op === 'remove') done = tree.remove(m.path);
    else if (m.op === 'rename') done = tree.rename(m.path, m.to);
    else if (m.op === 'read') {
      const node = tree.find(m.path);
      done = !!node && !node.kids;
      if (done) {
        const bytes = node.data.slice(0, node.size);
        self.postMessage({ kind: 'file', path: m.path, bytes: bytes.buffer }, [bytes.buffer]);
      }
    }
    if (!done) self.postMessage({ kind: 'files-refused', op: m.op, path: m.path });
    tellFiles();
  };
  // The audio lane (ADR-0372 SD4): what the page's device sends goes to the
  // Go module's pump, not to the Rust host, and earns no frame — a played
  // report arrives many times a second while something plays. Only the
  // device's announcement does, so that what the app says about its output
  // is redrawn. Until the reactor runs, messages wait here.
  let audioWaiting = [], audioIn = (bytes) => { audioWaiting.push(bytes); };
  self.onmessage = (e) => {
    const m = e.data;
    if (m.kind === 'files') { fileOp(m); return; }
    if (m.kind !== 'input') return;
    const b = new Uint8Array(m.bytes);
    if (b.length < 2) return;
    if (b[0] === PREFIX_AUDIO) {
      audioIn(b.slice(1));
      if (b[1] === AUDIO_KIND_DEVICE) wake();
      return;
    }
    if (b[0] === PREFIX_INPUT) stub.input(b.subarray(1));
    else if (b[0] === PREFIX_SESSION && stub.session(b.subarray(1)) === 1) sendHello();
    wake();
  };
  sendHello();
  const argv = [];
  if (q.get('app')) argv.push('-app', q.get('app'));
  // The module's environment: every `env=NAME=value` parameter, plus the
  // page's origin as the ClickHouse endpoint unless one is given — the
  // server behind the page proxies /ch/ to ClickHouse (`imzero2tab serve`), which is
  // how the data plane stays same-origin (ADR-0077 SD9). The module drops
  // what a link may not set (ADR-0391); BOXER_TAB_BASE, which that decision
  // reads the page's origin from, is the worker's alone.
  // Without a server there is no proxy, and the app's own default endpoint
  // stands.
  const env = q.getAll('env').filter((e) => !e.startsWith('BOXER_TAB_BASE='));
  if (server && !env.some((e) => e.startsWith('CLICKHOUSE_ENDPOINT='))) env.push(`CLICKHOUSE_ENDPOINT=${server}/ch/`);
  // The bundle's base, which the module resolves paths against (ADR-0299):
  // an applet document named by BOXER_SQLAPPLET_TAB_DOC. In a served bundle
  // the worker sits beside the page.
  env.push(`BOXER_TAB_BASE=${boot.base}`);
  // What the module asks for under a carried bundle's base is answered from
  // its files; undefined leaves a request to the network.
  const local = boot.files ? (url) => (url.startsWith(boot.base) ? boot.files.get(carriedPath(url)) || null : undefined) : undefined;
  const r = await startReactor({ goBytes, stub, argv, env, local, tree, fonts,
    onFilesWanted: async () => {
      files = await keepFiles(tree, tellFiles);
      log('worker — files: ' + (files.kept ? `${tree.list().length} kept in this browser` : 'not kept (' + files.why + ')'));
      tellFiles();
    },
    log: (l) => { tee(l); if (!l.startsWith('{')) log(l); } });
  log('worker — running the application');
  // Lane messages toward the device are wire messages like the mesh's, and
  // the page tells them apart by their prefix.
  r.onAudioOut((msg) => {
    const framed = new Uint8Array(1 + msg.length);
    framed[0] = PREFIX_AUDIO;
    framed.set(msg, 1);
    self.postMessage({ kind: 'mesh', bytes: framed.buffer }, [framed.buffer]);
  });
  // A failure in the lane must not stop the application: it is logged once
  // and the lane goes quiet. After the module has exited nothing is pumped.
  let audioFailed = false;
  audioIn = (bytes) => {
    if (exited || audioFailed) return;
    try { r.audioIn(bytes); } catch (err) { audioFailed = true; log('worker — audio lane stopped: ' + (err && err.message || err)); }
  };
  let frames = 0, timer = null, lastTick = -Infinity, exited = false;
  const minMs = 1000 / fps;
  const schedule = (ms) => { clearTimeout(timer); timer = setTimeout(tick, Math.max(0, ms)); };
  const tick = () => {
    timer = null;
    const early = lastTick + minMs - performance.now();
    if (early > 0) { schedule(early); return; }
    lastTick = performance.now();
    const rc = r.frame();
    frames++;
    if (rc !== 0) { exited = true; log(`worker — the application exited after ${frames} frames`); return; }
    schedule(continuous ? minMs : Math.min(Math.max(stub.repaintDelayMs(), minMs), idleMs));
  };
  wake = () => { if (!exited) schedule(0); };
  r.onHttpSettled(() => wake());
  for (const bytes of audioWaiting) audioIn(bytes);
  audioWaiting = null;
  tick();
} catch (err) {
  log('worker error: ' + (err && err.stack || err));
}
