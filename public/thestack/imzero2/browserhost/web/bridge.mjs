// The in-page FFFI2 bridge of the keelson-wasm-frame-cost trial (ADR-0077
// SD1/SD2): the Go frame producer (public/thestack/imzero2/egui2/demo/wasmspike,
// built for GOOS=js or GOOS=wasip1) writes its command stream to fd 1 and
// reads fetcher replies from fd 0; both are served synchronously by this file
// from the fffi2stub wasm module (rust/fffi2stub). No threads, no
// SharedArrayBuffer: a write is a call into the stub, and the stub's reply is
// already queued when Go's blocking read runs — the "sandwich" order.
//
// Runs under Node and in a browser worker; the host passes the loaded module
// bytes and a `log` sink.

export async function loadStub(stubBytes, tableText, stageW, stageH) {
  const { instance } = await WebAssembly.instantiate(stubBytes, {});
  const ex = instance.exports;
  const stub = {
    ex,
    mem: () => new Uint8Array(ex.memory.buffer),
    push(bytes) {
      const p = ex.stub_alloc(bytes.length);
      this.mem().set(bytes, p);
      const n = ex.stub_consume(bytes.length);
      if (n === 0) return null;
      const r = this.mem().slice(ex.stub_reply_ptr(), ex.stub_reply_ptr() + n);
      ex.stub_reply_clear();
      return r;
    },
    stats() {
      const s = (i) => Number(ex.stub_stat(i));
      return { messages: s(0), bytes: s(1), frames: s(2), fetches: s(3), maxMessage: s(4) };
    },
  };
  const t = new TextEncoder().encode(tableText);
  const p = ex.stub_alloc(t.length);
  stub.mem().set(t, p);
  const k = ex.stub_load_table(t.length);
  if (k === 0xffffffff) throw new Error('fffi2stub: fetch table rejected');
  ex.stub_set_stage(stageW, stageH);
  return stub;
}

// The real Rust host (rust/imzero2 built with --features browser): the
// shared interpreter and egui tessellating into the ADR-0128 mesh wire. Its
// only genuine import is the clock; the JavaScript-binding imports that a few
// dependencies declare are stubbed to throw, since nothing in the measured
// scenes reaches them (graph layouts, the time-range picker's wall clock).
// Slots of the host's host_font export, in its numbering; the same four the
// native hosts take as paths.
export const FONT_SLOTS = ['main', 'mono', 'phosphor', 'fallback'];

// fonts: {main, mono, phosphor, fallback} → bytes (ArrayBuffer or Uint8Array),
// each optional; a tab has no font files, so they cross as bytes before init.
// theme: the IMZERO2_THEME value the Go module is given, optional; the host has
// no environment of its own, so it crosses before init too (ADR-0258).
export async function loadHost(hostBytes, width, height, ppp, onMesh, paceMs, fonts, theme) {
  const module = await WebAssembly.compile(hostBytes);
  const imports = { env: { now_ms: () => performance.now() } };
  for (const i of WebAssembly.Module.imports(module)) {
    if (i.module === 'env' && i.name === 'now_ms') continue;
    imports[i.module] = imports[i.module] || {};
    if (i.kind === 'function') imports[i.module][i.name] = () => { throw new Error(`unwired import ${i.module}.${i.name} (needs wasm-bindgen glue)`); };
  }
  const instance = await WebAssembly.instantiate(module, imports);
  const ex = instance.exports;
  const mem = () => new Uint8Array(ex.memory.buffer);
  for (const [i, slot] of FONT_SLOTS.entries()) {
    if (!fonts || !fonts[slot]) continue;
    const b = new Uint8Array(fonts[slot]);
    const p = ex.host_alloc(b.length);
    mem().set(b, p);
    ex.host_font(i, b.length);
  }
  if (theme && ex.host_theme) {
    const b = new TextEncoder().encode(theme);
    const p = ex.host_alloc(b.length);
    mem().set(b, p);
    ex.host_theme(b.length);
  }
  ex.host_init(width, height, ppp);
  let stepNs = 0n, steps = 0, frames = 0, meshBytes = 0, lastFrameAt = 0;
  const now = () => (typeof process !== 'undefined' && process.hrtime) ? process.hrtime.bigint() : BigInt(Math.round(performance.now() * 1e6));
  return {
    ex,
    push(bytes) {
      const p = ex.host_alloc(bytes.length);
      mem().set(bytes, p);
      ex.host_write(bytes.length);
      return null; // replies come from step()
    },
    // Called when Go blocks on a read with nothing queued: interpret what
    // arrived (a frame, then its fetch, or a lone fetch) and hand back the
    // reply bytes. A rendered frame's mesh goes to onMesh.
    step() {
      const t0 = now();
      const rendered = ex.host_step();
      stepNs += now() - t0; steps++;
      if (rendered) {
        frames++;
        // one wire message at a time, as the carrier would send them
        const count = ex.host_mesh_count();
        for (let i = 0; i < count; i++) {
          const n = ex.host_mesh_len(i);
          meshBytes += n;
          const m = mem().slice(ex.host_mesh_ptr(i), ex.host_mesh_ptr(i) + n);
          if (onMesh) onMesh(m);
        }
        ex.host_mesh_clear();
        // Pacing for a demo: the Go loop runs as fast as it is answered, so
        // a worker that shows frames holds the reply until the frame's slot
        // is over (a spin, since a worker without SharedArrayBuffer cannot
        // sleep). Measurement runs leave paceMs unset.
        if (paceMs) {
          const t = performance.now();
          const wait = lastFrameAt + paceMs - t;
          if (wait > 0) { const until = t + wait; while (performance.now() < until) { /* spin */ } }
          lastFrameAt = performance.now();
        }
      }
      const rn = ex.host_reply_take();
      if (rn === 0) return null;
      return mem().slice(ex.host_reply_ptr(), ex.host_reply_ptr() + rn);
    },
    // One InputEvent as the viewer page encodes it, without the wire prefix.
    input(bytes) {
      const p = ex.host_alloc(bytes.length);
      mem().set(bytes, p);
      return ex.host_input(bytes.length) === 1;
    },
    // One SessionControl as the page encodes it, without the prefix: 1 when
    // the geometry changed (send a fresh hello), 2 when a paste was queued.
    session(bytes) {
      const p = ex.host_alloc(bytes.length);
      mem().set(bytes, p);
      return ex.host_session(bytes.length);
    },
    geometry() { return { width: ex.host_width(), height: ex.host_height(), ppp: ex.host_ppp() }; },
    // Milliseconds after the last pass at which egui asked to run again.
    repaintDelayMs() { return ex.host_repaint_delay_ms(); },
    lastError() { const n = ex.host_last_error(); return new TextDecoder().decode(mem().slice(ex.host_alloc(0), ex.host_alloc(0) + n)); },
    stats() {
      const s = (i) => Number(ex.host_stat(i));
      return { frames: s(0), bytesIn: s(1), lastInterpretUs: s(3), lastTessellateUs: s(4), lastSerializeUs: s(5), lastBodies: s(6), lastBodiesSent: s(7), errors: s(8), framesUnchanged: s(9), lastSentBbox: [10, 11, 12, 13].map((i) => { const b = new DataView(new ArrayBuffer(4)); b.setUint32(0, Number(ex.host_stat(i))); return Number(b.getFloat32(0).toFixed(1)); }), stepMs: Number(stepNs) / 1e6, steps, meshBytes, jsFrames: frames };
    },
  };
}

