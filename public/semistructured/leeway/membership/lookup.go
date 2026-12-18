package membership

// LookupI resolves a leeway membership name to the uint64 id carried on the
// wire for reference channels (hr, lr, lmr). Shared across SQL expansion,
// ClickHouse readback, and reflection codecs so every registry or map lookup
// satisfies one canonical interface.
type LookupI interface {
	LookupMembership(name string) (id uint64, err error)
}
