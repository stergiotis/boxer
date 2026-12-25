package loadstudy

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
	"github.com/stergiotis/boxer/public/db/fairlead"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
)

// Client is a minimal ClickHouse HTTP query surface — enough to pull a series
// out of the system logs and no more.
type Client struct {
	Endpoint string
	User     string
	Password string
	HTTP     *http.Client
}

// NewClientFromEnv builds a client from the CLICKHOUSE_* registry entries.
// The endpoint falls back to CLICKHOUSE_URL, then to localhost.
func NewClientFromEnv() (inst *Client) {
	endpoint := clickhouseenv.Endpoint.Get()
	if endpoint == "" {
		endpoint = clickhouseenv.URL.Get()
	}
	if endpoint == "" {
		endpoint = "http://localhost:8123/"
	}
	inst = &Client{
		Endpoint: endpoint,
		User:     clickhouseenv.User.Get(),
		Password: clickhouseenv.Password.Get(),
		HTTP:     &http.Client{Timeout: 2 * time.Minute},
	}
	return
}

// QueryTSV runs sql and returns the TSV body, one row per line.
func (inst *Client) QueryTSV(ctx context.Context, sql string) (rows []string, err error) {
	if inst == nil {
		err = eb.Build().Errorf("nil clickhouse client")
		return
	}
	httpClient := inst.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	sql, err = fairlead.Lead(ctx, fairlead.ExitServer, "loadstudy.query", sql)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, inst.Endpoint, strings.NewReader(sql))
	if err != nil {
		err = eb.Build().Str("endpoint", env.RedactURL(inst.Endpoint)).Errorf("build request: %w", err)
		return
	}
	if inst.User != "" {
		req.Header.Set("X-ClickHouse-User", inst.User)
	}
	if inst.Password != "" {
		req.Header.Set("X-ClickHouse-Key", inst.Password)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		err = eb.Build().Str("endpoint", env.RedactURL(inst.Endpoint)).Errorf("query: %w", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		err = eb.Build().Errorf("read response: %w", err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		err = eb.Build().Int("status", resp.StatusCode).Str("sql", truncate(sql, 600)).
			Str("body", truncate(string(body), 400)).Errorf("clickhouse rejected the query")
		return
	}

	text := strings.TrimRight(string(body), "\n")
	if text == "" {
		return
	}
	rows = strings.Split(text, "\n")
	return
}

func truncate(s string, n int) (out string) {
	out = s
	if len(out) > n {
		out = out[:n] + "…"
	}
	return
}

// Channel names the series this study extracts. Each is either a single
// ClickHouse asynchronous metric or a sum over a family of per-device ones,
// which is what keeps the set portable across hosts: device and interface names
// differ per machine, the aggregate does not.
type Channel struct {
	Name string
	// Metric selects one metric exactly; Prefix sums every metric starting with
	// it, across devices, before binning. Exactly one is set.
	Metric string
	Prefix string
	// MaxPlausible discards raw samples at or above it (applied in SQL before
	// device summation and bin averaging, and checked again on read), zero
	// meaning no bound.
	MaxPlausible float64
}

// bytesPerSecondCeiling is the plausibility bound for the byte-rate channels:
// one terabyte per second, orders above any device this will meet and fifteen
// orders below an underflowed counter.
const bytesPerSecondCeiling = 1.0e12

// DefaultChannels is the load surface this study reads: CPU split three ways,
// run-queue depth, resident memory, block IO in both directions, and inbound
// network.
var DefaultChannels = []Channel{
	{Name: "cpu_user", Metric: "OSUserTimeNormalized"},
	{Name: "cpu_system", Metric: "OSSystemTimeNormalized"},
	{Name: "cpu_iowait", Metric: "OSIOWaitTimeNormalized"},
	{Name: "load1", Metric: "LoadAverage1"},
	{Name: "mem_resident", Metric: "MemoryResident"},
	{Name: "block_read", Prefix: "BlockReadBytes_", MaxPlausible: bytesPerSecondCeiling},
	{Name: "block_write", Prefix: "BlockWriteBytes_", MaxPlausible: bytesPerSecondCeiling},
	{Name: "net_rx", Prefix: "NetworkReceiveBytes_", MaxPlausible: bytesPerSecondCeiling},
}

func validateChannels(channels []Channel) error {
	seen := make(map[string]struct{}, len(channels))
	for i, c := range channels {
		if c.Name == "" {
			return eb.Build().Int("index", i).Errorf("channel name must not be empty")
		}
		if _, dup := seen[c.Name]; dup {
			return eb.Build().Int("index", i).Str("name", c.Name).Errorf("duplicate channel name")
		}
		seen[c.Name] = struct{}{}
		if (c.Metric == "") == (c.Prefix == "") {
			return eb.Build().Int("index", i).Str("name", c.Name).Errorf("channel must set exactly one of Metric or Prefix")
		}
		if math.IsNaN(c.MaxPlausible) || math.IsInf(c.MaxPlausible, 0) || c.MaxPlausible < 0 {
			return eb.Build().Int("index", i).Str("name", c.Name).Float64("maxPlausible", c.MaxPlausible).
				Errorf("channel MaxPlausible must be finite and non-negative")
		}
	}
	return nil
}

// Spec parameterizes an extraction.
type Spec struct {
	// From and To bound the study window. To of zero means now.
	From time.Time
	To   time.Time
	// StepSeconds is the bin width the irregular 1 Hz samples are averaged onto.
	StepSeconds int32
	Channels    []Channel
	// EventKinds are the boxer.facts symbol values that count as events. Empty
	// accepts [DefaultEventKinds].
	EventKinds []string
}

// DefaultEventKinds are the fact symbols that mark a change in what the machine
// was being asked to do. Heartbeats are deliberately excluded: they fire on a
// timer rather than on anything happening.
var DefaultEventKinds = []string{"app-lifecycle", "runtime-run", "started", "stopped"}

// factsTimestampColumn is the leeway-generated timestamp column of boxer.facts.
const factsTimestampColumn = "`ts:ts:z64:47::0:`"

// factsTable is the relation events are read from: the facts read table
// (BOXER_FACTS_READ_TABLE, ADR-0402 §SD3), boxer.facts by default or when the
// setting is malformed.
func factsTable() (table string) {
	table, err := factsschema.ReadTable()
	if err != nil {
		table = factsschema.QualifiedTableName
	}
	return
}

// factsSymbolColumn holds each row's symbol values, which is where the fact kind
// lives.
const factsSymbolColumn = "`tv:symbol:value:val:s:124::I:0::data`"

// Series is the extracted study data: a regular time grid, one value slice per
// channel, the binned event count, and the bins an event fell into.
type Series struct {
	// Start is the timestamp of bin 0; Step is the bin width.
	Start time.Time
	Step  time.Duration

	// Names indexes Values: Values[i] is the series for Names[i].
	Names  []string
	Values [][]float64

	// EventRate counts events per bin.
	EventRate []float64

	// EventBins marks bins that contained at least one event.
	EventBins []bool

	// Gaps counts grid bins no sample landed in, worst channel.
	Gaps int32

	// ChannelGaps is the same count per channel, aligned with Names.
	ChannelGaps []int32

	// Rejected counts bin averages dropped by a channel's plausibility bound.
	Rejected int32
}

// Span is a stretch of the metric grid with no missing bin, together with how
// many events fell inside it.
type Span struct {
	From   time.Time
	To     time.Time
	Bins   int32
	Events int32
}

// FindSpans returns the gap-free spans of the metric grid over the lookback,
// longest first, keeping those with at least minBins bins and minEvents events.
func FindSpans(ctx context.Context, client *Client, lookback time.Duration, step int32, minBins int32, minEvents int32, kinds []string) (spans []Span, err error) {
	if step < 1 {
		err = eb.Build().Int32("step", step).Errorf("step must be at least one second")
		return
	}
	if len(kinds) == 0 {
		kinds = DefaultEventKinds
	}
	from := time.Now().UTC().Add(-lookback)

	rows, err := client.QueryTSV(ctx, spanSQL(from, step, minBins))
	if err != nil {
		return
	}
	stamps, err := eventStamps(ctx, client, from, kinds)
	if err != nil {
		return
	}

	stepDur := time.Duration(step) * time.Second
	for lineIdx, row := range rows {
		fields := strings.Split(row, "\t")
		if len(fields) != 3 {
			err = eb.Build().Int("row", lineIdx).Int("fields", len(fields)).Errorf("malformed span TSV row")
			return
		}
		start, parseErr := time.ParseInLocation("2006-01-02 15:04:05", fields[0], time.UTC)
		if parseErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("start", fields[0]).Errorf("parse span start: %w", parseErr)
			return
		}
		last, parseErr := time.ParseInLocation("2006-01-02 15:04:05", fields[1], time.UTC)
		if parseErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("end", fields[1]).Errorf("parse span end: %w", parseErr)
			return
		}
		bins, convErr := strconv.ParseInt(fields[2], 10, 32)
		if convErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("bins", fields[2]).Errorf("parse span bin count: %w", convErr)
			return
		}
		// The span ends one step past its last covered bin.
		end := last.Add(stepDur)

		var events int32
		for _, at := range stamps {
			if !at.Before(start) && at.Before(end) {
				events++
			}
		}
		if events < minEvents {
			continue
		}
		spans = append(spans, Span{From: start, To: end, Bins: int32(bins), Events: events})
	}
	sort.SliceStable(spans, func(a int, b int) bool { return spans[a].Bins > spans[b].Bins })
	return
}

