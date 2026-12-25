package play

import (
	"github.com/stergiotis/boxer/public/analytics/stats/distsql"
	"github.com/stergiotis/boxer/public/db/clickhouse/sqlfield"
)

// play_pane_formats_more.go holds more declared formats (ADR-0436 §SD1):
// every other pane whose tab draws only results of a shape.

func (inst seriesPanel) Format() *paneFormat { return &seriesFormat }

var seriesFormat = paneFormat{
	Name:  "The series plot",
	Draws: "Numbers against time, one line each.",
	Inputs: []paneInput{
		{Channel: chMain, Required: true, Forms: []paneForm{{
			Row: "One row is one moment.",
			Columns: []formatColumn{
				{Name: "time", Open: true, Kind: formatTime, Required: true, Doc: "the axis: the first DateTime64 or Date; a plain DateTime needs the cast"},
				{Name: "value", Open: true, Kind: formatNumber, Required: true, Doc: "one line per such column"},
			},
			Hint:    "SELECT toDateTime64(ts, 3) AS time, value FROM t ORDER BY time",
			CountBy: "time",
			Example: `SELECT
  toDateTime64('2026-03-02 00:00:00', 3, 'UTC') + INTERVAL number * 10 MINUTE AS time,
  round(40 + 15 * sin(number / 23) + number % 5, 1) AS load,
  round(25 + 6 * cos(number / 40) + number % 3, 1) AS queue
FROM numbers(288)
ORDER BY time`,
		}}},
		{Channel: chScores, Cte: seriesScoresNodeID, Forms: []paneForm{{
			Row: "One row is one moment's anomaly score, drawn on a plot of its own.",
			Columns: []formatColumn{
				{Name: "time", Open: true, Kind: formatTime, Required: true, Doc: "the moment, on the series' axis"},
				{Name: "score", Kind: formatNumber, Required: true, Doc: "the score"},
			},
			Hint: "scores AS (SELECT tsAnomalyScores(t, v, 60) FROM base)",
		}}},
		{Channel: chSpans, Cte: seriesSpansNodeID, Forms: []paneForm{{
			Row:     "One row is one stretch of time, shaded behind both plots.",
			Columns: bandColumns,
			Hint:    "spans AS (SELECT tsAnomalySpans(t, v, 60, 3) FROM base)",
		}}},
	},
}

// bandColumns is the shaded stretch the Series and the Timeline both draw.
var bandColumns = []formatColumn{
	{Name: timelineSlotBandFrom, Kind: formatDateTime, Required: true, Doc: "where it begins"},
	{Name: timelineSlotBandTo, Kind: formatDateTime, Required: true, Doc: "where it ends"},
	{Name: timelineSlotBandColor, Kind: formatText, Required: true, Doc: "a design-system colour, such as accent.default"},
	{Name: timelineSlotBandLabel, Kind: formatText, Doc: "its name"},
}

func (inst timelinePanel) Format() *paneFormat { return &timelineFormat }

var timelineFormat = paneFormat{
	Name:  "The timeline",
	Draws: "Events on a calendar axis, as spans, named moments or bare points.",
	Inputs: []paneInput{
		{Channel: chEvents, Required: true, Forms: []paneForm{
			{
				Name: "spans",
				Mark: timelineSlotTimeEnd,
				Row:  "One row is one stretch of time.",
				Columns: []formatColumn{
					{Name: timelineSlotTime, Kind: formatDateTime, Required: true, Doc: "where it begins"},
					{Name: timelineSlotTimeEnd, Kind: formatDateTime, Required: true, Doc: "where it ends"},
					{Name: timelineSlotLane, Kind: formatText, Doc: "the lane it is drawn in"},
					{Name: timelineSlotIntensity, Kind: formatNumber, Doc: "how strongly it is coloured"},
				},
				Hint: "SELECT toDateTime64(began, 3) AS _tl_time, toDateTime64(ended, 3) AS _tl_time_end, kind AS _tl_lane FROM t",
				Example: `SELECT
  toDateTime64('2026-03-02 08:00:00', 3, 'UTC') + INTERVAL number * 37 MINUTE AS _tl_time,
  _tl_time + INTERVAL 20 + (number * 13) % 60 MINUTE AS _tl_time_end,
  ['Load', 'Check', 'Publish'][number % 3 + 1] AS _tl_lane
FROM numbers(18)`,
			},
			{
				Name: "named moments",
				Mark: timelineSlotLabel,
				Row:  "One row is one moment with a name.",
				Columns: []formatColumn{
					{Name: timelineSlotTime, Kind: formatDateTime, Required: true, Doc: "the moment"},
					{Name: timelineSlotLabel, Kind: formatText, Required: true, Doc: "its name"},
				},
				Hint: "SELECT toDateTime64(ts, 3) AS _tl_time, title AS _tl_label FROM t",
				Example: `SELECT
  toDateTime64(at, 3, 'UTC') AS _tl_time,
  what AS _tl_label
FROM values('at String, what String',
  ('2026-03-02 08:15:00', 'Release 4.2'),
  ('2026-03-02 11:40:00', 'Failover drill'),
  ('2026-03-02 15:05:00', 'Rollback'),
  ('2026-03-02 17:30:00', 'Release 4.2.1'))`,
			},
			{
				Name: "points",
				Row:  "One row is one moment.",
				Columns: []formatColumn{
					{Name: timelineSlotTime, Kind: formatDateTime, Required: true, Doc: "the moment"},
				},
				Hint: "SELECT toDateTime64(ts, 3) AS _tl_time FROM t",
				Example: `SELECT
  toDateTime64('2026-03-02 08:00:00', 3, 'UTC') + INTERVAL number * number MINUTE AS _tl_time
FROM numbers(24)`,
			},
		}},
	},
}

