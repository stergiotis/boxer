package pcm

// Identity names the source a derived artefact (such as a peaks cache) was
// built from. This package does not compute it — higher layers fingerprint the
// recording's size, modification time and edge bytes — it stores the value
// verbatim so caches can compare it on load and reject a stale artefact.
type Identity struct {
	Hash            [32]byte
	SizeBytes       int64
	ModTimeUnixNano int64
}
