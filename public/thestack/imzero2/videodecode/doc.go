// Package videodecode turns the access units of an imzero2 host's video lane
// into pictures, by running one ffmpeg process per stream.
//
// The process reads IVF on its standard input and writes the planes of each
// picture on its standard output, which the package converts to RGBA. IVF is used because it states the length of each access
// unit up front: a raw H.264 stream shows where one ends only when the next
// begins, and the host sends the next only when its screen changes, so the
// last change before a pause would never be shown.
//
// Access units depend on each other, so a caller hands over every one, in
// order, whether or not anybody looks at the result. Pictures do not: a
// [Decoder] keeps the newest and drops the rest.
//
// ffmpeg is the program [github.com/stergiotis/boxer/public/extbin.Ffmpeg]
// names. Builds differ in what they decode, so [Trial] decodes a stored stream
// before a caller relies on the one it has. The package reads no environment
// and opens no connection; a caller that wants the decoder isolated passes its
// own [CommandFunc].
package videodecode
