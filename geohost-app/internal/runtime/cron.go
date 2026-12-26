package runtime

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ValidateCronExpr checks a standard 5-field cron expression:
// minute (0-59), hour (0-23), dom (1-31), month (1-12), dow (0-6, 0=Sunday).
func ValidateCronExpr(expr string) error {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return fmt.Errorf("cron expression must have 5 fields (min hour dom month dow)")
	}
	bounds := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}
	for i, f := range fields {
		if _, err := parseCronField(f, bounds[i][0], bounds[i][1]); err != nil {
			return fmt.Errorf("invalid cron field %q: %w", f, err)
		}
	}
	return nil
}

// CronMatches reports whether t (truncated to minute) matches the 5-field cron expr.
func CronMatches(expr string, t time.Time) bool {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return false
	}
	vals := [5]int{t.Minute(), t.Hour(), t.Day(), int(t.Month()), int(t.Weekday())}
	bounds := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}}
	for i, f := range fields {
		allowed, err := parseCronField(f, bounds[i][0], bounds[i][1])
		if err != nil || !allowed[vals[i]] {
			return false
		}
	}
	return true
}

func parseCronField(field string, min, max int) (map[int]bool, error) {
	allowed := make(map[int]bool)
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("empty element")
		}
		step := 1
		base := part
		if idx := strings.Index(part, "/"); idx >= 0 {
			var err error
			step, err = strconv.Atoi(part[idx+1:])
			if err != nil || step <= 0 {
				return nil, fmt.Errorf("invalid step %q", part[idx+1:])
			}
			base = part[:idx]
		}
		start, end := min, max
		if base != "*" {
			if idx := strings.Index(base, "-"); idx >= 0 {
				var err error
				start, err = strconv.Atoi(base[:idx])
				if err != nil {
					return nil, fmt.Errorf("invalid range start")
				}
				end, err = strconv.Atoi(base[idx+1:])
				if err != nil {
					return nil, fmt.Errorf("invalid range end")
				}
			} else {
				v, err := strconv.Atoi(base)
				if err != nil {
					return nil, fmt.Errorf("invalid value %q", base)
				}
				start, end = v, v
				if step > 1 {
					end = max
				}
			}
		}
		if start < min || end > max || start > end {
			return nil, fmt.Errorf("value out of bounds [%d,%d]", min, max)
		}
		for v := start; v <= end; v += step {
			allowed[v] = true
		}
	}
	return allowed, nil
}
