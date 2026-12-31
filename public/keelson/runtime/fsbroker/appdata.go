package fsbroker

// appdata.go — the app data area: one directory per app, owned by the
// runtime, which an app reaches by file NAME over runtime.fs.appdata.{op}. It is the
// Powerbox's answer for state an app keeps for itself rather than a file the
// user hands it: nothing is picked, so nothing waits on a person, and the
// authority is the manifest's `runtime.fs.appdata.>` declaration, which the bus
// enforces on publish. The broker keys the directory on the message's
// Sender — the bus's record of who published, not a payload claim — so an
// app can name only files in its own directory, and a name is a single path
// component, so it cannot name anything outside it.
//
// The ops are the ones a durable record needs and the handle ops do not give:
// an atomic replace (temporary file, fsync, rename), an append that is on
// disk when the reply lands, a stat and a listing.

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// SubjectAppDataPrefix is followed by the op: read, write, append, delete, stat, list.
// An app declares `runtime.fs.appdata.>` (Pub) to use its data area.
const SubjectAppDataPrefix = "runtime.fs.appdata."

const (
	AppDataOpRead   = "read"
	AppDataOpWrite  = "write"
	AppDataOpAppend = "append"
	AppDataOpDelete = "delete"
	AppDataOpStat   = "stat"
	AppDataOpList   = "list"
)

// AppDataDirEnv overrides where the app data areas live.
var AppDataDirEnv = env.NewPath(env.Spec{
	Name:        "BOXER_FS_APPDATA_DIR",
	Description: "fs broker: root of the per-app data areas (runtime.fs.appdata.*); empty uses <user config dir>/boxer/appdata",
	Category:    env.CategorySystem,
})

// maxAppDataNameLen bounds a file name in a data area.
const maxAppDataNameLen = 128

// AppDataRequest is the payload of every runtime.fs.appdata.{op} request. Like
// [DialogRequest] it is an ephemeral control-plane value and rides the
// buscodec default (canonical CBOR) path.
type AppDataRequest struct {
	// Name is the file within the app's data area: one path component of
	// letters, digits, '.', '_' and '-', not starting with '.'. Unused by list.
	Name string `cbor:"name"`
	// Data is what write stores and append adds.
	Data []byte `cbor:"data,omitempty"`
}

// AppDataEntry describes one file of a data area.
type AppDataEntry struct {
	Name    string `cbor:"name"`
	Size    int64  `cbor:"size"`
	ModTime int64  `cbor:"modTime"` // unix nanoseconds
}

// AppDataReply answers every runtime.fs.appdata.{op} request.
type AppDataReply struct {
	Ok     bool   `cbor:"ok"`
	Reason string `cbor:"reason,omitempty"`
	// NotExist is set when the named file is absent: a failed read, or a
	// stat that found nothing (Ok stays true for a stat).
	NotExist bool `cbor:"notExist,omitempty"`
	// Data is what read returned.
	Data []byte `cbor:"data,omitempty"`
	// Entry describes the file after write, append and stat.
	Entry AppDataEntry `cbor:"entry"`
	// Entries is what list returned, by name.
	Entries []AppDataEntry `cbor:"entries,omitempty"`
	// Location is the file's host path after write, append and stat. It is
	// for display — the app shows it so an operator can find the file from
	// a shell — and never needed to address the file.
	Location string `cbor:"location,omitempty"`
}

func MarshalAppDataRequest(r AppDataRequest) (b []byte, err error) {
	b, err = buscodec.Encode(r)
	if err != nil {
		err = eh.Errorf("fsbroker: marshal appdata request: %w", err)
	}
	return
}

func UnmarshalAppDataRequest(b []byte) (r AppDataRequest, err error) {
	if len(b) == 0 {
		return
	}
	r, err = buscodec.Decode[AppDataRequest](b)
	if err != nil {
		err = eh.Errorf("fsbroker: unmarshal appdata request: %w", err)
	}
	return
}

