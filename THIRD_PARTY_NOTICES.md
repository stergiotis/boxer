---
type: reference
audience: contributor
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-04-26
---

# Third-Party Notices

This document enumerates third-party software incorporated into boxer
along with its license. It complements the root [LICENSE](LICENSE) and
[NOTICE](NOTICE) files. boxer itself is MIT-licensed; see LICENSE for
the full text.

The categories below correspond to distinct redistribution mechanics:

- **Inline ports** are third-party source files committed directly into
  this repository's tree. Their original license text is reproduced
  verbatim both in the file header and in this document. A whole vendored
  crate (section 1.8) is the same mechanic at a larger grain: its upstream
  licence files travel with it rather than being repeated per file, and a
  `VENDORING.md` beside it records the upstream commit and every local delta.
- **Vendored binary artifacts** are pre-built binaries committed to the
  repository whose source lives elsewhere (or in a sibling directory).
- **Module-level Go dependencies** are pulled by `go.mod` at build time
  and are not redistributed in source form by this repository.
- **Build-time native and Rust dependencies of a shipped artifact**
  (section 4) are neither committed nor resolved by `go.mod`: they are
  built from pinned upstream source, or taken from the build host, and
  placed beside an executable. Their notices travel in the artifact
  rather than in this tree, so this document records what those
  obligations are and which script discharges them.

## 1. Inline ports (committed source)

### 1.1 Justin Talbot -- labeling (MIT)

- File: `public/math/numerical/finddivisions/finddivisions_talbot.go`
- Origin: <https://cran.r-project.org/web/packages/labeling/index.html>
- License: MIT

```
Copyright (c) 2020, Justin Talbot

Permission is hereby granted, free of charge, to any person obtaining
a copy of this software and associated documentation files (the
"Software"), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish,
distribute, sublicense, and/or sell copies of the Software, and to
permit persons to whom the Software is furnished to do so, subject to
the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
```

### 1.2 Stanford University -- labeling exhaustive (BSD-2-Clause)

- File: `public/math/numerical/finddivisions/finddivisions_talbot_legibility_exhaustive.go`
- Origin: <https://github.com/jtalbot/Labeling/blob/master/Layout/Formatters/QuantitativeFormatter.cs>
- License: BSD 2-Clause

```
Copyright (c) 2012, Stanford University
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.
2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE LIABLE FOR
ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES
(INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES;
LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND
ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### 1.3 Leon Sorokin -- uPlot time-axis design (MIT)

- File: `public/math/numerical/timeticks/timeticks_uplot.go`
- Origin: <https://github.com/leeoniya/uPlot> (`src/opts.js`)
- License: MIT
- Scope: the curated tick-step ladder, format-by-bucket convention, and
  multi-row context-label boundary detection follow uPlot's design. The
  Go code is an independent re-implementation written from notes, not a
  line-by-line port. Rollover rows are range-based here (each row groups
  ticks into contiguous runs sharing a boundary value) — a small
  generalisation over uPlot's point-anchored rendering of the same data.

```
The MIT License (MIT)

Copyright (c) 2022 Leon Sorokin

