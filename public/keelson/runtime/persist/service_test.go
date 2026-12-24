package persist

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

// newSetup constructs Inst + persist Service backed by an in-memory store,
// plus an app client with caps to drive its own persist subjects.
func newSetup(t *testing.T) (inst *inprocbus.Inst, svc *Service, appBus *inprocbus.Client, mem *MemoryBackend) {
	t.Helper()
	inst = inprocbus.NewInst(zerolog.Nop())
	inst.SetRequestTimeout(2 * time.Second)
	mem = NewMemoryBackend()
	svc, err := NewService(inst, zerolog.Nop(), mem)
	require.NoError(t, err)
	appBus = inst.NewClient("play", []app.SubjectFilter{
		{Pattern: "runtime.persist.play.>", Direction: app.CapDirectionPub, Reason: "play persists own state"},
	})
	return
}

func TestService_NilBackend_Rejected(t *testing.T) {
	inst := inprocbus.NewInst(zerolog.Nop())
	_, err := NewService(inst, zerolog.Nop(), nil)
	require.Error(t, err)
}

func TestService_NilInst_Rejected(t *testing.T) {
	_, err := NewService(nil, zerolog.Nop(), NewMemoryBackend())
	require.Error(t, err)
}

func TestService_Set_Then_Get_RoundTrips(t *testing.T) {
	_, svc, bus, _ := newSetup(t)
	defer svc.Close()

	// Set.
	setReplyBytes, err := bus.Request(t.Context(), SubjectFor("play", "tabs", OpSet), []byte("value-bytes"))
	require.NoError(t, err)
	setReply, err := UnmarshalReply(setReplyBytes)
	require.NoError(t, err)
	assert.Empty(t, setReply.Error)
	assert.False(t, setReply.Found)

	// Get.
	getReplyBytes, err := bus.Request(t.Context(), SubjectFor("play", "tabs", OpGet), nil)
	require.NoError(t, err)
	getReply, err := UnmarshalReply(getReplyBytes)
	require.NoError(t, err)
	assert.Empty(t, getReply.Error)
	assert.True(t, getReply.Found)
	assert.Equal(t, []byte("value-bytes"), getReply.Value)
}

func TestService_Get_MissingKey_ReportsNotFound(t *testing.T) {
	_, svc, bus, _ := newSetup(t)
	defer svc.Close()

	replyBytes, err := bus.Request(t.Context(), SubjectFor("play", "absent", OpGet), nil)
	require.NoError(t, err)
	reply, err := UnmarshalReply(replyBytes)
	require.NoError(t, err)
	assert.False(t, reply.Found)
	assert.Empty(t, reply.Error)
}

func TestService_Delete_RemovesKey(t *testing.T) {
	_, svc, bus, mem := newSetup(t)
	defer svc.Close()

	_, err := bus.Request(t.Context(), SubjectFor("play", "tabs", OpSet), []byte("x"))
	require.NoError(t, err)
	assert.Equal(t, 1, mem.Len())

	_, err = bus.Request(t.Context(), SubjectFor("play", "tabs", OpDelete), nil)
	require.NoError(t, err)
	assert.Equal(t, 0, mem.Len())

	getReplyBytes, _ := bus.Request(t.Context(), SubjectFor("play", "tabs", OpGet), nil)
	reply, _ := UnmarshalReply(getReplyBytes)
	assert.False(t, reply.Found)
}

func TestService_UnknownOp_ErrorReply(t *testing.T) {
	inst, svc, _, _ := newSetup(t)
	defer svc.Close()

	// We need a client allowed to publish to runtime.persist.play.tabs.weird,
	// which the default play client's "runtime.persist.play.>" cap covers.
	bus := inst.NewClient("play", []app.SubjectFilter{
		{Pattern: "runtime.persist.play.>", Direction: app.CapDirectionPub},
	})
	replyBytes, err := bus.Request(t.Context(), "runtime.persist.play.tabs.weird", nil)
	require.NoError(t, err)
	reply, err := UnmarshalReply(replyBytes)
	require.NoError(t, err)
	assert.Contains(t, reply.Error, "unknown op")
}

func TestService_MalformedSubject_ErrorReply(t *testing.T) {
	inst, svc, _, _ := newSetup(t)
	defer svc.Close()

	// Build a client with a broader cap to send any runtime.persist subject.
	bus := inst.NewClient("play", []app.SubjectFilter{
		{Pattern: "runtime.persist.>", Direction: app.CapDirectionPub},
	})
	replyBytes, err := bus.Request(t.Context(), "runtime.persist.play.tabs", nil) // missing op token
	require.NoError(t, err)
	reply, _ := UnmarshalReply(replyBytes)
	assert.Contains(t, reply.Error, "malformed")
}

func TestService_AliasSeparation_TwoAppsDontCollide(t *testing.T) {
	inst, svc, _, _ := newSetup(t)
	defer svc.Close()

	playBus := inst.NewClient("play", []app.SubjectFilter{
		{Pattern: "runtime.persist.play.>", Direction: app.CapDirectionPub},
	})
	imzBus := inst.NewClient("imztop", []app.SubjectFilter{
		{Pattern: "runtime.persist.imztop.>", Direction: app.CapDirectionPub},
	})
	_, err := playBus.Request(t.Context(), SubjectFor("play", "tabs", OpSet), []byte("p"))
	require.NoError(t, err)
	_, err = imzBus.Request(t.Context(), SubjectFor("imztop", "tabs", OpSet), []byte("i"))
	require.NoError(t, err)

	playGet, _ := playBus.Request(t.Context(), SubjectFor("play", "tabs", OpGet), nil)
	playReply, _ := UnmarshalReply(playGet)
	assert.Equal(t, "p", string(playReply.Value))

	imzGet, _ := imzBus.Request(t.Context(), SubjectFor("imztop", "tabs", OpGet), nil)
	imzReply, _ := UnmarshalReply(imzGet)
	assert.Equal(t, "i", string(imzReply.Value))
}

