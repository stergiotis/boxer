package definition

import (
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

func traitBlock() ir.AbstractType {
	return ir.NewAbstractType("block")
}
func traitWidget() ir.AbstractType {
	return ir.NewAbstractType("widget")
}
func structAtoms() ir.ConcreteType {
	return ir.NewConcreteType("atoms")
}
func structWidgetText() ir.ConcreteType {
	return ir.NewConcreteType("widgetText")
}
func structLabel() ir.ConcreteType {
	return ir.NewConcreteType("label", traitWidget())
}
func structLabelLinked() ir.ConcreteType {
	return ir.NewConcreteType("labelLinked", traitWidget())
}
func structButton() ir.ConcreteType {
	return ir.NewConcreteType("button", traitWidget())
}
func structListRow() ir.ConcreteType {
	return ir.NewConcreteType("listRow", traitWidget())
}
func structDragValue() ir.ConcreteType {
	return ir.NewConcreteType("dragValue", traitWidget())
}
func structSlider() ir.ConcreteType {
	return ir.NewConcreteType("slider", traitWidget())
}
func structSpinner() ir.ConcreteType {
	return ir.NewConcreteType("spinner", traitWidget())
}
func structCheckBox() ir.ConcreteType {
	return ir.NewConcreteType("checkbox", traitWidget())
}
func structTextEdit() ir.ConcreteType {
	return ir.NewConcreteType("textEdit", traitWidget())
}
func structDatePickerButton() ir.ConcreteType {
	return ir.NewConcreteType("datePickerButton", traitWidget())
}
func structDateTimePickerButton() ir.ConcreteType {
	return ir.NewConcreteType("dateTimePickerButton", traitWidget())
}
func structTimeRangePicker() ir.ConcreteType {
	return ir.NewConcreteType("timeRangePicker", traitWidget())
}
func structColor32() ir.ConcreteType {
	return ir.NewConcreteType("color32")
}
func structTableColumn() ir.ConcreteType {
	return ir.NewConcreteType("tableColumn")
}
func structTableHeaderText() ir.ConcreteType {
	return ir.NewConcreteType("tableHeaderText")
}
func structTableCell() ir.ConcreteType {
	return ir.NewConcreteType("tableCell")
}
func structEtColumn() ir.ConcreteType {
	return ir.NewConcreteType("etColumn")
}
func structEtHeaderText() ir.ConcreteType {
	return ir.NewConcreteType("etHeaderText")
}
func structEtDummy() ir.ConcreteType {
	return ir.NewConcreteType("etDummy")
}
func structNewTableColumn() ir.ConcreteType {
	return ir.NewConcreteType("newTableColumn")
}
func structNewTableHeight() ir.ConcreteType {
	return ir.NewConcreteType("newTableHeight")
}
func structNewTableDummy() ir.ConcreteType {
	return ir.NewConcreteType("newTableDummy")
}
func structCodeViewJob() ir.ConcreteType {
	return ir.NewConcreteType("codeViewJob")
}
func structStyledSections() ir.ConcreteType {
	return ir.NewConcreteType("styledSections")
}
func structCodeView() ir.ConcreteType {
	return ir.NewConcreteType("codeView", traitWidget())
}
func structHyperlink() ir.ConcreteType {
	return ir.NewConcreteType("hyperlink", traitWidget())
}
func structSelectableLabel() ir.ConcreteType {
	return ir.NewConcreteType("selectableLabel", traitWidget())
}
func structProgressBar() ir.ConcreteType {
	return ir.NewConcreteType("progressBar", traitWidget())
}
func structHoverUiDummy() ir.ConcreteType {
	return ir.NewConcreteType("hoverUiDummy")
}
func structContextMenuDummy() ir.ConcreteType {
	return ir.NewConcreteType("contextMenuDummy")
}
func structDockAreaDummy() ir.ConcreteType {
	return ir.NewConcreteType("dockAreaDummy")
}

func structMeshScreen() ir.ConcreteType {
	return ir.NewConcreteType("meshScreen", traitWidget())
}

func structImage() ir.ConcreteType {
	return ir.NewConcreteType("image", traitWidget())
}
