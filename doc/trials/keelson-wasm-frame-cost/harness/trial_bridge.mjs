// Trial-only bridge helpers for keelson-wasm-frame-cost (moved out of
// production public/thestack/imzero2/browserhost/web/bridge.mjs).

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

export function makeJsFs(queue, stderr) {
  const enosys = () => { const e = new Error('not implemented'); e.code = 'ENOSYS'; return e; };
  return {
    constants: { O_WRONLY: -1, O_RDWR: -1, O_CREAT: -1, O_TRUNC: -1, O_APPEND: -1, O_EXCL: -1, O_DIRECTORY: -1 },
    writeSync(fd, buf) { if (fd === 2) stderr(buf); return buf.length; },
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

export async function runArm({ target, goBytes, stub, argv, log, GoCtor, bridge }) {
  const { makeQueue, makeWasi, wasiImportsFor } = bridge;
  const lines = []; let partial = '';
  const stderrDec = new TextDecoder();
  const stderr = (b) => {
    partial += stderrDec.decode(b, { stream: true });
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
