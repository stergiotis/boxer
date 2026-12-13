// The file manager of a tab that serves files to its apps (tabhost's
// Services.Files, ADR-0418, proposed). The tab's worker holds the files and keeps them
// in the browser's storage; this script is the page's side: it lists them,
// takes files dropped on the page or chosen from the machine, hands one back
// as a download, renames and deletes. It defines the function the viewer page
// calls with its worker, and shows nothing until the worker says the module
// asked for files.
//
// To the worker: {kind: "files", op, path, …} with op put (bytes, mtime),
// mkdir, remove, rename (to) or read. From it: {kind: "files", entries,
// kept, why, pending} whenever the list changed, {kind: "file", path, bytes}
// for a read, and {kind: "files-refused", op, path} for what it did not do.
//
// The page's policy names its inline styles by digest, so everything here is
// styled through element.style and no style element is added.
"use strict";
globalThis.imzero2OnWorker = (worker) => {
  const el = (tag, style, text) => {
    const e = document.createElement(tag);
    Object.assign(e.style, style || {});
    if (text !== undefined) e.textContent = text;
    return e;
  };
  const action = (label, title, run) => {
    const a = el("a", { color: "#6a9fb5", textDecoration: "none", cursor: "pointer", marginRight: "10px" }, label);
    a.href = "#";
    a.title = title;
    a.addEventListener("click", (e) => { e.preventDefault(); run(); });
    return a;
  };
  const send = (op, path, more, transfer) => worker.postMessage({ kind: "files", op, path, ...more }, transfer || []);
  const size = (n) => (n < 1024 ? n + " B" : n < 1048576 ? (n / 1024).toFixed(1) + " KiB" : (n / 1048576).toFixed(1) + " MiB");
  const fromDisk = location.protocol === "file:";

  let state = null, notice = "";
  const link = action("", "the files this tab keeps in the browser", () => { panel.hidden = !panel.hidden; render(); });
  // The corners are rounded for more than looks. Chromium 158 leaves out the
  // part of the canvas an opaque rectangle covers and, for this WebGL
  // canvas, takes that part from the wrong end: a hole as large as the panel
  // opens at the bottom of the canvas (seen in a headless run). A panel that
  // is not a plain rectangle is not taken for a cover.
  const panel = el("div", { position: "fixed", top: "24px", right: "0", width: "min(560px, 100%)", maxHeight: "75%", overflow: "auto", boxSizing: "border-box",
    background: "#181818", color: "#c8c8c8", border: "1px solid #3d5562", borderRadius: "3px", padding: "8px 10px", zIndex: "10" });
  panel.hidden = true;
  const shade = el("div", { position: "fixed", inset: "0", background: "rgba(42, 58, 68, 0.75)", color: "#cfe3ee", display: "none",
    alignItems: "center", justifyContent: "center", fontSize: "16px", pointerEvents: "none", zIndex: "20" }, "Drop to add to this tab's files");
  const picker = el("input", { display: "none" });
  picker.type = "file";
  picker.multiple = true;

  const exists = (path) => state.entries.some((e) => e.path === path);
  // add stores the given [path, File] pairs, asking first when one would
  // take the place of a file that is here.
  const add = async (pairs) => {
    if (!state || pairs.length === 0) return;
    const taken = pairs.map(([path]) => path).filter(exists);
    if (taken.length > 0 && !confirm(`Replace ${taken.length === 1 ? taken[0] : taken.length + " files that are already here"}?`)) return;
    let unread = 0;
    for (const [path, file] of pairs) {
      let bytes;
      try { bytes = await file.arrayBuffer(); } catch { unread++; continue; }
      send("put", path, { bytes, mtime: file.lastModified }, [bytes]);
    }
    const stored = pairs.length - unread;
    notice = stored === 0 ? "" : `${taken.length === pairs.length ? "Replaced" : "Added"} ${pairs.length === 1 ? pairs[0][0] : stored + " files"}.`;
    if (unread > 0) notice += ` The browser did not let this page read ${unread === 1 && pairs.length === 1 ? pairs[0][0] : unread + " of them"}.`;
    panel.hidden = false;
  };
  // A dropped folder comes as an entry to walk; its files keep their path
  // below it. A browser may refuse to read an entry (Chromium does, on a
  // page opened from disk); those are counted in unread.
  const walk = (entry, prefix, out, unread) => new Promise((resolve) => {
    const failed = () => { unread.n++; resolve(); };
    if (entry.isFile) { entry.file((f) => { out.push([prefix + entry.name, f]); resolve(); }, failed); return; }
    if (!entry.isDirectory) { resolve(); return; }
    const reader = entry.createReader(), all = [];
    const more = () => reader.readEntries(async (batch) => {
      if (batch.length > 0) { all.push(...batch); more(); return; }
      // Made here, so that a folder with nothing in it is kept too.
      send("mkdir", prefix + entry.name);
      for (const e of all) await walk(e, prefix + entry.name + "/", out, unread);
      resolve();
    }, failed);
    more();
  });
  const carriesFiles = (e) => e.dataTransfer && Array.from(e.dataTransfer.types || []).includes("Files");
  // Without these a file dropped on the page replaces the tab with it.
  window.addEventListener("dragover", (e) => {
    if (!carriesFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = state ? "copy" : "none";
    if (state) shade.style.display = "flex";
  });
  window.addEventListener("dragleave", (e) => { if (!e.relatedTarget) shade.style.display = "none"; });
  window.addEventListener("drop", async (e) => {
    if (!carriesFiles(e)) return;
    e.preventDefault();
    shade.style.display = "none";
    if (!state) return;
    // Everything is taken from the transfer before the first await: it is
    // empty once the handler has returned. A dropped file is taken as the
    // file it is; only a folder needs its entry.
    const dropped = Array.from(e.dataTransfer.items || []).filter((i) => i.kind === "file")
      .map((i) => ({ file: i.getAsFile(), entry: i.webkitGetAsEntry ? i.webkitGetAsEntry() : null }));
    const pairs = [], unread = { n: 0 };
    for (const d of dropped) {
      if (d.entry && d.entry.isDirectory) await walk(d.entry, "", pairs, unread);
      else if (d.file) pairs.push([d.file.name, d.file]);
    }
    await add(pairs);
    if (unread.n > 0) {
      notice = `The browser did not let this page read ${unread.n} of the dropped folder's entries` + (fromDisk ? "; a page opened from disk may not read a dropped folder. Drop the files themselves, or use Add files…." : ".");
      panel.hidden = false;
      render();
    }
  });
  picker.addEventListener("change", async () => {
    await add(Array.from(picker.files).map((f) => [f.name, f]));
    picker.value = "";
  });

  const render = () => {
    if (!state) return;
    const files = state.entries.filter((e) => !e.dir);
    // Said where it shows without the list open: these files are not safe.
    link.textContent = `Files (${files.length})` + (!state.kept ? " — not kept" : state.why ? " — not saved" : "");
    if (panel.hidden) return;
    panel.replaceChildren();
    const head = el("div", { marginBottom: "6px" });
    head.append(el("b", { marginRight: "12px" }, "This tab's files"),
      action("Add files…", "copy files from this machine into the tab; dropping them on the page does the same", () => picker.click()),
      action("New folder…", "make a folder", () => { const p = prompt("Folder path"); if (p) send("mkdir", p); }),
      action("Close", "hide this list", () => { panel.hidden = true; const c = document.getElementById("screen"); if (c) c.focus(); }));
    panel.append(head);
    if (state.entries.length === 0) panel.append(el("div", { color: "#7a7a7a", margin: "8px 0" }, "Nothing here yet. Drop files on the page, or use Add files…; an app's Open… dialog then lists them, and what an app saves appears here."));
    for (const e of state.entries) {
      const row = el("div", { display: "flex", gap: "8px", alignItems: "baseline", padding: "1px 0" });
      row.append(el("span", { flex: "1 1 auto", overflowWrap: "anywhere", color: e.dir ? "#7a7a7a" : "#e0e0e0" }, e.path + (e.dir ? "/" : "")),
        el("span", { flex: "0 0 auto", color: "#7a7a7a" }, e.dir ? "" : size(e.size)));
      const acts = el("span", { flex: "0 0 auto" });
      if (!e.dir) acts.append(action("Download", "save a copy on this machine", () => send("read", e.path)));
      acts.append(action("Rename…", "give it another path in the tab", () => { const to = prompt("New path", e.path); if (to && to !== e.path) send("rename", e.path, { to }); }),
        action("Delete", "remove it from the tab", () => { if (confirm(`Delete ${e.path}${e.dir ? " and all in it" : ""}?`)) send("remove", e.path); }));
      row.append(acts);
      panel.append(row);
    }
    const kept = state.kept
      ? "Kept in this browser's storage" + (fromDisk ? ", which every page opened from disk in this browser can read" : ", for every tab of this site") + ". The browser may clear it: download what must last."
      : `Not kept: the browser gave no storage (${state.why}). These files last until the tab closes.`;
    const total = files.reduce((n, e) => n + e.size, 0);
    panel.append(el("div", { color: "#7a7a7a", marginTop: "8px" }, `${files.length} file${files.length === 1 ? "" : "s"}, ${size(total)}. ${kept}`));
    const why = /QuotaExceeded/.test(state.why) ? "the browser's storage for this page is full" : state.why;
    const status = state.kept && state.why ? `Could not save: ${why}. Saving is tried again with the next change; download what must last.` : state.pending > 0 ? "Saving…" : notice;
    if (status) panel.append(el("div", { color: state.kept && state.why ? "#d08770" : "#9a9a9a", marginTop: "4px" }, status));
  };

  worker.addEventListener("message", (e) => {
    const m = e.data;
    if (m.kind === "files") {
      if (!state) {
        const bar = document.getElementById("status");
        if (bar) bar.append(" · ", link);
        document.body.append(panel, shade, picker);
      }
      state = m;
      render();
    } else if (m.kind === "file") {
      const url = URL.createObjectURL(new Blob([m.bytes]));
      const a = el("a");
      a.href = url;
      a.download = m.path.split("/").pop();
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 60000);
    } else if (m.kind === "files-refused") {
      const did = { put: "add", mkdir: "make the folder", remove: "delete", rename: "rename", read: "download" }[m.op] || m.op;
      notice = `Could not ${did} ${m.path}` + (m.op === "rename" ? ": the new path is taken, or is not one a file can have." : ".");
      render();
    }
  });
};