// A reply queue shared by both shims: fd 1 writes go to the stub, whatever it
// answers is queued for fd 0 reads.
export function makeQueue(stub, log) {
  const q = [];
  let chunks = 0, writeNs = 0n;
  const now = () => (typeof process !== 'undefined' && process.hrtime) ? process.hrtime.bigint() : BigInt(Math.round(performance.now() * 1e6));
  return {
    write(bytes) {
      const t0 = now();
      chunks++;
      const r = stub.push(bytes);
      if (r) q.push(r);
      writeNs += now() - t0;
    },
    read(into) {
      if (q.length === 0 && stub.step) { const r = stub.step(); if (r) q.push(r); }
      if (q.length === 0) return -1; // would block: the protocol never lets this happen
      const r = q[0];
      const n = Math.min(into.length, r.length);
      into.set(r.subarray(0, n));
      if (n < r.length) q[0] = r.subarray(n); else q.shift();
      return n;
    },
    stats() { return { chunks, bridgeMs: Number(writeNs) / 1e6 }; },
    log,
  };
}

// GOOS=js: the `globalThis.fs` object wasm_exec.js routes syscall/js file
// operations through. Only fds 0/1/2 exist.
export function makeJsFs(queue, stderr) {
  const enosys = () => { const e = new Error('not implemented'); e.code = 'ENOSYS'; return e; };
  return {
    constants: { O_WRONLY: -1, O_RDWR: -1, O_CREAT: -1, O_TRUNC: -1, O_APPEND: -1, O_EXCL: -1, O_DIRECTORY: -1 },
    writeSync(fd, buf) { if (fd === 2 || fd === 1 && false) stderr(buf); return buf.length; },
    write(fd, buf, offset, length, position, cb) {
      const b = buf.subarray(offset, offset + length);
      if (fd === 2) { stderr(b); cb(null, length); return; }
      if (fd === 1) { queue.write(b); cb(null, length); return; }
      cb(enosys());
    },
    read(fd, buf, offset, length, position, cb) {
      if (fd !== 0) { cb(enosys()); return; }
      const n = queue.read(buf.subarray(offset, offset + length));
      if (n < 0) { cb(new Error('fd 0 read with no reply queued (the bridge would block)')); return; }
      cb(null, n);
    },
    fstat(fd, cb) { cb(null, { isDirectory: () => false, isFile: () => false, mode: 0o20000 | 0o666, size: 0, dev: 0, ino: 0, nlink: 1, uid: 0, gid: 0, rdev: 0, blksize: 4096, blocks: 0, atimeMs: 0, mtimeMs: 0, ctimeMs: 0 }); },
    open(p, f, m, cb) { cb(enosys()); }, close(fd, cb) { cb(null); }, fsync(fd, cb) { cb(null); },
    readdir(p, cb) { cb(enosys()); }, mkdir(p, m, cb) { cb(enosys()); }, unlink(p, cb) { cb(enosys()); },
    stat(p, cb) { cb(enosys()); }, lstat(p, cb) { cb(enosys()); }, rename(a, b, cb) { cb(enosys()); },
  };
}