Permission is hereby granted, free of charge, to any person obtaining
a copy of this software and associated documentation files (the
"Software"), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish,
distribute, sublicense, and/or sell copies of the Software, and to
permit persons to whom the Software is furnished to do so, subject to
the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
```

### 1.4 Redpanda Data -- Connect kafka I/O port (Apache-2.0)

- Files: `public/streaming/persisted/kafka/` (entire package directory).
- Origin: <https://github.com/redpanda-data/connect/tree/50aa034a668cc7d03d6acdcf63791fc36906a21c/internal/impl/kafka>
- Pinned commit: `50aa034a668cc7d03d6acdcf63791fc36906a21c` (2026-04-24).
- License: Apache License, Version 2.0.
- Decision record: [ADR-0005](doc/adr/0005-streaming-persisted-kafka-from-connect.md).
- Per-package NOTICE (provenance + modifications log per Apache-2.0 §4.b): [`public/streaming/persisted/kafka/NOTICE`](public/streaming/persisted/kafka/NOTICE).
- Scope: the franz-go (`kgo`) consumer and producer were ported and refactored to boxer style; the Benthos `service` framework dependency was dropped. The sarama variant, schema-registry input/output, Redpanda-specific wrappers, and the RCL-licensed `enterprise/` subdirectory were not ported. Transitive Go module dependencies introduced by this port (`github.com/twmb/franz-go` and submodules — BSD-3-Clause; `github.com/Jeffail/checkpoint` and `github.com/Jeffail/shutdown` — MIT; `github.com/testcontainers/testcontainers-go/modules/redpanda` — MIT, test-only) are tracked under section 3 via `go.mod`.

```
                                 Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/

   TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION

   1. Definitions.

      "License" shall mean the terms and conditions for use, reproduction,
      and distribution as defined by Sections 1 through 9 of this document.

      "Licensor" shall mean the copyright owner or entity authorized by
      the copyright owner that is granting the License.

      "Legal Entity" shall mean the union of the acting entity and all
      other entities that control, are controlled by, or are under common
      control with that entity. For the purposes of this definition,
      "control" means (i) the power, direct or indirect, to cause the
      direction or management of such entity, whether by contract or
      otherwise, or (ii) ownership of fifty percent (50%) or more of the
      outstanding shares, or (iii) beneficial ownership of such entity.

      "You" (or "Your") shall mean an individual or Legal Entity
      exercising permissions granted by this License.

      "Source" form shall mean the preferred form for making modifications,
      including but not limited to software source code, documentation
      source, and configuration files.

      "Object" form shall mean any form resulting from mechanical
      transformation or translation of a Source form, including but
      not limited to compiled object code, generated documentation,
      and conversions to other media types.

      "Work" shall mean the work of authorship, whether in Source or
      Object form, made available under the License, as indicated by a
      copyright notice that is included in or attached to the work
      (an example is provided in the Appendix below).

      "Derivative Works" shall mean any work, whether in Source or Object
      form, that is based on (or derived from) the Work and for which the
      editorial revisions, annotations, elaborations, or other modifications
      represent, as a whole, an original work of authorship. For the purposes
      of this License, Derivative Works shall not include works that remain
      separable from, or merely link (or bind by name) to the interfaces of,
      the Work and Derivative Works thereof.

      "Contribution" shall mean any work of authorship, including
      the original version of the Work and any modifications or additions
      to that Work or Derivative Works thereof, that is intentionally
      submitted to Licensor for inclusion in the Work by the copyright owner
      or by an individual or Legal Entity authorized to submit on behalf of
      the copyright owner. For the purposes of this definition, "submitted"
      means any form of electronic, verbal, or written communication sent
      to the Licensor or its representatives, including but not limited to
      communication on electronic mailing lists, source code control systems,
      and issue tracking systems that are managed by, or on behalf of, the
      Licensor for the purpose of discussing and improving the Work, but
      excluding communication that is conspicuously marked or otherwise
      designated in writing by the copyright owner as "Not a Contribution."

      "Contributor" shall mean Licensor and any individual or Legal Entity
      on behalf of whom a Contribution has been received by Licensor and
      subsequently incorporated within the Work.

   2. Grant of Copyright License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      copyright license to reproduce, prepare Derivative Works of,
      publicly display, publicly perform, sublicense, and distribute the
      Work and such Derivative Works in Source or Object form.

   3. Grant of Patent License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      (except as stated in this section) patent license to make, have made,
      use, offer to sell, sell, import, and otherwise transfer the Work,
      where such license applies only to those patent claims licensable
      by such Contributor that are necessarily infringed by their
      Contribution(s) alone or by combination of their Contribution(s)
      with the Work to which such Contribution(s) was submitted. If You
      institute patent litigation against any entity (including a
      cross-claim or counterclaim in a lawsuit) alleging that the Work
      or a Contribution incorporated within the Work constitutes direct
      or contributory patent infringement, then any patent licenses
      granted to You under this License for that Work shall terminate
      as of the date such litigation is filed.

   4. Redistribution. You may reproduce and distribute copies of the
      Work or Derivative Works thereof in any medium, with or without
      modifications, and in Source or Object form, provided that You
      meet the following conditions:

      (a) You must give any other recipients of the Work or
          Derivative Works a copy of this License; and

      (b) You must cause any modified files to carry prominent notices
          stating that You changed the files; and

      (c) You must retain, in the Source form of any Derivative Works
          that You distribute, all copyright, patent, trademark, and
          attribution notices from the Source form of the Work,
          excluding those notices that do not pertain to any part of
          the Derivative Works; and

      (d) If the Work includes a "NOTICE" text file as part of its
          distribution, then any Derivative Works that You distribute must
          include a readable copy of the attribution notices contained
          within such NOTICE file, excluding those notices that do not
          pertain to any part of the Derivative Works, in at least one
          of the following places: within a NOTICE text file distributed
          as part of the Derivative Works; within the Source form or
          documentation, if provided along with the Derivative Works; or,
          within a display generated by the Derivative Works, if and
          wherever such third-party notices normally appear. The contents
          of the NOTICE file are for informational purposes only and
          do not modify the License. You may add Your own attribution
          notices within Derivative Works that You distribute, alongside
          or as an addendum to the NOTICE text from the Work, provided
          that such additional attribution notices cannot be construed
          as modifying the License.

      You may add Your own copyright statement to Your modifications and
      may provide additional or different license terms and conditions
      for use, reproduction, or distribution of Your modifications, or
      for any such Derivative Works as a whole, provided Your use,
      reproduction, and distribution of the Work otherwise complies with
      the conditions stated in this License.

   5. Submission of Contributions. Unless You explicitly state otherwise,
      any Contribution intentionally submitted for inclusion in the Work
      by You to the Licensor shall be under the terms and conditions of
      this License, without any additional terms or conditions.
      Notwithstanding the above, nothing herein shall supersede or modify
      the terms of any separate license agreement you may have executed
      with Licensor regarding such Contributions.

   6. Trademarks. This License does not grant permission to use the trade
      names, trademarks, service marks, or product names of the Licensor,
      except as required for reasonable and customary use in describing the
      origin of the Work and reproducing the content of the NOTICE file.

   7. Disclaimer of Warranty. Unless required by applicable law or
      agreed to in writing, Licensor provides the Work (and each
      Contributor provides its Contributions) on an "AS IS" BASIS,
      WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
      implied, including, without limitation, any warranties or conditions
      of TITLE, NON-INFRINGEMENT, MERCHANTABILITY, or FITNESS FOR A
      PARTICULAR PURPOSE. You are solely responsible for determining the
      appropriateness of using or redistributing the Work and assume any
      risks associated with Your exercise of permissions under this License.

   8. Limitation of Liability. In no event and under no legal theory,
      whether in tort (including negligence), contract, or otherwise,
      unless required by applicable law (such as deliberate and grossly
      negligent acts) or agreed to in writing, shall any Contributor be
      liable to You for damages, including any direct, indirect, special,
      incidental, or consequential damages of any character arising as a
      result of this License or out of the use or inability to use the
      Work (including but not limited to damages for loss of goodwill,
      work stoppage, computer failure or malfunction, or any and all
      other commercial damages or losses), even if such Contributor
      has been advised of the possibility of such damages.

   9. Accepting Warranty or Additional Liability. While redistributing
      the Work or Derivative Works thereof, You may choose to offer,
      and charge a fee for, acceptance of support, warranty, indemnity,
      or other liability obligations and/or rights consistent with this
      License. However, in accepting such obligations, You may act only
      on Your own behalf and on Your sole responsibility, not on behalf
      of any other Contributor, and only if You agree to indemnify,
      defend, and hold each Contributor harmless for any liability
      incurred by, or claims asserted against, such Contributor by reason
      of your accepting any such warranty or additional liability.

   END OF TERMS AND CONDITIONS

   APPENDIX: How to apply the Apache License to your work.

      To apply the Apache License to your work, attach the following
      boilerplate notice, with the fields enclosed by brackets "[]"
      replaced with your own identifying information. (Don't include
      the brackets!)  The text should be enclosed in the appropriate
      comment syntax for the file format. We also recommend that a
      file or class name and description of purpose be included on the
      same "printed page" as the copyright notice for easier
      identification within third-party archives.

   Copyright [yyyy] [name of copyright owner]

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
```

### 1.5 Joe Neeman -- ojo / graggle patch-theory design (MIT)

- Files: `public/algebraicarch/pushout/pushoutgraph/` (entire subtree).
- Origin (source): <https://github.com/jneem/ojo>.
- Pinned upstream (source): `d24088016cff43ab2d03166d27539a06e96081a6`
  (HEAD as of 2026-05-04). Wayback snapshot:
  <https://web.archive.org/web/20260203233433/https://github.com/jneem/ojo>.
- Origin (companion writing): Joe Neeman's blog series, source repo
  <https://github.com/jneem/jneem.github.io>:
  - <https://jneem.github.io/merging/> — introduces the *graggle* model.
  - <https://jneem.github.io/pijul/> — patch composition and merging.
  - <https://jneem.github.io/pseudo/> — pseudo-edges across deletions.
- Pinned upstream (companion writing): `e709e085ad6a6badd86b79d8ad698ac1e2b1e716`
  (HEAD of `jneem/jneem.github.io` as of 2026-05-04). Wayback snapshots:
  - merging: <https://web.archive.org/web/20260208054945/https://jneem.github.io/merging/>
  - pijul: <https://web.archive.org/web/20260220064237/https://jneem.github.io/pijul/>
  - pseudo: <https://web.archive.org/web/20260221144337/https://jneem.github.io/pseudo/>
- License: MIT (ojo is dual-licensed `Apache-2.0 OR MIT`; boxer elects
  MIT to align with the project's own MIT licence). The companion blog
  posts have no declared licence — they are cited, not redistributed;
  the upstream repo SHA and the Wayback snapshots above provide
  archival pointers without re-hosting.
- Per-package NOTICE: [`public/algebraicarch/pushout/pushoutgraph/NOTICE`](public/algebraicarch/pushout/pushoutgraph/NOTICE).
- Scope: the `pushoutgraph` subtree borrows ojo's conceptual model — the
  *graggle* (graph-of-lines) data structure, which boxer names
  `PushoutGraph`; pseudo-edge bookkeeping
  over deleted regions, the patch-with-placeholder-hashes construction
  scheme, and the apply / unapply / reapply round-trip test pattern.
  The Go code is an independent re-implementation guided by Joe
  Neeman's blog series, not a line-by-line port of ojo's Rust source.
  The package was first authored in a sister project and vendored
  here; see commit `c6b802a` for the vendor record. The companion `pijul` subpackage shells out to the
  Pijul VCS binary; see [`public/algebraicarch/pushout/pijul/EXPLANATION.md`](public/algebraicarch/pushout/pijul/EXPLANATION.md)
  for the conceptual lineage.

```
MIT License

