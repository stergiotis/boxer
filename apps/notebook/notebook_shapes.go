package notebook

import "github.com/stergiotis/boxer/apps/notebook/nbdraft"

// What a run says of its records and the text's figures, shared with the
// windows that write notebooks.
type (
	// RecordColumn is one column of a record.
	RecordColumn = nbdraft.RecordColumn
	// RecordShape is one record as a live run computed it.
	RecordShape = nbdraft.RecordShape
	// FigureValue is one figure of the text over the records of a run.
	FigureValue = nbdraft.FigureValue
)

const (
	// ShapeSampleRows bounds a record's sampled rows.
	ShapeSampleRows = nbdraft.ShapeSampleRows
	// ShapeMaxColumns bounds the columns a shape lists and samples.
	ShapeMaxColumns = nbdraft.ShapeMaxColumns
)
