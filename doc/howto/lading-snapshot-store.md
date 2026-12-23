---
type: how-to
audience: developer or operator putting a file tree into the lading store
status: draft
# reviewed-by: "@<handle>"   # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD  # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to snapshot a file tree and query it

The task-oriented walk through the lading store: provision it, snapshot a
tree, then read that snapshot back three ways — as an `io/fs.FS` in Go, as SQL,
and as a file system rclone can mount. What the store *is* and why it is shaped
this way is [ADR-0198](../adr/0198-fs-snapshot-store.md); this page is the order
to do things in, and what the failures look like.

One distinction carries the page. **A snapshot is written once and never
changes.** There is no update path anywhere — not in the walker, not in the
adapter, not over SFTP — so every "modify" question below has the same answer:
take another snapshot. That is what makes the reads cacheable, the retention
declarative, and an interrupted walk something you can ignore rather than clean
up.

Package names are `lading*` and the ClickHouse tables are `boxer.fs*`. The two
answer different questions: `lading` is which subsystem owns them, `fs` is what
they hold, and it is the table names a query author sees.

To read the page by running it, [`scripts/dev/lading-demo.sh`](../../scripts/dev/lading-demo.sh)
does §1 to §3 against this repository — the tables, then five mounts: the
tracked tree, `doc/`, the `lading` packages, the checkout metadata-only, and a
generated tree carrying the edge cases §9 lists. It prints §5's and §6's read
paths with the ids filled in, writes a file of §5's queries with this run's
mounts and snapshots in them, and `lading-demo.sh purge` takes it back out.

## 1. Provision the tables

Once per store, and idempotently at every start:

```go
err := lading.Provision(ctx, exec, ladingschema.ProfileCorpus)   // creates + finishes
err = lading.Verify(ctx, exec)                                    // checks the live shape
```

`exec` is any `recordstore.ExecutorI` — `storeexec.New(chclient…)` against a
server, or `chexec.NewLocalExecutor` for a test. Provision creates
`boxer.fsmeta`, `boxer.fsdata` and `boxer.fssnap`, adds the materialised tree
columns, the path constraint and the directory skip index, and installs the
view that fills the snapshot index. `Verify` is not optional in a long-running
process: `CREATE TABLE IF NOT EXISTS` succeeds against any older shape, and a
table lacking a column the store reads fails every read until it is migrated
(`boxer schema plan` lists the statements).

**The profile is fixed at creation.** `ProfileCorpus` (few mounts, large files:
one block per mark, 1 MiB blocks, per-block digests) and `ProfileFleet` (very
many small trees) differ only in table parameters. A table that already exists
keeps the profile it was made under — changing it is a migration, not a
restart.

## 2. Get a mount id

A mount is identified by **a tagged id your application mints under its own
tag** ([ADR-0106](../adr/0106-identity-fibonacci-tags-build-tag-retirement.md)). The store claims no tag,
mints no id, never inspects the body and never assumes a tag width; it carries
what you give it. Two applications' mounts can share one store and cannot
collide, because the code is prefix-free.

Practically: claim a tag with `tagmint`, mint under it, and keep the id. Every
surface below accepts it in the spellings that suit them — a bare `uint64` in
Go, decimal or `0x`-prefixed in SQL and on the command line, 16 hex digits as a
directory name over SFTP.

Name→id resolution is yours, not the store's. `ladingingest.RecordPolicy`
writes a mount's declared policy — name, store, retention class, inline
threshold, text rule — to `boxer.facts` as a registry you can read back, and it
is deliberately *not* called by `Snapshot`: a policy is edited rarely, a
snapshot happens often, and calling it per walk turns a registry into a log.

## 3. Take a snapshot

```go
pol := ladingingest.DefaultPolicy()      // 30 days, 4 MiB inline, newline-cut text
pol.Ttl = ladingingest.TtlClass7d

res, err := ladingingest.Snapshot(ctx, os.DirFS("/some/tree"), mount, pol,
    lading.Stores{Meta: metaStore, Data: dataStore})
```