func MarshalAppDataReply(r AppDataReply) (b []byte, err error) {
	b, err = buscodec.Encode(r)
	if err != nil {
		err = eh.Errorf("fsbroker: marshal appdata reply: %w", err)
	}
	return
}

func UnmarshalAppDataReply(b []byte) (r AppDataReply, err error) {
	r, err = buscodec.Decode[AppDataReply](b)
	if err != nil {
		err = eh.Errorf("fsbroker: unmarshal appdata reply: %w", err)
	}
	return
}

// defaultAppDataRoot is [AppDataDirEnv], else <user config dir>/boxer/appdata:
// the areas hold records meant to survive a reboot, which rules the cache
// directory out. Empty when the host has neither, and the ops then refuse.
func defaultAppDataRoot() (root string) {
	if root = AppDataDirEnv.Get(); root != "" {
		return
	}
	if cfg, err := os.UserConfigDir(); err == nil {
		root = filepath.Join(cfg, "boxer", "appdata")
	}
	return
}

// SetAppDataRoot sets the root of the data areas; empty disables them.
func (inst *Service) SetAppDataRoot(root string) {
	inst.mu.Lock()
	inst.appDataRoot = root
	inst.mu.Unlock()
}

// appDataFilesDir is the leaf directory that holds an area's files. App ids
// nest ("x/widgets" and "x/widgets/table" are both valid), so the directory of
// one id's segments can hold another's; keeping the files one level down, in
// a directory no segment can be named, keeps an app's file names apart from
// the directories of the apps nested under it.
const appDataFilesDir = "@files"

// appDataDir is the data area of appId: the root, then one directory per
// segment of the id, so the tree reads as the ids do, then [appDataFilesDir].
func (inst *Service) appDataDir(appId app.AppIdT) (dir string, err error) {
	inst.mu.Lock()
	root := inst.appDataRoot
	inst.mu.Unlock()
	if root == "" {
		err = errors.New("no app data directory on this host")
		return
	}
	segs := strings.Split(string(appId), "/")
	for _, s := range segs {
		if s == "" || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "@") || strings.ContainsAny(s, "\\\x00") {
			err = eb.Build().Str("appId", string(appId)).Errorf("app id does not name a data area")
			return
		}
	}
	dir = filepath.Join(append(append([]string{root}, segs...), appDataFilesDir)...)
	return
}

