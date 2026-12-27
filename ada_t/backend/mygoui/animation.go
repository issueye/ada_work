package mygoui

// 声明式动画,retained 版:
//   - animate(毫秒):属性变化(颜色/透明度/尺寸/位姿/阴影/圆角)平滑过渡,
//     落到 mygo 的 ui.Animate 过渡层,不再逐属性 AnimateTo;
//   - transition(毫秒)+ enter/exit:同上,另带出现/离开位姿(s.Enter/s.Exit);
//   - keyframes/timeline:ui.Keyframes / ui.NewTimeline 产出动画值,
//     样式层读它逐帧跟随;规格变化时元素重建重播(见 render.go 的 DynamicOn)。
//
// 真正的插值与帧调度在 mygo 里,这里只解析 widget 属性。

import (
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/widget"
)

// transitionAttr 把 animate/transition 属性折成 ui.Animate 过渡层
// (+ Enter/Exit 位姿)。transition 优先于 animate(两者同给时取 transition
// 的时长,enter/exit 只认 transition)。
func transitionAttr(props map[string]any) (s.Attr, bool) {
	ms, isTransition := propFloat(props, "transition")
	prefix := "transition"
	if !isTransition || ms <= 0 {
		ms, _ = propFloat(props, "animate")
		prefix = "animate"
		isTransition = false
	}
	if ms <= 0 {
		return s.Attr{}, false
	}
	anim := ui.Animation{
		Duration: time.Duration(ms) * time.Millisecond,
		Ease:     ui.EaseOut,
	}
	if v, ok := props[prefix+"-ease"].(string); ok {
		anim.Ease = easingOf(v)
	}
	if d, ok := propFloat(props, prefix+"-delay"); ok && d > 0 {
		anim.Delay = time.Duration(d) * time.Millisecond
	}
	// Size 只动画显式 width/height:内容驱动的高度变化(卡片内展开
	// 编辑区)若也插值,子节点按最终高度排布、容器盒子却滞后,
	// 兄弟节点会与展开内容重叠且命中错位(MCP 请求头编辑区被下方
	// 新增表单盖住)。无显式尺寸时布局即时到位,颜色/位姿仍过渡。
	_, hasWidth := props["width"]
	_, hasHeight := props["height"]
	tr := &ui.Transition{
		Animation: anim,
		Colors:    true,
		Opacity:   true,
		Radius:    true,
		Shadow:    true,
		Pose:      true,
		Size:      hasWidth || hasHeight,
	}
	attrs := []s.Attr{ui.Animate(tr)}
	if isTransition {
		if d, ok := propFloat(props, "exit-delay"); ok && d > 0 {
			tr.ExitDelay = time.Duration(d) * time.Millisecond
		}
		if propBool(props, "enter") || props["enter"] == "true" {
			attrs = append(attrs, s.Enter(motionAttrs(props, "enter")...))
		}
		if propBool(props, "exit") || props["exit"] == "true" {
			attrs = append(attrs, s.Exit(motionAttrs(props, "exit")...))
		}
	}
	return s.Of(attrs...), true
}

// motionAttrs 从 enter-*/exit-* 构造出现/离开位姿;默认淡出并上移 4 DIP。
func motionAttrs(props map[string]any, prefix string) []s.Attr {
	opacity, y := float32(0), float32(-4)
	if v, ok := propFloat(props, prefix+"-y"); ok {
		y = float32(v)
	}
	if v, ok := propFloat(props, prefix+"-opacity"); ok {
		opacity = float32(v)
	}
	attrs := []s.Attr{s.Opacity(opacity), s.Y(y)}
	if v, ok := propFloat(props, prefix+"-scale"); ok {
		attrs = append(attrs, s.Scale(float32(v)))
	}
	return attrs
}

// transformAttrs 是静态位移/缩放/旋转/模糊(animate 时由过渡层平滑)。
func transformAttrs(props map[string]any) []s.Attr {
	var attrs []s.Attr
	if v, ok := propFloat(props, "x"); ok {
		attrs = append(attrs, s.X(float32(v)))
	}
	if v, ok := propFloat(props, "y"); ok {
		attrs = append(attrs, s.Y(float32(v)))
	}
	if v, ok := propFloat(props, "scale"); ok {
		attrs = append(attrs, s.Scale(float32(v)))
	} else {
		if v, ok := propFloat(props, "scale-x"); ok {
			attrs = append(attrs, s.ScaleX(float32(v)))
		}
		if v, ok := propFloat(props, "scale-y"); ok {
			attrs = append(attrs, s.ScaleY(float32(v)))
		}
	}
	if v, ok := propFloat(props, "rotate"); ok {
		attrs = append(attrs, s.Rotate(float32(v)))
	}
	if v, ok := propFloat(props, "blur"); ok {
		attrs = append(attrs, s.Blur(float32(v)))
	}
	return attrs
}

// animSpecKey 是 keyframes/timeline 规格的身份:规格或 run 变了,
// 元素重建、动画重播。无动画规格时返回空串。
func animSpecKey(props map[string]any) string {
	kf, _ := props["keyframes"].(string)
	tl, _ := props["timeline"].(string)
	if strings.TrimSpace(kf) == "" && strings.TrimSpace(tl) == "" {
		return ""
	}
	return kf + "\x00" + sprintAny(props["keyframes-run"]) + "\x00" +
		tl + "\x00" + sprintAny(props["timeline-run"])
}

