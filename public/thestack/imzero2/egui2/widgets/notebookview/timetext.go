package notebookview

import (
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
)

// timeText is how a table writes a column of UTC times: to the day, the
// minute, the second or the fraction, whichever is the coarsest that loses
// nothing of any value in it, so that hourly rows do not end in
// `:00.000Z`. utc says the text has a time of day, whose zone the header then
// names. ok is false for a column that is not one, among them a time in
// another zone: its offset belongs to each value.
func timeText(arr arrow.Array) (text func(row int64) string, utc bool, ok bool) {
	ts, isTs := arr.(*array.Timestamp)
	if !isTs {
		return nil, false, false
	}
	typ := ts.DataType().(*arrow.TimestampType)
	if typ.TimeZone != "UTC" {
		return nil, false, false
	}
	at := func(row int) time.Time { return ts.Value(row).ToTime(typ.Unit).UTC() }
	layouts := [...]string{time.DateOnly, "2006-01-02 15:04", time.DateTime, "2006-01-02 15:04:05.999999999"}
	fine := 0
	for row := 0; row < ts.Len() && fine < len(layouts)-1; row++ {
		if ts.IsNull(row) {
			continue
		}
		switch t := at(row); {
		case t.Nanosecond() != 0:
			fine = 3
		case t.Second() != 0:
			fine = max(fine, 2)
		case t.Hour() != 0 || t.Minute() != 0:
			fine = max(fine, 1)
		}
	}
	text = func(row int64) string {
		if row < 0 || int(row) >= ts.Len() || ts.IsNull(int(row)) {
			return ""
		}
		return at(int(row)).Format(layouts[fine])
	}
	return text, fine > 0, true
}