// The tab's file tree (ADR-0418, proposed): directories and files held in this
// worker's memory, which is what lets the module's file calls be answered
// synchronously. A directory is {kids}, a file {data, size}; both carry ino,
// name, parent and mtime (ms). A node taken out of the tree has no parent,
// and an open descriptor on it keeps working on bytes nobody else sees.
//
// onChange is told the path of every node that was added, removed, moved or
// written; whoever keeps the tree somewhere durable reads the tree's state
// for that path and stores or forgets it.
export const TREE_NAME_MAX = 255;
export function makeTree() {
  let nextIno = 2, onChange = () => {};
  const root = { ino: 1, kids: new Map(), parent: null, name: '', mtime: Date.now() };
  const nameBytes = new TextEncoder();
  // A name a directory may hold: not empty, not "." or "..", no separator,
  // no NUL, and short enough for one directory entry.
  const validName = (s) => s !== '' && s !== '.' && s !== '..' && !/[/\0]/.test(s) && nameBytes.encode(s).length <= TREE_NAME_MAX;
  const pathOf = (node) => {
    const parts = [];
    for (let n = node; n !== root; n = n.parent) { if (!n.parent) return null; parts.push(n.name); }
    return parts.reverse().join('/');
  };
  const told = (path) => { if (path) onChange(path); };
  const each = (node, fn) => { fn(node); if (node.kids) for (const k of node.kids.values()) each(k, fn); };
  const add = (parent, name, isDir) => {
    const node = { ino: nextIno++, parent, name, mtime: Date.now(), ...(isDir ? { kids: new Map() } : { data: new Uint8Array(0), size: 0 }) };
    parent.kids.set(name, node);
    parent.mtime = node.mtime;
    told(pathOf(node));
    return node;
  };
  const detach = (node) => {
    const path = pathOf(node);
    node.parent.kids.delete(node.name);
    node.parent.mtime = Date.now();
    node.parent = null;
    told(path);
  };
  // move puts node under parent as name, in place of what is there.
  const move = (node, parent, name) => {
    const before = [];
    each(node, (n) => before.push(pathOf(n)));
    const old = parent.kids.get(name);
    if (old) { each(old, (n) => before.push(pathOf(n))); old.parent = null; parent.kids.delete(name); }
    node.parent.kids.delete(node.name);
    node.parent.mtime = parent.mtime = Date.now();
    node.parent = parent; node.name = name;
    parent.kids.set(name, node);
    for (const p of before) told(p);
    each(node, (n) => told(pathOf(n)));
  };
  const changed = (node) => { node.mtime = Date.now(); told(pathOf(node)); };
  // Room for n bytes in a file, grown by doubling.
  const reserve = (node, n) => {
    if (node.data.length >= n) return;
    const grown = new Uint8Array(Math.max(n, node.data.length * 2, 4096));
    grown.set(node.data.subarray(0, node.size));
    node.data = grown;
  };
  const parts = (path) => path.split('/').filter((s) => s !== '');
  const find = (path) => {
    let n = root;
    for (const s of parts(path)) { n = n.kids && n.kids.get(s); if (!n) return undefined; }
    return n;
  };
  // mkdirs returns the directory at path, made with its parents; null where
  // a file is in the way or a name is not one a directory may hold.
  const mkdirs = (path) => {
    let n = root;
    for (const s of parts(path)) {
      if (!n.kids || !validName(s)) return null;
      n = n.kids.get(s) || add(n, s, true);
    }
    return n.kids ? n : null;
  };
  // put stores bytes as the file at path, with its parent directories; false
  // where the path cannot hold a file.
  const put = (path, bytes, mtime) => {
    const p = parts(path), name = p.pop();
    const dir = name === undefined ? null : mkdirs(p.join('/'));
    if (!dir || !validName(name)) return false;
    let node = dir.kids.get(name);
    if (node && node.kids) return false;
    if (!node) node = add(dir, name, false);
    node.data = bytes; node.size = bytes.length;
    changed(node);
    if (mtime) node.mtime = mtime;
    return true;
  };
  // remove takes the node at path out, with all below it.
  const remove = (path) => {
    const node = find(path);
    if (!node || node === root) return false;
    const below = [];
    each(node, (n) => { if (n !== node) below.push(pathOf(n)); });
    detach(node);
    for (const p of below) told(p);
    return true;
  };
  // rename moves the node at from to the free path to; false where from is
  // missing, to is taken, lies below from, or cannot be named.
  const rename = (from, to) => {
    const node = find(from), p = parts(to), name = p.pop();
    if (!node || node === root || name === undefined || !validName(name) || find(to)) return false;
    // Asked of the paths before a directory is made on the way to `to`.
    const own = parts(from);
    if (p.length >= own.length && own.every((s, i) => p[i] === s)) return false;
    const dir = mkdirs(p.join('/'));
    if (!dir) return false;
    move(node, dir, name);
    return true;
  };
  const list = () => {
    const out = [];
    each(root, (n) => { if (n !== root) out.push({ path: pathOf(n), dir: !!n.kids, size: n.kids ? 0 : n.size, mtime: n.mtime }); });
    return out.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
  };
  return { root, validName, pathOf, add, detach, move, changed, reserve, find, mkdirs, put, remove, rename, list,
    onChange(fn) { onChange = fn; } };
}