func TestService_AliasMismatch_Refused(t *testing.T) {
	// Even if a sender were given a permissive bus cap, persist.Service
	// refuses cross-alias writes and writes nothing to the target namespace.
	inst, svc, _, mem := newSetup(t)
	defer svc.Close()

	imzBus := inst.NewClient("imztop", []app.SubjectFilter{
		{Pattern: "runtime.persist.>", Direction: app.CapDirectionPub},
	})
	raw, err := imzBus.Request(t.Context(), SubjectFor("play", "tabs", OpSet), []byte("x"))
	require.NoError(t, err)
	rep, err := UnmarshalReply(raw)
	require.NoError(t, err)
	assert.Contains(t, rep.Error, "cannot access play")

	_, found, _ := mem.Get(t.Context(), aliasRef("play"), "tabs")
	assert.False(t, found, "refused cross-alias write must not mutate target namespace")
}

// refRecorder is a StorageBackendI that captures the ref of the last call
// so the service's attribution rule can be asserted at its own boundary.
type refRecorder struct {
	mu   sync.Mutex
	last StorageRef
}

var _ StorageBackendI = (*refRecorder)(nil)

func (inst *refRecorder) record(ref StorageRef) {
	inst.mu.Lock()
	inst.last = ref
	inst.mu.Unlock()
}

func (inst *refRecorder) Last() (ref StorageRef) {
	inst.mu.Lock()
	ref = inst.last
	inst.mu.Unlock()
	return
}

func (inst *refRecorder) Get(ctx context.Context, ref StorageRef, key string) (value []byte, found bool, err error) {
	inst.record(ref)
	return
}

func (inst *refRecorder) Set(ctx context.Context, ref StorageRef, key string, value []byte) (err error) {
	inst.record(ref)
	return
}

func (inst *refRecorder) Delete(ctx context.Context, ref StorageRef, key string) (err error) {
	inst.record(ref)
	return
}

func newRecorderSetup(t *testing.T) (inst *inprocbus.Inst, svc *Service, rec *refRecorder) {
	t.Helper()
	inst = inprocbus.NewInst(zerolog.Nop())
	inst.SetRequestTimeout(2 * time.Second)
	rec = &refRecorder{}
	svc, err := NewService(inst, zerolog.Nop(), rec)
	require.NoError(t, err)
	return
}

// The service attributes the durable AppId from the bus envelope whenever
// the sender owns the addressed alias. A fact-recording backend stamps that
// id on the row, so an app whose id differs from its alias still joins its
// own grant / audit / launch facts.
func TestService_AttributesSenderAppId(t *testing.T) {
	inst, svc, rec := newRecorderSetup(t)
	defer svc.Close()

	const id app.AppIdT = "elle/factsplay"
	require.Equal(t, "factsplay", id.DerivedAlias())
	bus := inst.NewClient(id, []app.SubjectFilter{
		{Pattern: "runtime.persist.factsplay.>", Direction: app.CapDirectionPub, Reason: "own state"},
	})

	_, err := bus.Request(t.Context(), SubjectFor(id.DerivedAlias(), "lastSql", OpSet), []byte("x"))
	require.NoError(t, err)

	got := rec.Last()
	assert.Equal(t, "factsplay", got.Alias)
	assert.Equal(t, id, got.AppId)
	assert.Equal(t, id, got.StateAppId())
}

// A sender addressing an alias it does not own is refused before the backend
// is touched.
func TestService_RefusesBackendWriteOnAliasMismatch(t *testing.T) {
	inst, svc, rec := newRecorderSetup(t)
	defer svc.Close()

	imzBus := inst.NewClient("imztop", []app.SubjectFilter{
		{Pattern: "runtime.persist.>", Direction: app.CapDirectionPub, Reason: "permissive for the test"},
	})

	raw, err := imzBus.Request(t.Context(), SubjectFor("play", "tabs", OpSet), []byte("x"))
	require.NoError(t, err)
	rep, err := UnmarshalReply(raw)
	require.NoError(t, err)
	assert.NotEmpty(t, rep.Error)

	got := rec.Last()
	assert.Empty(t, got.Alias, "backend must not be called on cross-alias mismatch")
	assert.Empty(t, got.AppId)
}

func TestCapsForAndKeyAllowed(t *testing.T) {
	exact := CapsFor("play", []string{"selectedTab", "rowLimit"})
	require.Len(t, exact, 2)
	assert.Equal(t, "runtime.persist.play.selectedTab.*", exact[0].Pattern)
	assert.Equal(t, "runtime.persist.play.rowLimit.*", exact[1].Pattern)
	assert.True(t, KeyAllowed([]string{"selectedTab", "title-"}, "selectedTab"))
	assert.True(t, KeyAllowed([]string{"selectedTab", "title-"}, "title-abc"))
	assert.False(t, KeyAllowed([]string{"selectedTab", "title-"}, "other"))
	assert.False(t, KeyAllowed([]string{"selectedTab"}, "selectedTab2"))
}
