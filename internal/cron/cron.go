// Package cron implements a small 5-field cron expression parser: minute,
// hour, day-of-month, month and day-of-week. Fields support `*`, lists, ranges
// and steps, plus the common `@daily`-style macros.
package cron

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed cron expression evaluated against local time.
type Schedule struct {
	minute, hour, dom, month, dow uint64
	domRestricted, dowRestricted  bool
}

var macros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

// Parse parses a 5-field cron expression. It returns an error describing the
// problem when the expression is invalid.
func Parse(expr string) (*Schedule, error) {
	s := strings.TrimSpace(expr)
	if s == "" {
		return nil, errors.New("cron 表达式不能为空")
	}
	if strings.HasPrefix(s, "@") {
		expanded, ok := macros[strings.ToLower(s)]
		if !ok {
			return nil, fmt.Errorf("不支持的 cron 宏 %q", s)
		}
		s = expanded
	}
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return nil, errors.New("cron 表达式需要 5 个字段：分 时 日 月 周")
	}
	sch := &Schedule{}
	var err error
	if sch.minute, _, err = parseField(fields[0], 0, 59, false); err != nil {
		return nil, fmt.Errorf("分钟字段：%w", err)
	}
	if sch.hour, _, err = parseField(fields[1], 0, 23, false); err != nil {
		return nil, fmt.Errorf("小时字段：%w", err)
	}
	if sch.dom, sch.domRestricted, err = parseField(fields[2], 1, 31, false); err != nil {
		return nil, fmt.Errorf("日字段：%w", err)
	}
	if sch.month, _, err = parseField(fields[3], 1, 12, false); err != nil {
		return nil, fmt.Errorf("月字段：%w", err)
	}
	if sch.dow, sch.dowRestricted, err = parseField(fields[4], 0, 7, true); err != nil {
		return nil, fmt.Errorf("周字段：%w", err)
	}
	return sch, nil
}

func parseField(field string, min, max int, normalizeDow bool) (uint64, bool, error) {
	var bits uint64
	restricted := field != "*" && field != "*/1"
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, false, errors.New("存在空的分段")
		}
		step := 1
		base := part
		if i := strings.Index(part, "/"); i >= 0 {
			base = part[:i]
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 || n > max {
				return 0, false, fmt.Errorf("步长 %q 不合法", part[i+1:])
			}
			step = n
		}
		var lo, hi int
		switch {
		case base == "*":
			lo, hi = min, max
		case strings.Contains(base, "-"):
			pair := strings.SplitN(base, "-", 2)
			a, err1 := strconv.Atoi(pair[0])
			b, err2 := strconv.Atoi(pair[1])
			if err1 != nil || err2 != nil || a < min || b > max || a > b {
				return 0, false, fmt.Errorf("范围 %q 不合法", base)
			}
			lo, hi = a, b
		default:
			v, err := strconv.Atoi(base)
			if err != nil || v < min || v > max {
				return 0, false, fmt.Errorf("取值 %q 不合法（%d-%d）", base, min, max)
			}
			lo = v
			if strings.Contains(part, "/") {
				hi = max
			} else {
				hi = v
			}
		}
		for v := lo; v <= hi; v += step {
			if normalizeDow && v == 7 {
				bits |= 1 << 0
				continue
			}
			bits |= 1 << uint(v)
		}
	}
	if bits == 0 {
		return 0, false, errors.New("字段没有匹配任何取值")
	}
	return bits, restricted, nil
}

// Match reports whether t (to minute precision, in its own location) falls on
// the schedule.
func (s *Schedule) Match(t time.Time) bool {
	if s.minute&(1<<uint(t.Minute())) == 0 {
		return false
	}
	if s.hour&(1<<uint(t.Hour())) == 0 {
		return false
	}
	if s.month&(1<<uint(int(t.Month()))) == 0 {
		return false
	}
	domMatch := s.dom&(1<<uint(t.Day())) != 0
	dowMatch := s.dow&(1<<uint(int(t.Weekday()))) != 0
	switch {
	case s.domRestricted && s.dowRestricted:
		return domMatch || dowMatch
	case s.domRestricted:
		return domMatch
	case s.dowRestricted:
		return dowMatch
	default:
		return true
	}
}

// Next returns the first scheduled minute strictly after `after`. The search
// stops five years ahead; ok is false when nothing matches.
func (s *Schedule) Next(after time.Time) (time.Time, bool) {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)
	for !t.After(limit) {
		if s.month&(1<<uint(int(t.Month()))) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.dayMatch(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if s.hour&(1<<uint(t.Hour())) == 0 {
			t = t.Truncate(time.Hour).Add(time.Hour)
			continue
		}
		if s.minute&(1<<uint(t.Minute())) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t, true
	}
	return time.Time{}, false
}

func (s *Schedule) dayMatch(t time.Time) bool {
	domMatch := s.dom&(1<<uint(t.Day())) != 0
	dowMatch := s.dow&(1<<uint(int(t.Weekday()))) != 0
	switch {
	case s.domRestricted && s.dowRestricted:
		return domMatch || dowMatch
	case s.domRestricted:
		return domMatch
	case s.dowRestricted:
		return dowMatch
	default:
		return true
	}
}