// spanSQL finds maximal runs of consecutive covered bins.
func spanSQL(from time.Time, step int32, minBins int32) (sql string) {
	sql = fmt.Sprintf(`WITH covered AS (
  SELECT toStartOfInterval(event_time, INTERVAL %d SECOND) AS b
  FROM system.asynchronous_metric_log
  WHERE metric = 'OSUserTimeNormalized' AND event_time >= %s
  GROUP BY b
),
marked AS (
  SELECT b,
         if(toUInt32(b) - lagInFrame(toUInt32(b), 1, toUInt32(b))
              OVER (ORDER BY b ROWS BETWEEN 1 PRECEDING AND CURRENT ROW) > %d, 1, 0) AS isNew
  FROM covered
),
grouped AS (
  SELECT b, sum(isNew) OVER (ORDER BY b ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS grp
  FROM marked
)
SELECT toString(toDateTime(min(b), 'UTC')), toString(toDateTime(max(b), 'UTC')), toString(count())
FROM grouped GROUP BY grp HAVING count() >= %d ORDER BY count() DESC
FORMAT TSV`, step, chTime(from), step, minBins)
	return
}

// eventStamps returns every event timestamp since from.
func eventStamps(ctx context.Context, client *Client, from time.Time, kinds []string) (stamps []time.Time, err error) {
	quoted := make([]string, 0, len(kinds))
	for _, k := range kinds {
		quoted = append(quoted, quote(k))
	}
	sql := fmt.Sprintf(`SELECT toString(toDateTime(%s, 'UTC')) FROM %s
WHERE %s >= %s AND hasAny(%s, [%s]) ORDER BY 1 FORMAT TSV`,
		factsTimestampColumn, factsTable(), factsTimestampColumn, chTime64(from),
		factsSymbolColumn, strings.Join(quoted, ", "))

	rows, err := client.QueryTSV(ctx, sql)
	if err != nil {
		return
	}
	for lineIdx, row := range rows {
		at, parseErr := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(row), time.UTC)
		if parseErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("value", row).Errorf("parse event timestamp: %w", parseErr)
			return
		}
		stamps = append(stamps, at)
	}
	return
}

