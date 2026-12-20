package fsbroker_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

func newAppDataSetup(t *testing.T) (inst *inprocbus.Inst, svc *fsbroker.Service, root string) {
	t.Helper()
	inst = inprocbus.NewInst(zerolog.Nop())
	inst.SetRequestTimeout(500 * time.Millisecond)
	svc, err := fsbroker.NewService(inst, zerolog.Nop())
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	root = t.TempDir()
	svc.SetAppDataRoot(root)
	return
}

func appDataClient(inst *inprocbus.Inst, id app.AppIdT) (c *fsbroker.AppDataClient) {
	return fsbroker.NewAppDataClient(inst.NewClient(id, []app.SubjectFilter{
		{Pattern: fsbroker.SubjectAppDataPrefix + ">", Direction: app.CapDirectionPub, Reason: "test app data area"},
	}))
}

func TestAppData_WriteReadAppendStatList(t *testing.T) {
	inst, _, root := newAppDataSetup(t)
	c := appDataClient(inst, "example.test/some/app")

	w, err := c.Write(t.Context(), "plan.json", []byte("{}\n"))
	require.NoError(t, err)
	want := filepath.Join(root, "example.test", "some", "app", "@files", "plan.json")
	assert.Equal(t, want, w.Location)
	assert.EqualValues(t, 3, w.Entry.Size)

	data, err := c.ReadFile(t.Context(), "plan.json")
	require.NoError(t, err)
	assert.Equal(t, "{}\n", string(data))

	require.NoError(t, c.WriteFile(t.Context(), "plan.json", []byte("{\"v\":2}\n")))
	data, err = c.ReadFile(t.Context(), "plan.json")
	require.NoError(t, err)
	assert.Equal(t, "{\"v\":2}\n", string(data), "a write replaces the file")

	require.NoError(t, c.AppendFile(t.Context(), "plan.json.journal", []byte("a\n")))
	require.NoError(t, c.AppendFile(t.Context(), "plan.json.journal", []byte("b\n")))
	data, err = c.ReadFile(t.Context(), "plan.json.journal")
	require.NoError(t, err)
	assert.Equal(t, "a\nb\n", string(data))

	st, err := c.Stat(t.Context(), "plan.json")
	require.NoError(t, err)
	assert.False(t, st.NotExist)
	assert.Equal(t, want, st.Location)

	entries, err := c.List(t.Context())
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	assert.ElementsMatch(t, []string{"plan.json", "plan.json.journal"}, names)
}

func TestAppData_MissingFile(t *testing.T) {
	inst, _, _ := newAppDataSetup(t)
	c := appDataClient(inst, "example.test/app")

	_, err := c.ReadFile(t.Context(), "absent.json")
	require.ErrorIs(t, err, fs.ErrNotExist)

	st, err := c.Stat(t.Context(), "absent.json")
	require.NoError(t, err, "a stat of a missing file is an answer")
	assert.True(t, st.NotExist)

	entries, err := c.List(t.Context())
	require.NoError(t, err, "an area never written is empty")
	assert.Empty(t, entries)
}

