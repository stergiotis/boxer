// Package nbhtml writes a notebook as one HTML file a browser reads with
// nothing beside it (ADR-0417).
//
// [Render] is a function of its input. The notebook's prose becomes HTML;
// a presentation cell is the SVG its renderer drew, handed in as bytes, or
// an HTML table; an image and a recording are embedded. The page loads
// nothing and runs nothing: it carries a content security policy without
// script, raw HTML in the prose is written as text, and a link is kept only
// under [LinkSchemes].
//
// The package draws nothing. The pictures come from a replay of each cell
// off the window (widgets/notebookview and the capture service), and the
// caller says which font faces the pictures name.
package nbhtml