// ValidAppDataName reports whether name can name a file in a data area.
func ValidAppDataName(name string) (ok bool) {
	if name == "" || len(name) > maxAppDataNameLen || name[0] == '.' {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func (inst *Service) handleAppData(msg *app.Msg) {
	op := strings.TrimPrefix(msg.Subject, SubjectAppDataPrefix)
	r, err := inst.appData(msg.Sender, op, msg.Payload)
	if err != nil {
		r = AppDataReply{Reason: err.Error()}
	}
	payload, merr := MarshalAppDataReply(r)
	if merr != nil {
		inst.log.Warn().Err(merr).Str("op", op).Msg("fsbroker: appdata reply marshal")
		return
	}
	_ = inst.busClient.Publish(msg.Reply, payload)
}

func (inst *Service) appData(sender app.AppIdT, op string, payload []byte) (r AppDataReply, err error) {
	var req AppDataRequest
	req, err = UnmarshalAppDataRequest(payload)
	if err != nil {
		return
	}
	var dir string
	dir, err = inst.appDataDir(sender)
	if err != nil {
		return
	}
	if op == AppDataOpList {
		r.Entries, err = listAppData(dir)
		r.Ok = err == nil
		return
	}
	if !ValidAppDataName(req.Name) {
		err = eb.Build().Str("name", req.Name).Errorf("not a data area file name")
		return
	}
	path := filepath.Join(dir, req.Name)
	inst.mu.Lock()
	maxRead := inst.maxReadBytes
	maxWrite := inst.maxWriteBytes
	maxDir := inst.maxAppDataBytes
	inst.mu.Unlock()
	if maxRead <= 0 {
		maxRead = DefaultMaxReadBytes
	}
	if maxWrite <= 0 {
		maxWrite = DefaultMaxWriteBytes
	}
	if maxDir <= 0 {
		maxDir = DefaultMaxAppDataBytes
	}
	if op == AppDataOpWrite || op == AppDataOpAppend || op == AppDataOpDelete {
		inst.appDataMu.Lock()
		defer inst.appDataMu.Unlock()
	}
	switch op {
	case AppDataOpRead:
		r.Data, err = readCapped(path, maxRead)
		if errors.Is(err, fs.ErrNotExist) {
			return AppDataReply{NotExist: true, Reason: "no such file: " + req.Name}, nil
		}
	case AppDataOpWrite:
		if int64(len(req.Data)) > maxWrite {
			err = eb.Build().Int64("maxWriteBytes", maxWrite).Errorf("write exceeds max write size")
			return
		}
		if err = checkAppDataQuota(dir, req.Name, int64(len(req.Data)), false, maxDir); err != nil {
			return
		}
		err = replaceFile(dir, path, req.Data)
	case AppDataOpAppend:
		var curSize int64
		if st, serr := os.Stat(path); serr == nil {
			curSize = st.Size()
		} else if !errors.Is(serr, fs.ErrNotExist) {
			err = serr
			return
		}
		if curSize+int64(len(req.Data)) > maxWrite {
			err = eb.Build().Int64("maxWriteBytes", maxWrite).Errorf("file exceeds max write size")
			return
		}
		if err = checkAppDataQuota(dir, req.Name, int64(len(req.Data)), true, maxDir); err != nil {
			return
		}
		err = appendFile(dir, path, req.Data)
	case AppDataOpDelete:
		err = os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return AppDataReply{NotExist: true, Reason: "no such file: " + req.Name}, nil
		}
		if err != nil {
			return
		}
		syncDir(dir)
		return AppDataReply{Ok: true}, nil
	case AppDataOpStat:
		// A stat of a missing file is an answer, not a failure.
	default:
		err = eb.Build().Str("op", op).Errorf("unsupported appdata op")
	}
	if err != nil {
		return
	}
	r.Ok = true
	if op != AppDataOpRead {
		st, serr := os.Stat(path)
		switch {
		case errors.Is(serr, fs.ErrNotExist):
			r.NotExist = true
		case serr != nil:
			return AppDataReply{}, serr
		default:
			r.Entry = AppDataEntry{Name: req.Name, Size: st.Size(), ModTime: st.ModTime().UnixNano()}
			r.Location = path
		}
	}
	return
}

// checkAppDataQuota verifies that adding addBytes (for append) or replacing
// targetName with addBytes (for write) keeps the total regular-file bytes in
// dir within maxDir. A change that does not make the area larger is always
// allowed: an area over its quota — the quota came later, or was lowered —
// must be able to shrink.
func checkAppDataQuota(dir string, targetName string, addBytes int64, isAppend bool, maxDir int64) (err error) {
	entries, lerr := listAppData(dir)
	if lerr != nil {
		return lerr
	}
	var total int64
	grow := addBytes
	for _, e := range entries {
		total += e.Size
		if !isAppend && e.Name == targetName {
			grow -= e.Size
		}
	}
	if grow > 0 && total+grow > maxDir {
		return eb.Build().Int64("maxDirBytes", maxDir).Errorf("app data area exceeds quota")
	}
	return nil
}

func readCapped(path string, max int64) (data []byte, err error) {
	if max <= 0 {
		max = DefaultMaxReadBytes
	}
	var f *os.File
	f, err = os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	data, err = io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(data)) > max {
		data, err = nil, eb.Build().Int64("maxReadBytes", max).Errorf("file exceeds max read size")
	}
	return
}

// replaceFile writes data to a temporary file beside path, syncs it, renames
// it over path and syncs the directory, so the name holds either the old
// bytes or the new ones, never a part.
func replaceFile(dir string, path string, data []byte) (err error) {
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	var f *os.File
	f, err = os.CreateTemp(dir, ".appdata-*")
	if err != nil {
		return
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return
	}
	syncDir(dir)
	return
}

