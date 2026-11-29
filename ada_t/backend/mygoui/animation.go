package mygoui

// 声明式动画:属性补间(animate)、关键帧(keyframes)、时间线(timeline)、
// 以及位移/缩放/旋转/模糊这类独立变换。真正的插值与帧调度在 mygo 里,
// 这里只负责把 widget 属性解析成 AnimateTo/Keyframes/Timeline 调用。

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/widget"
)

// applyTransform 应用静态/动画的位移、缩放、旋转与模糊。
// 位置/尺寸类动画是 "motion",模糊/透明度是 "non-motion"。
func applyTransform(el ui.Element, props map[string]any) ui.Element {
	anim, animate := animFor(props, false)
	tween := func(key string, target float32, nonMotion bool) float32 {
		if !animate {
			return target
		}
		a := anim
		a.NonMotion = nonMotion
		return el.AnimateTo(key, target, a)
	}

	x, hasX := propFloat(props, "x")
	y, hasY := propFloat(props, "y")
	if hasX || hasY {
		el = el.Translate(tween("x", float32(x), false), tween("y", float32(y), false))
	}
	if s, ok := propFloat(props, "scale"); ok {
		v := tween("scale", float32(s), false)
		el = el.Scale(v, v)
	} else {
		sx, hasSX := propFloat(props, "scale-x")
		sy, hasSY := propFloat(props, "scale-y")
		if hasSX || hasSY {
			if !hasSX {
				sx = 1
			}
			if !hasSY {
				sy = 1
			}
			el = el.Scale(tween("scale-x", float32(sx), false), tween("scale-y", float32(sy), false))
		}
	}
	if v, ok := propFloat(props, "rotate"); ok {
		el = el.Rotate(tween("rotate", float32(v), false))
	}
	if v, ok := propFloat(props, "blur"); ok {
		el = el.Blur(tween("blur", float32(v), true))
	}
	return el
}

// applyKeyframes 播放单条关键帧序列,并把结果写入 keyframes-property 指定的属性。
// 关键帧时间可用百分比(配合 keyframes-duration)或毫秒绝对值。
func applyKeyframes(el ui.Element, props map[string]any) ui.Element {
	src, _ := props["keyframes"].(string)
	if strings.TrimSpace(src) == "" {
		return el
	}
	prop := strings.ToLower(strings.TrimSpace(stringOf(props["keyframes-property"])))
	if prop == "" {
		prop = "opacity"
	}
	durMs, _ := propFloat(props, "keyframes-duration")
	if durMs <= 0 {
		durMs = 1000
	}
	frames, ok := parseKeyframes(src, durMs)
	if !ok {
		return el
	}
	applyKeyframesEase(frames, stringOf(props["keyframes-ease"]))
	opts := ui.KeyframeOptions{
		Run:       uint64(numberOf(props["keyframes-run"])),
		Repeat:    repeatOf(props, "keyframes-repeat"),
		Alternate: propBool(props, "keyframes-alternate"),
		NonMotion: nonMotionProp(prop),
	}
	if d, ok := propFloat(props, "keyframes-delay"); ok && d > 0 {
		opts.Delay = time.Duration(d) * time.Millisecond
	}
	v := el.Keyframes("keyframes", frames, opts)
	return applyScalar(el, prop, v)
}

// applyTimeline 播放多轨时间线:每条轨道是 "property:from>to@start-end"(ms)。
// 例子:opacity:0>1@0-200;y:20>0@0-300
func applyTimeline(el ui.Element, props map[string]any) ui.Element {
	src, _ := props["timeline"].(string)
	if strings.TrimSpace(src) == "" {
		return el
	}
	tracks, ok := parseTimeline(src)
	if !ok {
		return el
	}
	opts := ui.TimelineOptions{
		Run:       uint64(numberOf(props["timeline-run"])),
		Repeat:    repeatOf(props, "timeline-repeat"),
		Alternate: propBool(props, "timeline-alternate"),
		NonMotion: true,
	}
	for _, tr := range tracks {
		if !nonMotionProp(tr.prop) {
			opts.NonMotion = false
			break
		}
	}
	if d, ok := propFloat(props, "timeline-delay"); ok && d > 0 {
		opts.Delay = time.Duration(d) * time.Millisecond
	}
	ease := ui.EaseOut
	if s, ok := props["timeline-ease"].(string); ok {
		ease = easingOf(s)
	}
	tl := el.Timeline("timeline", opts)

	values := map[string]float32{}
	for _, tr := range tracks {
		v := tl.Tween(ui.Tween{
			From: tr.from, To: tr.to,
			Duration: time.Duration(tr.end-tr.start) * time.Millisecond,
			Ease:     ease,
		}, ui.AtTime(time.Duration(tr.start)*time.Millisecond))
		values[tr.prop] = v
	}

	if v, ok := values["x"]; ok {
		y := values["y"]
		el = el.Translate(v, y)
	} else if v, ok := values["y"]; ok {
		el = el.Translate(0, v)
	}
	if v, ok := values["scale"]; ok {
		el = el.Scale(v, v)
	} else if v, ok := values["scale-x"]; ok {
		sy := values["scale-y"]
		if _, ok := values["scale-y"]; !ok {
			sy = 1
		}
		el = el.Scale(v, sy)
	} else if v, ok := values["scale-y"]; ok {
		el = el.Scale(1, v)
	}
	if v, ok := values["rotate"]; ok {
		el = el.Rotate(v)
	}
	if v, ok := values["blur"]; ok {
		el = el.Blur(v)
	}
	if v, ok := values["opacity"]; ok {
		el = el.Opacity(v)
	}
	if v, ok := values["width"]; ok {
		el = el.Width(v)
	}
	if v, ok := values["height"]; ok {
		el = el.Height(v)
	}
	return el
}

