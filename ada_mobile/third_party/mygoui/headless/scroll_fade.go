package headless

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// ScrollFade configures the fading edges of a scrolling viewport.
type ScrollFade struct {
	// Size is the maximum depth in DIPs. Nonpositive values disable fading.
	Size float32
	// Background reactively supplies the opaque color behind the viewport for
	// a gradient overlay. A nil callback or translucent color fades the content
	// itself to reveal the background underneath.
	Background func() s.Color
}

// FadeScrollEdges adds a fade to a List, GridView or other scrolling element.
// Pass its existing TrackScroll state, or nil to install private tracking.
// Zero orientation defaults to vertical. The fade owns DrawOver and Effect
// but leaves scrollbar placement and hit testing to the caller.
func FadeScrollEdges(el ui.Element, state *ui.ScrollState, orientation ui.Orientation, fade ScrollFade) {
	if fade.Size <= 0 {
		return
	}
	if state == nil {
		state = ui.NewScrollState()
		el.TrackScroll(state)
	}
	window := ui.Current()
	size := el.Size()
	type paint struct {
		color  s.Color
		depths [4]float32
	}
	var depths [4]float32
	var values *shader.Values
	ui.Watch(func() paint {
		d := scrollFadeDepths(ScrollDistances(state), size.Get(), orientation, fade.Size)
		if orientation&ui.Horizontal != 0 && window.Direction() == ui.RightToLeft {
			d[2], d[3] = d[3], d[2]
		}
		color := s.Transparent
		if fade.Background != nil {
			bg := fade.Background()
			if bg.Themed() {
				bg = window.Theme().Resolve(bg)
			}
			if bg.A == 255 {
				color = bg
			}
		}
		return paint{color, d}
	}, func(next, prev paint) {
		depths = next.depths
		if next.color != prev.color {
			if next.color.A == 255 {
				stops := fadeStops(next.color)
				el.DrawOver(func(p *ui.Painter, r ui.Rect) { drawScrollFade(p, r, depths, stops) })
			} else if prev.color.A == 255 {
				el.DrawOver(nil)
			}
		}
		if next.color.A < 255 && depths != [4]float32{} {
			if values == nil {
				values = fadeShader.NewValues()
				el.Effect(fadeShader.Effect(shader.Options{Values: values}))
			}
			values.Vec4(fadeUniform, depths[0], depths[1], depths[2], depths[3])
		} else if values != nil {
			el.Effect(nil)
			values = nil
		}
		el.Repaint()
	})
}

func scrollFadeDepths(dist ScrollEdges, size ui.Size, orientation ui.Orientation, fadeDepth float32) [4]float32 {
	depth := func(distance, span float32) float32 {
		d := min(fadeDepth, span/2, float32(math.Round(float64(distance)*2))/2)
		if d <= 0.5 {
			return 0
		}
		return d
	}
	var d [4]float32
	if orientation == 0 || orientation&ui.Vertical != 0 {
		d[0], d[1] = depth(dist.YStart, size.Height), depth(dist.YEnd, size.Height)
	}
	if orientation&ui.Horizontal != 0 {
		d[2], d[3] = depth(dist.XStart, size.Width), depth(dist.XEnd, size.Width)
	}
	return d
}

func fadeStops(color s.Color) []ui.GradientStop {
	stops := make([]ui.GradientStop, 9)
	for i := range stops {
		t := float32(i) / 8
		stops[i] = ui.GradientStop{At: t, Color: color.Alpha(1 - t*t*(3-2*t))}
	}
	return stops
}

func drawScrollFade(p *ui.Painter, r ui.Rect, depths [4]float32, stops []ui.GradientStop) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	// Size publishes after paint. DrawOver already sees the resized box.
	depths[0], depths[1] = min(depths[0], r.H/2), min(depths[1], r.H/2)
	depths[2], depths[3] = min(depths[2], r.W/2), min(depths[3], r.W/2)
	bands := [4]ui.Rect{
		{X: r.X, Y: r.Y, W: r.W, H: depths[0]},
		{X: r.X, Y: r.Y + r.H - depths[1], W: r.W, H: depths[1]},
		{X: r.X, Y: r.Y, W: depths[2], H: r.H},
		{X: r.X + r.W - depths[3], Y: r.Y, W: depths[3], H: r.H},
	}
	for i, angle := range [...]float32{180, 0, 90, 270} {
		if depths[i] > 0 {
			p.FillGradient(bands[i], ui.LinearGradient{Angle: angle, Stops: stops}, 0)
		}
	}
}

var fadeShader = shader.MustCompile(`package main
var Depth vec4
func ramp(distance float, depth float) float {
	if depth <= 0.0 { return 1.0 }
	return smoothstep(0.0, depth, distance)
}
func ColorEffect(pos vec2, color vec4) vec4 {
	size := rectSize()
	d := min(Depth, size.yyxx * 0.5)
	a := ramp(pos.y, d.x) * ramp(size.y-pos.y, d.y) *
		ramp(pos.x, d.z) * ramp(size.x-pos.x, d.w)
	return color * a
}`)

var fadeUniform = fadeShader.Uniform("Depth")
