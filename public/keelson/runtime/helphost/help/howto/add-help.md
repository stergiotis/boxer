---
type: how-to
audience: developer
status: draft
title: Adding help docs to your app
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Adding help docs to your app

Steps:

1. Create a `help/` directory next to your `app_register.go`.
2. Author one or more `*.md` files inside it. Use ATX headings (`# `)
   and YAML frontmatter (see boxer's `doc/DOCUMENTATION_STANDARD.md`).
   Recommended starter shape:

   ```markdown
   ---
   type: explanation
   audience: end-user
   status: draft
   title: Your doc title
   ---

   # Your doc title

   Body…
   ```

3. In `app_register.go`, embed the directory and wire it into the
   manifest via `help.MustSub`:

   ```go
   import (
       "embed"
       "github.com/stergiotis/boxer/public/keelson/runtime/help"
   )

   //go:embed help
   var helpFS embed.FS

   var manifest = app.Manifest{
       // …
       Help: help.MustSub(helpFS, "help"),
   }
   ```

4. Rebuild. The help center lists the book under the first of the
   manifest's `Topics`, and F1 in the app's window opens it.

## Doc layout convention

- `help/overview.md` is the page the book opens on. Its first paragraph says who
  the app is for and what they need it for; the launcher shows that paragraph
  beside the app.
- Every other page is listed after it, in the order of the paths. The path is
  relative to `help/` and leaves out `.md`: `help/howto/replay.md` is
  `howto/replay`.
- The `type` in the frontmatter says what kind of page it is, and the help center
  shows it: `explanation`, `how-to`, `reference` or `tutorial`.
- The contents list the headings of the second and third level of the open page.
  The first heading repeats the title.
