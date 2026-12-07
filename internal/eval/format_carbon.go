//go:build !goblade_no_format

package eval

import (
	"math"
	"time"

	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/carbon"
)

func carbonHelpers(now carbon.DateTime) Namespace {
	r := formatRegistry{}
	add := r.add
	add("now", func() carbon.DateTime { return now }, 0, 0, checked)
	add("parse", func(s string, zone ...string) (carbon.DateTime, error) {
		return carbon.Parse(s, optional(zone, 0, "UTC"), now)
	}, 1, 2, checked)
	add("fromUnix", func(n format.PhpNumber, zone ...string) (carbon.DateTime, error) {
		z := optional(zone, 0, "UTC")
		if n.IsInt() {
			return carbon.CreateFromTimestamp(n.Int64(), z)
		}
		return carbon.CreateFromTimestamp(n.Float64(), z)
	}, 1, 2, checked)
	add("format", func(c *formatCall, d carbon.DateTime, pattern string) (string, error) {
		if err := datePatternBound(c, d, pattern); err != nil {
			return "", err
		}
		return carbon.Format(d, pattern), nil
	}, 2, 2, checked)
	add("isoFormat", func(c *formatCall, d carbon.DateTime, pattern string, locale ...string) (string, error) {
		if err := datePatternBound(c, d, pattern); err != nil {
			return "", err
		}
		return carbon.ISOFormat(d, pattern, locale...), nil
	}, 2, 3, checked)
	add("diffForHumans", func(d carbon.DateTime, other ...carbon.DateTime) (string, error) {
		return carbon.DiffForHumans(d, optional(other, 0, now), len(other) > 0)
	}, 1, 2, checked)
	for _, unit := range []struct {
		name string
		unit carbon.Unit
	}{
		{"Days", "day"}, {"Hours", "hour"}, {"Minutes", "minute"}, {"Seconds", "second"},
		{"Months", "month"}, {"Years", "year"}, {"Weeks", "week"},
	} {
		add("add"+unit.name, dateShift(unit.unit, false), 2, 3, checked)
		add("sub"+unit.name, dateShift(unit.unit, true), 2, 3, checked)
	}
	add("startOfDay", func(d carbon.DateTime) (carbon.DateTime, error) { return d.StartOf("day") }, 1, 1, checked)
	add("endOfDay", func(d carbon.DateTime) (carbon.DateTime, error) { return d.EndOf("day") }, 1, 1, checked)
	add("isPast", func(d carbon.DateTime) bool { return d.Time().Before(now.Time()) }, 1, 1, checked)
	add("isFuture", func(d carbon.DateTime) bool { return d.Time().After(now.Time()) }, 1, 1, checked)
	add("isToday", func(d carbon.DateTime) bool {
		y, m, day := now.Time().In(d.Time().Location()).Date()
		dy, dm, dd := d.Time().Date()
		return y == dy && m == dm && day == dd
	}, 1, 1, checked)
	add("toIso8601String", carbon.ToISO8601String, 1, 1, checked)
	add("toDateString", carbon.ToDateString, 1, 1, checked)
	add("toDateTimeString", carbon.ToDateTimeString, 1, 2, checked)
	add("timestamp", carbon.DateTime.Timestamp, 1, 1, checked)
	add("translatedFormat", func(c *formatCall, d carbon.DateTime, pattern, locale string) (string, error) {
		if err := datePatternBound(c, d, pattern); err != nil {
			return "", err
		}
		return carbon.TranslatedFormat(d, pattern, locale), nil
	}, 3, 3, checked)
	add("calendar", func(d, ref carbon.DateTime, locale string) string { return carbon.Calendar(d, ref, locale) }, 3, 3, checked)
	add("relative", func(d, ref carbon.DateTime, locale string) (string, error) {
		return carbon.DiffForHumans(d, ref, true, carbon.HumanOptions{Locale: locale})
	}, 3, 3, checked)
	add("diffDays", func(d, ref carbon.DateTime) (float64, error) {
		return d.DiffInUnit(ref, "day", carbon.DifferenceOptions{})
	}, 2, 2, checked)
	add("startOfQuarter", func(d carbon.DateTime) (carbon.DateTime, error) { return d.StartOf("quarter") }, 1, 1, checked)
	add("between", carbon.DateTime.Between, 4, 4, checked)
	add("toISOString", func(d carbon.DateTime) string {
		return d.Time().UTC().Format("2006-01-02T15:04:05.000000Z")
	}, 1, 1, checked)
	add("year", func(d carbon.DateTime) int { return d.Time().In(time.UTC).Year() }, 1, 1, checked)
	add("strtotime", phpStrtotime(now), 1, 2, checked)
	return Namespace(r)
}

func datePatternBound(c *formatCall, d carbon.DateTime, pattern string) error {
	zone, _ := d.Time().Zone()
	factor := max(128, len(zone), len(d.Time().Location().String()))
	return c.headroom(len(pattern), factor)
}

func dateShift(unit carbon.Unit, sub bool) func(carbon.DateTime, float64, ...bool) (carbon.DateTime, error) {
	return func(d carbon.DateTime, amount float64, overflow ...bool) (carbon.DateTime, error) {
		if math.IsNaN(amount) || math.IsInf(amount, 0) || math.Abs(amount) >= 1<<53 {
			return carbon.DateTime{}, badFormat("invalid date shift")
		}
		if sub {
			return d.SubUnit(unit, amount, overflow...)
		}
		return d.AddUnit(unit, amount, overflow...)
	}
}
