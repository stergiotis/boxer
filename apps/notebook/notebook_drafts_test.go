package notebook

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/docstore"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// failingStorage refuses what its switches say.
type failingStorage struct {
	*docstore.MemoryStorage
	gets, sets bool
}

func (inst *failingStorage) Get(ctx context.Context, key string) (value []byte, found bool, err error) {
	if inst.gets {
		return nil, false, errors.New("the store is away")
	}
	return inst.MemoryStorage.Get(ctx, key)
}

func (inst *failingStorage) Set(ctx context.Context, key string, value []byte) (err error) {
	if inst.sets {
		return errors.New("the store is away")
	}
	return inst.MemoryStorage.Set(ctx, key, value)
}

func windowOver(t *testing.T, storage app.StorageI, cfg []byte) (inst *App, closing func() (cfg []byte)) {
	t.Helper()
	inst = newApp()
	mc := app.NewStaticMountContext(AppId, zerolog.Nop(), storage, &app.NoopBus{}, nil)
	mc.SetLaunchConfig(cfg)
	require.NoError(t, inst.Mount(mc))
	return inst, func() (cfg []byte) {
		cfg, _, err := inst.ComposeWorkingset()
		require.NoError(t, err)
		require.NoError(t, inst.Unmount(mc))
		return cfg
	}
}

func draftsOf(t *testing.T, inst *App) (entries []draftEntry) {
	t.Helper()
	require.Eventually(t, func() bool { return !inst.pollDrafts() }, 60*time.Second, time.Millisecond)
	return inst.drafts.list()
}

func editSample(t *testing.T, inst *App, sample string, note string) {
	t.Helper()
	require.NoError(t, inst.openSample(sample))
	read(t, inst)
	_, err := inst.setText(thePerson, []byte(string(inst.doc.text)+"\n"+note+"\n"), note)
	require.NoError(t, err)
}

func TestWhatAClosedWindowHadIsBroughtBack(t *testing.T) {
	t.Cleanup(egui2test.Install())
	store := docstore.NewMemoryStorage()
	first, closeFirst := windowOver(t, store, nil)
	editSample(t, first, "minimal", "set aside")
	editSample(t, first, "report", "on screen")
	cfg := closeFirst()
	l, err := buscodec.Decode[launchcfg.NotebookLaunch](cfg)
	require.NoError(t, err)
	assert.Contains(t, l.Text, "on screen", "a text that fits comes along")
	require.NotZero(t, l.Draft)

	// The next plain open has the one that was on screen, and lists the other.
	second, closeSecond := windowOver(t, store, cfg)
	read(t, second)
	assert.Contains(t, string(second.doc.text), "on screen")
	entries := draftsOf(t, second)
	require.Len(t, entries, 1)
	assert.Equal(t, "minimal.md", entries[0].Name)

	// A window beside it is offered the same one and not the one in use.
	third, closeThird := windowOver(t, store, nil)
	require.Len(t, draftsOf(t, third), 1)
	require.NoError(t, third.openEdited(entries[0].Id))
	read(t, third)
	assert.Contains(t, string(third.doc.text), "set aside")
	revs, err := query[nbdraft.Revisions](t, third.Operations(), opListRevisions)
	require.NoError(t, err)
	assert.Len(t, revs.Revisions, 2, "its changes came with it")
	assert.Empty(t, second.drafts.list(), "it is open in the third")

	// Closed again, each is there once.
	closeSecond()
	closeThird()
	fourth, closeFourth := windowOver(t, store, nil)
	entries = draftsOf(t, fourth)
	require.Len(t, entries, 2)
	require.Error(t, fourth.openEdited(7))

	// One whose text has a home again is not kept.
	require.NoError(t, fourth.openEdited(entries[0].Id))
	read(t, fourth)
	fourth.doc.edited, fourth.doc.handed = false, false
	closeFourth()
	fifth, closeFifth := windowOver(t, store, nil)
	assert.Len(t, draftsOf(t, fifth), 1)
	closeFifth()
}

func TestALongNotebookSurvivesItsWindow(t *testing.T) {
	t.Cleanup(egui2test.Install())
	store := &failingStorage{MemoryStorage: docstore.NewMemoryStorage()}
	first, closeFirst := windowOver(t, store, nil)
	long := "# Long\n\n" + strings.Repeat("word ", 40000) + "\n"
	first.setDocument(&document{name: "long.md", origin: "test", text: []byte(long), fsys: emptyFS{}, handed: true})
	first.touched = true
	cfg := closeFirst()
	require.NotEmpty(t, cfg)
	assert.Less(t, len(cfg), 1000, "the config names the draft")

	// The store is away: nothing opens, and closing that window loses nothing.
	store.gets = true
	away, closeAway := windowOver(t, store, cfg)
	assert.Nil(t, away.doc)
	assert.NotEmpty(t, away.problemText(sourceHandOver))
	store.gets = false
	away.touched = true
	closeAway()

	second, closeSecond := windowOver(t, store, cfg)
	require.NotNil(t, second.doc)
	assert.Equal(t, long, string(second.doc.text))

	// Nor does a close whose writes fail.
	store.sets = true
	second.touched = true
	closeSecond()
	store.sets = false
	third, closeThird := windowOver(t, store, nil)
	require.Len(t, draftsOf(t, third), 1)
	closeThird()
}

func TestTheOldestDraftGoesFirst(t *testing.T) {
	store := docstore.NewMemoryStorage()
	var ids []uint64
	for range draftsMax + 3 {
		got, err := replaceDrafts(t.Context(), store, []draft{{entry: draftEntry{Name: "n.md"}, launch: launchcfg.NotebookLaunch{Text: "x", Name: "n.md"}}}, nil)
		require.NoError(t, err)
		ids = append(ids, got...)
	}
	entries, err := readDraftIndex(t.Context(), store)
	require.NoError(t, err)
	require.Len(t, entries, draftsMax)
	assert.Equal(t, ids[3], entries[0].Id)
	_, found, err := store.Get(t.Context(), draftKey(ids[0]))
	require.NoError(t, err)
	assert.False(t, found)
}
