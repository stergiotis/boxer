package ladingfs

import (
	"context"
	"maps"
	"os"
	"slices"
	"strings"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingpolicy"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

func dumpFlag() cli.Flag {
	return &cli.StringFlag{Name: "dump",
		Usage: "read this dump file instead of a store, with no server; when it holds one mount, an address may leave the mount out (:PATH)"}
}

// source is what a reading verb reads: a store, or a dump file.
type source struct {
	dump   *ladingdump.Dump
	exec   recordstore.ExecutorI
	layout ladingschema.Layout
	stores lading.Stores

	ledger   map[identifier.TaggedId][]ladingadapter.Snapshot
	policies map[identifier.TaggedId]ladingpolicy.LadingMount
	// policiesErr is why policies may lack some; a listing shows those
	// mounts by id and a name that is not found says so.
	policiesErr error
}

// openSource opens what the command's flags name: the dump under --dump where
// the command has that flag, and else the store.
func openSource(ctx context.Context, cmd *cli.Command) (src *source, err error) {
	if name := cmd.String("dump"); name != "" {
		if cmd.String("database") != "" {
			return nil, eh.Errorf("--dump and --database are exclusive")
		}
		src = &source{}
		src.dump, err = openDump(name)
		return
	}
	exec, err := connect(ctx)
	if err != nil {
		return
	}
	src = &source{exec: exec, layout: layoutOf(cmd)}
	err = lading.VerifyIn(ctx, exec, src.layout)
	if err != nil {
		return nil, eb.Build().Str("database", src.layout.DatabaseName()).Errorf("no usable store: %w", err)
	}
	src.stores = lading.NewStores(exec, src.layout)
	return
}

func openDump(name string) (d *ladingdump.Dump, err error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, eh.Errorf("%w", err)
	}
	defer func() { _ = f.Close() }()
	d, err = ladingdump.Open(f)
	if err != nil {
		err = eb.Build().Str("file", name).Errorf("open the dump: %w", err)
	}
	return
}

func (inst *source) close() {
	if inst.stores.Meta != nil {
		inst.stores.Meta.Close()
	}
	if inst.stores.Data != nil {
		inst.stores.Data.Close()
	}
}

// snapshots is every mount's complete snapshots, newest first, read once. A
// snapshot loaded twice is listed once; `boxer fs verify` is what reports it.
func (inst *source) snapshots(ctx context.Context) (ledger map[identifier.TaggedId][]ladingadapter.Snapshot, err error) {
	if inst.ledger != nil {
		return inst.ledger, nil
	}
	if inst.dump != nil {
		ledger = inst.dump.Ledger()
	} else if ledger, err = ladingadapter.LedgerIn(ctx, inst.exec, inst.layout); err != nil {
		return nil, eh.Errorf("list the snapshots: %w", err)
	}
	for mount, snaps := range ledger {
		ledger[mount] = slices.CompactFunc(snaps, func(a, b ladingadapter.Snapshot) bool { return a.Snap.Equal(b.Snap) })
	}
	inst.ledger = ledger
	return
}

// names is the policy recorded for each mount that has one. A dump carries
// none.
func (inst *source) names(ctx context.Context) map[identifier.TaggedId]ladingpolicy.LadingMount {
	if inst.policies != nil || inst.dump != nil {
		return inst.policies
	}
	inst.policies = map[identifier.TaggedId]ladingpolicy.LadingMount{}
	table := inst.layout.PolicyTable()
	readTable, err := factsschema.ReadTableFor(table)
	if err != nil {
		inst.policiesErr = err
		return inst.policies
	}
	st := ladingpolicy.NewPolicyStore(inst.exec, nil, ladingpolicy.PolicyStoreConfig{Table: table, ReadTable: readTable})
	defer st.Close()
	inst.policies, inst.policiesErr = ladingpolicy.Current(ctx, st)
	return inst.policies
}