// The wasi_snapshot_preview1 file and path calls over a tree, for the
// descriptors above fd 2: fd 3 is the tree's root, preopened as "/", which is
// where Go's runtime resolves every absolute path. There are no links and no
// permissions; a path may not leave the root.
function wasiFiles(tree, u8, dv) {
  const ESUCCESS = 0, EBADF = 8, EEXIST = 20, EINVAL = 28, EISDIR = 31, ENAMETOOLONG = 37, ENOENT = 44, ENOTDIR = 54, ENOTEMPTY = 55, ENOTCAPABLE = 76;
  const O_CREAT = 1, O_DIRECTORY = 2, O_EXCL = 4, O_TRUNC = 8, FDFLAG_APPEND = 1;
  const RIGHT_FD_READ = 2n, RIGHT_FD_WRITE = 64n, FILETYPE_DIRECTORY = 3, FILETYPE_REGULAR = 4;
  const PREOPEN = 3;
  const open = new Map([[PREOPEN, { node: tree.root, pos: 0, read: true, write: false, append: false }]]);
  let nextFd = PREOPEN + 1;
  const dec = new TextDecoder(), enc = new TextEncoder();
  const str = (p, n) => dec.decode(u8().subarray(p, p + n));
  // walk resolves path from dir: the node it names (undefined when its last
  // name is free) with the directory that holds, or would hold, it.
  const walk = (dir, path) => {
    let cur = dir, parent = dir.parent, name = dir.name;
    for (const s of path.split('/')) {
      if (s === '' || s === '.') continue;
      if (!cur) return { err: ENOENT };
      if (!cur.kids) return { err: ENOTDIR };
      if (s === '..') {
        if (cur === tree.root) return { err: ENOTCAPABLE };
        cur = cur.parent; parent = cur.parent; name = cur.name;
        continue;
      }
      parent = cur; name = s; cur = cur.kids.get(s);
    }
    return { parent, name, node: cur };
  };
  const at = (fd, p, n) => {
    const e = open.get(fd);
    if (!e) return { err: EBADF };
    if (!e.node.kids) return { err: ENOTDIR };
    return walk(e.node, str(p, n));
  };
  const stat = (out, node) => {
    const d = dv(), t = BigInt(Math.round(node.mtime)) * 1000000n;
    d.setBigUint64(out, 1n, true); d.setBigUint64(out + 8, BigInt(node.ino), true);
    d.setBigUint64(out + 16, 0n, true); d.setUint8(out + 16, node.kids ? FILETYPE_DIRECTORY : FILETYPE_REGULAR);
    d.setBigUint64(out + 24, 1n, true); d.setBigUint64(out + 32, BigInt(node.kids ? 0 : node.size), true);
    d.setBigUint64(out + 40, t, true); d.setBigUint64(out + 48, t, true); d.setBigUint64(out + 56, t, true);
  };
  const iovecs = (iovs, n, fn) => {
    const d = dv(); let total = 0;
    for (let i = 0; i < n; i++) {
      const p = d.getUint32(iovs + i * 8, true), l = d.getUint32(iovs + i * 8 + 4, true);
      const k = fn(p, l);
      total += k;
      if (k < l) break;
    }
    return total;
  };
  const readAt = (e, iovs, n, pos) => iovecs(iovs, n, (p, l) => {
    const k = Math.max(0, Math.min(l, e.node.size - pos));
    u8().set(e.node.data.subarray(pos, pos + k), p);
    pos += k;
    return k;
  });
  const writeAt = (e, iovs, n, pos) => {
    const total = iovecs(iovs, n, (p, l) => {
      tree.reserve(e.node, pos + l);
      // Bytes between the old end and a write past it read as zero.
      if (pos > e.node.size) e.node.data.fill(0, e.node.size, pos);
      e.node.data.set(u8().subarray(p, p + l), pos);
      pos += l;
      e.node.size = Math.max(e.node.size, pos);
      return l;
    });
    tree.changed(e.node);
    return total;
  };
  const file = (fd, forWrite) => {
    const e = open.get(fd);
    if (!e) return { err: EBADF };
    if (e.node.kids) return { err: EISDIR };
    if (forWrite ? !e.write : !e.read) return { err: EBADF };
    return { e };
  };
  return {
    fd_prestat_get(fd, out) {
      if (fd !== PREOPEN) return EBADF;
      dv().setUint8(out, 0); dv().setUint32(out + 4, 1, true);
      return ESUCCESS;
    },
    fd_prestat_dir_name(fd, p, n) {
      if (fd !== PREOPEN) return EBADF;
      if (n < 1) return EINVAL;
      u8()[p] = 0x2f;
      return ESUCCESS;
    },
    path_open(dirFd, _lookup, p, n, oflags, rights, _inheriting, fdflags, outFd) {
      const r = at(dirFd, p, n);
      if (r.err) return r.err;
      let node = r.node;
      if (node) {
        if ((oflags & O_CREAT) && (oflags & O_EXCL)) return EEXIST;
        if ((oflags & O_DIRECTORY) && !node.kids) return ENOTDIR;
      } else {
        if (!(oflags & O_CREAT) || (oflags & O_DIRECTORY)) return ENOENT;
        if (!tree.validName(r.name)) return enc.encode(r.name).length > TREE_NAME_MAX ? ENAMETOOLONG : EINVAL;
        node = tree.add(r.parent, r.name, false);
      }
      const write = (rights & RIGHT_FD_WRITE) !== 0n;
      if (node.kids && (write || (oflags & O_TRUNC))) return EISDIR;
      if ((oflags & O_TRUNC) && node.size > 0) { node.size = 0; tree.changed(node); }
      const fd = nextFd++;
      open.set(fd, { node, pos: 0, read: (rights & RIGHT_FD_READ) !== 0n, write, append: (fdflags & FDFLAG_APPEND) !== 0 });
      dv().setUint32(outFd, fd, true);
      return ESUCCESS;
    },
    fd_close(fd) {
      if (fd === PREOPEN || !open.delete(fd)) return EBADF;
      return ESUCCESS;
    },
    fd_read(fd, iovs, n, nr) {
      const { e, err } = file(fd, false);
      if (err) return err;
      const k = readAt(e, iovs, n, e.pos);
      e.pos += k;
      dv().setUint32(nr, k, true);
      return ESUCCESS;
    },
    fd_pread(fd, iovs, n, offset, nr) {
      const { e, err } = file(fd, false);
      if (err) return err;
      dv().setUint32(nr, readAt(e, iovs, n, Number(offset)), true);
      return ESUCCESS;
    },
    fd_write(fd, iovs, n, nw) {
      const { e, err } = file(fd, true);
      if (err) return err;
      if (e.append) e.pos = e.node.size;
      const k = writeAt(e, iovs, n, e.pos);
      e.pos += k;
      dv().setUint32(nw, k, true);
      return ESUCCESS;
    },
    fd_pwrite(fd, iovs, n, offset, nw) {
      const { e, err } = file(fd, true);
      if (err) return err;
      dv().setUint32(nw, writeAt(e, iovs, n, Number(offset)), true);
      return ESUCCESS;
    },
    fd_seek(fd, offset, whence, out) {
      const e = open.get(fd);
      if (!e) return EBADF;
      const base = whence === 0 ? 0 : whence === 1 ? e.pos : whence === 2 ? (e.node.kids ? 0 : e.node.size) : -1;
      const pos = base + Number(offset);
      if (base < 0 || pos < 0) return EINVAL;
      e.pos = pos;
      dv().setBigUint64(out, BigInt(pos), true);
      return ESUCCESS;
    },
    fd_sync(fd) { return open.has(fd) ? ESUCCESS : EBADF; },
    fd_fdstat_get(fd, out) {
      const e = open.get(fd);
      if (!e) return EBADF;
      const d = dv();
      d.setUint8(out, e.node.kids ? FILETYPE_DIRECTORY : FILETYPE_REGULAR);
      d.setUint16(out + 2, e.append ? FDFLAG_APPEND : 0, true);
      d.setBigUint64(out + 8, 0xffffffffffffffffn, true); d.setBigUint64(out + 16, 0xffffffffffffffffn, true);
      return ESUCCESS;
    },
    fd_fdstat_set_flags(fd, flags) {
      const e = open.get(fd);
      if (!e) return EBADF;
      e.append = (flags & FDFLAG_APPEND) !== 0;
      return ESUCCESS;
    },
    fd_fdstat_set_rights(fd) { return open.has(fd) ? ESUCCESS : EBADF; },
    fd_filestat_get(fd, out) {
      const e = open.get(fd);
      if (!e) return EBADF;
      stat(out, e.node);
      return ESUCCESS;
    },
    fd_filestat_set_size(fd, size) {
      const { e, err } = file(fd, true);
      if (err) return err;
      const n = Number(size);
      tree.reserve(e.node, n);
      if (n > e.node.size) e.node.data.fill(0, e.node.size, n);
      e.node.size = n;
      tree.changed(e.node);
      return ESUCCESS;
    },
    // One entry is 24 bytes and its name; what does not fit is cut, and the
    // caller asks again from the last whole entry's cookie. The listing is
    // taken when a read starts at cookie 0 and kept until the next one.
    fd_readdir(fd, buf, len, cookie, out) {
      const e = open.get(fd);
      if (!e) return EBADF;
      if (!e.node.kids) return ENOTDIR;
      if (cookie === 0n || !e.listing) e.listing = [...e.node.kids.values()].map((k) => ({ ino: k.ino, dir: !!k.kids, name: enc.encode(k.name) }));
      let used = 0;
      for (let i = Number(cookie); i < e.listing.length && used < len; i++) {
        const it = e.listing[i], rec = new Uint8Array(24 + it.name.length), d = new DataView(rec.buffer);
        d.setBigUint64(0, BigInt(i + 1), true); d.setBigUint64(8, BigInt(it.ino), true);
        d.setUint32(16, it.name.length, true); d.setUint8(20, it.dir ? FILETYPE_DIRECTORY : FILETYPE_REGULAR);
        rec.set(it.name, 24);
        const k = Math.min(rec.length, len - used);
        u8().set(rec.subarray(0, k), buf + used);
        used += k;
      }
      dv().setUint32(out, used, true);
      return ESUCCESS;
    },
    path_filestat_get(fd, _lookup, p, n, out) {
      const r = at(fd, p, n);
      if (r.err) return r.err;
      if (!r.node) return ENOENT;
      stat(out, r.node);
      return ESUCCESS;
    },
    path_filestat_set_times(fd, _lookup, p, n, _atim, mtim, fstflags) {
      const r = at(fd, p, n);
      if (r.err) return r.err;
      if (!r.node) return ENOENT;
      tree.changed(r.node);
      if (fstflags & 4) r.node.mtime = Number(mtim / 1000000n);
      return ESUCCESS;
    },
    path_create_directory(fd, p, n) {
      const r = at(fd, p, n);
      if (r.err) return r.err;
      if (r.node) return EEXIST;
      if (!tree.validName(r.name)) return enc.encode(r.name).length > TREE_NAME_MAX ? ENAMETOOLONG : EINVAL;
      tree.add(r.parent, r.name, true);
      return ESUCCESS;
    },
    path_remove_directory(fd, p, n) {
      const r = at(fd, p, n);
      if (r.err) return r.err;
      if (!r.node) return ENOENT;
      if (!r.node.kids) return ENOTDIR;
      if (r.node === tree.root) return EINVAL;
      if (r.node.kids.size > 0) return ENOTEMPTY;
      tree.detach(r.node);
      return ESUCCESS;
    },
    path_unlink_file(fd, p, n) {
      const r = at(fd, p, n);
      if (r.err) return r.err;
      if (!r.node) return ENOENT;
      if (r.node.kids) return EISDIR;
      tree.detach(r.node);
      return ESUCCESS;
    },
    path_rename(oldFd, op, on, newFd, np, nn) {
      const from = at(oldFd, op, on), to = at(newFd, np, nn);
      if (from.err || to.err) return from.err || to.err;
      if (!from.node) return ENOENT;
      if (from.node === tree.root || !to.parent) return EINVAL;
      if (from.node === to.node) return ESUCCESS;
      // A directory cannot move below itself.
      for (let d = to.parent; d; d = d.parent) if (d === from.node) return EINVAL;
      if (to.node) {
        if (!!to.node.kids !== !!from.node.kids) return to.node.kids ? EISDIR : ENOTDIR;
        if (to.node.kids && to.node.kids.size > 0) return ENOTEMPTY;
      } else if (!tree.validName(to.name)) return enc.encode(to.name).length > TREE_NAME_MAX ? ENAMETOOLONG : EINVAL;
      tree.move(from.node, to.parent, to.name);
      return ESUCCESS;
    },
    // Nothing in the tree is a link.
    path_readlink(fd, p, n) {
      const r = at(fd, p, n);
      if (r.err) return r.err;
      return r.node ? EINVAL : ENOENT;
    },
  };
}

