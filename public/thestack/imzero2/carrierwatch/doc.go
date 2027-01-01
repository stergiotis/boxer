// Package carrierwatch watches the screen of a running imzero2 headless host:
// it holds the connection to the host's carrier and keeps the newest screen: the
// decoded picture of a host that sends video, or the textures and meshes of one
// that sends drawing commands. Asked for control, it also sends the host input. It
// draws nothing, so any window can be built on it.
//
// Three rules of the video lane shape it:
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
// A viewer that has not asked for control sends no input, also when the host made
// it the active one for being the first. Then it only says which codecs this
// machine decodes, which the host's own codec control goes by, and which picture
// it has got to, which the host's pace goes by. Control ends when another viewer takes
// the session or the connection is lost, and has to be asked for again: a window
// left open does not type into a host by itself.
//
// It opens no connection itself: Config.Open does, which is where a window asks
// the runtime for one.
package carrierwatch
