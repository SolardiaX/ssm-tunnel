package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parseDuration parses a duration from the config: Go time.ParseDuration syntax, plus a day unit d
// (e.g. 30d) and a bare 0. Negative values are not allowed.
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "0" {
		return 0, nil
	}
	var d time.Duration
	var err error
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int64
		n, err = strconv.ParseInt(days, 10, 64)
		if err == nil && n > int64(1<<63-1)/int64(24*time.Hour) {
			err = fmt.Errorf("out of range")
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(s)
	}
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (examples: 30s, 5m, 2h, 30d, 0)", s)
	}
	if d < 0 {
		return 0, fmt.Errorf("duration must not be negative: %q", s)
	}
	return d, nil
}
