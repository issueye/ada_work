package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron 是解析后的 5 段 cron(分 时 日 月 周)。语义与 ada_go 的 platform/sched 一致:
// 只支持 *、*/step、a、a-b、a-b/step、逗号列表与月份/星期的英文缩写;
// 日与周都受限时「任一满足」。
// ada_chat 不能依赖 ada_go 模块,这里是平台的独立副本;改语义时同步
// platform/sched/cron.go 与两边同源的 cron_contract_test.go。
//
// 桌面宿主用它算「下一次该跑了吗」;时区取传入 time.Location(任务按本机时区执行)。
type Cron struct {
	minutes map[int]bool
	hours   map[int]bool
	doms    map[int]bool
	months  map[int]bool
	dows    map[int]bool
	domStar bool
	dowStar bool
}

var cronMonthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var cronDowNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// ParseCron 解析 5 段表达式;非法输入返回错误,不做「尽量理解」。
func ParseCron(spec string) (*Cron, error) {
	fields := strings.Fields(spec)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron 需要 5 段(分 时 日 月 周),得到 %d 段: %q", len(fields), spec)
	}
	minutes, _, err := parseCronField(fields[0], 0, 59, nil)
	if err != nil {
		return nil, err
	}
	hours, _, err := parseCronField(fields[1], 0, 23, nil)
	if err != nil {
		return nil, err
	}
	doms, domStar, err := parseCronField(fields[2], 1, 31, nil)
	if err != nil {
		return nil, err
	}
	months, _, err := parseCronField(fields[3], 1, 12, cronMonthNames)
	if err != nil {
		return nil, err
	}
	dows, dowStar, err := parseCronField(fields[4], 0, 7, cronDowNames)
	if err != nil {
		return nil, err
	}
	if dows[7] {
		dows[0] = true
		delete(dows, 7)
	}
	return &Cron{
		minutes: minutes, hours: hours, doms: doms, months: months, dows: dows,
		domStar: domStar, dowStar: dowStar,
	}, nil
}

func parseCronField(field string, min, max int, names map[string]int) (map[int]bool, bool, error) {
	set := make(map[int]bool)
	star := false
	for _, raw := range strings.Split(field, ",") {
		part := strings.TrimSpace(raw)
		if part == "" {
			return nil, false, fmt.Errorf("cron 段里有空项: %q", field)
		}
		base := part
		step := 1
		if i := strings.Index(part, "/"); i >= 0 {
			base = part[:i]
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return nil, false, fmt.Errorf("cron 步长非法: %q", part)
			}
			step = n
		}
		switch {
		case base == "*":
			star = true
			for v := min; v <= max; v += step {
				set[v] = true
			}
		case strings.Contains(base, "-"):
			parts := strings.SplitN(base, "-", 2)
			lo, err := parseCronValue(parts[0], names)
			if err != nil {
				return nil, false, err
			}
			hi, err := parseCronValue(parts[1], names)
			if err != nil {
				return nil, false, err
			}
			if lo < min || hi > max || lo > hi {
				return nil, false, fmt.Errorf("cron 范围越界: %q(%d..%d,允许 %d..%d)", base, lo, hi, min, max)
			}
			for v := lo; v <= hi; v += step {
				set[v] = true
			}
		default:
			v, err := parseCronValue(base, names)
			if err != nil {
				return nil, false, err
			}
			if v < min || v > max {
				return nil, false, fmt.Errorf("cron 取值越界: %q(%d,允许 %d..%d)", base, v, min, max)
			}
			if step > 1 {
				for x := v; x <= max; x += step {
					set[x] = true
				}
			} else {
				set[v] = true
			}
		}
	}
	return set, star, nil
}

func parseCronValue(s string, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToLower(s)]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("cron 值不是数字: %q", s)
	}
	return v, nil
}

// Next 返回 after 之后(不含 after 所在那一分钟)的第一个触发时间;
// 5 年内无解返回 false(例如 2 月 30 日这种永远不存在的日期)。
func (c *Cron) Next(after time.Time) (time.Time, bool) {
	loc := after.Location()
	floor := after.Truncate(time.Minute).Add(time.Minute)
	cur := time.Date(floor.Year(), floor.Month(), floor.Day(), 0, 0, 0, 0, loc)
	for i := 0; i < 366*5; i++ {
		y, mo, d := cur.Date()
		if !c.months[int(mo)] {
			cur = time.Date(y, mo+1, 1, 0, 0, 0, 0, loc)
			floor = cur
			continue
		}
		if !c.dayMatches(d, int(cur.Weekday())) {
			cur = cur.AddDate(0, 0, 1)
			floor = cur
			continue
		}
		h0, m0 := 0, 0
		if sameCronDay(cur, floor) {
			h0, m0 = floor.Hour(), floor.Minute()
		}
		for h := h0; h < 24; h++ {
			if !c.hours[h] {
				continue
			}
			startMinute := 0
			if h == h0 {
				startMinute = m0
			}
			for m := startMinute; m < 60; m++ {
				if !c.minutes[m] {
					continue
				}
				cand := time.Date(cur.Year(), cur.Month(), cur.Day(), h, m, 0, 0, loc)
				if !cand.Before(floor) {
					return cand, true
				}
			}
		}
		cur = cur.AddDate(0, 0, 1)
		floor = cur
	}
	return time.Time{}, false
}

func (c *Cron) dayMatches(dom, dow int) bool {
	domOK := c.domStar || c.doms[dom]
	dowOK := c.dowStar || c.dows[dow]
	switch {
	case c.domStar && c.dowStar:
		return true
	case c.domStar:
		return dowOK
	case c.dowStar:
		return domOK
	default:
		return domOK || dowOK
	}
}

func sameCronDay(a, b time.Time) bool {
	y1, m1, d1 := a.Date()
	y2, m2, d2 := b.Date()
	return y1 == y2 && m1 == m2 && d1 == d2
}

// NextCron 是宿主用的便捷入口:解析 cron 并返回下一次触发;cron 非法或无解时返回零值。
func NextCron(spec string, after time.Time) (time.Time, bool, error) {
	c, err := ParseCron(spec)
	if err != nil {
		return time.Time{}, false, err
	}
	next, ok := c.Next(after)
	return next, ok, nil
}
