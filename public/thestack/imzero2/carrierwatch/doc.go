// Package carrierwatch watches the screen of a running imzero2 headless host:
// it holds the connection to the host's carrier, decodes the video lane and
// keeps the newest picture. It sends no input and draws nothing, so any window
// can be built on it.
//
// Three rules of the lane shape it:
//
//   - A viewer that is alone on a host gets one keyframe, at the start. Every
//     access unit is therefore decoded, in order, also while nobody looks.
//     After a gap or a decoding error the connection is closed and opened
//     again, which is how a viewer asks for a new keyframe.
//   - The host drops a viewer that stops reading, so reading never waits for a
//     window.
//   - A new hello may arrive at any time, with another size or codec. It starts
//     a new stream and so a new decoder.
//
// Only addresses of this machine are accepted: the carrier has neither
// encryption nor a login.
package carrierwatch
