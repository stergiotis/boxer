package carrierwatch

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// The messages of the mesh lane: a kind byte and then little-endian fields.
const (
	meshFrame   byte = 1
	meshTexture byte = 2
	meshRetire  byte = 3

	meshFrameHead   = 1 + 4 + 4 + 4
	meshTextureHead = 1 + 7*4

	// maxMeshTextures bounds the pixels, in bytes, one screen may keep here.
	maxMeshTextures = 512 << 20
)

// errMesh ends a connection whose drawing commands do not hold together.
var errMesh = errors.New("the host's drawing commands do not hold together")

// meshRevisions counts over all screens of the process, so that a renderer
// that still holds the screen of an earlier session never takes it for this one.
var meshRevisions atomic.Uint64

type meshTex struct {
	w, h int
	msg  []byte // a whole-texture message
}

// MeshScreen is a host's screen as the textures and meshes it draws. It holds
// the full state for one renderer, which takes what changed since it last
// asked. Its memory is what the host's screen needs, and at most as much again
// for what was not taken yet.
type MeshScreen struct {
	mu       sync.Mutex
	w, h     int
	frames   uint64
	at       time.Time
	head     []byte // the frame message up to its hashes
	order    []uint64
	bodies   map[uint64][]byte
	textures map[uint32]*meshTex

	// textureBytes is the size of all textures.
	textureBytes int

	// changed are the texture messages since the last taking and changedBytes
	// their size. behind says that there were too many to keep, so that the next
	// taking is of everything. dirty says that a frame arrived since, and taken
	// are the bodies the renderer holds.
	changed      [][]byte
	changedBytes int
	behind       bool
	dirty        bool
	taken        map[uint64]struct{}
	revision     uint64
}

func newMeshScreen() *MeshScreen {
	return &MeshScreen{bodies: map[uint64][]byte{}, textures: map[uint32]*meshTex{}, taken: map[uint64]struct{}{}}
}

// Size is the screen's size in pixels, how many frames it had, and when the
// newest one arrived.
func (inst *MeshScreen) Size() (w, h int, frames uint64, at time.Time) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.w, inst.h, inst.frames, inst.at
}

// Take returns what brings a renderer from revision base to revision, each
// message behind its length. data is empty when nothing changed. With all the
// renderer is taken to hold nothing, and base is 0.
func (inst *MeshScreen) Take(all bool) (base uint64, revision uint64, data []byte) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	all = all || inst.behind || inst.revision == 0
	if inst.frames == 0 || (!all && !inst.dirty) {
		return inst.revision, inst.revision, nil
	}
	base = inst.revision
	if all {
		base = 0
		clear(inst.taken)
		inst.changed = nil
		for _, t := range inst.textures {
			inst.changed = append(inst.changed, t.msg)
		}
	}
	for _, m := range inst.changed {
		data = appendSized(data, m)
	}
	frame := slices.Clone(inst.head)
	frame = binary.LittleEndian.AppendUint32(frame, uint32(len(inst.order)))
	for _, h := range inst.order {
		frame = binary.LittleEndian.AppendUint64(frame, h)
	}
	countAt, count := len(frame), uint32(0)
	frame = binary.LittleEndian.AppendUint32(frame, 0)
	now := make(map[uint64]struct{}, len(inst.order))
	for _, h := range inst.order {
		if _, twice := now[h]; twice {
			continue
		}
		now[h] = struct{}{}
		if _, held := inst.taken[h]; held {
			continue
		}
		frame = binary.LittleEndian.AppendUint64(frame, h)
		frame = appendSized(frame, inst.bodies[h])
		count++
	}
	binary.LittleEndian.PutUint32(frame[countAt:], count)
	data = appendSized(data, frame)
	live := binary.LittleEndian.AppendUint32([]byte{meshRetire}, uint32(len(inst.textures)))
	for key := range inst.textures {
		live = binary.LittleEndian.AppendUint32(live, key)
	}
	data = appendSized(data, live)
	inst.changed, inst.changedBytes, inst.behind = nil, 0, false
	inst.dirty, inst.taken = false, now
	inst.revision = meshRevisions.Add(1)
	return base, inst.revision, data
}

func appendSized(dst []byte, b []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(dst, uint32(len(b))), b...)
}