// GOOS=wasip1: the wasi_snapshot_preview1 imports Go's runtime needs, with
// fd 0/1 on the queue and fd 2 on the log. With a tree (makeTree) the module
// has that as its file system, rooted at "/"; without one it has none.
// env: "NAME=value" strings the module sees as its environment (Go's
// os.Getenv; the ADR-0009 registry reads its variables from there).
// local, when given, answers a request without the network: for a URL it
// returns the body's bytes, null for "no such file" (a 404), or undefined
// for a URL that is not its own, which then goes out as any other.
// The tree's calls answer ENOSYS, as without one, until serveFiles is called:
// a module that does not ask for files has none.
export function makeWasi(queue, stderr, argv, env = [], local = undefined, tree = undefined) {
  let mem;
  const u8 = () => new Uint8Array(mem.buffer);
  const dv = () => new DataView(mem.buffer);
  const all = tree ? wasiFiles(tree, u8, dv) : null;
  let files = null;
  const ESUCCESS = 0, EAGAIN = 6, EBADF = 8, ENOSYS = 52;
  const enc = new TextEncoder();
  const args = argv.map((a) => enc.encode(a + '\0'));
  const envs = env.map((e) => enc.encode(e + '\0'));
  const nowNs = () => (typeof process !== 'undefined' && process.hrtime) ? process.hrtime.bigint() : BigInt(Math.round(performance.now() * 1e6));
  const imports = {
    args_sizes_get(pc, pb) { dv().setUint32(pc, args.length, true); dv().setUint32(pb, args.reduce((s, a) => s + a.length, 0), true); return ESUCCESS; },
    args_get(argvp, buf) { let off = buf; for (let i = 0; i < args.length; i++) { dv().setUint32(argvp + 4 * i, off, true); u8().set(args[i], off); off += args[i].length; } return ESUCCESS; },
    environ_sizes_get(pc, pb) { dv().setUint32(pc, envs.length, true); dv().setUint32(pb, envs.reduce((s, a) => s + a.length, 0), true); return ESUCCESS; },
    environ_get(envp, buf) { let off = buf; for (let i = 0; i < envs.length; i++) { dv().setUint32(envp + 4 * i, off, true); u8().set(envs[i], off); off += envs[i].length; } return ESUCCESS; },
    clock_time_get(id, prec, out) { const t = id === 0 ? BigInt(Date.now()) * 1000000n : nowNs(); dv().setBigUint64(out, t, true); return ESUCCESS; },
    // One call to the browser fills at most 65536 bytes.
    random_get(p, n) { for (let o = 0; o < n; o += 65536) crypto.getRandomValues(u8().subarray(p + o, p + Math.min(n, o + 65536))); return ESUCCESS; },
    proc_exit(code) { throw { wasiExit: code }; },
    sched_yield() { return ESUCCESS; },
    // Go's runtime sleeps and waits on timers through poll_oneoff. Only clock
    // subscriptions are honoured: the shortest one is slept for (Atomics.wait
    // where a SharedArrayBuffer exists, a spin otherwise) and reported as the
    // single event. An fd subscription cannot be served here (fd 0 is never
    // "readable" ahead of the protocol), so it is reported ready at once.
    poll_oneoff(inp, out, n, nev) {
      const d = dv();
      let best = -1, bestNs = 0n, events = 0;
      for (let i = 0; i < n; i++) {
        const sub = inp + i * 48;
        const tag = d.getUint8(sub + 8);
        if (tag === 0) {
          const timeout = d.getBigUint64(sub + 24, true);
          const flags = d.getUint16(sub + 40, true);
          const rel = (flags & 1) ? timeout - nowNs() : timeout;
          if (best < 0 || rel < bestNs) { best = i; bestNs = rel; }
        }
      }
      if (best >= 0) {
        const ms = Number(bestNs) / 1e6;
        if (ms > 0) {
          if (typeof SharedArrayBuffer !== 'undefined') { Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms); }
          else { const t = performance.now() + ms; while (performance.now() < t) { /* spin */ } }
        }
      }
      for (let i = 0; i < n; i++) {
        const sub = inp + i * 48, tag = d.getUint8(sub + 8);
        if (tag === 0 && i !== best) continue;
        const ev = out + events * 32;
        d.setBigUint64(ev, d.getBigUint64(sub, true), true);
        d.setUint16(ev + 8, 0, true);
        d.setUint8(ev + 10, tag);
        d.setBigUint64(ev + 16, 0n, true);
        d.setUint16(ev + 24, 0, true);
        events++;
      }
      d.setUint32(nev, events, true);
      return ESUCCESS;
    },
    fd_close(fd) { return files && fd > 2 ? files.fd_close(fd) : ESUCCESS; },
    fd_fdstat_get(fd, out) { if (fd > 2) return files ? files.fd_fdstat_get(fd, out) : EBADF; const d = dv(); d.setUint8(out, 2); d.setUint16(out + 2, 0, true); d.setBigUint64(out + 8, 0n, true); d.setBigUint64(out + 16, 0n, true); return ESUCCESS; },
    fd_fdstat_set_flags(fd, flags) { return files && fd > 2 ? files.fd_fdstat_set_flags(fd, flags) : ESUCCESS; },
    // The root is announced whether or not the tree is served yet: Go's
    // runtime lists the preopened directories once, when it starts.
    fd_prestat_get(fd, out) { return all ? all.fd_prestat_get(fd, out) : EBADF; },
    fd_prestat_dir_name(fd, p, n) { return all ? all.fd_prestat_dir_name(fd, p, n) : EBADF; },
    fd_write(fd, iovs, n, nw) {
      if (files && fd > 2) return files.fd_write(fd, iovs, n, nw);
      const d = dv(); let total = 0;
      for (let i = 0; i < n; i++) {
        const p = d.getUint32(iovs + i * 8, true), l = d.getUint32(iovs + i * 8 + 4, true);
        const b = u8().subarray(p, p + l);
        if (fd === 2) stderr(b);
        else if (fd === 1) queue.write(b);
        else return EBADF;
        total += l;
      }
      d.setUint32(nw, total, true); return ESUCCESS;
    },
    fd_read(fd, iovs, n, nr) {
      if (files && fd > 2) return files.fd_read(fd, iovs, n, nr);
      if (fd !== 0) return EBADF;
      const d = dv(); let total = 0;
      for (let i = 0; i < n; i++) {
        const p = d.getUint32(iovs + i * 8, true), l = d.getUint32(iovs + i * 8 + 4, true);
        const k = queue.read(u8().subarray(p, p + l));
        if (k < 0) { if (total === 0) { queue.log('fd_read with no reply queued'); return EAGAIN; } break; }
        total += k;
        if (k < l) break;
      }
      d.setUint32(nr, total, true); return ESUCCESS;
    },
  };
  // The calls that only a descriptor of the tree, or a path under one, can
  // be meant by. On fd 0 to 2 they answer as they do without a tree.
  if (all) {
    for (const name of ['path_open', 'fd_pread', 'fd_pwrite', 'fd_seek', 'fd_sync', 'fd_fdstat_set_rights', 'fd_filestat_get', 'fd_filestat_set_size', 'fd_readdir',
      'path_filestat_get', 'path_filestat_set_times', 'path_create_directory', 'path_remove_directory', 'path_unlink_file', 'path_rename', 'path_readlink']) {
      imports[name] = (fd, ...rest) => (files && (fd > 2 || name.startsWith('path_')) ? files[name](fd, ...rest) : ENOSYS);
    }
  }
  // Anything else Go's runtime imports (file and path calls a program with
  // no filesystem never reaches, links in one that has a tree) answers
  // ENOSYS.
  const seen = new Set();
  const stubbed = new Proxy(imports, {
    get(t, name) {
      if (name in t) return t[name];
      return () => { if (!seen.has(name)) { seen.add(name); queue.log('wasi: ' + String(name) + ' called; answered ENOSYS'); } return ENOSYS; };
    },
  });
  // The module's own host imports (Go `//go:wasmimport env …`): HTTP, which
  // a wasip1 module cannot do itself. The Go side frames a request as
  // method, url, "Name: value" lines and body, each behind a u32 length;
  // the reply is status (0 when the host could not perform it, the message
  // in the header slot), headers and body the same way. Performed with a
  // synchronous XMLHttpRequest, which a worker may issue; a host without
  // one (Node) answers status 0.
  let httpReply = null;
  // The asynchronous path (ADR-0263 Update 2026-10-03): http_start begins a
  // fetch() and returns a handle at once; the reply waits in `pending` until
  // the module collects it, and onSettled (the worker's wake) earns the
  // module a frame to notice. Frames keep coming while a request is out.
  const pending = new Map();
  let nextHandle = 1;
  let onSettled = () => {};
  const audioIn = [];
  // Until the host says where lane messages go, they wait.
  let audioOutEarly = [];
  let onAudioOut = (m) => { audioOutEarly.push(m); };
  const u32 = (b, o) => new DataView(b.buffer, b.byteOffset).getUint32(o, true);
  const field = (b, o) => { const n = u32(b, o); return [b.subarray(o + 4, o + 4 + n), o + 4 + n]; };
  const frame = (status, headers, body) => {
    const h = enc.encode(headers);
    const out = new Uint8Array(12 + h.length + body.length);
    const d = new DataView(out.buffer);
    d.setUint32(0, status, true); d.setUint32(4, h.length, true); out.set(h, 8);
    d.setUint32(8 + h.length, body.length, true); out.set(body, 12 + h.length);
    return out;
  };
  const answered = (url) => {
    const b = local ? local(url) : undefined;
    if (b === undefined) return null;
    return b ? frame(200, 'content-length: ' + b.length, b) : frame(404, '', new Uint8Array());
  };
  const env_imports = {
    http_fetch(reqPtr, n) {
      const req = u8().slice(reqPtr, reqPtr + n);
      let o = 0, method, url, headers, body;
      [method, o] = field(req, o); [url, o] = field(req, o); [headers, o] = field(req, o); [body, o] = field(req, o);
      const dec = new TextDecoder();
      if ((httpReply = answered(dec.decode(url)))) return httpReply.length;
      if (typeof XMLHttpRequest === 'undefined') { httpReply = frame(0, 'no synchronous HTTP in this host', new Uint8Array()); return httpReply.length; }
      try {
        const xhr = new XMLHttpRequest();
        xhr.open(dec.decode(method), dec.decode(url), false);
        xhr.responseType = 'arraybuffer';
        for (const line of dec.decode(headers).split('\n')) {
          const i = line.indexOf(':'); if (i < 0) continue;
          const k = line.slice(0, i).trim();
          if (/^(host|content-length|connection|accept-encoding|user-agent)$/i.test(k)) continue; // the browser owns these
          try { xhr.setRequestHeader(k, line.slice(i + 1).trim()); } catch (_) { /* forbidden header name */ }
        }
        xhr.send(body.length ? body : null);
        const respBody = xhr.response ? new Uint8Array(xhr.response) : new Uint8Array();
        httpReply = frame(xhr.status || 0, xhr.status ? xhr.getAllResponseHeaders().replace(/\r/g, '') : 'network error', respBody);
      } catch (e) {
        httpReply = frame(0, String(e && e.message || e), new Uint8Array());
      }
      return httpReply.length;
    },
    http_take(dst, cap) {
      if (!httpReply) return 0;
      const n = Math.min(cap, httpReply.length);
      u8().set(httpReply.subarray(0, n), dst);
      httpReply = null;
      return n;
    },
    http_start(reqPtr, n) {
      if (typeof fetch === 'undefined') return 0;
      const req = u8().slice(reqPtr, reqPtr + n);
      let o = 0, method, url, headers, body;
      [method, o] = field(req, o); [url, o] = field(req, o); [headers, o] = field(req, o); [body, o] = field(req, o);
      const dec = new TextDecoder();
      const h = nextHandle++;
      const ctl = new AbortController();
      const entry = { ctl, reply: answered(dec.decode(url)) };
      pending.set(h, entry);
      if (entry.reply) { onSettled(); return h; }
      const hdrs = new Headers();
      for (const line of dec.decode(headers).split('\n')) {
        const i = line.indexOf(':'); if (i < 0) continue;
        const k = line.slice(0, i).trim();
        if (/^(host|content-length|connection|accept-encoding|user-agent)$/i.test(k)) continue; // the browser owns these
        try { hdrs.append(k, line.slice(i + 1).trim()); } catch (_) { /* forbidden header name */ }
      }
      const m = dec.decode(method);
      fetch(dec.decode(url), { method: m, headers: hdrs, body: body.length && m !== 'GET' && m !== 'HEAD' ? body : undefined, signal: ctl.signal })
        .then(async (r) => {
          const b = new Uint8Array(await r.arrayBuffer());
          const hs = []; r.headers.forEach((v, k) => hs.push(k + ': ' + v));
          return frame(r.status, hs.join('\n'), b);
        })
        .catch((e) => frame(0, String(e && e.message || e), new Uint8Array()))
        .then((reply) => { if (pending.get(h) === entry) { entry.reply = reply; onSettled(); } });
      return h;
    },
    http_ready(h) {
      const e = pending.get(h);
      return e && e.reply ? e.reply.length : 0;
    },
    http_collect(h, dst, cap) {
      const e = pending.get(h);
      if (!e || !e.reply) return 0;
      const n = Math.min(cap, e.reply.length);
      u8().set(e.reply.subarray(0, n), dst);
      pending.delete(h);
      return n;
    },
    http_abort(h) {
      const e = pending.get(h);
      if (!e) return;
      pending.delete(h);
      e.ctl.abort();
    },
    // The audio lane (ADR-0372 SD4): a worker has no audio device, so the
    // module's lane messages are handed to the host, which posts them to the
    // page; what the page sends back waits in audioIn until the module's
    // audio_pump export reads it with audio_recv. A message that does not
    // fit the module's buffer is dropped: what a device sends is a few
    // integers.
    audio_send(ptr, n) {
      onAudioOut(u8().slice(ptr, ptr + n));
    },
    audio_recv(dst, cap) {
      for (;;) {
        const m = audioIn.shift();
        if (!m) return 0;
        if (m.length > cap) continue;
        u8().set(m, dst);
        return m.length;
      }
    },
  };
  return { imports: stubbed, env: env_imports, setMemory(m) { mem = m; }, serveFiles() { files = all; }, onHttpSettled(fn) { onSettled = fn; }, httpPending: () => pending.size,
    onAudioOut(fn) { onAudioOut = fn; for (const m of audioOutEarly) fn(m); audioOutEarly = []; }, audioPush(bytes) { audioIn.push(bytes); },
    names: (mod) => WebAssembly.Module.imports(mod).map((i) => i.name) };
}