// Len returns the number of bins.
func (inst *Series) Len() (n int32) {
	n = int32(len(inst.EventRate))
	return
}

// truncateUnixInterval aligns t down to a multiple of stepSeconds relative to
// the Unix epoch (1970-01-01 00:00:00 UTC), matching ClickHouse's
// toStartOfInterval(event_time, INTERVAL stepSeconds SECOND). Go's
// time.Time.Truncate aligns relative to 0001-01-01 UTC and disagrees for steps
// that do not divide 62135596800.
func truncateUnixInterval(t time.Time, stepSeconds int32) time.Time {
	s := int64(stepSeconds)
	sec := t.UTC().Unix()
	aligned := sec - ((sec%s)+s)%s
	return time.Unix(aligned, 0).UTC()
}

// Extract pulls the study series out of ClickHouse.
//
// Metric values are averaged within each bin. Per-device families are filtered
// by MaxPlausible and summed across devices at each source timestamp before
// averaging, so a machine with three disks and one with one produce comparable
// numbers.
func Extract(ctx context.Context, client *Client, spec Spec) (inst *Series, err error) {
	if spec.StepSeconds < 1 {
		err = eb.Build().Int32("stepSeconds", spec.StepSeconds).Errorf("step must be at least one second")
		return
	}
	if spec.From.IsZero() {
		err = eb.Build().Errorf("study window has no start")
		return
	}
	to := spec.To
	if to.IsZero() {
		to = time.Now()
	}
	if !to.After(spec.From) {
		err = eb.Build().Errorf("study window ends before it starts")
		return
	}
	channels := spec.Channels
	if len(channels) == 0 {
		channels = DefaultChannels
	}
	if err = validateChannels(channels); err != nil {
		return
	}
	kinds := spec.EventKinds
	if len(kinds) == 0 {
		kinds = DefaultEventKinds
	}

	step := time.Duration(spec.StepSeconds) * time.Second
	start := truncateUnixInterval(spec.From, spec.StepSeconds)
	bins := int32(to.UTC().Sub(start) / step)
	if bins < 2 {
		err = eb.Build().Int32("bins", bins).Errorf("study window holds fewer than two bins")
		return
	}

	inst = &Series{
		Start:       start,
		Step:        step,
		Names:       make([]string, 0, len(channels)),
		Values:      make([][]float64, 0, len(channels)),
		ChannelGaps: make([]int32, 0, len(channels)),
		EventRate:   make([]float64, bins),
		EventBins:   make([]bool, bins),
	}

	metricRows, err := client.QueryTSV(ctx, metricSQL(channels, start, to, spec.StepSeconds))
	if err != nil {
		return
	}
	byChannel := make(map[string][]float64, len(channels))
	seen := make(map[string][]bool, len(channels))
	bounds := make(map[string]float64, len(channels))
	for _, c := range channels {
		byChannel[c.Name] = make([]float64, bins)
		seen[c.Name] = make([]bool, bins)
		bounds[c.Name] = c.MaxPlausible
	}
	for lineIdx, row := range metricRows {
		fields := strings.Split(row, "\t")
		if len(fields) != 3 {
			err = eb.Build().Int("row", lineIdx).Int("fields", len(fields)).Errorf("malformed metric TSV row")
			return
		}
		idx, inRange, parseErr := binIndex(fields[0], start, step, bins)
		if parseErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("stamp", fields[0]).Errorf("parse metric bin timestamp: %w", parseErr)
			return
		}
		if !inRange {
			continue
		}
		values, known := byChannel[fields[1]]
		if !known {
			continue
		}
		v, convErr := strconv.ParseFloat(fields[2], 64)
		if convErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("channel", fields[1]).Str("value", fields[2]).Errorf("parse metric value: %w", convErr)
			return
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			inst.Rejected++
			continue
		}
		if bound := bounds[fields[1]]; bound > 0.0 && v >= bound {
			// Defense-in-depth alongside SQL-level MaxPlausible filtering.
			inst.Rejected++
			continue
		}
		values[idx] = v
		seen[fields[1]][idx] = true
	}

	var worstGaps int32
	for _, c := range channels {
		gaps := forwardFill(byChannel[c.Name], seen[c.Name])
		if gaps > worstGaps {
			worstGaps = gaps
		}
		inst.Names = append(inst.Names, c.Name)
		inst.Values = append(inst.Values, byChannel[c.Name])
		inst.ChannelGaps = append(inst.ChannelGaps, gaps)
	}
	inst.Gaps = worstGaps

	eventRows, err := client.QueryTSV(ctx, eventSQL(kinds, start, to, spec.StepSeconds))
	if err != nil {
		return
	}
	for lineIdx, row := range eventRows {
		fields := strings.Split(row, "\t")
		if len(fields) != 2 {
			err = eb.Build().Int("row", lineIdx).Int("fields", len(fields)).Errorf("malformed event TSV row")
			return
		}
		idx, inRange, parseErr := binIndex(fields[0], start, step, bins)
		if parseErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("stamp", fields[0]).Errorf("parse event bin timestamp: %w", parseErr)
			return
		}
		if !inRange {
			continue
		}
		count, convErr := strconv.ParseFloat(fields[1], 64)
		if convErr != nil {
			err = eb.Build().Int("row", lineIdx).Str("count", fields[1]).Errorf("parse event count: %w", convErr)
			return
		}
		inst.EventRate[idx] = count
		inst.EventBins[idx] = count > 0
	}
	return
}