func (inst distPanel) Format() *paneFormat { return &distFormat }

var distFormat = paneFormat{
	Name:  "The distribution",
	Draws: "How the values of a column are spread, one curve per series.",
	Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{{
		Row: "One row is one series, summed up as its quantiles.",
		Columns: []formatColumn{
			{Name: distsql.ColSeries, Required: true, Doc: "the series' name"},
			{Name: distsql.ColN, Kind: formatWhole, Required: true, Doc: "how many values it has"},
			{Name: distsql.ColPs, Kind: formatNumbers, Required: true, Doc: "the probabilities, rising, between 0 and 1"},
			{Name: distsql.ColQs, Kind: formatNumbers, Required: true, Doc: "the quantile at each of them"},
			{Name: distsql.ColNNull, Kind: formatWhole, Doc: "how many values were NULL"},
			{Name: distsql.ColXMin, Kind: formatNumber, Doc: "the smallest value"},
			{Name: distsql.ColXMax, Kind: formatNumber, Doc: "the largest value"},
			{Name: distsql.ColMean, Kind: formatNumber, Doc: "the mean"},
			{Name: distsql.ColSd, Kind: formatNumber, Doc: "the standard deviation"},
			{Name: distsql.ColSkew, Kind: formatNumber, Doc: "the skewness"},
			{Name: distsql.ColKurt, Kind: formatNumber, Doc: "the kurtosis"},
			{Name: distsql.ColHistLo, Kind: formatNumbers, Doc: "each histogram bin's low end; needs hist_hi and hist_w"},
			{Name: distsql.ColHistHi, Kind: formatNumbers, Doc: "each bin's high end"},
			{Name: distsql.ColHistW, Kind: formatNumbers, Doc: "each bin's weight"},
			{Name: distsql.ColEstimator, Doc: "what computed the quantiles"},
		},
		Hint: "SELECT descriptiveStatistics(x) FROM t",
		Example: `SELECT
  if(number % 2 = 0, 'before', 'after') AS series,
  count() AS n,
  [0.01, 0.05, 0.1, 0.25, 0.5, 0.75, 0.9, 0.95, 0.99] AS ps,
  quantilesExact(0.01, 0.05, 0.1, 0.25, 0.5, 0.75, 0.9, 0.95, 0.99)(
    exp(sin(number) + cos(number * 1.7)) * if(number % 2 = 0, 100., 70.)) AS qs
FROM numbers(4000)
GROUP BY series`,
	}}}},
}

func (inst treemapPanel) Format() *paneFormat { return &treemapFormat }
func (inst iciclePanel) Format() *paneFormat  { return &icicleFormat }

var (
	treemapFormat = hierarchyFormat("The treemap",
		"A hierarchy as nested rectangles, each as large as its value.",
		formatColumn{Name: hierColorCol, Doc: "a number or a name each cell is coloured by"},
		formatColumn{Name: hierColorMinCol, Doc: "the low end of a numeric colour scale"},
		formatColumn{Name: hierColorMaxCol, Doc: "the high end of it"},
		formatColumn{Name: hierColorUnitCol, Doc: "the colour's unit"})
	icicleFormat = hierarchyFormat("The flame view",
		"A hierarchy as stacked bars, each as wide as its value.")
)