// Builds a complete import object for a module from the shim, one entry per
// import the module declares (a Proxy cannot back WebAssembly.instantiate).
export function wasiImportsFor(module, shim) {
  const o = {}, env = {};
  for (const i of WebAssembly.Module.imports(module)) {
    if (i.module === 'wasi_snapshot_preview1') o[i.name] = shim.imports[i.name];
    else if (i.module === 'env') env[i.name] = (shim.env && shim.env[i.name]) || (() => { throw new Error('unwired host import env.' + i.name); });
  }
  return { wasi_snapshot_preview1: o, env };
}

// Runs one arm. `goBytes` is the Go module, `target` "js" or "wasip1",
// `argv` the wasmspike flags. Resolves with {result, stub, bridge, wallMs}
// once Go exits; the RESULT line is parsed from what Go wrote to fd 2.
export async function runArm({ target, goBytes, stub, argv, log, GoCtor }) {
  const lines = []; let partial = '';
  const stderr = (b) => {
    partial += new TextDecoder().decode(b);
    let i;
    while ((i = partial.indexOf('\n')) >= 0) { const l = partial.slice(0, i); partial = partial.slice(i + 1); lines.push(l); if (log) log(l); }
  };
  const queue = makeQueue(stub, log || (() => {}));
  const t0 = performance.now();
  if (target === 'js') {
    globalThis.fs = makeJsFs(queue, stderr);
    const go = new GoCtor();
    go.argv = ['wasmspike', ...argv];
    go.env = {};
    const exited = new Promise((res) => { go.exit = (code) => res(code); });
    const { instance } = await WebAssembly.instantiate(goBytes, go.importObject);
    go.run(instance);
    await exited;
    // A Go timer still scheduled at exit would call _resume on an exited
    // program (wasm_exec.js throws); drop them.
    for (const id of go._scheduledTimeouts.values()) clearTimeout(id);
    go._scheduledTimeouts.clear();
  } else if (target === 'wasip1') {
    const wasi = makeWasi(queue, stderr, ['wasmspike', ...argv]);
    const module = await WebAssembly.compile(goBytes);
    const instance = await WebAssembly.instantiate(module, wasiImportsFor(module, wasi));
    wasi.setMemory(instance.exports.memory);
    try { instance.exports._start(); } catch (e) { if (!(e && e.wasiExit !== undefined)) throw e; }
  } else {
    throw new Error('unknown target ' + target);
  }
  const wallMs = performance.now() - t0;
  const r = lines.find((l) => l.startsWith('RESULT '));
  return { result: r ? JSON.parse(r.slice(7)) : null, stub: stub.stats(), bridge: queue.stats(), wallMs, lines };
}