// binIndex maps a ClickHouse datetime string onto the grid. Returns a parse
// error if stamp is malformed, or inRange == false if the parsed timestamp
// falls outside [start, start + bins*step).
func binIndex(stamp string, start time.Time, step time.Duration, bins int32) (idx int32, inRange bool, err error) {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", stamp, time.UTC)
	if err != nil {
		return 0, false, err
	}
	offset := t.Sub(start)
	if offset < 0 {
		return 0, false, nil
	}
	i := int32(offset / step)
	if i >= bins {
		return 0, false, nil
	}
	return i, true, nil
}

// forwardFill carries the last observed value across bins nothing landed in and
// returns how many it had to invent. Leading bins before the first observation
// take that observation.
func forwardFill(values []float64, seen []bool) (gaps int32) {
	first := -1
	for i, ok := range seen {
		if ok {
			first = i
			break
		}
	}
	if first < 0 {
		gaps = int32(len(values))
		return
	}
	for i := range first {
		values[i] = values[first]
		gaps++
	}
	last := values[first]
	for i := first; i < len(values); i++ {
		if seen[i] {
			last = values[i]
			continue
		}
		values[i] = last
		gaps++
	}
	return
}

func metricSQL(channels []Channel, from time.Time, to time.Time, step int32) (sql string) {
	var cases strings.Builder
	var filter strings.Builder
	cases.WriteString("multiIf(")
	for i, c := range channels {
		if i > 0 {
			filter.WriteString(" OR ")
		}
		var pred string
		if c.Prefix != "" {
			pred = fmt.Sprintf("startsWith(metric, %s)", quote(c.Prefix))
		} else {
			pred = fmt.Sprintf("metric = %s", quote(c.Metric))
		}
		if c.MaxPlausible > 0 {
			pred = fmt.Sprintf("(%s AND value < %s)", pred, strconv.FormatFloat(c.MaxPlausible, 'g', -1, 64))
		}
		fmt.Fprintf(&cases, "%s, %s, ", pred, quote(c.Name))
		filter.WriteString(pred)
	}
	cases.WriteString("'')")

	// Two levels: filter implausible per-device wraps first, sum a per-device
	// family within one source timestamp, then average those over the bin.
	sql = fmt.Sprintf(`SELECT toString(toDateTime(bin, 'UTC')) AS b, ch, toString(avg(v)) AS value
FROM (
  SELECT toStartOfInterval(event_time, INTERVAL %d SECOND) AS bin,
         event_time AS et,
         %s AS ch,
         sum(value) AS v
  FROM system.asynchronous_metric_log
  WHERE event_time >= %s AND event_time < %s AND (%s)
  GROUP BY bin, et, ch
  HAVING ch != ''
)
GROUP BY b, ch
ORDER BY b, ch
FORMAT TSV`, step, cases.String(), chTime(from), chTime(to), filter.String())
	return
}