// hierarchyFormat is the format the two hierarchy panes share; only the
// treemap has room for a colour.
func hierarchyFormat(name string, draws string, colour ...formatColumn) paneFormat {
	value := formatColumn{Name: hierValueCol, Required: true, Offer: formatNumber, Doc: "its own quantity, without what lies below it"}
	unit := formatColumn{Name: hierUnitCol, Doc: "the unit the values are shown with"}
	return paneFormat{Name: name, Draws: draws, Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{
		{
			Name: "nodes",
			Mark: hierParentCol,
			Row:  "One row is one node.",
			Columns: append([]formatColumn{
				{Name: hierIDCol, Required: true, Doc: "the node"},
				{Name: hierParentCol, Required: true, Doc: "the id of the node above; empty for a root"},
				value,
				{Name: hierLabelCol, Doc: "the name drawn instead of the id"},
				unit,
			}, colour...),
			Hint: "SELECT id, parent_id AS parent, size AS value FROM t",
			Example: `SELECT * FROM values(
  'id String, parent String, value UInt32',
  ('company', '', 0),
  ('sales', 'company', 4), ('build', 'company', 6),
  ('north', 'sales', 18), ('south', 'sales', 11),
  ('server', 'build', 25), ('client', 'build', 16), ('docs', 'build', 5))`,
		},
		{
			Name: "paths",
			Row:  "One row is one path from the root to a leaf. What lies between is added up.",
			Columns: append([]formatColumn{
				{Name: hierStackCol, Kind: formatList, Required: true, Doc: "the path, outermost first; split a text at its separator"},
				value,
				unit,
			}, colour...),
			Hint: "SELECT splitByChar('/', path) AS stack, sum(bytes) AS value FROM t GROUP BY stack",
			Example: `SELECT
  splitByChar('/', path) AS stack,
  bytes AS value
FROM values('path String, bytes UInt32',
  ('home/ada/notes', 120), ('home/ada/photos', 940),
  ('home/bob/music', 610), ('home/bob/notes', 75),
  ('var/log/app', 330),    ('var/log/system', 210),
  ('var/cache', 480))`,
		},
	}}}}
}

func (inst worldPanel) Format() *paneFormat { return &worldFormat }

var worldFormat = paneFormat{
	Name:  "The world map",
	Draws: "Countries, coloured by a value.",
	Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{{
		Row: "One row is one country.",
		Columns: []formatColumn{
			{Name: "country", Open: true, Kind: formatText, Required: true, Doc: "ISO 3166 codes of two or three letters, or country names, in half of its values or more"},
			{Name: "value", Open: true, Kind: formatNumber, Doc: "the value a country is coloured by; the pane chooses among several"},
		},
		Hint: "SELECT country, count() AS n FROM t GROUP BY country",
		Example: `SELECT * FROM values(
  'country String, population Float64',
  ('Germany', 83.2), ('France', 68.1), ('Norway', 5.5),
  ('Brazil', 216.4), ('India', 1428.6), ('Japan', 124.5),
  ('Egypt', 112.7),  ('Canada', 40.1), ('Australia', 26.5))`,
	}}}},
}

func (inst vectorFieldPanel) Format() *paneFormat { return &vectorFieldFormat }

var vectorFieldFormat = paneFormat{
	Name:  "The flow map",
	Draws: "A field of directions, as particles drifting on a map.",
	Inputs: []paneInput{
		{Channel: chVectorField, Cte: vectorFieldNodeID, Required: true, Forms: []paneForm{{
			Row: "One row is one point of a regular grid, at one time.",
			Columns: []formatColumn{
				{Name: sqlfield.ColLat, Kind: formatDecimal, Required: true, Doc: "degrees north"},
				{Name: sqlfield.ColLon, Kind: formatDecimal, Required: true, Doc: "degrees east"},
				{Name: sqlfield.ColU, Kind: formatDecimal, Required: true, Doc: "the speed towards the east"},
				{Name: sqlfield.ColV, Kind: formatDecimal, Required: true, Doc: "the speed towards the north"},
				{Name: sqlfield.ColTime, Doc: "the time, for a field that changes"},
			},
			Hint: "WITH vector_field AS (SELECT lat, lon, wind_east AS u, wind_north AS v FROM t) SELECT count() FROM vector_field",
			Example: `WITH vector_field AS (
  SELECT
    60 - toFloat64(intDiv(number, 61)) AS lat,
    -20 + toFloat64(number % 61) AS lon,
    12 + 6 * cos(radians(6 * lat)) AS u,
    8 * sin(radians(9 * lon)) AS v
  FROM numbers(31 * 61)
)
SELECT count() AS points FROM vector_field`,
		}}},
		{Channel: chVectorFieldOpts, Cte: vectorFieldOptsNodeID, Forms: []paneForm{{
			Row: "Its one row describes the field.",
			Columns: []formatColumn{
				{Name: vectorFieldOptNameCol, Doc: "the field's name"},
				{Name: vectorFieldOptUnitCol, Doc: "the unit of the speed"},
				{Name: vectorFieldOptSpeedMaxCol, Offer: formatNumber, Doc: "the speed at the top of the colour scale"},
				{Name: vectorFieldOptFamilyCol, Doc: "a field family of stored tables, read in place of the query"},
			},
			Hint: "vector_field_opts AS (SELECT 'wind' AS name, 'm/s' AS unit)",
		}}},
		{Channel: chVectorFieldSites, Cte: vectorFieldSitesNodeID, Forms: []paneForm{{
			Row: "One row is one place the field was measured at.",
			Columns: []formatColumn{
				{Name: vectorFieldSiteLatCol, Kind: formatNumber, Required: true, Doc: "degrees north"},
				{Name: vectorFieldSiteLonCol, Kind: formatNumber, Required: true, Doc: "degrees east"},
				{Name: vectorFieldSiteLabelCol, Doc: "its name"},
				{Name: vectorFieldSiteRadiusCol, Kind: formatNumber, Doc: "the radius it stands for, in kilometres"},
			},
			Hint: "vector_field_sites AS (SELECT lat, lon, station AS label FROM s)",
		}}},
	},
}

