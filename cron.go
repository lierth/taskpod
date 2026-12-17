package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type cronSpec struct {
	minute        uint64 // bits 0..59
	hour          uint32 // bits 0..23
	dom           uint32 // bits 1..31
	month         uint16 // bits 1..12
	dow           uint8  // bits 0..6 (0=Sunday)
	domRestricted bool
	dowRestricted bool
}

var cronMonthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var cronDowNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// parseCron parses a standard 5-field cron expression or common @macro.
func parseCron(expr string) (*cronSpec, error) {
	raw := strings.TrimSpace(expr)
	if raw == "" {
		return nil, errors.New("Cron 表达式不能为空")
	}
	switch strings.ToLower(raw) {
	case "@yearly", "@annually":
		raw = "0 0 1 1 *"
	case "@monthly":
		raw = "0 0 1 * *"
	case "@weekly":
		raw = "0 0 * * 0"
	case "@daily", "@midnight":
		raw = "0 0 * * *"
	case "@hourly":
		raw = "0 * * * *"
	}

	fields := strings.Fields(raw)
	if len(fields) != 5 {
		return nil, errors.New("Cron 表达式需要 5 段（分 时 日 月 周），例如 0 9 * * *")
	}

	minMask, err := parseCronField(fields[0], 0, 59, nil, false)
	if err != nil {
		return nil, fmt.Errorf("分钟字段无效: %w", err)
	}
	hourMask, err := parseCronField(fields[1], 0, 23, nil, false)
	if err != nil {
		return nil, fmt.Errorf("小时字段无效: %w", err)
	}
	domMask, err := parseCronField(fields[2], 1, 31, nil, false)
	if err != nil {
		return nil, fmt.Errorf("日期字段无效: %w", err)
	}
	monthMask, err := parseCronField(fields[3], 1, 12, cronMonthNames, false)
	if err != nil {
		return nil, fmt.Errorf("月份字段无效: %w", err)
	}
	dowMask, err := parseCronField(fields[4], 0, 7, cronDowNames, true)
	if err != nil {
		return nil, fmt.Errorf("星期字段无效: %w", err)
	}

	return &cronSpec{
		minute:        minMask,
		hour:          uint32(hourMask),
		dom:           uint32(domMask),
		month:         uint16(monthMask),
		dow:           uint8(dowMask),
		domRestricted: fields[2] != "*",
		dowRestricted: fields[4] != "*",
	}, nil
}

func parseCronField(field string, minVal, maxVal int, names map[string]int, mapSevenToZero bool) (uint64, error) {
	var mask uint64
	parts := strings.Split(field, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, errors.New("包含空项")
		}

		step := 1
		rangePart := part
		if strings.Contains(part, "/") {
			seg := strings.Split(part, "/")
			if len(seg) != 2 {
				return 0, fmt.Errorf("无效步长 %q", part)
			}
			rangePart = seg[0]
			s, err := strconv.Atoi(seg[1])
			if err != nil || s <= 0 {
				return 0, fmt.Errorf("步长必须为正整数: %q", part)
			}
			step = s
		}

		var start, end int
		if rangePart == "*" {
			start = minVal
			end = maxVal
			if mapSevenToZero && end == 7 {
				end = 6
			}
		} else if strings.Contains(rangePart, "-") {
			bounds := strings.Split(rangePart, "-")
			if len(bounds) != 2 {
				return 0, fmt.Errorf("无效范围 %q", rangePart)
			}
			var err error
			start, err = parseCronValue(bounds[0], minVal, maxVal, names)
			if err != nil {
				return 0, err
			}
			end, err = parseCronValue(bounds[1], minVal, maxVal, names)
			if err != nil {
				return 0, err
			}
			if start > end {
				return 0, fmt.Errorf("范围起点大于终点: %q", rangePart)
			}
		} else {
			var err error
			start, err = parseCronValue(rangePart, minVal, maxVal, names)
			if err != nil {
				return 0, err
			}
			if strings.Contains(part, "/") {
				end = maxVal
				if mapSevenToZero && end == 7 {
					end = 6
				}
			} else {
				end = start
			}
		}

		for v := start; v <= end; v += step {
			bit := v
			if mapSevenToZero && bit == 7 {
				bit = 0
			}
			mask |= 1 << uint(bit)
		}
	}
	if mask == 0 {
		return 0, errors.New("未匹配任何值")
	}
	return mask, nil
}

func parseCronValue(token string, minVal, maxVal int, names map[string]int) (int, error) {
	lower := strings.ToLower(strings.TrimSpace(token))
	if names != nil {
		if v, ok := names[lower]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(lower)
	if err != nil {
		return 0, fmt.Errorf("无法解析数值 %q", token)
	}
	if v < minVal || v > maxVal {
		return 0, fmt.Errorf("数值 %d 超出范围 [%d, %d]", v, minVal, maxVal)
	}
	return v, nil
}

func (c *cronSpec) matchesDay(t time.Time) bool {
	domMatch := (c.dom & (1 << uint(t.Day()))) != 0
	dowMatch := (c.dow & (1 << uint(t.Weekday()))) != 0
	if c.domRestricted && c.dowRestricted {
		return domMatch || dowMatch
	}
	if c.domRestricted {
		return domMatch
	}
	if c.dowRestricted {
		return dowMatch
	}
	return true
}

// next returns the earliest fire time strictly after after.
func (c *cronSpec) next(after time.Time) (time.Time, bool) {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limitYear := t.Year() + 5

	for t.Year() <= limitYear {
		if (c.month & (1 << uint(t.Month()))) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.matchesDay(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if (c.hour & (1 << uint(t.Hour()))) == 0 {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if (c.minute & (1 << uint(t.Minute()))) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t, true
	}
	return time.Time{}, false
}

func nextCronTime(expr string, after time.Time) (time.Time, error) {
	spec, err := parseCron(expr)
	if err != nil {
		return time.Time{}, err
	}
	next, ok := spec.next(after)
	if !ok {
		return time.Time{}, errors.New("未来 5 年内没有符合该 Cron 的触发时间")
	}
	return next, nil
}

func previewCronTimes(expr string, from time.Time, count int) ([]string, error) {
	if count <= 0 {
		count = 3
	}
	if count > 10 {
		count = 10
	}
	spec, err := parseCron(expr)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, count)
	cursor := from
	for i := 0; i < count; i++ {
		next, ok := spec.next(cursor)
		if !ok {
			break
		}
		out = append(out, next.Format("2006-01-02 15:04"))
		cursor = next
	}
	if len(out) == 0 {
		return nil, errors.New("未找到未来触发时间")
	}
	return out, nil
}
