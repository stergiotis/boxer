package trail

import "github.com/stergiotis/boxer/public/functional/option"

// EngineExperts is one line of an inference server's expert log (ADR-0421
// (proposed) §SD3): for one request of a model that routes each row
// through a few of many experts, which experts were chosen at which
// routing site, how often and with how much gate weight. The row's time is
// the line's, which the log writes to the second. File and Offset are as
// on [EngineRun].
//
// The line carries no response id. Session, Turn and Step are the label a
// request line carries too; the label may repeat, so a join to
// [EngineRequest] is narrowed by time and stays approximate.
//
// The matrix is six parallel arrays, one element per use: UseKind says
// whose choice the use records ("uses" the router's, "ran" the experts
// that ran where the server rerouted rows afterwards), Phase what the rows
// were for, Site and Expert where, Selections how often and Weight the sum
// of the gate weights. RowsPhase and Rows are two more, one element per
// phase: how many rows the phase routed.
type EngineExperts struct {
	_ struct{} `kind:"engineExperts"`

	Id uint64 `lw:",id"`
	// Kind's value is the label; its membership id is what a query filters on.
	Kind    string                `lw:"runtimeKindEngineExperts,symbol"`
	File    string                `lw:"engineExpertsFile,symbol"`
	Offset  uint64                `lw:"engineExpertsOffset,u64Array,unit"`
	Session option.Option[string] `lw:"engineExpertsSession,stringArray,unit"`
	Turn    option.Option[uint32] `lw:"engineExpertsTurn,u32Array,unit"`
	Step    option.Option[uint32] `lw:"engineExpertsStep,u32Array,unit"`
	Model   option.Option[string] `lw:"engineExpertsModel,symbol"`
	// Sites and Experts are the matrix's extent, and K how many experts a
	// row is routed through at a site.
	Sites   uint32 `lw:"engineExpertsSites,u32Array,unit"`
	Experts uint32 `lw:"engineExpertsExperts,u32Array,unit"`
	K       uint32 `lw:"engineExpertsK,u32Array,unit"`

	UseKind    []string  `lw:"engineExpertsUseKind,symbolArray"`
	Phase      []string  `lw:"engineExpertsPhase,symbolArray"`
	Site       []uint32  `lw:"engineExpertsSite,u32Array"`
	Expert     []uint32  `lw:"engineExpertsExpert,u32Array"`
	Selections []uint64  `lw:"engineExpertsSelections,u64Array"`
	Weight     []float64 `lw:"engineExpertsWeight,f64Array"`

	RowsPhase []string `lw:"engineExpertsRowsPhase,symbolArray"`
	Rows      []uint64 `lw:"engineExpertsRows,u64Array"`
}
