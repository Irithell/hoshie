package store

import (
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Time is a database timestamp. Older databases mix three encodings in the same
// columns: epoch milliseconds (INTEGER), ISO 8601 text and "YYYY-MM-DD HH:MM:SS"
// (the CURRENT_TIMESTAMP default). Time reads all three and always writes epoch
// milliseconds.
type Time struct {
	time.Time
}

// At returns t truncated to the millisecond precision the database keeps.
func At(t time.Time) Time {
	return Time{t.UTC().Truncate(time.Millisecond)}
}

// FromMillis returns the time for an epoch-milliseconds value.
func FromMillis(ms int64) Time {
	return Time{time.UnixMilli(ms).UTC()}
}

// Millis returns t as epoch milliseconds.
func (t Time) Millis() int64 {
	return t.UnixMilli()
}

// Value stores t as epoch milliseconds.
func (t Time) Value() (driver.Value, error) {
	return t.UnixMilli(), nil
}

// textLayouts are tried in order for timestamps stored as text.
var textLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05",
}

// Scan reads any of the three encodings. The driver already parses text in
// DATETIME columns into time.Time; text is still handled for other column types.
func (t *Time) Scan(src any) error {
	switch v := src.(type) {
	case int64:
		*t = FromMillis(v)
	case float64:
		*t = FromMillis(int64(v))
	case time.Time:
		*t = Time{v.UTC()}
	case []byte:
		return t.parse(string(v))
	case string:
		return t.parse(v)
	default:
		return fmt.Errorf("unsupported timestamp %T", src)
	}
	return nil
}

func (t *Time) parse(s string) error {
	s = strings.TrimSpace(s)
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		*t = FromMillis(ms)
		return nil
	}
	for _, layout := range textLayouts {
		if parsed, err := time.Parse(layout, s); err == nil {
			*t = Time{parsed.UTC()}
			return nil
		}
	}
	return fmt.Errorf("unrecognised timestamp %q", s)
}
