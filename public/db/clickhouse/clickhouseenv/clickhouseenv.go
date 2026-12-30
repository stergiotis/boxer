// Package clickhouseenv centralises the ClickHouse-related environment
// variables consumed across boxer: the funccharacterize fuzzer,
// the play HMI, and the live test harness. Each spec is
// registered with the boxer-wide registry (ADR-0058).
//
// Names match the ClickHouse client-tool convention (CLICKHOUSE_USER /
// CLICKHOUSE_PASSWORD / CLICKHOUSE_DATABASE / CLICKHOUSE_ENDPOINT) and are
// not BOXER_*-prefixed: the names are shared with external tooling.
package clickhouseenv

import "github.com/stergiotis/boxer/public/config/env"

var (
	User = env.NewString(env.Spec{
		Name:        "CLICKHOUSE_USER",
		Default:     "default",
		Description: "ClickHouse user; defaults to the unauthenticated \"default\" account",
		Category:    env.CategoryDatabase,
	})

	Password = env.NewString(env.Spec{
		Name:        "CLICKHOUSE_PASSWORD",
		Description: "ClickHouse password; consumers typically omit the auth header when empty",
		Category:    env.CategoryDatabase,
		Sensitive:   true,
	})

	Database = env.NewString(env.Spec{
		Name:        "CLICKHOUSE_DATABASE",
		Description: "ClickHouse database; consumers omit the X-ClickHouse-Database header when empty",
		Category:    env.CategoryDatabase,
	})

	// Endpoint is the one name for the server's address. It declares no
	// default, so that a test can tell a server that was named from none; a
	// client takes the address from chclient.ConfigFromEnv, which has it.
	Endpoint = env.NewString(env.Spec{
		Name:        "CLICKHOUSE_ENDPOINT",
		Description: "ClickHouse HTTP endpoint, with or without a trailing slash; when unset, clients use http://localhost:8123/ and live tests skip",
		Category:    env.CategoryDatabase,
	})
)