func (inst layeredGraphPanel) Format() *paneFormat { return &networkFormat }
func (inst graphviewPanel) Format() *paneFormat    { return &graphviewFormat }

const graphHint = "WITH edges AS (SELECT a AS source, b AS target FROM t) SELECT * FROM edges"

const graphExample = `WITH edges AS (
  SELECT * FROM values(
    'source String, target String',
    ('web', 'api'), ('api', 'auth'), ('api', 'orders'),
    ('orders', 'database'), ('auth', 'database'),
    ('orders', 'mail'), ('web', 'cdn'))
)
SELECT * FROM edges`

var networkFormat = paneFormat{
	Name:  "The graph",
	Draws: "Nodes and the edges between them, laid out in layers.",
	Inputs: []paneInput{
		{Channel: chEdges, Cte: networkEdgesNodeID, Required: true, Forms: []paneForm{{
			Row: "One row is one edge.",
			Columns: []formatColumn{
				{Name: networkSourceCol, Required: true, Doc: "the node the edge leaves"},
				{Name: networkTargetCol, Required: true, Doc: "the node it reaches"},
				{Name: networkLabelCol, Doc: "a text on the edge"},
				{Name: networkToneCol, Doc: "a design-system tone for its colour"},
				{Name: networkWeightCol, Kind: formatNumber, Doc: "how thick it is drawn"},
			},
			Hint:    graphHint,
			Example: graphExample,
		}}},
		{Channel: chVertices, Cte: networkVerticesNodeID, Forms: []paneForm{{
			Row: "One row decorates one node.",
			Columns: []formatColumn{
				{Name: networkIDCol, Required: true, Doc: "the node, as the edges name it"},
				{Name: networkLabelCol, Doc: "the name drawn instead of the id"},
				{Name: networkGroupCol, Doc: "nodes of one group share a colour"},
				{Name: networkShapeCol, Doc: "the node's outline"},
				{Name: networkToneCol, Doc: "a design-system tone for its colour"},
				{Name: networkWeightCol, Kind: formatNumber, Doc: "how large it is drawn"},
				{Name: networkOpacityCol, Kind: formatNumber, Doc: "from 0, not drawn, to 1"},
				{Name: networkSelectedCol, Kind: formatFlag, Doc: "marks it"},
			},
			Hint: "vertices AS (SELECT id, name AS label, team AS `group` FROM t)",
		}}},
	},
}