func applyScalar(el ui.Element, prop string, v float32) ui.Element {
	switch prop {
	case "opacity":
		return el.Opacity(v)
	case "blur":
		return el.Blur(v)
	case "scale":
		return el.Scale(v, v)
	case "scale-x":
		return el.Scale(v, 1)
	case "scale-y":
		return el.Scale(1, v)
	case "rotate":
		return el.Rotate(v)
	case "x":
		return el.Translate(v, 0)
	case "y":
		return el.Translate(0, v)
	case "width":
		return el.Width(v)
	case "height":
		return el.Height(v)
	}
	return el
}

type timelineTrack struct {
	prop       string
	from, to   float32
	start, end int64 // ms
}

func parseTimeline(src string) ([]timelineTrack, bool) {
	var out []timelineTrack
	for _, part := range strings.Split(src, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prop, rest, ok := strings.Cut(part, ":")
		if !ok {
			return nil, false
		}
		rest = strings.TrimSpace(rest)
		vals, at, ok := strings.Cut(rest, "@")
		if !ok {
			return nil, false
		}
		from, to, ok := strings.Cut(vals, ">")
		if !ok {
			return nil, false
		}
		start, end, ok := strings.Cut(at, "-")
		if !ok {
			return nil, false
		}
		f, err1 := strconv.ParseFloat(strings.TrimSpace(from), 64)
		rv, err2 := strconv.ParseFloat(strings.TrimSpace(to), 64)
		s, err3 := strconv.ParseFloat(strings.TrimSpace(start), 64)
		e, err4 := strconv.ParseFloat(strings.TrimSpace(end), 64)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || e <= s {
			return nil, false
		}
		p := strings.ToLower(strings.TrimSpace(prop))
		switch p {
		case "opacity", "blur", "scale", "scale-x", "scale-y", "rotate", "x", "y", "width", "height":
		default:
			return nil, false
		}
		out = append(out, timelineTrack{prop: p, from: float32(f), to: float32(rv), start: int64(s), end: int64(e)})
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func parseKeyframes(src string, durMs float64) ([]ui.Keyframe, bool) {
	var out []ui.Keyframe
	for _, part := range strings.Split(src, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		atStr, valStr, ok := strings.Cut(part, ":")
		if !ok {
			return nil, false
		}
		atStr = strings.TrimSpace(atStr)
		var ms float64
		if strings.HasSuffix(atStr, "%") {
			pct, err := strconv.ParseFloat(strings.TrimSuffix(atStr, "%"), 64)
			if err != nil {
				return nil, false
			}
			ms = durMs * pct / 100
		} else {
			v, err := strconv.ParseFloat(atStr, 64)
			if err != nil {
				return nil, false
			}
			ms = v
		}
		val, err := strconv.ParseFloat(strings.TrimSpace(valStr), 64)
		if err != nil {
			return nil, false
		}
		out = append(out, ui.Keyframe{At: time.Duration(ms) * time.Millisecond, Value: float32(val)})
	}
	if len(out) == 0 || out[0].At != 0 {
		return nil, false
	}
	for i := 1; i < len(out); i++ {
		if out[i].At <= out[i-1].At {
			return nil, false
		}
	}
	return out, true
}

// applyKeyframesEase 把全局缓动写入每一段的终点帧。
func applyKeyframesEase(frames []ui.Keyframe, ease string) {
	if ease == "" || len(frames) < 2 {
		return
	}
	e := easingOf(ease)
	for i := 1; i < len(frames); i++ {
		frames[i].Ease = e
	}
}

func repeatOf(props map[string]any, key string) int {
	v, ok := props[key]
	if !ok {
		return 0
	}
	if s, ok := v.(string); ok {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "forever" || s == "infinite" || s == "inf" {
			return ui.RepeatForever
		}
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
		return 0
	}
	if n, ok := props[key].(float64); ok {
		return int(n)
	}
	return 0
}

func numberOf(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case string:
		f, _ := strconv.ParseFloat(t, 64)
		return f
	}
	return 0
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

func nonMotionProp(prop string) bool {
	return prop == "opacity" || prop == "blur"
}

// withStagger 给列表子项注入进入/退出延迟:父容器 stagger 毫秒,子项按顺序递增。
// 只有声明了 transition 的子项参与,其它子项原样返回。
func withStagger(n *widget.Node, index, total int, staggerMs float64, reverse bool) *widget.Node {
	if n == nil || staggerMs <= 0 {
		return n
	}
	if _, ok := n.Props["transition"]; !ok {
		return n
	}
	idx := index
	if reverse {
		idx = total - 1 - index
	}
	cp := *n
	cp.Props = make(map[string]any, len(n.Props)+2)
	for k, v := range n.Props {
		cp.Props[k] = v
	}
	delay := float64(idx) * staggerMs
	if _, ok := cp.Props["transition-delay"]; !ok {
		cp.Props["transition-delay"] = delay
	}
	if _, ok := cp.Props["exit-delay"]; !ok {
		cp.Props["exit-delay"] = delay
	}
	return &cp
}