Copyright (c) 2018-2019 Joe Neeman

Permission is hereby granted, free of charge, to any person obtaining
a copy of this software and associated documentation files (the
"Software"), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish,
distribute, sublicense, and/or sell copies of the Software, and to
permit persons to whom the Software is furnished to do so, subject to
the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
```

### 1.6 Grafana Labs -- time-range-picker UX (Apache-2.0)

- Files: `public/thestack/imzero2/egui2/widgets/timerangepicker/` (derivative work).
- Origin: <https://github.com/grafana/grafana> (`packages/grafana-data` +
  `public/app/core/components/TimePicker`).
- Copyright: 2014-2022 Grafana Labs.
- Pinned upstream: `84411794f37db9f70276c6aab54d4f5ec5fd7498` (2022-04-12,
  tag `v7.5.17` -- the last Apache-2.0 release before Grafana's v8.0 switch to
  AGPL-3.0; only pre-switch sources are used).
- Use: the time-range-picker UX shape and default preset labels, ported per
  [ADR-0016](doc/adr/0016-imzero2-time-range-picker.md). Grafana's datemath
  relative-expression grammar is NOT ported (expressions are ClickHouse SQL
  evaluated by `clickhouse-local`).
- Authoritative NOTICE:
  [`.../timerangepicker/NOTICE`](public/thestack/imzero2/egui2/widgets/timerangepicker/NOTICE).
  Per Apache-2.0 section 4 that NOTICE content must accompany redistribution.

### 1.7 Fatih Arslan -- camelcase splitter (MIT)

- File: `public/app/commands/compression/dict.go` (the `splitCamelCase` function).
- Origin: <https://github.com/fatih/camelcase> (MIT).
- Use: case-boundary tokenization of corpus words for compression-dictionary
  building. The ~30-line `Split` algorithm was inlined verbatim (with in-file
  attribution) to avoid a single-function third-party module dependency.

### 1.8 DGriffin91 -- egui_software_backend (MIT OR Apache-2.0)

- Directory: `rust/imzero2/vendor/egui_software_backend/` (the crate and its
  `constify` proc-macro), consumed as a path dependency by the imzero2
  `headless_soft` feature.
- Origin: <https://github.com/DGriffin91/egui_software_backend>, commit
  `1ab06af49887d7c4137570dd885cddc3fa30b4aa` (release 0.0.3, 2026-04-14).
- Use: CPU rasterization of egui frames for the GPU-less headless pixel host,
  replacing `wgpu` + `egui-wgpu`.
- Licence: dual MIT OR Apache-2.0; both texts travel with the directory
  (`LICENSE-MIT`, `LICENSE-APACHE`). boxer elects **MIT**, matching the root
  [LICENSE](LICENSE); the Apache-2.0 text is retained because upstream offers
  it and removing an offered licence is not ours to do.
- Local deltas: the egui pin, four removed optional surfaces, and two methods
  widened to `pub`. Each is listed with its reason in
  [`.../vendor/egui_software_backend/VENDORING.md`](rust/imzero2/vendor/egui_software_backend/VENDORING.md),
  which is also the re-sync procedure.
- Not covered by `scripts/ci/license_gate.sh`: that gate reads a
  `cyclonedx-gomod` SBOM and so sees Go modules only (ADR-0004). Rust
  dependencies are governed by this document.

### 1.9 Volodymyr Agafonkin / CloudMade -- Leaflet map core, ported (BSD-2-Clause)

- Directory: `public/thestack/imzero2/egui2/widgets/portolan/` — a Go port of
  Leaflet's map kernel (coordinate reference systems, projections, geometry
  utilities, view state, gesture handlers and tile pyramid as the milestones of
  ADR-0204 land), re-targeted onto the imzero2 painter lane. Not a vendored
  copy: the code is re-idiomised Go; what is Leaflet's is the algorithms and
  their behaviour, transliterated module by module (the map is in the
  package's `doc.go`).
- Origin: <https://github.com/Leaflet/Leaflet>, commit
  `c96f31a7a350a07cfbc852cf88e6ca69af5f5ec9` (the 2.0.0-alpha.1 line).
- Use: the slippy-map widget; it replaced the `walkers` crate binding
  (ADR-0056) at ADR-0204 M4.
- Licence: BSD-2-Clause; the text travels with the package as
  `LICENSE-leaflet.txt`, and the package comment carries the attribution.
  BSD-2 is compatible with the root [LICENSE](LICENSE) (MIT) — the notice and
  disclaimer are what must be retained, and they are.
- Not covered by `scripts/ci/license_gate.sh` for the same reason as 1.8:
  the port is first-party Go source, not a module dependency.

### 1.10 The winit contributors -- winit (Apache-2.0)

- Directory: `rust/imzero2/vendor/winit/`, which replaces the crates.io
  `winit` for the imzero2 desktop client through `[patch.crates-io]`.
- Origin: <https://github.com/rust-windowing/winit>, release `0.30.13` as
  published on crates.io.
- Use: the windowing library under eframe; carried for a bounded wait on
  Wayland frame callbacks (ADR-0332).
- Licence: Apache-2.0; the text travels with the directory (`LICENSE`).
  Apache-2.0 §4(b) asks that modified files say so: every changed site is
  marked `// boxer delta:`, and the deltas are listed with their reasons in
  [`.../vendor/winit/VENDORING.md`](rust/imzero2/vendor/winit/VENDORING.md),
  which is also the re-sync procedure. Upstream ships no NOTICE file.
