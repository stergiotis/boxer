// Package finddivisions computes numeric axis tick positions and unified label
// notations for linear and logarithmic scales.
//
// It provides two families of tick placement:
//
//   - Moving / viewport axes ([Viewport], [ViewportLog10]): extents are fixed
//     by the caller's view, ticks sit on round multiples inside the view, and
//     step selection stays invariant under panning except where label widths
//     or unit prefixes change.
//   - Fixed / fitted axes ([Talbot], [TalbotLogarithmic], [Heckbert], [Nelder]):
//     extents may be rounded outward to enclose a data range once.
//
// [Units] and [Notation] provide shared axis and single-value formatting across
// plain numbers, SI prefixes, durations, IEC binary byte prefixes, and custom
// formatters ([NotatorFunc]).
package finddivisions
