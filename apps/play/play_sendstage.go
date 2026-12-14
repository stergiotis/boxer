package play

import (
	"context"
	"io"
	"strings"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/keelson/data/passreg"
	"github.com/stergiotis/boxer/public/semistructured/leeway/lwsql"
)

// ColumnNamesFunc answers a table's physical column names in order, db ""
// for the connection's current database. It is the one question the
// pre-execute stage's late-bound passes ask of a server.
type ColumnNamesFunc func(ctx context.Context, db string, table string) (names []string, err error)

// columnNamesQuery is the probe a [ColumnNamesFunc] over a server sends.
const columnNamesQuery = "SELECT name FROM system.columns " +
	"WHERE table = {tbl:String} AND database = if({db:String} = '', currentDatabase(), {db:String}) " +
	"ORDER BY position FORMAT TabSeparated"

// columnNamesOf reads the probe's answer: one name a line. Physical leeway
// names hold only ':' and identifier characters, so nothing is unescaped.
func columnNamesOf(raw string) (names []string) {
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			names = append(names, line)
		}
	}
	return
}

// ColumnNamesOver is the probe over a connection of the caller's own, sent
// with the settings the caller's statements carry.
func ColumnNamesOver(client *chclient.Client, settings map[string]string) ColumnNamesFunc {
	return func(ctx context.Context, db string, table string) (names []string, err error) {
		body, err := client.QueryParamsSettings(ctx, columnNamesQuery, map[string]string{"tbl": table, "db": db}, settings)
		if err != nil {
			return nil, err
		}
		defer func() { _ = body.Close() }()
		raw, err := io.ReadAll(io.LimitReader(body, 1<<20))
		if err != nil {
			return nil, err
		}
		return columnNamesOf(string(raw)), nil
	}
}

// newPassBinding is the value the stage's late-bound passes are realised
// against, over one endpoint's column lists: the one place it is put
// together, for a play client and for a [SendStage] alike.
func newPassBinding(columns ColumnNamesFunc) (binding *clientPassBinding, provider *passes.CachingSchemaProvider) {
	provider = passes.NewCachingSchemaProvider(schemaCacheTTL, &chSchemaProvider{fetch: columns}, schemaCacheMaxTables)
	binding = &clientPassBinding{
		Resolver:        lwsql.NewResolver(provider),
		SchemaProviderI: provider,
		// Every mount, and that is a position rather than a default nobody
		// took: play already routes `boxer.fsmeta` and `boxer.fsdata` to the
		// pinned server as ordinary tables, so a user can read any mount's
		// rows by typing the table name. Gating the macro more tightly than
		// the tables it reads would refuse the convenient spelling of a query
		// the inconvenient spelling still answers. A host that does have a
		// mount-level policy — the SFTP head has one — states it there.
		MountVisibilityI: ladingsql.VisibleAll{},
	}
	return
}

// SendStage is play's pre-execute stage for a sender that is not a play
// client: a programme that sends a statement on a connection of its own
// and wants the text a play window would send for it (ADR-0425). It is the
// stage alone. Statement parameters, spliced expressions, the selection
// conditions and the session and introspection tables are a play window's
// run path and are not applied.
//
// A SendStage is for one goroutine at a time. Its column lists are cached
// as a play client's are, so one that outlives a run answers from what it
// read first: a sender that wants today's schema makes one per run.
type SendStage struct {
	reg     *passreg.Registry
	binding *clientPassBinding
}

// NewSendStage is the stage of the process ([passreg.Default], which
// [RegisterHostSql] fills) over the column lists columns answers. A nil
// columns leaves the late-bound passes out, as a play client without an
// endpoint does.
func NewSendStage(columns ColumnNamesFunc) *SendStage {
	return NewSendStageOf(passreg.Default, columns)
}

// NewSendStageOf is [NewSendStage] over a registry of the caller's.
func NewSendStageOf(reg *passreg.Registry, columns ColumnNamesFunc) *SendStage {
	inst := &SendStage{reg: reg}
	if columns != nil {
		inst.binding, _ = newPassBinding(columns)
	}
	return inst
}

// Rewrite is the text the stage makes of statement, and the steps that
// failed on it and were passed over, each "name: reason". The stage is
// best-effort (ADR-0108 §SD3): a step that fails leaves the text as the
// steps before it left it.
func (inst *SendStage) Rewrite(statement string) (sent string, skipped []string) {
	var binding any
	if inst.binding != nil {
		binding = inst.binding
	}
	sent = inst.reg.ApplyBestEffortBoundObserved(passreg.StagePreExecute, statement, binding, zerolog.Nop(), func(o passreg.ApplyObservation) {
		if o.Outcome == passreg.ApplyOutcomeSkipped && o.Err != nil {
			skipped = append(skipped, o.Name+": "+o.Err.Error())
		}
	})
	return
}
