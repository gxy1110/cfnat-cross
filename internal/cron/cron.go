// Package cron 实现 5 段 cron 表达式解析与下次触发时间计算。
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Expr 是解析后的 cron 表达式。
type Expr struct {
	minute [60]bool
	hour   [24]bool
	dom    [32]bool
	month  [13]bool
	dow    [7]bool

	domStar bool
	dowStar bool
	raw     string
}

var monthNames = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
	"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

var dowNames = map[string]int{
	"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6,
}

// Parse 解析标准 5 段 cron（分 时 日 月 周）。
func Parse(s string) (*Expr, error) {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron 需要 5 段（分 时 日 月 周），当前为 %d 段", len(fields))
	}
	e := &Expr{raw: s, domStar: fields[2] == "*" || fields[2] == "?", dowStar: fields[4] == "*" || fields[4] == "?"}
	parsers := []struct {
		field string
		min   int
		max   int
		set   func(int)
		names map[string]int
	}{
		{fields[0], 0, 59, func(v int) { e.minute[v] = true }, nil},
		{fields[1], 0, 23, func(v int) { e.hour[v] = true }, nil},
		{fields[2], 1, 31, func(v int) { e.dom[v] = true }, nil},
		{fields[3], 1, 12, func(v int) { e.month[v] = true }, monthNames},
		{fields[4], 0, 7, func(v int) { e.dow[v%7] = true }, dowNames},
	}
	for _, p := range parsers {
		if err := parseField(p.field, p.min, p.max, p.names, p.set); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func parseField(field string, min, max int, names map[string]int, set func(int)) error {
	field = strings.TrimSpace(field)
	if field == "" {
		return fmt.Errorf("cron 字段为空")
	}
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		step := 1
		if i := strings.Index(part, "/"); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return fmt.Errorf("cron 步长无效: %q", part)
			}
			step = n
			part = part[:i]
		}
		lo, hi := min, max
		if part != "*" && part != "?" {
			if i := strings.Index(part, "-"); i >= 0 {
				var err error
				lo, err = parseValue(part[:i], names)
				if err != nil {
					return err
				}
				hi, err = parseValue(part[i+1:], names)
				if err != nil {
					return err
				}
			} else {
				v, err := parseValue(part, names)
				if err != nil {
					return err
				}
				lo, hi = v, v
			}
		}
		if lo < min || hi > max || lo > hi {
			return fmt.Errorf("cron 范围越界: %q（允许 %d-%d）", part, min, max)
		}
		for v := lo; v <= hi; v += step {
			set(v)
		}
	}
	return nil
}

func parseValue(s string, names map[string]int) (int, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if names != nil {
		if v, ok := names[s]; ok {
			return v, nil
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("cron 字段无效: %q", s)
	}
	return n, nil
}

// String 返回原始表达式。
func (e *Expr) String() string { return e.raw }

// Next 返回 after 之后的下一次触发时间（本地时区）。
func (e *Expr) Next(after time.Time) time.Time {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)
	for t.Before(limit) {
		if e.month[t.Month()] && e.matchDay(t) &&
			e.hour[t.Hour()] && e.minute[t.Minute()] {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

func (e *Expr) matchDay(t time.Time) bool {
	domOK := e.dom[t.Day()]
	dowOK := e.dow[int(t.Weekday())]
	if e.domStar && e.dowStar {
		return true
	}
	if e.domStar {
		return dowOK
	}
	if e.dowStar {
		return domOK
	}
	// 标准 cron：日和周都限定时取或。
	return domOK || dowOK
}

// ParseInterval 解析 "6h"、"30m"、"1d"、"90s" 形式的间隔。
func ParseInterval(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, fmt.Errorf("间隔为空")
	}
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("间隔无效: %q", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return 0, fmt.Errorf("间隔无效: %q（示例 30m、6h、1d）", s)
}
