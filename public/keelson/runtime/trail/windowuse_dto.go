package trail

// WindowUse is what the person did with one window, written as the window
// leaves (ADR-0443 (proposed) §SD1). The window is the row's [Origin]. It
// holds totals and the time of the last input: no key, position or argument. A
// window nobody touched has a row too, so no use and no record differ.
type WindowUse struct {
	_ struct{} `kind:"windowUse"`

	Id uint64 `lw:",id"`
	// Kind's value is the label; its membership id is what a query filters on.
	Kind string `lw:"runtimeKindWindowUse,symbol"`
	// ActiveMs is the time between inputs close enough together to count as
	// using the window, a lower bound; LastInputMs when the person last gave
	// it input in Unix milliseconds, zero for never.
	ActiveMs    uint64 `lw:"windowUseActiveMs,u64Array,unit"`
	LastInputMs uint64 `lw:"windowUseLastInputMs,u64Array,unit"`
	// Commands are the commands the person ran through the app's own
	// controls, sorted; CommandCounts how often, in the same order.
	Commands      []string `lw:"windowUseCommands,stringArray"`
	CommandCounts []uint64 `lw:"windowUseCommandCounts,u64Array"`
}