// Starts a wasip1 reactor build of the Go module (-buildmode=c-shared, the
// spike's -reactor flag): `_initialize` runs main, which sets the loop up and
// returns; `frame()` then runs one frame per call, so the caller owns the
// cadence and yields between frames — the worker receives input then. The
// result's `frame` returns 0 while the loop runs and 1 once it stopped.
// idlFingerprint reads a module's IDL fingerprint export (ADR-0278 SD6): the
// value the code generator wrote into both halves' enums, or undefined for a
// module built before the export existed.
export function idlFingerprint(exports, name) {
  return typeof exports[name] === 'function' ? BigInt.asUintN(64, BigInt(exports[name]())) : undefined;
}

// checkIdl refuses a Go module and a browser host generated from different
// IDLs, before either runs a frame: the opcodes and reply shapes would not
// line up, and nothing downstream would say so. Two modules that both predate
// the export are let through; one that has it beside one that does not is
// a mixed pair and refused.
export function checkIdl(goFp, hostFp) {
  if (goFp === undefined && hostFp === undefined) return;
  if (goFp !== hostFp) {
    const hex = (v) => (v === undefined ? 'none' : '0x' + v.toString(16).padStart(16, '0'));
    throw new Error(`the Go module (IDL ${hex(goFp)}) and the browser host (IDL ${hex(hostFp)}) come from different generations of the bindings; rebuild the bundle from one tree`);
  }
}