// A name is one path component, so no request can reach outside the area,
// and nothing starting with a dot, which is where replace's temporary files
// live.
func TestAppData_RefusesNamesThatAreNotOneComponent(t *testing.T) {
	inst, _, root := newAppDataSetup(t)
	c := appDataClient(inst, "example.test/app")
	for _, name := range []string{"", "../escape", "a/b", ".hidden", "..", "a\\b", "sp ace"} {
		err := c.WriteFile(t.Context(), name, []byte("x"))
		assert.Errorf(t, err, "name %q", name)
		assert.NotErrorIs(t, err, fs.ErrNotExist)
	}
	_, err := os.Stat(filepath.Join(root, "escape"))
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// The area's directory is built from the sender's id, one directory per
// segment. An id with a segment that is empty, starts with a dot, could be
// taken for the files directory or holds a backslash names no area, so no id
// reaches outside the root or into another area's files.
func TestAppData_RefusesAppIdsThatDoNotNameAnArea(t *testing.T) {
	inst, _, root := newAppDataSetup(t)
	for _, id := range []app.AppIdT{
		"../escape",
		"example.test/../../escape",
		"example.test/.hidden",
		"example.test//app",
		"example.test/app/",
		"example.test/@files",
		"example.test/a\\b",
		"example.test/a\x00b",
	} {
		c := appDataClient(inst, id)
		err := c.WriteFile(t.Context(), "x.json", []byte("x"))
		assert.Errorf(t, err, "write as %q", id)
		_, err = c.List(t.Context())
		assert.Errorf(t, err, "list as %q", id)
	}
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing is written under the root")
	_, err = os.Stat(filepath.Join(filepath.Dir(root), "escape"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "nor beside it")
}

// A read answers with the whole file or refuses: a file at the cap is read,
// one byte over it is not.
func TestAppData_ReadIsCapped(t *testing.T) {
	inst, svc, _ := newAppDataSetup(t)
	svc.SetMaxReadBytes(8)
	c := appDataClient(inst, "example.test/app")

	require.NoError(t, c.WriteFile(t.Context(), "at.bin", []byte("12345678")))
	data, err := c.ReadFile(t.Context(), "at.bin")
	require.NoError(t, err)
	assert.Equal(t, "12345678", string(data))

	require.NoError(t, c.WriteFile(t.Context(), "over.bin", []byte("123456789")))
	data, err = c.ReadFile(t.Context(), "over.bin")
	require.ErrorContains(t, err, "exceeds max read size")
	assert.Empty(t, data)
}

// Each app sees only its own area: the directory is keyed on the bus's
// sender, not on anything in the payload.
func TestAppData_AreasAreSeparateByApp(t *testing.T) {
	inst, _, _ := newAppDataSetup(t)
	a := appDataClient(inst, "example.test/a")
	b := appDataClient(inst, "example.test/b")
	require.NoError(t, a.WriteFile(t.Context(), "x.json", []byte("a")))
	_, err := b.ReadFile(t.Context(), "x.json")
	assert.ErrorIs(t, err, fs.ErrNotExist)
	entries, err := b.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// App ids nest, so one app's area can sit under another's directory. The
// outer app must not be able to see the inner one's directory, nor break it by
// taking its name first.
func TestAppData_NestedAppIdsAreSeparate(t *testing.T) {
	inst, _, _ := newAppDataSetup(t)
	outer := appDataClient(inst, "example.test/widgets")
	inner := appDataClient(inst, "example.test/widgets/table")

	require.NoError(t, outer.WriteFile(t.Context(), "table", []byte("outer")), "the outer app names a file after the inner app's segment")
	require.NoError(t, inner.WriteFile(t.Context(), "x.json", []byte("inner")), "the inner app's area still works")

	data, err := outer.ReadFile(t.Context(), "table")
	require.NoError(t, err)
	assert.Equal(t, "outer", string(data))
	entries, err := outer.List(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "table", entries[0].Name)

	_, err = outer.ReadFile(t.Context(), "x.json")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestAppData_NeedsTheCap(t *testing.T) {
	inst, _, _ := newAppDataSetup(t)
	c := fsbroker.NewAppDataClient(inst.NewClient("example.test/nocap", nil))
	err := c.WriteFile(t.Context(), "x.json", []byte("x"))
	assert.ErrorIs(t, err, inprocbus.ErrPermissionViolation)
}

func TestAppData_NoRootRefuses(t *testing.T) {
	inst, svc, _ := newAppDataSetup(t)
	svc.SetAppDataRoot("")
	c := appDataClient(inst, "example.test/app")
	err := c.WriteFile(t.Context(), "x.json", []byte("x"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no app data directory")
}

func TestAppData_Delete(t *testing.T) {
	inst, _, _ := newAppDataSetup(t)
	c := appDataClient(inst, "example.test/app")

	require.ErrorIs(t, c.RemoveFile(t.Context(), "missing.json"), fs.ErrNotExist)

	require.NoError(t, c.WriteFile(t.Context(), "temp.json", []byte("hi")))
	require.NoError(t, c.RemoveFile(t.Context(), "temp.json"))
	_, err := c.ReadFile(t.Context(), "temp.json")
	assert.ErrorIs(t, err, fs.ErrNotExist)
	entries, err := c.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, entries)

	require.ErrorIs(t, c.RemoveFile(t.Context(), "temp.json"), fs.ErrNotExist)
}

func TestAppData_WriteAndAppendCapped(t *testing.T) {
	inst, svc, _ := newAppDataSetup(t)
	svc.SetMaxWriteBytes(8)
	c := appDataClient(inst, "example.test/app")

	require.NoError(t, c.WriteFile(t.Context(), "ok.bin", []byte("12345678")))
	err := c.WriteFile(t.Context(), "big.bin", []byte("123456789"))
	require.ErrorContains(t, err, "exceeds max write size")

	require.NoError(t, c.WriteFile(t.Context(), "log.bin", []byte("12345")))
	require.NoError(t, c.AppendFile(t.Context(), "log.bin", []byte("678")))
	err = c.AppendFile(t.Context(), "log.bin", []byte("9"))
	require.ErrorContains(t, err, "exceeds max write size")
	got, err := c.ReadFile(t.Context(), "log.bin")
	require.NoError(t, err)
	assert.Equal(t, "12345678", string(got))
}

func TestAppData_DirQuotaEnforced(t *testing.T) {
	inst, svc, _ := newAppDataSetup(t)
	svc.SetMaxWriteBytes(16)
	svc.SetMaxAppDataBytes(10)
	c := appDataClient(inst, "example.test/app")

	require.NoError(t, c.WriteFile(t.Context(), "a.bin", []byte("123456")))
	require.NoError(t, c.WriteFile(t.Context(), "b.bin", []byte("7890")))

	// Exceeding quota via new file or append is refused.
	err := c.WriteFile(t.Context(), "c.bin", []byte("x"))
	require.ErrorContains(t, err, "exceeds quota")
	err = c.AppendFile(t.Context(), "b.bin", []byte("x"))
	require.ErrorContains(t, err, "exceeds quota")

	// Replacing an existing file within quota succeeds because its old size is replaced.
	require.NoError(t, c.WriteFile(t.Context(), "a.bin", []byte("abcdef")))

	// Deleting a file frees quota for new writes.
	require.NoError(t, c.RemoveFile(t.Context(), "b.bin"))
	require.NoError(t, c.WriteFile(t.Context(), "c.bin", []byte("1234")))

	// An area already over a lowered quota can shrink, and not grow.
	svc.SetMaxAppDataBytes(5)
	require.NoError(t, c.WriteFile(t.Context(), "a.bin", []byte("abcde")))
	require.ErrorContains(t, c.WriteFile(t.Context(), "a.bin", []byte("abcdef")), "exceeds quota")
}

// Writers that arrive together share one quota.
func TestAppData_DirQuotaHoldsUnderConcurrentWrites(t *testing.T) {
	inst, svc, _ := newAppDataSetup(t)
	svc.SetMaxAppDataBytes(10)
	c := appDataClient(inst, "example.test/app")
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := range 16 {
		wg.Go(func() {
			if c.WriteFile(t.Context(), "f"+strconv.Itoa(i), []byte("1234")) == nil {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 2, ok.Load())
}