// appendFile appends data to path and syncs it before returning.
func appendFile(dir string, path string, data []byte) (err error) {
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	var f *os.File
	f, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return
}

// syncDir makes a rename in dir durable; best effort, as not every platform
// can open a directory for syncing.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// listAppData lists the files of a data area by name; a missing area is empty.
// Temporary files of an unfinished replace, and anything else no name could
// address, are left out.
func listAppData(dir string) (entries []AppDataEntry, err error) {
	var des []os.DirEntry
	des, err = os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return
	}
	for _, de := range des {
		if !de.Type().IsRegular() || !ValidAppDataName(de.Name()) {
			continue
		}
		info, ierr := de.Info()
		if ierr != nil {
			continue
		}
		entries = append(entries, AppDataEntry{Name: de.Name(), Size: info.Size(), ModTime: info.ModTime().UnixNano()})
	}
	return
}

// AppDataClient is an app's side of its data area. Its ReadFile, WriteFile
// and AppendFile have the shape a store over names wants (a missing file is
// an error wrapping fs.ErrNotExist). Every call is a bus request; call it off
// the frame goroutine.
type AppDataClient struct {
	bus     app.BusI
	timeout time.Duration
}

func NewAppDataClient(bus app.BusI) (inst *AppDataClient) {
	return &AppDataClient{bus: bus, timeout: HandleOpTimeout}
}

func (inst *AppDataClient) request(ctx context.Context, op string, req AppDataRequest) (r AppDataReply, err error) {
	var payload, body []byte
	payload, err = MarshalAppDataRequest(req)
	if err != nil {
		return
	}
	body, err = app.RequestWithin(ctx, inst.bus, inst.timeout, SubjectAppDataPrefix+op, payload)
	if err != nil {
		return
	}
	r, err = UnmarshalAppDataReply(body)
	if err != nil {
		return
	}
	switch {
	case r.NotExist && !r.Ok:
		err = eb.Build().Str("op", op).Str("name", req.Name).Errorf("fsbroker: appdata: %w", fs.ErrNotExist)
	case !r.Ok:
		err = eb.Build().Str("op", op).Str("name", req.Name).Errorf("fsbroker: appdata: %w", errors.New(r.Reason))
	}
	return
}

func (inst *AppDataClient) ReadFile(ctx context.Context, name string) (data []byte, err error) {
	var r AppDataReply
	r, err = inst.request(ctx, AppDataOpRead, AppDataRequest{Name: name})
	data = r.Data
	return
}

func (inst *AppDataClient) WriteFile(ctx context.Context, name string, data []byte) (err error) {
	_, err = inst.Write(ctx, name, data)
	return
}

// AppendFile appends data to name in the app's data area.
func (inst *AppDataClient) AppendFile(ctx context.Context, name string, data []byte) (err error) {
	_, err = inst.request(ctx, AppDataOpAppend, AppDataRequest{Name: name, Data: data})
	return
}

// RemoveFile deletes name from the app's data area; a missing file returns
// an error wrapping fs.ErrNotExist.
func (inst *AppDataClient) RemoveFile(ctx context.Context, name string) (err error) {
	_, err = inst.request(ctx, AppDataOpDelete, AppDataRequest{Name: name})
	return
}

// Write replaces name and returns what the broker reports of it afterwards.
func (inst *AppDataClient) Write(ctx context.Context, name string, data []byte) (r AppDataReply, err error) {
	return inst.request(ctx, AppDataOpWrite, AppDataRequest{Name: name, Data: data})
}

// Stat describes name; r.NotExist is set when it is absent.
func (inst *AppDataClient) Stat(ctx context.Context, name string) (r AppDataReply, err error) {
	return inst.request(ctx, AppDataOpStat, AppDataRequest{Name: name})
}

// List names the files of the data area.
func (inst *AppDataClient) List(ctx context.Context) (entries []AppDataEntry, err error) {
	var r AppDataReply
	r, err = inst.request(ctx, AppDataOpList, AppDataRequest{})
	entries = r.Entries
	return
}
