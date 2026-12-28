package tsx

import (
	"math"
	"time"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type styleAttr = style.Attr

// wireOnDraw attaches a JSX `onDraw={(p, rect) => ...}` callback directly to
// el.Draw, exposing MyGo's native GPU ui.Painter to TSX with a single reused
// painter JS object per session.
func (s *session) wireOnDraw(el ui.Element, props *engine.Object) {
	if props == nil {
		return
	}
	fn := s.getCallbackProp(props, s.keys.onDraw)
	if fn == nil {
		return
	}
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		pObj := s.ensurePainterObject()
		prev := s.activePainter
		s.activePainter = p
		defer func() { s.activePainter = prev }()

		rectObj := s.r.NewObjectCap(4)
		rectObj.DefineOwnDataFast(s.r, s.keys.x, engine.NumberValue(float64(r.X)), attrDefault)
		rectObj.DefineOwnDataFast(s.r, s.keys.y, engine.NumberValue(float64(r.Y)), attrDefault)
		rectObj.DefineOwnDataFast(s.r, s.keys.width, engine.NumberValue(float64(r.W)), attrDefault)
		rectObj.DefineOwnDataFast(s.r, s.keys.height, engine.NumberValue(float64(r.H)), attrDefault)

		if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{
			engine.ObjectValue(pObj),
			engine.ObjectValue(rectObj),
		}); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	})
}