`res` carries the snapshot's instant (`res.Snap` — the name you pin to later),
its expiry, and the walk's totals. Any `fs.FS` works: `os.DirFS`, an
`embed.FS`, a `zip.Reader`, an `fstest.MapFS`, a capability grant, or the
rclone source of §7.

The same walk from the command line, for a tree the process can read:

```sh
boxer fs snapshot --mount 0x3BFE363BCF148002 --name my-tree --ttl-days 7 /some/tree
boxer fs snapshot --mount 0x3BFE363BCF148002 --remote s3:bucket/prefix   # any rclone remote (§7)
```

`--name` also writes the policy record, so the `lading` sqlapplet book and the
browser show the mount by that name; `--meta-only`, `--inline-max`,
`--text-rule`, `--skip-ref-hash` and `--profile` mirror the policy fields
below, and the tables are provisioned idempotently first unless
`--no-provision` is given — with `--name`, so is the facts table in the
store's database that the record goes to, and under `--no-provision` a
missing one stops the command before the walk. `--database` names a store that lives outside the
default database (§1); every `boxer fs` verb takes it. The command prints the
snapshot's instant and the walk's totals.

What the policy decides:

| Field | Effect |
|---|---|
| `Ttl` | retention class, **in whole days**. Rows expire at the end of the snapshot's day plus the class. |
| `InlineMax` | files up to this size have their content stored; larger ones record `ref` — size, mtime and hash, no bytes. It is also the walker's memory bound per file. |
| `SkipRefHash` | leave files above `InlineMax` unread: `ref` with size and mtime and an empty hash. The default streams each through BLAKE3, which is a full read of every large file per walk. |
| `Text` | `TextRuleSniff` cuts text at newlines; `TextRuleNever` cuts everything at fixed offsets. |
| `MetaOnly` | stat only: no blocks at all, one row per node. |
| `Profile` | block size, and whether each block carries its own BLAKE3 digest. |

**Whole days is a constraint, not a style.** The tables partition by expiry day
and drop whole parts; a sub-day class would leave partitions partially expired,
and a partially expired part keeps its expired rows through every background
merge. `Policy` refuses a zero class for the same reason.

**A failed walk needs no cleanup.** The root row is written last, alone, after
everything else is durable — and a snapshot is complete exactly when that row
exists. A walk that dies half way leaves rows no query can reach, which `TTL`
then removes. Retry by taking a new snapshot; there is nothing to roll back.
Every read path applies the rule: the macros resolve snapshots from the index,
the adapter refuses an instant with no root row on its first call, and the
SFTP head lists only what the index lists.

**A node that cannot be read becomes a row, not an error.** Its `err` column
carries the failure and the walk continues, so a tree with one unreadable
directory is still a snapshot and the failure is queryable:
`SELECT path, err FROM fs(m) WHERE err != ''`.

## 4. Read it back in Go

```go
view, found, err := ladingadapter.OpenLatest(ctx, exec, stores, mount)
data, err := fs.ReadFile(view, "a/b.txt")
```

The result is an ordinary `fs.FS` — `StatFS`, `ReadDirFS`, `ReadFileFS`,
`GlobFS`, `ReadLinkFS`, `SubFS`, with a `File` that is also an `io.ReaderAt`
and an `io.Seeker`. `testing/fstest.TestFS` passes against it.

Pin a specific snapshot with `ladingadapter.Open(stores, mount, snap)`;
`Snapshots(ctx, exec, mount)` lists the complete ones newest-first, and
`Mounts(ctx, exec)` lists the store's mounts. Both read the snapshot index, so
they cost one row per snapshot rather than a scan.

**The view cannot shift under you.** Every query it issues carries the mount
and the snapshot, so a walk finishing while you read changes nothing you can
see. That is also why its caches never invalidate.

Two reads fail on purpose rather than returning zero bytes:

- `ErrNoContent` — a directory, a symlink, or a file under a metadata-only
  policy. It lists and stats; it has no bytes.
