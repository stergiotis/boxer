package capslock

// Side-effect imports of boxer's own apps for TestAppSetIsComplete and
// TestAnalyse_MatchesBaseline. Kept in a _test.go file so library consumers
// (such as downstream repositories importing public/keelson/security/capslock)
// do not pull boxer's 33 apps into their dependency graph.
import (
	_ "github.com/stergiotis/boxer/apps/adhocdemo"
	_ "github.com/stergiotis/boxer/apps/agentconsole"
	_ "github.com/stergiotis/boxer/apps/appstate"
	_ "github.com/stergiotis/boxer/apps/capdemo"
	_ "github.com/stergiotis/boxer/apps/capinspector"
	_ "github.com/stergiotis/boxer/apps/chat"
	_ "github.com/stergiotis/boxer/apps/fibscope"
	_ "github.com/stergiotis/boxer/apps/hello"
	_ "github.com/stergiotis/boxer/apps/imagescope"
	_ "github.com/stergiotis/boxer/apps/imzrt"
	_ "github.com/stergiotis/boxer/apps/imztop"
	_ "github.com/stergiotis/boxer/apps/jackstay"
	_ "github.com/stergiotis/boxer/apps/mdedit"
	_ "github.com/stergiotis/boxer/apps/notebook"
	_ "github.com/stergiotis/boxer/apps/notebookcreator"
	_ "github.com/stergiotis/boxer/apps/notebookdemo"
	_ "github.com/stergiotis/boxer/apps/opsdemo"
	_ "github.com/stergiotis/boxer/apps/play"
	_ "github.com/stergiotis/boxer/apps/servicedemo"
	_ "github.com/stergiotis/boxer/apps/splashscreen"
	_ "github.com/stergiotis/boxer/apps/sqlappletcreator"
	_ "github.com/stergiotis/boxer/apps/tally"
	_ "github.com/stergiotis/boxer/apps/taskdemo"
	_ "github.com/stergiotis/boxer/apps/terrainscope"
	_ "github.com/stergiotis/boxer/apps/watchbill"
	_ "github.com/stergiotis/boxer/apps/watchbilldemo"
	_ "github.com/stergiotis/boxer/apps/writingstylescope"
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/idsshowcase"
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/leewaywidgets"
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/logdemo"
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/regex_explorer"
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/sccmap"
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/widgets"
)
