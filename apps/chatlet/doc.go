// Package chatlet mints specialised `apps/chat` launcher entries from
// committed Markdown documents (ADR-0364): one document, one app. Frontmatter
// declares the manifest, ceiling caps, lane pin, starters, and stops; the body
// is the system prompt. Only committed books are read so prompt instructions
// stay reviewed in version control.
package chatlet