var graphviewFormat = paneFormat{
	Name:  "The live graph",
	Draws: "Nodes and the edges between them, laid out by a simulation you can drag.",
	Inputs: []paneInput{
		{Channel: chEdges, Cte: networkEdgesNodeID, Required: true, Forms: []paneForm{{
			Row: "One row is one edge.",
			Columns: []formatColumn{
				{Name: networkSourceCol, Required: true, Doc: "the node the edge leaves"},
				{Name: networkTargetCol, Required: true, Doc: "the node it reaches"},
				{Name: networkEdgeIDCol, Doc: "tells edges between the same two nodes apart"},
				{Name: networkLabelCol, Doc: "a text on the edge"},
				{Name: networkToneCol, Doc: "a design-system tone for its colour"},
				{Name: networkWeightCol, Kind: formatNumber, Doc: "how thick it is drawn"},
				{Name: networkOpacityCol, Kind: formatNumber, Doc: "from 0, not drawn, to 1"},
				{Name: networkLengthCol, Kind: formatNumber, Doc: "the length it tends to"},
				{Name: networkStrengthCol, Kind: formatNumber, Doc: "how hard it pulls; 0 draws it and does not pull"},
				{Name: networkPickCol, Kind: formatFlag, Doc: "whether the pointer finds it"},
				{Name: networkSelectedCol, Kind: formatFlag, Doc: "marks it"},
			},
			Hint:    graphHint,
			Example: graphExample,
		}}},
		{Channel: chVertices, Cte: networkVerticesNodeID, Forms: []paneForm{{
			Row: "One row decorates one node.",
			Columns: []formatColumn{
				{Name: networkIDCol, Required: true, Doc: "the node, as the edges name it"},
				{Name: networkLabelCol, Doc: "the name drawn instead of the id"},
				{Name: networkGroupCol, Doc: "nodes of one group share a colour"},
				{Name: networkGroupsCol, Kind: formatTexts, Doc: "the groups it lies in, drawn as areas"},
				{Name: networkShapeCol, Doc: "the node's outline"},
				{Name: networkToneCol, Doc: "a design-system tone for its colour"},
				{Name: networkWeightCol, Kind: formatNumber, Doc: "how large it is drawn"},
				{Name: networkRadiusCol, Kind: formatNumber, Doc: "its radius, in place of the weight"},
				{Name: networkOpacityCol, Kind: formatNumber, Doc: "from 0, not drawn, to 1"},
				{Name: networkDonutCol, Kind: formatNumbers, Doc: "a ring of slices around it"},
				{Name: networkDonutTotalCol, Kind: formatNumber, Doc: "what the whole ring stands for"},
				{Name: networkDonutTonesCol, Kind: formatTexts, Doc: "a tone per slice"},
				{Name: networkPickCol, Kind: formatFlag, Doc: "whether the pointer finds it"},
				{Name: networkSelectedCol, Kind: formatFlag, Doc: "marks it"},
				{Name: networkFitCol, Kind: formatFlag, Doc: "the view is fitted to such nodes"},
				{Name: networkLabelAlwaysCol, Kind: formatFlag, Doc: "keeps its label at every zoom"},
				{Name: networkCenterCol, Kind: formatFlag, Doc: "the centre of a radial layout"},
				{Name: networkPinXCol, Kind: formatNumber, Doc: "holds it at this place across"},
				{Name: networkPinYCol, Kind: formatNumber, Doc: "holds it at this place down"},
				{Name: networkLatCol, Kind: formatNumber, Doc: "degrees north, for a graph on a map"},
				{Name: networkLonCol, Kind: formatNumber, Doc: "degrees east, for a graph on a map"},
				{Name: networkStartXCol, Kind: formatNumber, Doc: "where the simulation starts it, across"},
				{Name: networkStartYCol, Kind: formatNumber, Doc: "where the simulation starts it, down"},
				{Name: networkPullXCol, Kind: formatNumber, Doc: "the place it is drawn towards, across"},
				{Name: networkPullYCol, Kind: formatNumber, Doc: "the place it is drawn towards, down"},
				{Name: networkPullSCol, Kind: formatNumber, Doc: "how hard, both ways"},
				{Name: networkPullSXCol, Kind: formatNumber, Doc: "how hard, across"},
				{Name: networkPullSYCol, Kind: formatNumber, Doc: "how hard, down"},
			},
			Hint: "vertices AS (SELECT id, name AS label, team AS `group` FROM t)",
		}}},
		{Channel: chGraphOpts, Cte: networkGraphOptsNodeID, Forms: []paneForm{{
			Row: "Its one row holds the settings of the drawing.",
			Columns: []formatColumn{
				{Name: graphOptLayoutCol, Doc: "force, force_gravity, hierarchical, radial or random"},
				{Name: graphOptOrientationCol, Doc: "top_down or left_right, for the hierarchical layout"},
				{Name: graphOptRowDistCol, Kind: formatNumber, Doc: "the distance between its layers"},
				{Name: graphOptColDistCol, Kind: formatNumber, Doc: "the distance within a layer"},
				{Name: graphOptRingDistCol, Kind: formatNumber, Doc: "the distance between the rings of the radial layout"},
				{Name: graphOptForceModelCol, Doc: "fr or neighbour_embedding"},
				{Name: graphOptKScaleCol, Kind: formatNumber, Doc: "how far apart the forces keep the nodes"},
				{Name: graphOptGravityCol, Kind: formatNumber, Doc: "the pull towards the middle"},
				{Name: graphOptExaggerationCol, Kind: formatNumber, Doc: "how tightly neighbour_embedding gathers clusters"},
				{Name: graphOptHideEdgesCol, Kind: formatFlag, Doc: "draws the nodes alone"},
				{Name: graphOptUndirectedCol, Kind: formatFlag, Doc: "draws the edges without arrows"},
				{Name: graphOptPinOnDragCol, Kind: formatFlag, Doc: "keeps a node where it was dropped"},
				{Name: graphOptSizeByCol, Doc: "the column or metric the nodes are sized by"},
				{Name: graphOptToneByCol, Doc: "the one they are coloured by"},
				{Name: graphOptOpacityByCol, Doc: "the one they are faded by"},
				{Name: graphOptAuraByCol, Doc: "the one the areas are drawn from"},
				{Name: graphOptDistanceFromCol, Doc: "selection or hover: where distances are measured from"},
			},
			Hint: "graph_opts AS (SELECT 'hierarchical' AS layout, 'pagerank' AS size_by)",
		}}},
	},
}

