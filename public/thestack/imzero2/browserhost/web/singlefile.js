// The start of a single-file tab (tabhost's `singlefile`, ADR-0278 Update
// 2026-12-11): the document carries the worker's source and its bundle's
// files in data blocks, and this script hands them to the viewer page as the
// function it looks for. A page opened from disk can start a worker only
// from a blob and can fetch nothing, so the worker is built here and the
// bundle is posted to it.
//
// The link is the served page's: what follows the first `?` of its
// `worker=` parameter is the worker's query; a link without the parameter
// takes the query the file was written with.
"use strict";
globalThis.imzero2EmbeddedWorker = () => {
  // A block is read once and then dropped, so the document does not keep a
  // second copy of what the worker holds.
  const take = (el) => { if (!el) return ""; const text = el.textContent; el.remove(); return text; };
  const block = (id) => take(document.getElementById(id));
  const worker = new Worker(URL.createObjectURL(new Blob([block("imzero2-worker")], { type: "text/javascript" })));
  const link = new URLSearchParams(location.search).get("worker");
  const at = link === null ? -1 : link.indexOf("?");
  const query = link === null ? block("imzero2-query") : at < 0 ? "" : link.slice(at + 1);
  const files = {};
  for (const el of document.querySelectorAll("script[data-imzero2-file]")) files[el.dataset.imzero2File] = take(el);
  worker.postMessage({ kind: "boot", query, files });
  return worker;
};