// animValues 在元素创建时(组件作用域内)按 props 建 keyframes/timeline
// 动画值,返回「读当前值拼样式」的函数;无有效规格返回 nil。
// 返回的函数在 s.Dynamic 里调用,读动画值即订阅逐帧更新。
func animValues(props map[string]any) func() s.Attr {
	var parts []func() s.Attr
	if a := keyframesValue(props); a != nil {
		parts = append(parts, a)
	}
	if a := timelineValues(props); a != nil {
		parts = append(parts, a)
	}
	if len(parts) == 0 {
		return nil
	}
	return func() s.Attr {
		attrs := make([]s.Attr, 0, len(parts))
		for _, p := range parts {
			attrs = append(attrs, p())
		}
		return s.Of(attrs...)
	}
}

// keyframesValue 播放单条关键帧序列,结果写入 keyframes-property
// 指定的属性。关键帧时间可用百分比(配合 keyframes-duration)或毫秒。
func keyframesValue(props map[string]any) func() s.Attr {
	src, _ := props["keyframes"].(string)
	if strings.TrimSpace(src) == "" {
		return nil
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
	if !ok || len(frames) < 2 {
		return nil
	}
	applyKeyframesEase(frames, stringOf(props["keyframes-ease"]))
	opts := ui.KeyframeOptions{
		Repeat:    repeatOf(props, "keyframes-repeat"),
		Alternate: propBool(props, "keyframes-alternate"),
		NonMotion: nonMotionProp(prop),
	}
	if d, ok := propFloat(props, "keyframes-delay"); ok && d > 0 {
		opts.Delay = time.Duration(d) * time.Millisecond
	}
	v := ui.Keyframes(frames, opts)
	return func() s.Attr { return scalarAttr(prop, v.Get()) }
}

// timelineValues 播放多轨时间线:每条轨道是 "property:from>to@start-end"(ms)。
// 例子:opacity:0>1@0-200;y:20>0@0-300
func timelineValues(props map[string]any) func() s.Attr {
	src, _ := props["timeline"].(string)
	if strings.TrimSpace(src) == "" {
		return nil
	}
	tracks, ok := parseTimeline(src)
	if !ok {
		return nil
	}
	opts := ui.TimelineOptions{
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
	if v, ok := props["timeline-ease"].(string); ok {
		ease = easingOf(v)
	}
	tl := ui.NewTimeline(opts)
	values := map[string]*ui.Memo[float32]{}
	for _, tr := range tracks {
		values[tr.prop] = tl.Tween(ui.Tween{
			From: tr.from, To: tr.to,
			Duration: time.Duration(tr.end-tr.start) * time.Millisecond,
			Ease:     ease,
		}, ui.AtTime(time.Duration(tr.start)*time.Millisecond))
	}
	return func() s.Attr {
		var attrs []s.Attr
		for prop, memo := range values {
			attrs = append(attrs, scalarAttr(prop, memo.Get()))
		}
		return s.Of(attrs...)
	}
}

func scalarAttr(prop string, v float32) s.Attr {
	switch prop {
	case "opacity":
		return s.Opacity(v)
	case "blur":
		return s.Blur(v)
	case "scale":
		return s.Scale(v)
	case "scale-x":
		return s.ScaleX(v)
	case "scale-y":
		return s.ScaleY(v)
	case "rotate":
		return s.Rotate(v)
	case "x":
		return s.X(v)
	case "y":
		return s.Y(v)
	case "width":
		return s.Width(v)
	case "height":
		return s.Height(v)
	}
	return s.Attr{}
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
		sv, err3 := strconv.ParseFloat(strings.TrimSpace(start), 64)
		e, err4 := strconv.ParseFloat(strings.TrimSpace(end), 64)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || e <= sv {
			return nil, false
		}
		p := strings.ToLower(strings.TrimSpace(prop))
		switch p {
		case "opacity", "blur", "scale", "scale-x", "scale-y", "rotate", "x", "y", "width", "height":
		default:
			return nil, false
		}
		out = append(out, timelineTrack{prop: p, from: float32(f), to: float32(rv), start: int64(sv), end: int64(e)})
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
	if str, ok := v.(string); ok {
		str = strings.ToLower(strings.TrimSpace(str))
		if str == "forever" || str == "infinite" || str == "inf" {
			return ui.RepeatForever
		}
		if n, err := strconv.Atoi(str); err == nil {
			return n
		}
		return 0
	}
	if n, ok := v.(float64); ok {
		return int(n)
	}
	return 0
}

func stringOf(v any) string {
	str, _ := v.(string)
	return str
}

func nonMotionProp(prop string) bool {
	return prop == "opacity" || prop == "blur"
}

func easingOf(v string) ui.Easing {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "linear":
		return ui.Linear
	case "in":
		return ui.EaseIn
	case "in-out", "inout":
		return ui.EaseInOut
	case "out", "":
		return ui.EaseOut
	}
	return ui.EaseOut
}

// withStagger 给列表子项注入进入/退出延迟:父容器 stagger 毫秒,子项按顺序递增。
// 只有声明了 transition 的子项参与,其它子项原样返回。对账时在比较前
// 应用,延迟变化会作为 props 变化传到子项样式层。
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