- `ErrReferenced` — a `ref` entry, whose content was above the inline
  threshold. Supply a `SourceFetcherI` through
  `ladingadapter.WithSourceFetcher` to serve those from wherever the original
  still lives; without one the store will not pretend.

### The same from a shell

The reading verbs of `boxer fs` take one form of address,
`MOUNT[@SNAPSHOT][:PATH]`:

```sh
boxer fs mounts                          # what there is, with the recorded names
boxer fs snapshots my-tree               # its snapshots; the address column is pasteable
boxer fs ls my-tree:doc                  # the newest snapshot
boxer fs ls -R my-tree@latest~1:doc      # the one before it
boxer fs stat my-tree:doc/README.md
boxer fs cat 0x3BFE363BCF148002@2026-08-20T10:15:00.967744578Z:doc/README.md
```

`MOUNT` is an id or a name recorded with `--name`; a name two mounts carry is
refused with their ids. `SNAPSHOT` is `latest`, `latest~N`, or an instant in
the spelling these commands print, the SFTP head's or Unix nanoseconds. `cat`
compares the content with the recorded digest before it prints any of it.

`--json` prints one object per row instead of the table, for a script or an
agent. A listing stops at `--limit` rows, 1000 unless told otherwise, and says
so on standard error. `--dump FILE` reads a dump (§8) instead of a store, with
no server. `boxer fs <verb> --help` has the rest.

## 5. Query it in SQL

Three table-function macros, expanded before the statement leaves the process:

```sql
SELECT path, size FROM fs(0x3BFE363BCF148001) WHERE NOT is_dir ORDER BY size DESC LIMIT 20
```

| Macro | Grain | Columns |
|---|---|---|
| `fs(m[, snap])` | one row per node per snapshot | `mount`, `path`, `snap`, `expires_at`, `node_kind`, `content`, `mode`, `block_size`, `blocks`, `size`, `mtime`, `link_target`, `err`, `content_hash`, `text`, `name`, `dir`, `depth`, `ext`, `is_dir`, `is_symlink` |
| `fsdata(m[, snap])` | one row per stored block | `mount`, `path`, `seq`, `snap`, `expires_at`, `data`, `hash`, `line0` |
| `fssnap(m)` | one row per complete snapshot | `mount`, `snap`, `expires_at`, `snap_entries`, `snap_bytes`, `ttl_class`, `text_rule`, `inline_max` |

The second argument selects the snapshot: omitted means the newest complete
one, `'*'` means all of them, a **string** is a datetime literal, and a
**number** is Unix nanoseconds. Those are not interchangeable — a plain number
handed to `toDateTime64` is read as *seconds* whatever the scale says, so
nanoseconds saturate to the year 2262 and match nothing. The expansion uses
`fromUnixTimestamp64Nano`; if you build such a literal by hand, do the same.

In `play` the macros expand through the standard pre-execute pass registry, so
typing one into the SQL editor works with nothing to wire. Elsewhere, run a
statement through the expansion directly:

```go
sql, err := ladingsql.Expand(ladingsql.Config{Visibility: vis}, userSQL)
```

From a shell, `boxer fs sql` expands a statement and runs it, if it only reads;
`--expand` prints it for another client instead:

```sh
boxer fs sql "SELECT ext, sum(size) AS bytes FROM fs(0x3BFE363BCF148002) GROUP BY ext ORDER BY bytes DESC"
```

`-` reads the statement from stdin. `SET param_m = '*';` lines ahead of it fill
the slots, so a chapter of the `lading` book runs as it is written.

`Config.Layout` is the same `ladingschema.Layout` the store was provisioned
under; the zero value is the default database.

A host that applies the registry instead binds a `MountVisibilityI` into the
value it hands `ApplyBestEffortBound`; without one the factory declines, the
macro is left alone, and the server answers "unknown table function `fs`". That
is deliberate — an expansion is an authorisation decision, so a host that
states no policy gets no expansion rather than a default one.

`Visibility` decides which mounts the statement may read, and **nil refuses
every mount** — a capability check that defaults to open is not one. Use
`VisibleSet{…}` for an explicit list, `VisibleUnderTag{…}` for "every id under
this tag", or `VisibleAll{}` where the caller has already decided. A mount you
may not read is refused at expansion rather than filtered, because "no rows"
and "not yours" are different answers.