export async function startReactor({ goBytes, stub, argv, log, env, local, tree, onFilesWanted, fonts }) {
  const lines = []; let partial = '';
  const stderr = (b) => {
    partial += new TextDecoder().decode(b);
    let i;
    while ((i = partial.indexOf('\n')) >= 0) { const l = partial.slice(0, i); partial = partial.slice(i + 1); lines.push(l); if (log) log(l); }
  };
  const queue = makeQueue(stub, log || (() => {}));
  // Go runs neither main nor reads argv in a c-shared module: the arguments
  // go NUL-separated into the buffer the module exports, and setup runs the
  // entry the module registered on them (browserhost.SetMain). A module
  // that needs a flag to know it is a reactor (the trial's spike) gets it
  // from the caller's argv.
  const wasi = makeWasi(queue, stderr, ['wasmspike'], env || [], local, tree);
  const module = await WebAssembly.compile(goBytes);
  const instance = await WebAssembly.instantiate(module, wasiImportsFor(module, wasi));
  wasi.setMemory(instance.exports.memory);
  instance.exports._initialize();
  if (stub.ex) checkIdl(idlFingerprint(instance.exports, 'idl_fingerprint'), idlFingerprint(stub.ex, 'host_idl_fingerprint'));
  // A module that serves files to its apps says so before it is set up
  // (ADR-0418, proposed): the tree is filled first, since no file call can wait.
  if (tree && typeof instance.exports.files_wanted === 'function' && instance.exports.files_wanted() === 1) {
    if (onFilesWanted) await onFilesWanted();
    wasi.serveFiles();
  }
  // A module that measures text shapes it with the faces the host draws in
  // (ADR-0419): it is given the bytes the host was given, before it is set
  // up. font_buf answers 0 for a face the module does not take. The buffer
  // is looked up after the call, which may have grown the memory.
  if (fonts && typeof instance.exports.font_buf === 'function') {
    for (const [i, slot] of FONT_SLOTS.entries()) {
      if (!fonts[slot]) continue;
      const b = new Uint8Array(fonts[slot]);
      const at = instance.exports.font_buf(i, b.length) >>> 0;
      if (at) new Uint8Array(instance.exports.memory.buffer).set(b, at);
    }
  }
  const args = new TextEncoder().encode(argv.join('\0'));
  if (args.length > instance.exports.argcap()) throw new Error('reactor: arguments exceed the module\'s buffer');
  new Uint8Array(instance.exports.memory.buffer).set(args, instance.exports.argbuf());
  const ready = instance.exports.setup(args.length);
  if (ready !== 0) throw new Error('reactor: setup did not leave a frame loop (' + ready + ')');
  return {
    frame() { try { return instance.exports.frame(); } catch (e) { if (e && e.wasiExit !== undefined) return 1; throw e; } },
    // A request the module started asynchronously settled: the worker
    // answers with a frame, in which the waiting goroutine collects it.
    onHttpSettled(fn) { wasi.onHttpSettled(fn); },
    // The audio lane: onAudioOut is given each message the module sends
    // toward the device; audioIn queues one from the device and runs the
    // module's pump, which is not a frame. A module built without the lane
    // has no pump, and what is queued for it is never read.
    onAudioOut(fn) { wasi.onAudioOut(fn); },
    audioIn(bytes) {
      if (typeof instance.exports.audio_pump !== 'function') return;
      wasi.audioPush(bytes);
      try { instance.exports.audio_pump(); } catch (e) { if (!(e && e.wasiExit !== undefined)) throw e; }
    },
    lines,
    stats: () => ({ stub: stub.stats(), bridge: queue.stats() }),
  };
}