- Not covered by `scripts/ci/license_gate.sh`, for the reason given in 1.8.

### 1.12 The fux contributors -- fux-vt (MIT)

- Directory: `rust/imzero2/vendor/fux-vt/`, a path dependency of the
  imzero2 client.
- Origin: <https://github.com/gold-silver-copper/fux>, the `fux-vt` crate at
  commit `03f8d6ce5f8e9617a949def80729d1c09cf9491c` (past release `0.16.0`).
- Use: the VT core of the console widget (ADR-0359).
- Licence: MIT; the text travels with the directory (`LICENSE`). The
  deletions made to it are listed in
  [`.../vendor/fux-vt/VENDORING.md`](rust/imzero2/vendor/fux-vt/VENDORING.md),
  which is also the re-sync procedure.
- Not covered by `scripts/ci/license_gate.sh`, for the reason given in 1.8.

### 1.13 Carmine Paolino -- zapfast, techniques ported (MIT)

- Origin: <https://github.com/crmne/zapfast>, commit
  `421d194fb45530ad0811e2b5d81be8f805c47748`.
- Use: techniques from this egui desktop application, reimplemented in the
  imzero2 host, its IDL, Go widgets and the scene tooling. The ports and
  the rules they follow are in
  [ADR-0363](doc/adr/0363-porting-from-an-end-user-egui-application.md)
  (proposed). No zapfast file is vendored, and zapfast is not a dependency.
