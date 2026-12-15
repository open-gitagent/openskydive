// A trigger's schedule: the days and times it plays, in its time zone.

package triggers

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// Schedule is when a trigger plays: at each of its times, "09:00" or
// "17:30", on each of its days ("mon" to "sun"; none is every day), in its
// time zone, an IANA name such as "Asia/Kolkata" ("" is UTC).
type Schedule struct {
	Days  []string `json:"days,omitempty"`
	Times []string `json:"times"`
	Zone  string   `json:"zone,omitempty"`
}

// dayNames are the days a schedule names, in time.Weekday's order.
var dayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Check says what is wrong with s, if anything: a day or a time it does
// not know, a time twice, no time at all, or a zone not known here.
func (s Schedule) Check() error {
	if len(s.Times) == 0 {
		return errors.New("a schedule needs at least one time, such as 09:00")
	}
	for i, t := range s.Times {
		if _, err := time.Parse("15:04", t); err != nil || len(t) != 5 {
			return fmt.Errorf("time %q: give hours and minutes, such as 09:00 or 17:30", t)
		}
		if slices.Contains(s.Times[:i], t) {
			return fmt.Errorf("time %s is given twice", t)
		}
	}
	for _, d := range s.Days {
		if !slices.Contains(dayNames, d) {
			return fmt.Errorf("day %q: give mon, tue, wed, thu, fri, sat or sun", d)
		}
	}
	if _, err := time.LoadLocation(s.Zone); err != nil {
		return fmt.Errorf("time zone %q: %w", s.Zone, err)
	}
	return nil
}

// Last is the last of s's times at or before now, or zero when none falls
// in the week before it. s has been checked.
func (s Schedule) Last(now time.Time) time.Time {
	var last time.Time
	for _, t := range s.week(now, -1) {
		if !t.After(now) && t.After(last) {
			last = t
		}
	}
	return last
}

// Next is the first of s's times after now, or zero when none falls in the
// week after it. s has been checked.
func (s Schedule) Next(now time.Time) time.Time {
	var next time.Time
	for _, t := range s.week(now, 1) {
		if t.After(now) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	return next
}

// week is each of s's times on its days from now's day through the eight
// days in way's direction (-1 back, 1 on), in s's zone: one more than a
// week, so a schedule of one day a week always has one.
func (s Schedule) week(now time.Time, way int) []time.Time {
	zone, err := time.LoadLocation(s.Zone)
	if err != nil {
		return nil // Check refuses such a schedule before it is kept
	}
	local := now.In(zone)
	var all []time.Time
	for d := range 8 {
		day := local.AddDate(0, 0, d*way)
		if len(s.Days) > 0 && !slices.Contains(s.Days, dayNames[day.Weekday()]) {
			continue
		}
		for _, hm := range s.Times {
			t, _ := time.Parse("15:04", hm)
			all = append(all, time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, zone))
		}
	}
	return all
}
