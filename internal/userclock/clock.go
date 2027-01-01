// Package userclock separates local civil dates from absolute timestamps.
package userclock

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"
)

const DefaultName = "Europe/Moscow"

var Default = func() *time.Location {
	loc, err := time.LoadLocation(DefaultName)
	if err != nil {
		panic(err)
	}
	return loc
}()

func Load(name string) (*time.Location, error) {
	if name != "UTC" && (!strings.Contains(name, "/") || len(name) > 100 || strings.HasPrefix(name, "posix/") || strings.HasPrefix(name, "right/")) {
		return nil, fmt.Errorf("use an IANA timezone, e.g. Europe/Moscow")
	}
	return time.LoadLocation(name)
}

func OrDefault(loc *time.Location) *time.Location {
	if loc == nil {
		return Default
	}
	return loc
}

// Date returns the local calendar day encoded as a UTC-midnight DATE label.
// It is NOT the instant of local midnight.
func Date(now time.Time, loc *time.Location) time.Time {
	y, m, d := now.In(OrDefault(loc)).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func Morning(now time.Time, loc *time.Location) time.Time {
	loc = OrDefault(loc)
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d, 9, 0, 0, 0, loc)
}

func Tomorrow(now time.Time, loc *time.Location) time.Time {
	return Morning(now, loc).AddDate(0, 0, 1)
}
