package play

// play_pane_formats.go holds the declared formats (ADR-0436 §SD1).
// The examples bring their own rows, so each runs on any server; a test
// parses each, and holds every declaration to its own pane's check.

func (inst kanbanPanel) Format() *paneFormat { return &kanbanFormat }

var kanbanFormat = paneFormat{
	Name:  "The board",
	Draws: "A board: cards sorted into lanes.",
	Inputs: []paneInput{
		{Channel: chMain, Required: true, Forms: []paneForm{{
			Row: "One row is one card.",
			Columns: []formatColumn{
				{Name: kanbanLaneCol, Required: true, Doc: "the card's lane; lanes keep the order of the rows"},
				{Name: kanbanTitleCol, Required: true, Doc: "the card's title"},
				{Name: kanbanSubtitleCol, Doc: "a second line on the card"},
				{Name: kanbanDotPrefix, Prefix: true, Kind: formatWhole, Doc: "a count drawn as dots; up to three such columns"},
			},
			Hint: "SELECT status AS lane, name AS title FROM t",
			Example: `SELECT * FROM values(
  'lane String, title String, subtitle String, dot_done UInt32, dot_open UInt32',
  ('To do',   'Write the release notes', 'due Friday',   0, 3),
  ('To do',   'Order the new disks',     'two quotes',   1, 1),
  ('Doing',   'Move the archive',        '60% copied',   3, 2),
  ('Doing',   'Review the access list',  'with Dana',    2, 1),
  ('Done',    'Renew the certificates',  'valid a year', 4, 0))`,
		}}},
		{Channel: chLanes, Cte: kanbanLanesNodeID, Forms: []paneForm{{
			Row: "One row is one lane, in the order the board shows them, empty ones included.",
			Columns: []formatColumn{
				{Name: kanbanLaneCol, Required: true, Doc: "the lane's name, as the cards spell it"},
			},
			Hint: "lanes AS (SELECT arrayJoin(['To do', 'Doing', 'Done']) AS lane)",
		}}},
	},
}

func (inst chartPanel) Format() *paneFormat { return &chartFormat }

var chartFormat = paneFormat{
	Name:  "The chart",
	Draws: "Bars, lines or points, or a heatmap.",
	Inputs: []paneInput{
		{Channel: chMain, Required: true, Forms: []paneForm{
			{
				Name: "series",
				Row:  "One row is one position along the axis. Every column with a number becomes a series.",
				Columns: []formatColumn{
					{Name: "value", Open: true, Kind: formatNumber, Required: true, Doc: "one series per such column"},
					{Name: chartColX, Doc: "the position; without it the rows are numbered"},
					{Name: chartColSeries, Doc: "splits the values into one series per distinct entry"},
					{Name: chartColLo, Kind: formatNumber, Doc: "the low end of a value's range; needs hi"},
					{Name: chartColHi, Kind: formatNumber, Doc: "the high end of a value's range; needs lo"},
					{Name: chartColLabel, Doc: "a name drawn beside the point"},
					{Name: chartColTip, Doc: "a text shown when the pointer is on the point"},
				},
				Hint:    "SELECT kind AS x, count() AS n FROM t GROUP BY x ORDER BY n DESC",
				CountBy: chartColX,
				Example: `SELECT * FROM values(
  'x String, planned UInt32, actual UInt32',
  ('Mon', 12, 10),
  ('Tue', 14, 15),
  ('Wed', 11, 13),
  ('Thu', 16, 12),
  ('Fri',  9,  9))`,
			},
			{
				Name: "heatmap",
				Mark: chartColZ,
				Row:  "One row is one cell; no two rows share a cell.",
				Columns: []formatColumn{
					{Name: chartColX, Required: true, Doc: "the cell's column"},
					{Name: chartColY, Required: true, Doc: "the cell's row"},
					{Name: chartColZ, Kind: formatNumber, Required: true, Doc: "the value the cell is coloured by"},
				},
				Hint: "SELECT toHour(ts) AS x, toDayOfWeek(ts) AS y, count() AS z FROM t GROUP BY x, y",
				Example: `SELECT
  number % 24 AS x,
  intDiv(number, 24) + 1 AS y,
  round(50 + 40 * sin(x / 4) + 5 * y) AS z
FROM numbers(168)`,
			},
		}},
	},
}

func (inst sankeyPanel) Format() *paneFormat { return &sankeyFormat }

var sankeyFormat = paneFormat{
	Name:  "The flow diagram",
	Draws: "Flows between nodes, as bands as wide as their value.",
	Inputs: []paneInput{
		{Channel: chFlows, Cte: sankeyFlowsNodeID, Required: true, Forms: []paneForm{{
			Row: "One row is one flow. Rows with the same source and target are added up.",
			Columns: []formatColumn{
				{Name: sankeySourceCol, Required: true, Doc: "the node the flow leaves"},
				{Name: sankeyTargetCol, Required: true, Doc: "the node it reaches"},
				{Name: sankeyValueCol, Required: true, Offer: formatNumber, Doc: "how much flows, a number above zero"},
				{Name: sankeyLabelCol, Doc: "a text shown for the flow"},
				{Name: sankeyToneCol, Doc: "a design-system tone for its colour"},
			},
			Hint: "WITH flows AS (SELECT a AS source, b AS target, sum(v) AS value FROM t GROUP BY 1, 2) SELECT * FROM flows",
			Example: `WITH flows AS (
  SELECT * FROM values(
    'source String, target String, value UInt32',
    ('Coal',  'Power', 40),
    ('Wind',  'Power', 25),
    ('Gas',   'Power', 15),
    ('Gas',   'Heat',  30),
    ('Power', 'Homes', 45),
    ('Power', 'Works', 35),
    ('Heat',  'Homes', 30))
)
SELECT * FROM flows`,
		}}},
		{Channel: chNodes, Cte: sankeyNodesNodeID, Forms: []paneForm{{
			Row: "One row decorates one node.",
			Columns: []formatColumn{
				{Name: sankeyIDCol, Required: true, Doc: "the node, as the flows name it"},
				{Name: sankeyLabelCol, Doc: "the name drawn instead of the id"},
				{Name: sankeyStageCol, Doc: "the column the node stands in; given for every node, the columns are fixed"},
				{Name: sankeyOrderCol, Doc: "its place within the column"},
				{Name: sankeyGroupCol, Doc: "nodes of one group share a colour"},
				{Name: sankeyToneCol, Doc: "a design-system tone for its colour"},
			},
			Hint: "nodes AS (SELECT id, name AS label FROM t)",
		}}},
	},
}