What the expansion carries that you never type: the newest snapshot resolved
from the index (so it can only be a *complete* one), `expiresAt > now()` on the
same column the `TTL` names (so results and disk usage can only diverge in disk
usage), and the visibility check.

Worked queries — grep with real line numbers, history, diff between two
snapshots, `du`, identical content, the block audit — are ADR-0198 §7, and each
one runs as a test in `ladingsql`'s integration lane.

The common ones are verbs, written once in package `ladingquery` and shared
with the browser:

```sh
boxer fs find my-tree --ext md --min-size 10000 --largest
boxer fs grep -i 'todo' my-tree:doc
boxer fs diff my-tree                       # the newest snapshot against the one before
boxer fs diff my-tree@latest~5:doc my-tree:doc --ignore-times
boxer fs history my-tree:doc/README.md      # one path through every snapshot
boxer fs du my-tree
```

`find`, `grep` and `du` also take `*` for the mount or the snapshot. They run
in the server and so need a store; `boxer fs load` (§8) puts a dump into one.
The macros call leeway's read functions: a server that has none answers that
an `LW_…` function is unknown, and `boxer leeway sqlsurface install` installs
them.

## 6. Mount it with rclone

The store speaks SFTP on a pipe. rclone runs the head in place of ssh, so
there is no socket, no port and no credential — possession of the pipe is the
authorisation:

```sh
rclone mount --read-only \
  ':sftp,ssh="boxer fs sftp-stdio --mount 0x3BFE363BCF148001",shell_type=unix:/3bfe363bcf148001/latest' \
  /mnt/x
```

Two things have to be on the machine first, and neither comes with a checkout:

- **rclone 1.64 or later.** The `ssh` option is what makes rclone run a
  command instead of dialing a server, and distro packages can predate it
  (Ubuntu's 1.60 does).
  [scripts/dev/install-rclone.sh](../../scripts/dev/install-rclone.sh)
  installs a pinned release, checksum-verified, into `~/.local/bin` or the
  directory it is given.
- **`boxer` as an executable on `PATH`,** built from this tree or one recent
  enough to have `fs sftp-stdio`. rclone starts the command itself, not
  through a shell, so an alias or a shell function does not reach it. With
  the build environment of
  [ADR-0215](../adr/0215-retire-mimalloc-reproducible-builds.md) sourced:

  ```sh
  source scripts/dev/go-build-env.sh
  go build $BOXER_GO_FLAGS -tags "$BOXER_GO_TAGS" -o ~/.local/bin/boxer ./public/app
  ```

  An absolute path in `ssh="…"` works as well. A copy on `PATH` does not
  follow the checkout: rebuild it when the `fs` commands change.

The head reads the store with the ClickHouse settings of the shell rclone is
started from, as every `boxer` command does.

`shell_type=unix` is worth setting: without it rclone runs the command a second
time to probe the remote shell. The tree is:

```
/                              every mount this head may serve
/<mount>/                      its complete snapshots, and `latest`
/<mount>/<snapshot>/<path>     the snapshot itself
```

Mount directories are 16 hex digits; snapshot directories are
`20060102T150405.000000000Z`, so they sort chronologically. Time travel is `cd`
into another snapshot. `latest` is the only mutable name in the tree, which is
why a VFS cache of a snapshot path can be kept for a very long time
(`--read-only --dir-cache-time 1000h --vfs-cache-mode full`).

`boxer fs sftp-stdio` requires `--mount <id>` (repeatable) or an explicit
`--all-mounts`. A mount you may not read is *absent*, not forbidden — a tree
that answered "permission denied" for one name and "no such file" for another
would let a client enumerate what it cannot read.

mdedit's *File › Copy the rclone mount command* copies this command for the
snapshot the document it shows was read from, with `/mnt/x` to replace by a
directory of yours
([ADR-0342](../adr/0342-chat-artefact-export-to-lading-and-the-handover-to-mdedit-by-snapshot.md)
§SD5).

When the mount fails, the message says how far rclone got. In the order the
steps happen:

- **`couldn't connect to ssh-agent`**, or **`couldn't connect SSH: dial tcp
  :22: connect: connection refused`** — the rclone that ran ignores the `ssh`
  option and is dialing an ssh server; which of the two depends on whether an
  agent is running. `rclone help backend sftp` lists the option as
  `RCLONE_SFTP_SSH` where it exists. If a new rclone is installed and `which
  rclone` names it, the shell may still run the old one from its hash table,
  which `which` does not consult: `type rclone` shows what will run, and
  `hash -r` clears the stale entry.
- **`ssh external: start process: exec: "boxer": executable file not found in
  $PATH`** — rclone is new enough, and there is no `boxer` executable for it
  to start.
- **`couldn't initialise SFTP: error receiving version packet from server`** —
  `boxer` started and the SFTP handshake broke. What follows names the
  symptom, not the cause:
  - **`unexpected EOF`** — the command exited without writing anything. A
    `boxer` built before this subcommand existed answers `No help topic for
    'fs'` and exits; that is the usual cause, and it looks identical to a
    store that is genuinely unreachable.
  - **`packet too long`** — the command wrote something that is not SFTP to
    stdout. Anything on stdout corrupts the stream, a usage message included.

rclone discards the head's stderr, which is where the diagnosis goes, so run
the `ssh=` command by hand to read it. `rclone lsf` against the same remote
string exercises the whole path without FUSE or a mount point.

Everything else is rclone's: `rclone serve s3/webdav/nfs/docker` in front of
the pipe with rclone's own users, keys and TLS; `hasher` for checksums in
rclone's vocabulary; `union` for a writable scratch layer over a read-only
snapshot; filters; the web GUI.

## 7. Snapshot anything rclone can reach

The other direction — S3, Azure, Drive, WebDAV, a `crypt` remote, any of
rclone's backends — is an `fs.FS` like any other:

```go
src, err := ladingremote.Serve(ctx, "s3:bucket/prefix",
    ladingremote.WithArgs("--exclude", "*.tmp", "--links"))
defer src.Close()

res, err := ladingingest.Snapshot(ctx, src, mount, pol, stores)
```

`WithArgs` hands flags to the `rclone serve sftp` on the other side of the
pipe: filters run at the *source*, so what they exclude never reaches this
process, and `--links` is what makes a symlink arrive at all (§10).
`WithSubdir` roots the walk inside what rclone serves. **`Close` is not
optional**: it shuts the pipe and reaps the process. On the command line the
same flags are `--rclone-arg`, repeatable.

## 8. Publish a scratch tree and browse it

An app that has computed something tree-shaped — a rendered bundle, a
generated corpus, a set of files it fetched — publishes it as a short-lived
mount and opens the browser on it
([ADR-0222](../adr/0222-tally-composition-surface.md)):

```go
res, err := ladingadhoc.Publish(ctx, exec, ladingadhoc.PublishInput{
    FS:        tree,          // any io/fs.FS
    Name:      "my scratch tree",
    Publisher: string(ManifestId),
    Mount:     held,          // zero mints one; a held id republishes into it
})
```

`res.Mount` and `res.Snap` are the location to point a `tallyLaunch` config
at. Everything in this document then applies to the published tree: it
previews, diffs, `du`s and answers the same SQL as a recorded mount.

Two properties worth knowing before reaching for it. The mount carries an
ad-hoc tag rather than yours, so `ladingadhoc.Visibility()` scopes a reader to
published trees and nothing else — at the cost that a tag names a space rather
than a list, so `fs('*')` is refused under it and a query must name its mount.
And publishing is a publish: the rows are in ClickHouse for the retention
class whether or not anyone opens a window, so a tree with something in it
that should not persist is one to think about first. Repeated publishes pass
the held mount id back rather than minting a second mount, which is what keeps
a button someone presses twice from leaving two mounts in the list.

### One file instead of a store

A tree that should travel — a report and the results beside it, a folder to
hand to someone — becomes one file, with no server on either side:

```sh
boxer fs dump --out report.lading.arrow /some/tree
```

The command walks the tree, writes it as one snapshot into the file and
prints what it made of the tree. It needs no server and no other program.
Without `--mount` the snapshot is recorded under a fresh ad-hoc mount id. In
Go it is `ladingdump.WriteTree(ctx, fsys, mount, policy, w)`.

Snapshots a store already has go into a file as they are:

```sh
boxer fs dump --out docs.lading.arrow --snapshot my-tree@latest --snapshot other-tree@*
```

The file reads back three ways: a notebook window's **Open file…** opens a
notebook in it with its stored results, `ladingdump.Open` hands out the tree
as an `io/fs.FS`, and `ladingdump.Load` copies the snapshot into a store. The
first two decode the file in Go and need no server and no other program; the
whole file is held in memory while it is open.

Two things to read in the printed line. `referenced` counts files larger than
`--inline-max` (1 GiB here, far above the store's default): they are listed in
the file without their content, and the command says so on standard error.
`--ttl-days` is how long a store the file is loaded into keeps the snapshot;
a file that is opened does not expire.

```sh
boxer fs ls --dump report.lading.arrow                # the reading verbs of §4, no server
boxer fs extract --dump report.lading.arrow ./report  # back to a directory
boxer fs load report.lading.arrow                     # into the store the environment names
```

`load` verifies the file (§11) before it inserts anything. The tables enforce
no key, so a snapshot loaded twice would be there twice, with every count and
sum over it doubled; `load` therefore refuses a snapshot the store has rows
of, and `--replace` deletes those rows first. That is also the way to run a
load again that failed half way: unlike a walk, it comes back under the same
instant. In Go the two are `ladingdump.ErrPresent` and `LoadOptions.Replace`.

`extract` works on a store as well and takes an address, so it restores a
subdirectory or one file of an older snapshot. It writes only into an empty
directory, checks each file against its digest, and restores permission bits
and modification times. What the snapshot does not hold it lists on standard
error, and exits with 5.

## 9. Retire a mount

Retention is declarative, so the normal answer is to do nothing — rows expire
and whole parts drop. When you need it gone sooner, a per-mount purge is one
lightweight statement per table, because nothing is shared and nothing is
reference-counted:

```go
err := lading.Purge(ctx, exec, mount)        // PurgeIn(ctx, exec, layout, mount) for another database
```

```sh
boxer fs purge --mount 0x3BFE363BCF148002
boxer fs purge --mount my-tree --snapshot latest~3   # one snapshot; lading.PurgeSnapshotIn
```

Both issue `DELETE FROM <table> WHERE <id column> = <mount>` against the three
tables, with the physical column name resolved rather than typed. The mount's
policy record in `boxer.facts` is left alone: it describes the mount, not a
snapshot of it, and the next walk will want it.

## 10. What does not work, and why

Collected here rather than discovered later. Each was measured, and most are
somebody else's limit rather than the store's.

- **`PREWHERE` does not survive a macro.** The expansion is a subquery, and
  ClickHouse allows `PREWHERE` only against a table or table function. Use
  `WHERE`; what is lost is the pre-filter. A caller who needs it reads the
  physical table.
- **rclone carries no file modes, in either direction.** `rclone copy
  --metadata` out of the store restores content and mtime but not permissions —
  its `sftp` backend documents no system metadata — and `rclone serve sftp`
  reports 0644 for every file on the way in. The store records the mode
  correctly at both ends; rclone is the part that does not ask.
- **mtimes over SFTP are whole seconds.** A snapshot of a remote records
  seconds where a local walk records nanoseconds.
- **Symlinks through rclone ingress need `--links`.** Without it,
  `rclone serve sftp` does not show a symlink at all. With it, the node arrives
  as a symlink with its target, and the adapter resolves it normally.
- **`text = true` is a guarantee, and a file with a very long line will not get
  it.** Where the flag is set, every block boundary falls immediately after a
  newline, so a line-oriented query is exact. A file carrying a line longer
  than one block is stored `text = false` and cut at fixed offsets instead —
  raise the block size if you need the guarantee for it.
- **A byte offset maps to a block ordinal only for non-text files.** A text
  file's blocks end where its newlines were, so the adapter materialises it
  whole on first read — bounded by `InlineMax`, since a file has blocks at all
  only if it was under it.
- **Nothing is deduplicated.** Two identical files are two copies; identical
  content is a *question* you can ask (`GROUP BY content_hash HAVING count() >
  1`) rather than a storage strategy. Sharing would make a block's lifetime the
  maximum over its references, which `TTL` cannot express.
- **This is not a hot serving path.** Every adapter call is a query —
  millisecond latency, batch and templating shaped. The SFTP head serialises
  against the store, because the generated stores are single-goroutine. One
  open `*File` is safe for the parallel `ReadAt` calls `io.ReaderAt` promises;
  an `FS`, and two handles on one, are not.
- **A snapshot is addressable only once it is complete.** `ladingingest.
  Snapshot` returns its `Result` even when the walk failed, so a caller can
  hold the instant of a walk that never committed — but the adapter answers
  "not found" for every name under it, the head does not list it, and no macro
  selects it. A walk whose root could not be stat'd writes no snapshot at all
  rather than one nothing can list.
- **`latest` over SFTP lags by a few seconds.** The head re-reads a mount's
  snapshot list once it is older than five seconds, so a walk that finishes
  under a running `rclone mount` shows up on the next directory read after
  that, not instantly. The views themselves never go stale: a snapshot cannot
  change.
- **Compare pins `join_use_nulls = 0`.** The diff idiom reads a missing join
  side as an empty path, which is how ClickHouse fills a `FULL OUTER JOIN`
  under that setting. It is the default, but a session can change it, and
  under `1` the idiom classifies nothing rather than failing — so the chapter,
  the browser and the operations test carry the `SETTINGS` clause.
- **A profile only applies at creation.** `Provision` renders the granularity
  into the `CREATE TABLE`, and `IF NOT EXISTS` means an existing table keeps
  the profile it was made under. Changing one is a migration.

## 11. Check that a snapshot is sound

A read notices a block that is missing and does not notice one whose bytes
changed: the digests are recorded beside the content and only `cat` and
`extract` compare them. A lost entry row is noticed by nothing. The check is
its own verb:

```sh
boxer fs verify my-tree                        # the newest snapshot
boxer fs verify '*@*'                          # everything
boxer fs verify --dump report.lading.arrow     # a file, with no server
boxer fs verify my-tree --against /some/tree   # and is the directory still that?
```

It holds the rows against what the walk recorded about them: the commit
record's entry count and byte total, each file's blocks, size and digest, the
order and line numbers of the blocks, the per-block digests where the profile
keeps them, and the snapshot index against the root rows. Each finding names
the check, the path and what did not agree. The bytes are read in the server,
several times over, so it costs a few passes over the snapshots in scope.

| Exit code | Meaning |
|---|---|
| 0 | nothing found |
| 1 | the check did not get through |
| 3 | a snapshot is damaged |
| 4 | the snapshot is sound, and the directory under `--against` differs from it |

`--json` prints one document of schema `boxer.lading-verify/1`. The rules are
in package `ladingverify`; the browser's Problems tab and the `lading` book's
audit chapter run the same ones.

A clean result is about damage. The digests lie in the same tables as the
bytes, so whoever can rewrite one can rewrite the other, and a file the policy
left as `ref` has no bytes here to check. An unfinished walk is mentioned and
is no finding: its rows are out of every reader's reach and expire.

Related: [ADR-0198](../adr/0198-fs-snapshot-store.md) for the decisions and the
dated record of what each milestone corrected;
[the compact design](../adr-background-work/iofs-clickhouse-snapshot-store-compact.md)
for the schema and the SQL catalogue;
[lessons from rclone's architecture](../explanation/rclone-architecture-lessons.md)
for why the transport is shaped this way.