func (s *session) ensurePainterObject() *engine.Object {
	if s.painterObj != nil {
		return s.painterObj
	}
	r := s.r
	o := r.NewObjectCap(24)

	def := func(name string, length int, fn engine.NativeFunc) {
		o.DefineOwnDataFast(r, r.KeyFromGoString(name), engine.ObjectValue(
			r.NewNativeFunction(r.InternGoString(name), length, fn),
		), attrDefault)
	}

	// fill(x, y, w, h, color, radius?)
	def("fill", 5, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		w, _ := valueToFloat32(engine.Arg(args, 2))
		h, _ := valueToFloat32(engine.Arg(args, 3))
		c := parseColor(r, engine.Arg(args, 4))
		rad, _ := valueToFloat32(engine.Arg(args, 5))
		p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, c, rad)
		return engine.Undefined(), nil
	})

	// border(x, y, w, h, color, width, radius?)
	def("border", 6, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		w, _ := valueToFloat32(engine.Arg(args, 2))
		h, _ := valueToFloat32(engine.Arg(args, 3))
		c := parseColor(r, engine.Arg(args, 4))
		bw, _ := valueToFloat32(engine.Arg(args, 5))
		rad, _ := valueToFloat32(engine.Arg(args, 6))
		p.Border(ui.Rect{X: x, Y: y, W: w, H: h}, c, bw, rad)
		return engine.Undefined(), nil
	})

	// strokeDashed(x, y, w, h, color, radius, width)
	def("strokeDashed", 7, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		w, _ := valueToFloat32(engine.Arg(args, 2))
		h, _ := valueToFloat32(engine.Arg(args, 3))
		c := parseColor(r, engine.Arg(args, 4))
		rad, _ := valueToFloat32(engine.Arg(args, 5))
		bw, _ := valueToFloat32(engine.Arg(args, 6))
		p.StrokeDashed(ui.Rect{X: x, Y: y, W: w, H: h}, c, rad, bw)
		return engine.Undefined(), nil
	})

	// shadow(x, y, w, h, radius, ox, oy, blur, spread, color)
	def("shadow", 10, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		w, _ := valueToFloat32(engine.Arg(args, 2))
		h, _ := valueToFloat32(engine.Arg(args, 3))
		rad, _ := valueToFloat32(engine.Arg(args, 4))
		ox, _ := valueToFloat32(engine.Arg(args, 5))
		oy, _ := valueToFloat32(engine.Arg(args, 6))
		blur, _ := valueToFloat32(engine.Arg(args, 7))
		spread, _ := valueToFloat32(engine.Arg(args, 8))
		c := parseColor(r, engine.Arg(args, 9))
		p.Shadow(ui.Rect{X: x, Y: y, W: w, H: h}, rad, ox, oy, blur, spread, c)
		return engine.Undefined(), nil
	})

	// insetShadow(x, y, w, h, radius, ox, oy, blur, spread, color)
	def("insetShadow", 10, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		w, _ := valueToFloat32(engine.Arg(args, 2))
		h, _ := valueToFloat32(engine.Arg(args, 3))
		rad, _ := valueToFloat32(engine.Arg(args, 4))
		ox, _ := valueToFloat32(engine.Arg(args, 5))
		oy, _ := valueToFloat32(engine.Arg(args, 6))
		blur, _ := valueToFloat32(engine.Arg(args, 7))
		spread, _ := valueToFloat32(engine.Arg(args, 8))
		c := parseColor(r, engine.Arg(args, 9))
		p.InsetShadow(ui.Rect{X: x, Y: y, W: w, H: h}, rad, ox, oy, blur, spread, c)
		return engine.Undefined(), nil
	})

	// fillCircle(cx, cy, radius, color)
	def("fillCircle", 4, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		cx, _ := valueToFloat32(engine.Arg(args, 0))
		cy, _ := valueToFloat32(engine.Arg(args, 1))
		rad, _ := valueToFloat32(engine.Arg(args, 2))
		c := parseColor(r, engine.Arg(args, 3))
		p.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}, c, rad)
		return engine.Undefined(), nil
	})

	// strokeCircle(cx, cy, radius, width, color)
	def("strokeCircle", 5, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		cx, _ := valueToFloat32(engine.Arg(args, 0))
		cy, _ := valueToFloat32(engine.Arg(args, 1))
		rad, _ := valueToFloat32(engine.Arg(args, 2))
		bw, _ := valueToFloat32(engine.Arg(args, 3))
		c := parseColor(r, engine.Arg(args, 4))
		p.Border(ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}, c, bw, rad)
		return engine.Undefined(), nil
	})

	// line(x0, y0, x1, y1, width, color)
	def("line", 6, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		x0, _ := valueToFloat32(engine.Arg(args, 0))
		y0, _ := valueToFloat32(engine.Arg(args, 1))
		x1, _ := valueToFloat32(engine.Arg(args, 2))
		y1, _ := valueToFloat32(engine.Arg(args, 3))
		bw, _ := valueToFloat32(engine.Arg(args, 4))
		c := parseColor(r, engine.Arg(args, 5))
		p.Line(x0, y0, x1, y1, bw, c)
		return engine.Undefined(), nil
	})

	// polyline(points: [number, number][], width, color)
	def("polyline", 3, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		ptsVal := engine.Arg(args, 0)
		if !engine.IsArray(ptsVal) {
			return engine.Undefined(), nil
		}
		elems := jsArrayValues(r, ptsVal.AsObject())
		pts := make([][2]float32, 0, len(elems))
		for _, el := range elems {
			if !engine.IsArray(el) {
				continue
			}
			pair := jsArrayValues(r, el.AsObject())
			if len(pair) < 2 {
				continue
			}
			px, _ := valueToFloat32(pair[0])
			py, _ := valueToFloat32(pair[1])
			pts = append(pts, [2]float32{px, py})
		}
		bw, _ := valueToFloat32(engine.Arg(args, 1))
		c := parseColor(r, engine.Arg(args, 2))
		p.StrokePolyline(pts, bw, c)
		return engine.Undefined(), nil
	})

	// fillPath(path, color)
	def("fillPath", 2, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		if path := extractPath(engine.Arg(args, 0)); path != nil {
			p.FillPath(path, parseColor(r, engine.Arg(args, 1)))
		}
		return engine.Undefined(), nil
	})

	// strokePath(path, width, color)
	def("strokePath", 3, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		if path := extractPath(engine.Arg(args, 0)); path != nil {
			bw, _ := valueToFloat32(engine.Arg(args, 1))
			p.StrokePath(path, bw, parseColor(r, engine.Arg(args, 2)))
		}
		return engine.Undefined(), nil
	})

	// text(str, x, y, opts?: { color?, fontSize?, fontWeight?, font?, maxWidth? })
	def("text", 3, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		if p == nil {
			return engine.Undefined(), nil
		}
		str := valueToString(r, engine.Arg(args, 0))
		x, _ := valueToFloat32(engine.Arg(args, 1))
		y, _ := valueToFloat32(engine.Arg(args, 2))
		c := style.Palette.Text
		var maxW float32 = math.MaxFloat32
		var attrs []style.Attr
		if optVal := engine.Arg(args, 3); optVal.IsObject() {
			opt := optVal.AsObject()
			if v, ok := opt.GetOwnProperty(r.KeyFromGoString("color")); ok && !v.Value.IsUndefined() {
				c = parseColor(r, v.Value)
			}
			if v, ok := opt.GetOwnProperty(r.KeyFromGoString("fontSize")); ok && !v.Value.IsUndefined() {
				if fs, ok := valueToFloat32(v.Value); ok && fs > 0 {
					attrs = append(attrs, style.FontSize(fs))
				}
			}
			if v, ok := opt.GetOwnProperty(r.KeyFromGoString("fontWeight")); ok && !v.Value.IsUndefined() {
				attrs = append(attrs, style.FontWeight(parseWeight(r, v.Value)))
			}
			if v, ok := opt.GetOwnProperty(r.KeyFromGoString("font")); ok && v.Value.IsString() {
				attrs = append(attrs, style.Font(valueToString(r, v.Value)))
			}
			if v, ok := opt.GetOwnProperty(r.KeyFromGoString("maxWidth")); ok && !v.Value.IsUndefined() {
				if mw, ok := valueToFloat32(v.Value); ok && mw > 0 {
					maxW = mw
				}
			}
		}
		var st style.Attr
		if len(attrs) > 0 {
			st = style.Of(attrs...)
		}
		layout := p.ShapeText(str, st, maxW)
		if layout != nil {
			p.Text(layout, x, y, p.Theme().Resolve(c))
		}
		return engine.Undefined(), nil
	})

	// clip(x, y, w, h, radius, fn)
	def("clip", 6, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		fnVal := engine.Arg(args, 5)
		if p == nil || !engine.IsCallable(fnVal) {
			return engine.Undefined(), nil
		}
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		w, _ := valueToFloat32(engine.Arg(args, 2))
		h, _ := valueToFloat32(engine.Arg(args, 3))
		rad, _ := valueToFloat32(engine.Arg(args, 4))
		fn := fnVal.AsObject()
		p.Clip(ui.Rect{X: x, Y: y, W: w, H: h}, rad, func() {
			if _, err := s.callFn(fn, engine.Undefined(), nil); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
		return engine.Undefined(), nil
	})

	// clipPath(path, fn)
	def("clipPath", 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		p := s.activePainter
		path := extractPath(engine.Arg(args, 0))
		fnVal := engine.Arg(args, 1)
		if p == nil || path == nil || !engine.IsCallable(fnVal) {
			return engine.Undefined(), nil
		}
		fn := fnVal.AsObject()
		p.ClipPath(path, func() {
			if _, err := s.callFn(fn, engine.Undefined(), nil); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
		return engine.Undefined(), nil
	})

	def("animationFrame", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if s.activePainter != nil {
			s.activePainter.AnimationFrame()
		}
		return engine.Undefined(), nil
	})
	def("repaintNext", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if s.activePainter != nil {
			s.activePainter.RepaintNext()
		}
		return engine.Undefined(), nil
	})
	def("repaintAfter", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if s.activePainter != nil {
			ms, _ := valueToFloat64(engine.Arg(args, 0))
			if ms > 0 {
				s.activePainter.RepaintAfter(time.Duration(ms * float64(time.Millisecond)))
			}
		}
		return engine.Undefined(), nil
	})
	def("hovered", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		return engine.Bool(s.activePainter != nil && s.activePainter.Hovered()), nil
	})
	def("pressed", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		return engine.Bool(s.activePainter != nil && s.activePainter.Pressed()), nil
	})
	def("disabled", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		return engine.Bool(s.activePainter != nil && s.activePainter.Disabled()), nil
	})
	def("scale", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if s.activePainter == nil {
			return engine.NumberValue(1), nil
		}
		return engine.NumberValue(float64(s.activePainter.Scale())), nil
	})
	def("now", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if s.activePainter == nil {
			return engine.NumberValue(0), nil
		}
		return engine.NumberValue(float64(s.activePainter.Now().UnixNano()) / 1e9), nil
	})

	s.painterObj = o
	return o
}

