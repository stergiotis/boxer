package scene

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
	"github.com/stergiotis/boxer/public/db/fairlead"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/fs/lading/ladingpolicy"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/keelson/data/storeexec"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
)

// requires.go is the registry of preconditions a scene may name (ADR-0248
// §SD6). A precondition that does not hold skips the scene: it says something
// about the machine, not about the app, and reporting it as a failure would
// teach people to ignore failures.

const (
	// RequireClickHouse holds when the configured ClickHouse answers.
	RequireClickHouse = "clickhouse"
	// RequireTablePrefix + a table name holds when that table has rows.
	RequireTablePrefix = "table:"
	// RequireExistsPrefix + a table name holds when that table exists, rows
	// or not: a store a scene writes into, provisioned but maybe empty.
	RequireExistsPrefix = "exists:"
	// RequireDurableHost names what a scene's host cannot have: the runtime's
	// store on ClickHouse. A host a scene launched keeps app state in memory
	// (ADR-0396 §7), and the audit trail and the watchbill worker open on the
	// same backend, so it never holds. It skips a scene about those two with
	// that reason, where it would otherwise wait for rows that cannot come.
	RequireDurableHost = "durable-host"
	// RequireMountPrefix + a name holds when the lading store the environment
	// configures has a mount declared under that name: a scene that browses a
	// tree names the snapshot it was written against.
	RequireMountPrefix = "mount:"
	// RequireExePrefix + the name of a program declared in the extbin registry
	// holds when that program resolves. Declared ones only: which programs a
	// scene may depend on is the same auditable list as everything else boxer
	// spawns.
	RequireExePrefix = "exe:"
)

func clickhouseQuery(sql string) (out string, err error) {
	ctx := context.Background()
	sql, err = fairlead.Lead(ctx, fairlead.ExitServer, "scene.requires", sql)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, clickhouseenv.URL.Get(), bytes.NewBufferString(sql))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "text/plain")
	if user := clickhouseenv.User.Get(); user != "" {
		req.Header.Set("X-ClickHouse-User", user)
	}
	if pass := clickhouseenv.Password.Get(); pass != "" {
		req.Header.Set("X-ClickHouse-Key", pass)
	}
	if db := clickhouseenv.Database.Get(); db != "" {
		req.Header.Set("X-ClickHouse-Database", db)
	}
	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", eb.Build().Int("status", resp.StatusCode).Str("body", strings.TrimSpace(string(b))).Errorf("ClickHouse refused the query")
	}
	return strings.TrimSpace(string(b)), nil
}

// mountDeclared reports whether a mount of the lading store is declared under
// name, reading the policies the way a mount list does.
func mountDeclared(name string) (found bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exec, err := storeexec.New(chclient.New(chclient.ConfigFromEnv(), nil), nil)
	if err != nil {
		return
	}
	var layout ladingschema.Layout
	read, err := factsschema.ReadTableFor(layout.PolicyTable())
	if err != nil {
		return
	}
	st := ladingpolicy.NewPolicyStore(exec, nil, ladingpolicy.PolicyStoreConfig{Table: layout.PolicyTable(), ReadTable: read})
	defer st.Close()
	mounts, err := ladingpolicy.Current(ctx, st)
	for _, m := range mounts {
		found = found || m.Name == name
	}
	return
}

// CheckFallbackFont returns the reason why family is unavailable, or "" when
// empty or installed on this machine.
func CheckFallbackFont(family string) string {
	if family == "" || resolveFont(family, family) != "" {
		return ""
	}
	return "font family " + strconv.Quote(family) + " is not installed"
}

// CheckRequire reports why a named precondition does not hold, or "" when it
// does. An unknown name is an error: a typo must not read as "holds".
func CheckRequire(name string) (unmet string, err error) {
	switch {
	case name == RequireClickHouse:
		if _, e := clickhouseQuery("SELECT 1"); e != nil {
			return "no ClickHouse at " + env.RedactURL(clickhouseenv.URL.Get()), nil
		}
		return "", nil
	case strings.HasPrefix(name, RequireTablePrefix):
		table := strings.TrimPrefix(name, RequireTablePrefix)
		// The name is interpolated, so hold it to what a table name can be.
		if table == "" || strings.ContainsAny(table, " ;'\"`()\n") {
			return "", eb.Build().Str("require", name).Errorf("not a table name")
		}
		out, e := clickhouseQuery("SELECT 1 FROM " + table + " LIMIT 1")
		if e != nil {
			return "table " + table + " is not readable", nil
		}
		if out == "" {
			return "table " + table + " is empty", nil
		}
		return "", nil
	case strings.HasPrefix(name, RequireExistsPrefix):
		table := strings.TrimPrefix(name, RequireExistsPrefix)
		if table == "" || strings.ContainsAny(table, " ;'\"`()\n") {
			return "", eb.Build().Str("require", name).Errorf("not a table name")
		}
		out, e := clickhouseQuery("EXISTS TABLE " + table)
		if e != nil {
			return "no ClickHouse at " + env.RedactURL(clickhouseenv.URL.Get()), nil
		}
		if out != "1" {
			return "table " + table + " does not exist", nil
		}
		return "", nil
	case strings.HasPrefix(name, RequireMountPrefix):
		mount := strings.TrimPrefix(name, RequireMountPrefix)
		if mount == "" {
			return "", eb.Build().Str("require", name).Errorf("not a mount name")
		}
		found, e := mountDeclared(mount)
		switch {
		case e != nil:
			return "the lading store's mounts are not readable", nil
		case !found:
			return "the lading store has no mount named " + mount, nil
		}
		return "", nil
	case name == RequireDurableHost:
		return "a scene's host keeps the runtime's store in memory (ADR-0396 §7), so it has no durable trail and no watchbill worker", nil
	case strings.HasPrefix(name, RequireExePrefix):
		exe := strings.TrimPrefix(name, RequireExePrefix)
		for _, p := range extbin.Registry() {
			if p.Name == exe {
				if _, ok := p.Resolve(); !ok {
					return exe + " is not installed", nil
				}
				return "", nil
			}
		}
		return "", eb.Build().Str("require", name).Errorf("not a program the extbin registry declares")
	default:
		return "", eb.Build().Str("require", name).
			Errorf("unknown scene precondition (known: " + RequireClickHouse + ", " + RequireTablePrefix + "<name>, " + RequireExistsPrefix + "<name>, " + RequireDurableHost + ", " + RequireMountPrefix + "<name>, " + RequireExePrefix + "<name>)")
	}
}