func eventSQL(kinds []string, from time.Time, to time.Time, step int32) (sql string) {
	quoted := make([]string, 0, len(kinds))
	for _, k := range kinds {
		quoted = append(quoted, quote(k))
	}
	sql = fmt.Sprintf(`SELECT toString(toDateTime(toStartOfInterval(%s, INTERVAL %d SECOND), 'UTC')) AS b, toString(count()) AS c
FROM %s
WHERE %s >= %s AND %s < %s
  AND hasAny(%s, [%s])
GROUP BY b
ORDER BY b
FORMAT TSV`,
		factsTimestampColumn, step, factsTable(),
		factsTimestampColumn, chTime64(from), factsTimestampColumn, chTime64(to),
		factsSymbolColumn, strings.Join(quoted, ", "))
	return
}

func chTime(t time.Time) (lit string) {
	lit = "toDateTime(" + quote(t.UTC().Format("2006-01-02 15:04:05")) + ", 'UTC')"
	return
}

func chTime64(t time.Time) (lit string) {
	lit = "toDateTime64(" + quote(t.UTC().Format("2006-01-02 15:04:05")) + ", 9, 'UTC')"
	return
}

func quote(s string) (lit string) {
	lit = "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(s) + "'"
	return
}

// EventLabels turns the bins that held an event into a label vector, widened by
// tolerance bins on each side.
func EventLabels(series *Series, tolerance int32) (labels []bool) {
	n := series.Len()
	labels = make([]bool, n)
	for i, hit := range series.EventBins {
		if !hit {
			continue
		}
		lo := max(int32(i)-tolerance, 0)
		hi := int32(i) + tolerance
		if hi >= n {
			hi = n - 1
		}
		for j := lo; j <= hi; j++ {
			labels[j] = true
		}
	}
	return
}

