package violator

import "c"

const (
	icon     = "\uf000"
	labelFit = "fit"
)

var icons = struct{ PhX string }{"\uf000"}

func raw() {
	c.Label("save changes").Send() // want `L1: label .* lowercase`
	c.Label("open file").Send()    // want `L1: label .* lowercase`
	c.Label("hello").Send()        // want `L1: label .* lowercase`
}

// First Unicode letter is lowercase even though leading char is not a letter
// — but only the FIRST LETTER counts, and non-letters are skipped over.
func skipLeadingNonLetters() {
	c.Label("  trim me").Send()   // want `L1: label .* lowercase`
	c.Label("\t indented").Send() // want `L1: label .* lowercase`
}

func passes() {
	c.Label("Save Changes").Send()    // Title Case in plain text — passes, it may be a name
	c.Label("Open file").Send()       // Sentence case — passes
	c.Label("OK").Send()              // all-caps — passes
	c.Label("404 — not found").Send() // leading digit — passes (status fragment)
	c.Label("(loading...)").Send()    // leading paren — passes
	c.Label("…").Send()               // no letters at all — passes
	c.Label("").Send()                // empty — passes
	c.Label("3.14").Send()            // pure numeric — passes
}

func titleCaseControls() {
	c.Button(1, c.Atoms().Text("Save Changes").Keep())                             // want `L1: Button label "Save Changes" is in Title Case`
	c.Button(1, c.Atoms().Text(icon+" Open File").Keep())                          // want `L1: Button label " Open File" is in Title Case`
	c.Button(1, c.Atoms().BeginRichText("Delete All Rows").Strong().End().Keep())  // want `L1: Button label "Delete All Rows" is in Title Case`
	c.Button(1, c.Atoms().BeginRichTextColored(0, 0, "Run Query").End().Keep())    // want `L1: Button label "Run Query" is in Title Case`
	c.MenuButton(c.Atoms().Text("Change Points").Keep())                           // want `L1: MenuButton label`
	c.Window(1, c.WidgetText().Text("Table of Contents").Keep())                   // want `L1: Window label`
	c.CollapsingHeader(1, c.WidgetText().Text("Advanced Settings").Keep())         // want `L1: CollapsingHeader label`
	c.Checkbox(1, true, "Show Grid")                                               // want `L1: Checkbox label`
	c.ComboBox(1, c.WidgetText().Text("Colour Map").Keep(), c.WidgetText().Keep()) // want `L1: ComboBox label`
}

func sentenceCaseControls(name string) {
	c.Button(1, c.Atoms().Text("Save changes").Keep())
	c.Button(1, c.Atoms().Text("Save").Keep())
	c.Button(1, c.Atoms().Text("Copy SQL").Keep())       // acronym
	c.Button(1, c.Atoms().Text("Save as SVG…").Keep())   // acronym
	c.Button(1, c.Atoms().Text("Fly to Wrocław").Keep()) // want `L1: Button label "Fly to Wrocław" is in Title Case`
	c.Button(1, c.Atoms().Text(name).Keep())             // not a literal — not seen
	c.Checkbox(1, true, "Show grid")
	c.Checkbox(1, true, "Inject NaN/+Inf")                                                           // mixed spellings are not plain words
	c.ComboBox(1, c.WidgetText().Text("Colour map").Keep(), c.WidgetText().Text("Cool Warm").Keep()) // the selected value is data
}

func lowercaseButtons(name string) {
	c.Button(1, c.Atoms().Text("fit").Keep())                           // want `L1: Button label "fit" starts with a lowercase`
	c.Button(1, c.Atoms().Text("copy SQL").Keep())                      // want `starts with a lowercase`
	c.Button(1, c.Atoms().Text(icons.PhX+" reload").Keep())             // want `starts with a lowercase`
	c.Button(1, c.Atoms().Text(icons.PhX).Text("reload").Keep())        // want `starts with a lowercase`
	c.MenuButton(c.Atoms().BeginRichText("file").Strong().End().Keep()) // want `L1: MenuButton label "file" starts`
	c.Button(1, c.Atoms().Text("Open ").Text("in play").Keep())         // later segments continue the label
	c.Button(1, c.Atoms().Text(name+" rows").Keep())                    // starts with a variable
	c.Button(1, c.Atoms().Text("× remove").Keep())                      // want `starts with a lowercase`
	c.Button(1, c.Atoms().Text(labelFit).Keep())                        // want `L1: Button label "fit" starts`
	c.Button(1, c.Atoms().Text("−").Keep())                             // no letters
	c.Checkbox(1, true, "grid")                                         // options may be lowercase
	c.CollapsingHeader(1, c.WidgetText().Text("details").Keep())        // not a button
}