// mount resolves the mount part of an address, or a --mount flag: an id, or a
// recorded name. It does not ask whether the mount has a snapshot.
func (inst *source) mount(ctx context.Context, text string) (mount identifier.TaggedId, err error) {
	if text == "" {
		if inst.dump == nil {
			err = eh.Errorf("the address names no mount; `boxer fs mounts` lists them")
			return
		}
		ledger, _ := inst.snapshots(ctx)
		if len(ledger) != 1 {
			err = eb.Build().Int("mounts", len(ledger)).Errorf("the dump holds more than one mount; name one, `boxer fs mounts --dump FILE` lists them")
			return
		}
		for mount = range ledger {
		}
		return
	}
	mount, isID, err := mountID(text)
	if isID || err != nil {
		return
	}
	if inst.dump != nil {
		err = eb.Build().Str("mount", text).Errorf("not a mount id, and a dump records no names; `boxer fs mounts --dump FILE` lists the ids")
		return
	}
	var ids []identifier.TaggedId
	for id, pol := range inst.names(ctx) {
		if pol.Name == text {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	switch len(ids) {
	case 1:
		return ids[0], nil
	case 0:
		b := eb.Build().Str("mount", text).Str("table", inst.layout.PolicyTable())
		if inst.policiesErr != nil {
			return 0, b.Errorf("no mount goes by that name, and not all names could be read: %w", inst.policiesErr)
		}
		return 0, b.Errorf("no mount goes by that name; `boxer fs mounts` lists them")
	}
	spelled := make([]string, len(ids))
	for i, id := range ids {
		spelled[i] = textValue(id)
	}
	return 0, eb.Build().Str("mount", text).Strs("ids", spelled).Errorf("more than one mount goes by that name; use the id")
}

// mountID reads a mount written as an id. isID is false for text that is no
// number, which may be a name; a number that is no mount id is an error.
// Sixteen hex digits with a letter among them are the SFTP head's directory
// name for a mount.
func mountID(text string) (mount identifier.TaggedId, isID bool, err error) {
	digits := strings.Trim(text, "0123456789") == ""
	if digits || strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		mount, err = parseMount(text)
		return mount, true, err
	}
	if len(text) == 16 {
		if v, perr := parseUint(text, 16); perr == nil && identifier.TaggedId(v).IsValid() {
			return identifier.TaggedId(v), true, nil
		}
	}
	return
}

// pinned is an address resolved to one snapshot.
type pinned struct {
	mount identifier.TaggedId
	snap  ladingadapter.Snapshot
	path  string
}

func (inst pinned) scope() ladingsql.Scope {
	return ladingsql.Scope{Mount: inst.mount, Snap: inst.snap.Snap}
}

// pin resolves an address that has to name one snapshot of one mount.
func (inst *source) pin(ctx context.Context, a address) (p pinned, err error) {
	if a.mount == wildcard || a.snap.all {
		err = eb.Build().Str("address", a.text).Errorf("this needs one snapshot of one mount; * names many")
		return
	}
	p.path = a.path
	p.mount, err = inst.mount(ctx, a.mount)
	if err != nil {
		return
	}
	ledger, err := inst.snapshots(ctx)
	if err != nil {
		return
	}
	snaps := ledger[p.mount]
	if len(snaps) == 0 {
		err = eb.Build().Stringer("mount", hexID(p.mount)).Errorf("the mount has no complete snapshot here; `boxer fs mounts` lists those that do")
		return
	}
	at := a.snap.back
	if !a.snap.at.IsZero() {
		at = slices.IndexFunc(snaps, func(s ladingadapter.Snapshot) bool { return s.Snap.Equal(a.snap.at) })
		if at < 0 {
			err = eb.Build().Stringer("mount", hexID(p.mount)).Time("snapshot", a.snap.at).Time("newest", snaps[0].Snap).
				Errorf("the mount has no complete snapshot of that instant; `boxer fs snapshots` lists them")
			return
		}
	}
	if at >= len(snaps) {
		err = eb.Build().Stringer("mount", hexID(p.mount)).Int("snapshots", len(snaps)).Int("back", at).
			Errorf("the mount has fewer snapshots than that")
		return
	}
	p.snap = snaps[at]
	return
}

// scope resolves an address that may name many. One snapshot is pinned to its
// instant, so every statement of a command is about the same one.
func (inst *source) scope(ctx context.Context, a address) (scope ladingsql.Scope, err error) {
	if a.mount == wildcard {
		if a.snap.back > 0 {
			err = eb.Build().Str("address", a.text).Errorf("latest~N counts back in one mount; name it")
			return
		}
		return ladingsql.Scope{AllMounts: true, AllSnapshots: a.snap.all, Snap: a.snap.at}, nil
	}
	if a.snap.all {
		scope.AllSnapshots = true
		scope.Mount, err = inst.mount(ctx, a.mount)
		return
	}
	p, err := inst.pin(ctx, a)
	return p.scope(), err
}

// refs lists the snapshots an address names, by mount and then newest first.
func (inst *source) refs(ctx context.Context, a address) (refs []ladingdump.Ref, err error) {
	if a.mount != wildcard && !a.snap.all {
		var p pinned
		p, err = inst.pin(ctx, a)
		return []ladingdump.Ref{{Mount: p.mount, Snap: p.snap.Snap}}, err
	}
	ledger, err := inst.snapshots(ctx)
	if err != nil {
		return
	}
	mounts := slices.Sorted(maps.Keys(ledger))
	if a.mount != wildcard {
		var mount identifier.TaggedId
		mount, err = inst.mount(ctx, a.mount)
		if err != nil {
			return
		}
		mounts = []identifier.TaggedId{mount}
	}
	for _, mount := range mounts {
		if a.snap.all {
			for _, s := range ledger[mount] {
				refs = append(refs, ladingdump.Ref{Mount: mount, Snap: s.Snap})
			}
			continue
		}
		one := a
		one.mount = textValue(mount)
		var p pinned
		p, err = inst.pin(ctx, one)
		if err != nil {
			return
		}
		refs = append(refs, ladingdump.Ref{Mount: mount, Snap: p.snap.Snap})
	}
	if len(refs) == 0 {
		err = eb.Build().Str("address", a.text).Errorf("no complete snapshot goes by that address")
	}
	return
}

// view opens a pinned snapshot as a file system. Without content it holds the
// entries alone, read in one pass.
func (inst *source) view(ctx context.Context, p pinned, content bool) (fsys *ladingadapter.FS, err error) {
	if inst.dump != nil {
		return inst.dump.FS(ladingdump.Ref{Mount: p.mount, Snap: p.snap.Snap})
	}
	stores := inst.stores
	if !content {
		stores.Data = nil
	}
	fsys, err = ladingadapter.Open(stores, p.mount, p.snap.Snap, ladingadapter.WithContext(ctx))
	if err != nil {
		return nil, eh.Errorf("open the snapshot: %w", err)
	}
	return
}

// hexID prints a mount id the way every surface accepts it.
type hexID identifier.TaggedId

func (inst hexID) String() string { return textValue(identifier.TaggedId(inst)) }

// oneAddress reads the command's only argument as an address. Over a dump it
// may be missing, which is the root of its only mount's newest snapshot.
func oneAddress(cmd *cli.Command) (a address, err error) {
	switch {
	case cmd.NArg() == 1:
		return parseAddress(cmd.Args().First())
	case cmd.NArg() == 0 && cmd.String("dump") != "":
		return parseAddress("")
	}
	err = eh.Errorf("exactly one argument, an address: " + addressUsage + "; `boxer fs mounts` lists the mounts")
	return
}
