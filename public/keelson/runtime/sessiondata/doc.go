// Package sessiondata is the session data capability (ADR-0406): named,
// task-scoped intermediate SQL results cached in a ClickHouse HTTP session
// owned by the capability. Definitions persist across server session loss so
// referenced datasets are recreated in dependency order on demand.
//
// Statements reference datasets as `session('<name>')`. [Service.Prepare]
// binds those references to cached temporary tables, attaches referenced
// `keelson('<alias>')` ad-hoc datasets as external data, and returns a
// [Binding] for execution. Every task-supplied defining query is vetted as a
// plain read before wrapping.
package sessiondata