func (inst filesPanel) Format() *paneFormat { return &filesFormat }

var filesFormat = paneFormat{
	Name:  "The file browser",
	Draws: "Paths, as a tree of directories to browse.",
	Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{{
		Row: "One row is one file or directory. Every other column is shown beside it.",
		Columns: []formatColumn{
			{Name: pathPathCol, Required: true, Doc: "the path, with / between its parts"},
			{Name: pathIsDirCol, Doc: "true for a directory; one with entries below it is known without"},
			{Name: pathSizeCol, Doc: "its size in bytes"},
			{Name: pathMtimeCol, Doc: "when it was last changed"},
			{Name: pathSymlinkCol, Doc: "true for a symbolic link"},
			{Name: pathLinkCol, Doc: "what the link points to"},
		},
		Hint: "SELECT file AS path, bytes AS size FROM t",
		Example: `SELECT * FROM values(
  'path String, size UInt64, owner String',
  ('src/main.go', 4210, 'ada'),
  ('src/store/read.go', 9120, 'bob'),
  ('src/store/write.go', 7340, 'bob'),
  ('doc/overview.md', 2980, 'cy'),
  ('doc/img/layout.png', 48120, 'cy'),
  ('README.md', 1650, 'ada'))`,
	}}}},
}

func (inst cardgridPanel) Format() *paneFormat { return &cardgridFormat }

var cardgridFormat = paneFormat{
	Name:  "The card grid",
	Draws: "Cards in a grid, each with a title, a picture or text, and its facts.",
	Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{
		{
			Name: "picture or text",
			Mark: cardgridHeroCol,
			Row:  "One row is one card. A column that is no slot becomes a fact on it.",
			Columns: append([]formatColumn{
				{Name: cardgridHeroCol, Required: true, Doc: "the card's large content: an image, a recording, Markdown or text"},
				{Name: cardgridHeroCol + rowGlossSuffix, Doc: "its media type, row by row, such as image/png; the text slots take one too"},
				{Name: cardgridTitleCol, Doc: "the card's title"},
			}, cardgridSlotColumns...),
			Hint: "SELECT content AS card_hero, mime AS card_hero_gloss, name AS card_title FROM t",
			Example: "SELECT\n  name AS card_title,\n  text AS `card_hero@text/markdown`,\n  owner\n" + `FROM values(
  'name String, text String, owner String',
  ('Ingest',  '**Late** by two hours.\n\n- cause: a full disk', 'ada'),
  ('Archive', 'Grew by a *tenth* this week.', 'bob'),
  ('Search',  'Nothing to report.', 'cy'))`,
		},
		{
			Name: "titles",
			Row:  "One row is one card. A column that is no slot becomes a fact on it.",
			Columns: append([]formatColumn{
				{Name: cardgridTitleCol, Required: true, Doc: "the card's title"},
				{Name: cardgridHeroCol, Doc: "the card's large content: an image, a recording, Markdown or text"},
			}, cardgridSlotColumns...),
			Hint: "SELECT name AS card_title, note AS card_body FROM t",
			Example: `SELECT
  title AS card_title, area AS card_overline,
  note AS card_body, tone AS card_tone, owner
FROM values(
  'title String, area String, note String, tone String, owner String',
  ('Ingest lag',     'pipeline', 'The overnight load finished late.', 'warning', 'ada'),
  ('Archive size',   'storage',  'Grew by a tenth this week.',        'info',    'bob'),
  ('Open incidents', 'on call',  'Nothing is waiting.',               'success', 'cy'))`,
		},
	}}},
}

