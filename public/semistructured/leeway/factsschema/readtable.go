package factsschema

import (
	runtimefacts "github.com/stergiotis/boxer/public/keelson/runtime/factsschema"
)

// QualifiedTableName is a compatibility re-export of
// [runtimefacts.QualifiedTableName].
const QualifiedTableName = runtimefacts.QualifiedTableName

// ReadTableSetting is a compatibility re-export of
// [runtimefacts.ReadTableSetting] (registered once in keelson/runtime/factsschema).
var ReadTableSetting = runtimefacts.ReadTableSetting

// ReadTable delegates to [runtimefacts.ReadTable].
func ReadTable() (ref string, err error) {
	return runtimefacts.ReadTable()
}

// ReadTableFor delegates to [runtimefacts.ReadTableFor].
func ReadTableFor(table string) (ref string, err error) {
	return runtimefacts.ReadTableFor(table)
}