func extractPath(v engine.Value) *ui.Path {
	if !v.IsObject() {
		return nil
	}
	p, _ := v.AsObject().Internal().(*ui.Path)
	return p
}

// jsCreatePath implements `createPath()` in "mygo/ui", returning a chainable
// native *ui.Path handle for vector drawing with Painter.fillPath / strokePath / clipPath.
func (s *session) jsCreatePath(r *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
	path := &ui.Path{}
	o := r.NewObjectCap(16)
	o.SetInternal(path)
	self := engine.ObjectValue(o)

	def := func(name string, length int, fn engine.NativeFunc) {
		o.DefineOwnDataFast(r, r.KeyFromGoString(name), engine.ObjectValue(
			r.NewNativeFunction(r.InternGoString(name), length, fn),
		), attrDefault)
	}

	def("reset", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		path.Reset()
		return self, nil
	})
	def("moveTo", 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		path.MoveTo(x, y)
		return self, nil
	})
	def("lineTo", 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		path.LineTo(x, y)
		return self, nil
	})
	def("quadTo", 4, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		cx, _ := valueToFloat32(engine.Arg(args, 0))
		cy, _ := valueToFloat32(engine.Arg(args, 1))
		x, _ := valueToFloat32(engine.Arg(args, 2))
		y, _ := valueToFloat32(engine.Arg(args, 3))
		path.QuadTo(cx, cy, x, y)
		return self, nil
	})
	def("cubeTo", 6, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		c1x, _ := valueToFloat32(engine.Arg(args, 0))
		c1y, _ := valueToFloat32(engine.Arg(args, 1))
		c2x, _ := valueToFloat32(engine.Arg(args, 2))
		c2y, _ := valueToFloat32(engine.Arg(args, 3))
		x, _ := valueToFloat32(engine.Arg(args, 4))
		y, _ := valueToFloat32(engine.Arg(args, 5))
		path.CubeTo(c1x, c1y, c2x, c2y, x, y)
		return self, nil
	})
	def("circle", 3, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		cx, _ := valueToFloat32(engine.Arg(args, 0))
		cy, _ := valueToFloat32(engine.Arg(args, 1))
		rad, _ := valueToFloat32(engine.Arg(args, 2))
		path.Circle(cx, cy, rad)
		return self, nil
	})
	def("close", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		path.Close()
		return self, nil
	})
	def("cap", 1, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		switch valueToString(r, engine.Arg(args, 0)) {
		case "butt":
			path.Cap(ui.ButtCap)
		case "square":
			path.Cap(ui.SquareCap)
		default:
			path.Cap(ui.RoundCap)
		}
		return self, nil
	})
	def("join", 1, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		switch valueToString(r, engine.Arg(args, 0)) {
		case "miter":
			path.Join(ui.MiterJoin)
		case "bevel":
			path.Join(ui.BevelJoin)
		default:
			path.Join(ui.RoundJoin)
		}
		return self, nil
	})
	def("miterLimit", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		m, _ := valueToFloat32(engine.Arg(args, 0))
		path.MiterLimit(m)
		return self, nil
	})
	def("dash", 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		off, _ := valueToFloat32(engine.Arg(args, 0))
		var lengths []float32
		if len(args) > 1 && engine.IsArray(args[1]) {
			for _, el := range jsArrayValues(r, args[1].AsObject()) {
				f, _ := valueToFloat32(el)
				lengths = append(lengths, f)
			}
		} else {
			for _, a := range args[1:] {
				f, _ := valueToFloat32(a)
				lengths = append(lengths, f)
			}
		}
		path.Dash(off, lengths...)
		return self, nil
	})
	def("fillRule", 1, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if valueToString(r, engine.Arg(args, 0)) == "evenodd" {
			path.FillRule(ui.EvenOdd)
		} else {
			path.FillRule(ui.NonZero)
		}
		return self, nil
	})
	def("trim", 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		from, _ := valueToFloat32(engine.Arg(args, 0))
		to, _ := valueToFloat32(engine.Arg(args, 1))
		path.Trim(from, to)
		return self, nil
	})
	def("contains", 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		x, _ := valueToFloat32(engine.Arg(args, 0))
		y, _ := valueToFloat32(engine.Arg(args, 1))
		return engine.Bool(path.Contains(x, y)), nil
	})
	def("bounds", 0, func(r *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		b := path.Bounds()
		bo := r.NewObjectCap(4)
		bo.DefineOwnDataFast(r, s.keys.x, engine.NumberValue(float64(b.X)), attrDefault)
		bo.DefineOwnDataFast(r, s.keys.y, engine.NumberValue(float64(b.Y)), attrDefault)
		bo.DefineOwnDataFast(r, s.keys.width, engine.NumberValue(float64(b.W)), attrDefault)
		bo.DefineOwnDataFast(r, s.keys.height, engine.NumberValue(float64(b.H)), attrDefault)
		return engine.ObjectValue(bo), nil
	})

	return self, nil
}