// LabelledFraction returns the share of bins the labels cover, or 0 for an
// empty label slice.
func LabelledFraction(labels []bool) (frac float64) {
	if len(labels) == 0 {
		return 0
	}
	var count int
	for _, l := range labels {
		if l {
			count++
		}
	}
	frac = float64(count) / float64(len(labels))
	return
}

// Summarize describes a channel's distribution, for reporting what the detector
// was actually handed.
type Summarize struct {
	Min      float64
	Max      float64
	Mean     float64
	StdDev   float64
	Constant bool
}

// Describe summarizes one channel using Welford's one-pass variance.
func Describe(values []float64) (out Summarize) {
	if len(values) == 0 {
		return
	}
	out.Min = values[0]
	out.Max = values[0]
	var mean, m2 float64
	for i, v := range values {
		if v < out.Min {
			out.Min = v
		}
		if v > out.Max {
			out.Max = v
		}
		delta := v - mean
		mean += delta / float64(i+1)
		m2 += delta * (v - mean)
	}
	out.Mean = mean
	out.StdDev = math.Sqrt(m2 / float64(len(values)))
	out.Constant = out.Min == out.Max
	return
}

// SortedNames returns the channel names in a stable order, so a report reads the
// same way twice.
func (inst *Series) SortedNames() (names []string) {
	names = append(names, inst.Names...)
	sort.Strings(names)
	return
}

// Channel returns a channel's values by name.
func (inst *Series) Channel(name string) (values []float64, ok bool) {
	for i, n := range inst.Names {
		if n == name {
			values = inst.Values[i]
			ok = true
			return
		}
	}
	return
}

// GapsFor returns how many bins were forward-filled for one channel.
func (inst *Series) GapsFor(name string) (gaps int32, ok bool) {
	for i, n := range inst.Names {
		if n == name {
			gaps = inst.ChannelGaps[i]
			ok = true
			return
		}
	}
	return
}