// apply folds a message of the host in. shown says that it completed a frame.
func (inst *MeshScreen) apply(msg []byte) (shown bool, err error) {
	if len(msg) == 0 {
		return false, errMesh
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	switch msg[0] {
	case meshFrame:
		return true, inst.applyFrame(msg)
	case meshTexture:
		return false, inst.applyTexture(msg)
	case meshRetire:
		if len(msg) < 5 || uint64(len(msg)-5) != 4*uint64(binary.LittleEndian.Uint32(msg[1:])) {
			return false, errMesh
		}
		live := make(map[uint32]struct{}, (len(msg)-5)/4)
		for at := 5; at < len(msg); at += 4 {
			live[binary.LittleEndian.Uint32(msg[at:])] = struct{}{}
		}
		for key, t := range inst.textures {
			if _, ok := live[key]; !ok {
				inst.textureBytes -= len(t.msg)
				delete(inst.textures, key)
			}
		}
	}
	return false, nil
}

func (inst *MeshScreen) applyFrame(msg []byte) error {
	if len(msg) < meshFrameHead+4 {
		return errMesh
	}
	w := math.Float32frombits(binary.LittleEndian.Uint32(msg[5:]))
	h := math.Float32frombits(binary.LittleEndian.Uint32(msg[9:]))
	if !(w >= 1 && w <= 1<<15 && h >= 1 && h <= 1<<15) {
		return errMesh
	}
	rest := msg[meshFrameHead:]
	n := uint64(binary.LittleEndian.Uint32(rest))
	if rest = rest[4:]; uint64(len(rest)) < 8*n+4 {
		return errMesh
	}
	order := make([]uint64, n)
	for i := range order {
		order[i] = binary.LittleEndian.Uint64(rest[8*i:])
	}
	rest = rest[8*n:]
	n = uint64(binary.LittleEndian.Uint32(rest))
	rest = rest[4:]
	for range n {
		if len(rest) < 12 {
			return errMesh
		}
		hash, size := binary.LittleEndian.Uint64(rest), uint64(binary.LittleEndian.Uint32(rest[8:]))
		if rest = rest[12:]; uint64(len(rest)) < size {
			return errMesh
		}
		// A copy, or one small mesh that stays would keep the whole message.
		inst.bodies[hash], rest = slices.Clone(rest[:size]), rest[size:]
	}
	next := make(map[uint64][]byte, len(order))
	for _, hash := range order {
		body, ok := inst.bodies[hash]
		if !ok {
			return errMesh
		}
		next[hash] = body
	}
	inst.head, inst.order, inst.bodies = slices.Clone(msg[:meshFrameHead]), order, next
	inst.w, inst.h, inst.at = int(math.Round(float64(w))), int(math.Round(float64(h))), time.Now()
	inst.frames++
	inst.dirty = true
	return nil
}

func (inst *MeshScreen) applyTexture(msg []byte) error {
	if len(msg) < meshTextureHead {
		return errMesh
	}
	var f [7]int
	for i := range f {
		v := binary.LittleEndian.Uint32(msg[1+4*i:])
		if i > 0 && v > 1<<15 {
			return errMesh
		}
		f[i] = int(v)
	}
	key, fw, fh, x, y, w, h := uint32(f[0]), f[1], f[2], f[3], f[4], f[5], f[6]
	pixels := msg[meshTextureHead:]
	if x+w > fw || y+h > fh || len(pixels) != 4*w*h {
		return errMesh
	}
	t := inst.textures[key]
	if w == fw && h == fh {
		if t != nil {
			inst.textureBytes -= len(t.msg)
		}
		if inst.textureBytes += len(msg); inst.textureBytes > maxMeshTextures {
			return eb.Build().Int("bytes", inst.textureBytes).Int("max", maxMeshTextures).Errorf("the host's screen needs too much memory")
		}
		inst.textures[key] = &meshTex{w: fw, h: fh, msg: msg}
	} else {
		if t == nil || t.w != fw || t.h != fh {
			return errMesh
		}
		// The message that brought the whole may still wait in changed. The
		// renderer then gets this part twice, which comes to the same.
		for row := range h {
			copy(t.msg[meshTextureHead+4*((y+row)*fw+x):], pixels[4*row*w:4*(row+1)*w])
		}
	}
	if inst.behind {
		return nil
	}
	inst.changed = append(inst.changed, msg)
	if inst.changedBytes += len(msg); inst.changedBytes > inst.textureBytes {
		inst.changed, inst.changedBytes, inst.behind = nil, 0, true
	}
	return nil
}

// Mesh returns the screen of a host that sends drawing commands. ok is false
// before its first frame, and for a host that sends video.
func (inst *Watcher) Mesh() (screen *MeshScreen, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.meshShown, inst.meshShown != nil
}

// meshArrived folds a message of the mesh lane in.
func (inst *Watcher) meshArrived(msg []byte) (err error) {
	if inst.mesh == nil {
		return nil // of a stream that is over
	}
	shown, err := inst.mesh.apply(msg)
	if err != nil {
		return eh.Errorf("unable to show the host's screen: %w", err)
	}
	inst.mu.Lock()
	inst.status.Bytes += uint64(len(msg))
	if shown {
		if inst.since.IsZero() {
			inst.since = time.Now()
		}
		inst.meshShown = inst.mesh
		inst.status.Units++
		inst.status.State, inst.status.Err = StateWatching, nil
	}
	inst.mu.Unlock()
	if shown {
		inst.changed()
	}
	return nil
}