// cardgridSlotColumns is the slots both forms leave optional.
var cardgridSlotColumns = []formatColumn{
	{Name: cardgridOverlineCol, Doc: "a small line above the title"},
	{Name: cardgridSubtitleCol, Doc: "a second line under it"},
	{Name: cardgridBodyCol, Doc: "a paragraph"},
	{Name: cardgridTagsCol, Doc: "a list of tags"},
	{Name: cardgridToneCol, Doc: "a design-system tone for its edge"},
	{Name: cardgridFooterCol, Doc: "a small line at the bottom"},
}

func (inst chatPanel) Format() *paneFormat { return &chatFormat }

var chatFormat = paneFormat{
	Name:  "The transcript",
	Draws: "Messages between people, in the order they were sent.",
	Inputs: []paneInput{
		{Channel: chMain, Required: true, Forms: []paneForm{{
			Row: "One row is one message. A column with another name is shown inside it.",
			Columns: []formatColumn{
				{Name: chatTsCol, Kind: formatDateTime, Required: true, Doc: "when it was sent"},
				{Name: chatSenderCol, Required: true, Doc: "who sent it"},
				{Name: chatBodyCol, Required: true, Doc: "the text"},
				{Name: chatIdCol, Doc: "the message, for replies and reactions to name"},
				{Name: chatReplyToCol, Doc: "the id of the message it answers"},
				{Name: chatSystemCol, Kind: formatFlag, Doc: "true for a notice nobody sent"},
				{Name: chatDeletedCol, Kind: formatFlag, Doc: "true for a message taken back"},
				{Name: chatEditedAtCol, Kind: formatDateTime, Doc: "when it was changed"},
				{Name: chatStatusCol, Doc: "such as sent, delivered or read"},
				{Name: chatConversationCol, Doc: "the conversation it belongs to"},
			},
			Hint: "SELECT toDateTime64(sent_at, 3) AS ts, author AS sender, text AS body FROM t ORDER BY ts",
			Example: `SELECT
  toDateTime64(sent, 3, 'UTC') AS ts, sender, body
FROM values('sent String, sender String, body String',
  ('2026-03-02 09:00:00', 'Ada', 'Did the load finish overnight?'),
  ('2026-03-02 09:04:10', 'Bob', 'At 03:12. The page was cached.'),
  ('2026-03-02 09:04:40', 'Bob', 'Refreshing it now.'),
  ('2026-03-02 09:12:00', 'Ada', 'I see it, thanks.'))
ORDER BY ts`,
		}}},
		{Channel: chParticipants, Cte: chatParticipantsNodeID, Forms: []paneForm{{
			Row: "One row is one person.",
			Columns: []formatColumn{
				{Name: chatSenderCol, Required: true, Doc: "the person, as the messages name them"},
				{Name: chatNameCol, Doc: "the name shown"},
				{Name: chatColorCol, Doc: "a design-system colour, such as accent.default"},
			},
			Hint: "participants AS (SELECT login AS sender, full_name AS name FROM people)",
		}}},
		{Channel: chReactions, Cte: chatReactionsNodeID, Forms: []paneForm{{
			Row: "One row is one reaction.",
			Columns: []formatColumn{
				{Name: chatIdCol, Required: true, Doc: "the id of the message"},
				{Name: chatKeyCol, Required: true, Doc: "the reaction, such as an emoji"},
				{Name: chatSenderCol, Doc: "who reacted"},
			},
			Hint: "reactions AS (SELECT message_id AS id, emoji AS key FROM reactions_log)",
		}}},
	},
}

func (inst bowtiePanel) Format() *paneFormat { return &bowtieFormat }

var bowtieFormat = paneFormat{
	Name:  "The bow-tie",
	Draws: "One event, the threats that lead to it, its consequences, and the barriers between.",
	Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{{
		Row: "One row is one barrier on a path.",
		Columns: []formatColumn{
			{Name: bowtieTopEventCol, Required: true, Doc: "the event in the middle, the same in every row"},
			{Name: bowtieSideCol, Required: true, Doc: "prevention, before the event, or mitigation, after it"},
			{Name: bowtiePathCol, Required: true, Doc: "the threat or the consequence"},
			{Name: bowtieBarrierCol, Doc: "the barrier; needs step and status"},
			{Name: bowtieStepCol, Kind: formatWhole, Doc: "its place on the path, 1 nearest the threat or the event"},
			{Name: bowtieStatusCol, Doc: "effective, degraded, failed or untested"},
			{Name: bowtieEvidenceCol, Doc: "what the status rests on, shown under the pointer"},
		},
		Hint: "SELECT 'Data breach' AS top_event, side, cause AS path, step, barrier, status FROM t",
		Example: `SELECT 'Data breach' AS top_event, * FROM values(
  'side String, path String, step UInt8, barrier String, status String',
  ('prevention', 'Phishing',        1, 'Mail filter',       'degraded'),
  ('prevention', 'Phishing',        2, 'Second factor',     'effective'),
  ('prevention', 'Unpatched server', 1, 'Monthly patching', 'untested'),
  ('mitigation', 'Data is sold',    1, 'Outbound alarms',   'failed'),
  ('mitigation', 'Work stops',      1, 'Restore from backup', 'effective'))`,
	}}}},
}