- Files: a ported file that follows zapfast's code closely enough to be a
  translation (ADR-0363 §SD2) carries the notice below in its header and
  is listed here:
  - `rust/imzero2/src/imzero2/a11y.rs` (the announcer and the list
    semantics, after zapfast's `announcer.rs` and `ui/list_nav.rs`);
  - `rust/imzero2/imzero2_egui/src/style/selection.rs` (the shared selection
    column, after zapfast's `markup::paint_selectable`).
- Licence: MIT, compatible with the root [LICENSE](LICENSE).

```
MIT License

Copyright (c) 2026 Carmine Paolino

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### 1.14 Rerun Technologies AB -- egui_table (MIT OR Apache-2.0)

- Directory: `rust/imzero2/vendor/egui_table/`, which replaces the crates.io
  `egui_table` for the imzero2 clients through `[patch.crates-io]`.
- Origin: <https://github.com/rerun-io/egui_table>, release `0.10.0` as
  published on crates.io (upstream commit
  `50ce9113cb090b47f00628742c3e4dfcaadb02e7`).
- Use: the table widget behind the etable binding; carried for a fix to its
  scroll offset inside a scrolling parent.
- Licence: dual MIT OR Apache-2.0; both texts travel with the directory
  (`LICENSE-MIT`, `LICENSE-APACHE`, taken from the upstream commit, as the
  published crate omits them). boxer elects **MIT**, matching the root
  [LICENSE](LICENSE). The changed sites are marked `// boxer delta:` and
  listed in
  [`.../vendor/egui_table/VENDORING.md`](rust/imzero2/vendor/egui_table/VENDORING.md),
  which is also the re-sync procedure.
- Not covered by `scripts/ci/license_gate.sh`, for the reason given in 1.8.

## 2. Vendored binary artifacts

### 2.1 h3.wasm -- H3 hierarchical geospatial index (Apache-2.0)

- Artifact: `public/science/geo/h3/internal/h3o_wasm/h3.wasm`
- Built from: `rust/h3bridge/` (MIT OR Apache-2.0, this repository)
- Embeds: the [`h3o`](https://crates.io/crates/h3o) Rust crate by
  HydroniumLabs (Apache-2.0), which is a Rust port of Uber's H3 library.
- Build provenance: the artifact is byte-reproducible from the bridge
  sources. CI enforces parity via `scripts/ci/h3_wasm_parity.sh`, which
  rebuilds the wasm and byte-compares against the committed copy.

When a downstream binary embeds or redistributes this `.wasm` file, that
constitutes binary redistribution of `h3o`. Per Apache-2.0 section 4,
the Apache-2.0 license text plus any upstream NOTICE content from `h3o`
must accompany the redistribution. The `rust/h3bridge` crate itself is
dual-licensed `MIT OR Apache-2.0`, allowing downstream redistributors to
elect either license for the bridge layer; the underlying `h3o`
attribution remains required in either case.

### 2.2 Embedded UI fonts (rust/imzero2)

The imzero2 egui renderer embeds three fonts via `include_bytes!`
(`rust/imzero2/imzero2_egui/src/style/tokens/typography.rs`):

- **IDS Mono** -- `rust/imzero2/assets/fonts/ids-mono/IDSMono-Regular.ttf`.
  SIL Open Font License 1.1, Reserved Font Name "IDS Mono"; Copyright (c) 2026
  Panos Stergiotis and the IDS Mono contributors. License text:
  [`.../ids-mono/LICENSE`](rust/imzero2/assets/fonts/ids-mono/LICENSE).
- **Phosphor** -- `rust/imzero2/assets/fonts/phosphor/Phosphor.ttf`. MIT.
  License text: [`.../phosphor/LICENSE`](rust/imzero2/assets/fonts/phosphor/LICENSE).
- **Iosevka Aile** -- `rust/imzero2/assets/fonts/iosevka-aile/IosevkaAile-Regular.ttf`.
  SIL Open Font License 1.1; Copyright (c) 2015-2026 Renzhi Li (aka. Belleve
  Invis), upstream <https://github.com/be5invis/Iosevka>. License text:
  [`.../iosevka-aile/LICENSE`](rust/imzero2/assets/fonts/iosevka-aile/LICENSE).

Only the `Regular` weight of IDS Mono is embedded; the five upstream
italic/bold variants are not vendored. PragmataPro is never shipped -- it is a
personal-install monospace override (ADR-0030 section SD11).

### 2.3 GRIB reader data: WMO code tables and ecCodes test files (public/science/geo/grib)

The GRIB reader (ADR-0292) carries data, not code, from two third parties:

- **WMO code tables** -- `public/science/geo/grib/tables/wmo/*.tsv`, reduced
  from <https://github.com/wmo-im/GRIB2> and <https://github.com/wmo-im/CCT>
  and embedded in the reader. MIT; Copyright (c) World Meteorological
  Organization. License text:
  [`.../wmo/LICENSE.wmo-im.txt`](public/science/geo/grib/tables/wmo/LICENSE.wmo-im.txt);
  origin and versions in `.../wmo/SOURCES.txt`.
- **ecCodes test data** -- `public/science/geo/grib/testdata/ec_*` and the
  `syn_*` messages re-packed from them, used by tests only and not built into
  any binary. Apache-2.0; Copyright ECMWF. Notice:
  [`.../testdata/NOTICE.ecCodes.txt`](public/science/geo/grib/testdata/NOTICE.ecCodes.txt).

The remaining fixtures beside them are NOAA products, works of the US
Government, as `.../testdata/SOURCES.txt` records per file.

## 3. Module-level Go dependencies

The authoritative list of Go module dependencies is `go.mod` (with
exact versions pinned in `go.sum`). Their license files are present in
the local module cache (`$(go env GOMODCACHE)`) once dependencies are
fetched.

A machine-readable license inventory can be regenerated at any time:

```
go tool github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod mod \
    -licenses=true -test=true -json -output sbom.json
go run ./public/app gov license-gate --sbom sbom.json --csv third_party_licenses.csv
```

This is not committed to the repository because it is fully derived
from `go.mod` + `go.sum` and would otherwise drift on every dependency
update. The CSV columns are
`module,version,spdx_id,category,ecosystem,declared`: `ecosystem` is `go`
for these rows and `declared` repeats the identifier. The Rust crate
trees join the same inventory (section 4.4).

### 3.1 Compliance gate

CI rejects any transitive dependency whose license falls into the
`forbidden` or `restricted` categories enumerated in
[`public/gov/licensegate/policy.go`](public/gov/licensegate/policy.go) --
principally AGPL-\*, GPL-\*, LGPL-\*, SSPL, BUSL, OSL, and CC-BY-NC-\*,
plus other copyleft or commercially-restrictive terms. boxer's MIT
license is incompatible with copyleft inbound dependencies, and the
gate enforces this prospectively. See
`.github/workflows/licenses.yaml` and `scripts/ci/license_gate.sh`;
the design rationale is in
[ADR-0004](doc/adr/0004-license-gate-cyclonedx.md). The same gate, under
the same policy map, classifies the Rust crate trees
([ADR-0246](doc/adr/0246-license-gate-rust-crate-trees.md), section 4.4).

The gate does **not** fail on `unknown` classifications. A handful of
upstream modules ship their `LICENSE` in a form `cyclonedx-gomod`'s
detector cannot classify (e.g. `LICENSE.md` instead of `LICENSE`, or
an Apache header without a canonical license file). The gate surfaces
these cases as a trailing "unresolved licenses" block for periodic
manual review -- typically the upstream license is well-known and
permissive, but the detector did not classify it. If a new entry
appears in that block on a dependency bump, verify the upstream
license manually before merging.

Where an upstream is dual-licensed and the detector reports only the
copyleft branch, the elected SPDX ID is recorded in the
`moduleLicenseElection` map in `policy.go`. The current entry is
`github.com/golang/freetype → FTL` (per upstream LICENSE: the project
is offered under either the FreeType License (BSD-like) or
GPL-2.0-or-later; boxer elects FTL).

### 3.2 Apache-2.0 dependencies and downstream NOTICE propagation

A subset of `go.mod` dependencies are Apache-2.0-licensed and ship
their own `NOTICE` files (notably `github.com/apache/arrow-go/v18`
and `github.com/tetratelabs/wazero`; the authoritative list is the
`boxer gov license-gate` CSV inventory regenerated as shown above).

When boxer is consumed in **source form** (`go get`, module proxy),
downstream users receive these dependencies independently with their
own LICENSE/NOTICE files intact -- no propagation by boxer is required.

When a downstream **binary** statically links these dependencies, the
binary's distributor must propagate the upstream NOTICE contents per
Apache-2.0 section 4(d). boxer's own [NOTICE](NOTICE) is not a
substitute for the upstream NOTICEs; both must travel with the binary.

## 4. Windows viewer redistributables (rust/imzero2-viewer)

This material is neither committed to the tree nor pulled by `go.mod`.
[`scripts/dev/build-viewer-deps.sh`](scripts/dev/build-viewer-deps.sh)
builds it from pinned, checksummed upstream source and
[`scripts/dev/build-viewer.sh`](scripts/dev/build-viewer.sh) assembles
it into the crate's `target/windows-portable/` -- the directory a
distributor would ship. Nothing here reaches a binary built from the Go
tree. See [ADR-0243](doc/adr/0243-imzero2-native-windows-viewer.md).

The obligations below attach to whoever distributes that directory, and
the material that discharges them is placed in it by the two scripts.

### 4.1 FFmpeg -- libavcodec / libavutil (LGPL-2.1-or-later)

- Built shared (`--enable-shared --disable-static`) and configured
  without `--enable-gpl`, `--enable-nonfree` and `--enable-version3`, so
  the libraries are LGPL-2.1-or-later and the viewer links them
  dynamically. `--enable-gpl` would make them GPL, `--enable-nonfree`
  undistributable and `--enable-version3` LGPL-3; the first two cannot
  ship beside an MIT binary, and none of the three is needed for the
  codecs this viewer decodes.
- `COPYING.LGPLv2.1` is placed at `licenses/FFmpeg-LGPL-2.1.txt`; the
  upstream tarball and the exact build script are placed under
  `sources/`, which is what LGPL-2.1 section 6 asks of a distributor who
  links the library dynamically.
- Distributing a *modified* FFmpeg requires distributing its
  corresponding source; the pinned tarball alone no longer suffices.

### 4.2 dav1d (BSD-2-Clause)

- Built shared from pinned upstream source as FFmpeg's AV1 decoder.
- `COPYING` is placed at `licenses/dav1d.txt` and the upstream tarball
  under `sources/`. Attribution is the whole of the obligation.

### 4.3 MinGW-w64 runtime (GCC Runtime Library Exception; winpthreads)

- `libgcc_s_seh-1.dll` and `libwinpthread-1.dll` are copied from the
  build host's toolchain, not built here. `libgcc_s` is
  GPL-3.0-or-later under the GCC Runtime Library Exception, which is
  what permits shipping it beside an MIT binary -- the exception text
  must travel with it. winpthreads carries its own permissive notice.
- Because the files come from the host, their notices depend on the
  packager's distribution: `MINGW_LICENSE_DIR` supplies them and is
  copied to `licenses/mingw/`. `build-viewer.sh` refuses to build
  without it; `--skip-runtime-licenses` proceeds for a local build and
  writes a `NOT-FOR-REDISTRIBUTION.txt` marker into the directory.

### 4.4 Rust dependencies (locked crate tree)

- `rust/imzero2-viewer/Cargo.lock` is the source of truth. `boxer gov
  cargo-licenses`
  ([`public/gov/cargolicenses`](public/gov/cargolicenses/cargolicenses.go))
  copies the notice files out of the *locked sources* -- not the registry
  metadata -- into `licenses/rust/`, one directory per crate plus an
  `INDEX.txt` recording each crate's declared SPDX expression.
- The tree is predominantly `MIT OR Apache-2.0`, with Unicode-3.0,
  BSD-3-Clause, ISC, WTFPL and CDLA-Permissive-2.0 also declared
  outright. Copying files rather than electing an identifier also
  discharges the conjunctions, such as `ring` (`Apache-2.0 AND ISC`),
  where both notices are required.
- **Declaration-only crates.** A crate that publishes no notice file
  gets no directory under `licenses/rust/`; its `INDEX.txt` line is the
  whole record. `ffmpeg-sys-next` is one (WTFPL, which asks nothing of a
  distributor), but `prost-reflect` and `r-efi` are the case that
  matters: their elected MIT terms do require a copyright notice, and
  upstream ships none to copy. Recovering it from the upstream
  repository falls to whoever distributes the artifact; `INDEX.txt` is
  what surfaces the case.
- **Gated.** `scripts/ci/license_gate.sh` runs `cargo metadata --locked`
  over every `rust/*/Cargo.lock` and hands each document to the section
  3.1 gate beside the Go SBOM, so a lockfile bump that brings in a
  copyleft crate fails CI. What the gate classifies is each crate's own
  declaration: a crate that mis-declares passes, and the files
  `gov cargo-licenses` ships remain what a distributor actually reads.
- **Elections are automatic and recorded.** The gate evaluates each
  crate's SPDX expression rather than splitting it into identifiers
  ([ADR-0246](doc/adr/0246-license-gate-rust-crate-trees.md) SD3): a
  disjunction elects its most permissive branch, and a conjunction is
  bound by its most restrictive, so an unclassifiable conjunct can never
  clear a copyleft one. `r-efi`'s `MIT OR Apache-2.0 OR
  LGPL-2.1-or-later` elects MIT. Unlike the Go side's
  `moduleLicenseElection`, no entry is kept by hand; the inventory's
  `declared` column holds the expression each election was made from.

## Maintaining this document

- When adding an inline port of third-party code, append a subsection
  under section 1 with the original license text reproduced verbatim,
  matching the file header.
- When adding a vendored binary artifact, append a subsection under
  section 2 with the build provenance and license chain.
- Module-level dependency updates do not require edits here: `go.mod`
  is the source of truth and the `boxer gov license-gate` CI gate is the guard.
- When a build script starts placing a new third-party file beside a
  shipped artifact, append a subsection under section 4 naming the
  terms, the script that supplies the notice, and where it lands in the
  artifact. The gate covers the crate tree in section 4.4, not files a
  build script places, so this section is the only record of those.