func (inst riskMatrixPanel) Format() *paneFormat { return &riskMatrixFormat }

var riskMatrixFormat = paneFormat{
	Name:  "The risk matrix",
	Draws: "Risks by likelihood and impact, both as ranges.",
	Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{{
		Row: "One row is one risk.",
		Columns: []formatColumn{
			{Name: riskIdCol, Required: true, Doc: "a short name, drawn in the matrix"},
			{Name: riskPLoCol, Kind: formatDecimal, Required: true, Doc: "the least likelihood in a year, above 0"},
			{Name: riskPHiCol, Kind: formatDecimal, Required: true, Doc: "the greatest"},
			{Name: riskImpactLoCol, Kind: formatDecimal, Required: true, Doc: "the least impact, above 0"},
			{Name: riskImpactHiCol, Kind: formatDecimal, Required: true, Doc: "the greatest"},
			{Name: riskNameCol, Doc: "the risk in words"},
			{Name: riskInhPrefix + riskPLoCol, Kind: formatDecimal, Doc: "the same before controls; all four or none"},
			{Name: riskInhPrefix + riskPHiCol, Kind: formatDecimal, Doc: "the greatest likelihood before controls"},
			{Name: riskInhPrefix + riskImpactLoCol, Kind: formatDecimal, Doc: "the least impact before controls"},
			{Name: riskInhPrefix + riskImpactHiCol, Kind: formatDecimal, Doc: "the greatest impact before controls"},
			{Name: riskAppetiteCol, Kind: formatDecimal, Doc: "the loss a year the risk may carry; one expected to lose more is marked"},
		},
		Hint: "SELECT ref AS id, title AS name, p_low AS p_lo, p_high AS p_hi, loss_low AS impact_lo, loss_high AS impact_hi FROM t",
		Example: `SELECT * FROM values(
  'id String, name String, p_lo Float64, p_hi Float64, impact_lo Float64, impact_hi Float64',
  ('R1', 'Ransomware',         0.03, 0.15, 800000, 12000000),
  ('R2', 'Region outage',      0.02, 0.08, 200000,  3000000),
  ('R3', 'Supplier insolvent', 0.05, 0.20, 300000,  4000000),
  ('R4', 'Payment fraud',      0.20, 0.60,  20000,   400000),
  ('R5', 'Late report',        0.10, 0.30,  50000,   600000))`,
	}}}},
}

func (inst tolerancePanel) Format() *paneFormat { return &toleranceFormat }

var toleranceFormat = paneFormat{
	Name:  "The tolerance chart",
	Draws: "How long each service would be down, against how long it may be.",
	Inputs: []paneInput{{Channel: chMain, Required: true, Forms: []paneForm{{
		Row: "One row is one service in one scenario.",
		Columns: []formatColumn{
			{Name: tolServiceCol, Required: true, Doc: "the service"},
			{Name: tolToleranceCol + tolHoursSuffix, Or: tolToleranceCol, Kind: formatDecimal, Required: true,
				Doc: "the longest it may be down, the same in all its rows; tolerance needs a unit, as tolerance@gloss/duration;unit=min"},
			{Name: tolScenarioCol, Required: true, Doc: "what happened"},
			{Name: tolRecoveryCol + tolHoursSuffix, Or: tolRecoveryCol, Kind: formatDecimal, Required: true,
				Doc: "how long it would be down; recovery needs a unit in the same way"},
		},
		Hint: "SELECT svc AS service, limit_h AS tolerance_hours, exercise AS scenario, down_h AS recovery_hours FROM t",
		Example: `SELECT * FROM values(
  'service String, tolerance_hours Float64, scenario String, recovery_hours Float64',
  ('Order intake', 24, 'Ransomware',    72),
  ('Order intake', 24, 'Region outage', 10),
  ('Dispatch',     12, 'Ransomware',    48),
  ('Dispatch',     12, 'Region outage',  6),
  ('Payroll',      72, 'Ransomware',    60),
  ('Payroll',      72, 'Region outage',  8))`,
	}}}},
}
