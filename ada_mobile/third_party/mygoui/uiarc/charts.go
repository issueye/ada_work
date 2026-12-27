package uiarc

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

// ChartPalette returns mygoui's 8-color Oklab-calibrated data visualization palette.
func ChartPalette(t Tokens) [8]s.Color {
	return [8]s.Color{
		t.Tones.Sky,
		t.Tones.Teal,
		t.Tones.Violet,
		t.Tones.Amber,
		t.Tones.Rose,
		t.Tones.Green,
		t.Tones.Orchid,
		t.TextSecondary,
	}
}

func chartSeriesColor(custom s.Color, index int, t Tokens) s.Color {
	if custom.IsSet() {
		return custom
	}
	pal := ChartPalette(t)
	return pal[index%len(pal)]
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func finiteOr(v, fallback float64) float64 {
	if isFinite(v) {
		return v
	}
	return fallback
}

type chartScale struct {
	linear chart.Linear
	unit   float64
}

func (s chartScale) At(v float64) float32 {
	if s.unit != 1 {
		v /= s.unit
	}
	return s.linear.At(v)
}

func (s chartScale) ticks() []chart.Tick {
	ticks := s.linear.Ticks(4)
	if s.unit != 1 {
		for i := range ticks {
			ticks[i].Value *= s.unit
			ticks[i].Label = formatCompactNumber(ticks[i].Value)
		}
	}
	return ticks
}

func axisScale(lo, hi float64) chartScale {
	if hi <= lo {
		hi = lo + 1
	}
	unit := 1.0
	// Keep the span finite in Linear.At and preserve decimal tick spacing.
	if !isFinite(hi - lo) {
		unit = 1e308
		lo, hi = lo/unit, hi/unit
	}
	sc := chart.NewLinear(lo, hi).Nice(4)
	if !isFinite(sc.Lo*unit) || !isFinite(sc.Hi*unit) || !isFinite(sc.Hi-sc.Lo) || sc.Hi <= sc.Lo {
		sc = chart.NewLinear(lo, hi)
	}
	sc.Format = formatCompactNumber
	return chartScale{linear: sc, unit: unit}
}

func formatChartNumber(v float64, unit string) string {
	if !isFinite(v) {
		return "0"
	}
	absV := math.Abs(v)
	decimals := 0
	if absV > 0 && absV < 10 && math.Abs(v-math.Round(v)) > 1e-6 {
		decimals = 1
	}
	out := formatGroupedFloat(v, decimals, true)
	if unit != "" {
		return out + " " + unit
	}
	return out
}

func formatCompactNumber(v float64) string {
	if !isFinite(v) {
		return "0"
	}
	if v == 0 {
		v = 0
	}
	absV := math.Abs(v)
	switch {
	case absV >= 1e15:
		return strconv.FormatFloat(v, 'g', 6, 64)
	case absV >= 1_000_000:
		return strings.TrimSuffix(strconv.FormatFloat(v/1_000_000, 'f', 1, 64), ".0") + "M"
	case absV >= 1_000:
		return strings.TrimSuffix(strconv.FormatFloat(v/1_000, 'f', 1, 64), ".0") + "K"
	case absV > 0 && absV < 10 && math.Abs(v-math.Round(v)) > 1e-6:
		return strconv.FormatFloat(v, 'f', 1, 64)
	default:
		r := math.Round(v)
		if r == 0 {
			r = 0
		}
		return strconv.FormatFloat(r, 'f', 0, 64)
	}
}

type chartLegendItem struct {
	Key    string
	Label  string
	Color  func(Tokens) s.Color
	Dashed bool
	Suffix string
}

func chartShell(
	title, subtitle, label string,
	trailing func(),
	attrs []s.Attr,
	tokens func() Tokens,
	body func(),
) ui.Element {
	root := Surface(func() {
		if title != "" || subtitle != "" || trailing != nil {
			ui.Row().BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Start), s.Justify(s.SpaceBetween),
				s.Width(s.Fill), s.Gap(12), s.Wrap(true),
			).Children(func() {
				ui.Column().BaseStyle(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					if title != "" {
						ui.Text(title).BaseStyle(s.FontSize(TypeScale.Base), s.FontWeight(TypeScale.HeadingWeight)).
							Style(s.TextColor(func() s.Color { return tokens().Foreground }))
					}
					if subtitle != "" {
						ui.Text(subtitle).BaseStyle(s.FontSize(TypeScale.XS)).
							Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
					}
				})
				if trailing != nil {
					trailing()
				}
			})
		}
		if body != nil {
			body()
		}
	}, append([]s.Attr{s.Width(s.Fill), s.Padding(18, 20), s.Gap(14), s.Radius(Radii.Panel)}, attrs...)...)
	if label != "" {
		root.Role(ui.RoleGroup).Label(label)
	}
	return root
}

type chartTooltipSeries struct {
	Key   string
	Label string
	Color func(Tokens) s.Color
}

func chartSeriesTooltipOverride(
	hoverIdx *ui.Signal[int],
	hidden *ui.Signal[map[string]bool],
	allSeries []chartTooltipSeries,
	pointLabel func(int) string,
	pointValue func(int, string) string,
	tokens func() Tokens,
) Override {
	return Override{
		Style: []s.Attr{
			s.Direction(s.Vertical), s.Align(s.Start),
			s.Padding(8, 12), s.Gap(4), s.Radius(Radii.Control),
			s.MaxWidth(280),
			s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(
					s.Background(t.SurfaceRaised),
					s.BorderColor(t.Border),
					s.TextColor(t.Foreground),
					t.Shadows.FloatingAttr(),
				)
			}),
		},
		Content: Slot{
			Render: func() ui.Element {
				return ui.Column().BaseStyle(s.Gap(4), s.MinWidth(110)).
					Children(func() {
						ui.Show(func() bool { return hoverIdx.Get() < 0 }, func() {
							ui.Text("← / → to inspect").BaseStyle(s.FontSize(TypeScale.XS), s.SingleLine(true)).
								Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
						}, func() {
							ui.Text(func() string {
								return pointLabel(hoverIdx.Get())
							}).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.SingleLine(true)).
								Style(s.TextColor(func() s.Color { return tokens().Foreground }))
							for _, sr := range allSeries {
								series := sr
								ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Width(s.Fill), s.Gap(10)).
									Hidden(func() bool { return hidden.Get()[series.Key] }).
									Children(func() {
										ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
											ui.Box().BaseStyle(s.Size(7), s.Radius(Radii.Pill), s.NoShrink(true)).
												Style(s.Background(func() s.Color { return series.Color(tokens()) })).
												AccessHidden(true)
											ui.Text(series.Label).BaseStyle(s.FontSize(TypeScale.XS), s.SingleLine(true)).
												Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
										})
										ui.Text(func() string {
											return pointValue(hoverIdx.Get(), series.Key)
										}).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.FontFeatures("tnum"), s.NoShrink(true)).
											Style(s.TextColor(func() s.Color { return tokens().Foreground }))
									})
							}
						})
					})
			},
		},
	}
}

func chartLegendRow(items []chartLegendItem, hidden *ui.Signal[map[string]bool], onToggle func(key string), tokens func() Tokens) {
	ui.Row().Role(ui.RoleGroup).Label("Chart legend").
		BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Wrap(true), s.Gap(8), s.Width(s.Fill)).
		Children(func() {
			for _, it := range items {
				item := it
				isHidden := func() bool {
					return hidden.Get()[item.Key]
				}
				headless.Button("Toggle "+item.Label).Role(ui.RoleButton).
					Checked(func() bool { return !isHidden() }).
					BaseStyle(
						s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6),
						s.Height(26), s.Padding(0, 10), s.Radius(Radii.Pill), s.BorderWidth(1),
						s.Cursor(s.CursorPointer), inputMotion,
					).
					Style(s.Dynamic(func() s.Attr {
						t := tokens()
						if isHidden() {
							return s.Of(s.Background(s.Transparent), s.BorderColor(t.BorderSubtle), s.TextColor(t.TextMuted), s.Opacity(.55))
						}
						return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.Border), s.TextColor(t.Foreground),
							s.Hover(s.BorderColor(t.BorderStrong)))
					})).
					OnClick(func() {
						if onToggle != nil {
							onToggle(item.Key)
						}
					}).
					Children(func() {
						swW := float32(8)
						swH := float32(8)
						swR := float32(4)
						if item.Dashed {
							swW, swH, swR = 12, 2.5, 1
						}
						ui.Box().BaseStyle(s.Width(swW), s.Height(swH), s.Radius(swR), s.NoShrink(true)).
							Style(s.Background(func() s.Color { return item.Color(tokens()) })).AccessHidden(true)
						ui.Text(item.Label).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true))
						if item.Suffix != "" {
							ui.Text(item.Suffix).BaseStyle(s.FontSize(11), s.FontFeatures("tnum"), s.NoWrap(true)).
								Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
						}
					})
			}
		})
}

func chartToggleHiddenKey(hidden *ui.Signal[map[string]bool], key string, total int) {
	cur := hidden.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		if v {
			next[k] = true
		}
	}
	if next[key] {
		delete(next, key)
	} else if len(next) < total-1 {
		next[key] = true
	}
	hidden.Set(next)
}

func chartAxisLabel(side chart.Side, tick chart.Tick, tokens func() Tokens) {
	ui.Text(tick.Label).BaseStyle(
		s.FontSize(11), s.FontFeatures("tnum"), s.NoWrap(true),
	).Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
}

func chartDrawHorizontalGrid(p *ui.Painter, r ui.Rect, ticks []chart.Tick, t Tokens) {
	for _, tk := range ticks {
		y := chart.Y(r, tk.At)
		c := t.BorderSubtle
		if tk.Value == 0 {
			c = t.Border
		}
		p.Line(r.X, y, r.X+r.W, y, 1, c)
	}
}

func thinBottomTicks(ticks []chart.Tick, maxCount int) []chart.Tick {
	if len(ticks) <= maxCount || maxCount < 2 {
		return ticks
	}
	stride := (len(ticks) - 1 + maxCount - 2) / (maxCount - 1)
	if stride < 1 {
		stride = 1
	}
	out := make([]chart.Tick, 0, maxCount)
	for i := 0; i < len(ticks); i += stride {
		out = append(out, ticks[i])
	}
	last := ticks[len(ticks)-1]
	if out[len(out)-1].Label != last.Label {
		out[len(out)-1] = last
	}
	return out
}

func chartEmptyFrame(height float32, message string, tokens func() Tokens) ui.Element {
	if message == "" {
		message = "No data available"
	}
	return ui.Box().BaseStyle(
		s.Width(s.Fill), s.Height(height), s.Align(s.Center), s.Justify(s.Center),
		s.Radius(Radii.Control), s.BorderWidth(1),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.Background(t.SurfaceMuted.Alpha(.45)), s.BorderColor(t.BorderSubtle))
	})).Children(func() {
		ui.Text(message).BaseStyle(s.FontSize(TypeScale.SM)).
			Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
	})
}

func samplePositions(n int) []float32 {
	xs := make([]float32, n)
	if n == 1 {
		xs[0] = .5
		return xs
	}
	for i := range xs {
		xs[i] = float32(i) / float32(n-1)
	}
	return xs
}

// Keep the original samples for selection. Only the painted line skips
// missing values and joins their finite neighbors.
type chartTrace struct {
	xs, ys         []float32
	curve          chart.Curve
	filled, dashed bool
	rect           ui.Rect
	pixels         int
	line, area     *ui.Path
}

func newChartTrace(xs []float32, values []float64, scale chartScale, inset float32) chartTrace {
	trace := chartTrace{xs: make([]float32, 0, len(xs)), ys: make([]float32, 0, len(xs))}
	for i, v := range values {
		if !isFinite(v) {
			continue
		}
		y := inset + scale.At(v)*(1-2*inset)
		if isFinite(float64(y)) {
			trace.xs = append(trace.xs, xs[i])
			trace.ys = append(trace.ys, y)
		}
	}
	return trace
}

func (tr *chartTrace) draw(p *ui.Painter, r ui.Rect, width float32, col s.Color) {
	pixels := int(math.Ceil(float64(r.W * p.Scale())))
	if tr.rect != r || tr.pixels != pixels {
		tr.rect, tr.pixels = r, pixels
		xs, ys := tr.xs, tr.ys
		// Step transitions and dash lengths depend on the exact vertices.
		if len(xs) > 2*pixels && !tr.dashed && (tr.curve == chart.CurveLinear || tr.curve == chart.CurveMonotone) {
			xs, ys = chart.MinMax(nil, nil, xs, ys, pixels)
		}
		if tr.filled {
			tr.area = chart.Area(r, xs, nil, ys, tr.curve)
		}
		tr.line = chart.Line(r, xs, ys, tr.curve).Cap(ui.RoundCap).Join(ui.RoundJoin)
		if tr.dashed {
			tr.line.Dash(0, 5, 4)
		}
	}
	if tr.area != nil {
		p.FillPathGradient(tr.area, ui.LinearGradient{From: col.Alpha(.20), To: col.Alpha(0), Angle: 180})
	}
	p.StrokePath(tr.line, width, col)
}

// LineSeries defines one series in LineChart.
type LineSeries struct {
	Key    string
	Label  string
	Color  s.Color
	Dashed bool
	Area   *bool
}

// LinePoint defines one x-axis sample in LineChart.
type LinePoint struct {
	Label     string
	AxisLabel string
	Values    map[string]float64
}

// LineChartOptions configures LineChart.
type LineChartOptions struct {
	Title       string
	Subtitle    string
	Label       string
	Unit        string
	Height      float32
	Curve       chart.Curve
	HideLegend  bool
	FormatValue func(float64) string
	OnHover     func(index int)
	Style       []s.Attr
}

// LineChart renders a multi-series line/area chart using ui/chart Plot,
// Scales, Monotone/Linear curves, Oklab palette, interactive legend toggles,
// crosshair RuleX, and TooltipFollowsPointer.
func LineChart(data []LinePoint, series []LineSeries, options LineChartOptions) ui.Element {
	tokens := CurrentTokens()
	height := options.Height
	if height <= 0 {
		height = 220
	}
	curve := options.Curve
	if curve == 0 && len(data) > 2 {
		curve = chart.CurveMonotone
	}
	fmtVal := options.FormatValue
	if fmtVal == nil {
		fmtVal = func(v float64) string { return formatChartNumber(v, options.Unit) }
	}
	label := options.Label
	if label == "" {
		label = options.Title
		if label == "" {
			label = "Line chart"
		}
	}

	hidden := ui.NewSignalFunc(map[string]bool{}, nil)
	hoverIdx := ui.NewSignal(-1)
	if options.OnHover != nil {
		ui.Watch(hoverIdx.Get, func(idx, _ int) { options.OnHover(idx) })
	}

	n := len(data)
	xs := samplePositions(n)
	type linePlot struct {
		series []LineSeries
		scale  chartScale
		ticks  []chart.Tick
		traces []chartTrace
	}
	plot := ui.NewMemoFunc(func() linePlot {
		h := hidden.Get()
		var model linePlot
		var rows [][]float64
		var lo, hi float64
		for _, sr := range series {
			if h[sr.Key] {
				continue
			}
			model.series = append(model.series, sr)
			row := make([]float64, n)
			for i, pt := range data {
				v := pt.Values[sr.Key]
				row[i] = v
				if isFinite(v) {
					lo, hi = min(lo, v), max(hi, v)
				}
			}
			rows = append(rows, row)
		}
		model.scale = axisScale(lo, hi)
		model.ticks = model.scale.ticks()
		for i, sr := range model.series {
			trace := newChartTrace(xs, rows[i], model.scale, 0)
			trace.curve, trace.dashed = curve, sr.Dashed
			trace.filled = sr.Key == series[0].Key && len(rows) <= 2
			if sr.Area != nil {
				trace.filled = *sr.Area
			}
			model.traces = append(model.traces, trace)
		}
		return model
	}, nil)
	allBottomTicks := make([]chart.Tick, n)
	for i, pt := range data {
		lbl := pt.AxisLabel
		if lbl == "" {
			lbl = pt.Label
		}
		allBottomTicks[i] = chart.Tick{At: xs[i], Value: float64(i), Label: lbl}
	}
	bottomTicks := thinBottomTicks(allBottomTicks, 6)

	fmtDatum := func(v float64) string {
		if !isFinite(v) {
			return "—"
		}
		return fmtVal(v)
	}
	describeAt := func(i int) string {
		if i < 0 || i >= n {
			return ""
		}
		pt := data[i]
		vis := plot.Get().series
		parts := make([]string, 0, len(vis))
		for _, sr := range vis {
			parts = append(parts, fmt.Sprintf("%s %s", sr.Label, fmtDatum(pt.Values[sr.Key])))
		}
		return pt.Label + ": " + strings.Join(parts, " · ")
	}
	hoverSummary := func() string {
		i := hoverIdx.Get()
		if i < 0 || i >= n {
			return ""
		}
		pt := data[i]
		vis := plot.Get().series
		parts := make([]string, 0, len(vis))
		for _, sr := range vis {
			parts = append(parts, fmt.Sprintf("%s %s", sr.Label, fmtDatum(pt.Values[sr.Key])))
		}
		return pt.Label + " · " + strings.Join(parts, " · ")
	}

	seriesColorIdx := make(map[string]int, len(series))
	tooltipSeries := make([]chartTooltipSeries, len(series))
	for i, sr := range series {
		idx := i
		sSpec := sr
		seriesColorIdx[sSpec.Key] = idx
		tooltipSeries[i] = chartTooltipSeries{
			Key:   sSpec.Key,
			Label: sSpec.Label,
			Color: func(t Tokens) s.Color { return chartSeriesColor(sSpec.Color, idx, t) },
		}
	}

	return chartShell(options.Title, options.Subtitle, label, nil, options.Style, tokens, func() {
		if len(data) == 0 || len(series) == 0 {
			chartEmptyFrame(height, "No series data", tokens)
			return
		}

		if !options.HideLegend && len(series) > 1 {
			items := make([]chartLegendItem, len(series))
			for i, sr := range series {
				idx := i
				sSpec := sr
				items[i] = chartLegendItem{
					Key:    sSpec.Key,
					Label:  sSpec.Label,
					Dashed: sSpec.Dashed,
					Color:  func(t Tokens) s.Color { return chartSeriesColor(sSpec.Color, idx, t) },
				}
			}
			chartLegendRow(items, hidden, func(key string) {
				chartToggleHiddenKey(hidden, key, len(series))
			}, tokens)
		}

		// Reserve right padding so centered final X-axis tick stays clear of card edge.
		ui.Box().BaseStyle(s.Width(s.Fill), s.Padding(0, 22, 0, 0)).Children(func() {
			chart.Plot(chart.Axes{
				Gap: 8,
				Ticks: func(side chart.Side) []chart.Tick {
					switch side {
					case chart.Left:
						return plot.Get().ticks
					case chart.Bottom:
						return bottomTicks
					default:
						return nil
					}
				},
				Label: func(side chart.Side, tick chart.Tick) {
					chartAxisLabel(side, tick, tokens)
				},
			}, func(area ui.Element) {
				chart.Select(area, chart.Selection{
					Index:    hoverIdx,
					Xs:       func() []float32 { return xs },
					Label:    label,
					Describe: describeAt,
				})
				TooltipWith(area, func() string {
					if s := hoverSummary(); s != "" {
						return s
					}
					return label
				}, TooltipOptions{
					FollowsPointer: true,
					FollowAxes:     []s.Axis{s.Horizontal},
					Override: chartSeriesTooltipOverride(
						hoverIdx, hidden, tooltipSeries,
						func(i int) string {
							if i < 0 || i >= n {
								return ""
							}
							return data[i].Label
						},
						func(i int, key string) string {
							if i < 0 || i >= n {
								return ""
							}
							return fmtDatum(data[i].Values[key])
						},
						tokens,
					),
				})

				// Exit transitions can still paint after the memo owner is disposed.
				var model linePlot
				area.Draw(func(p *ui.Painter, r ui.Rect) {
					if r.W <= 0 || r.H <= 0 {
						return
					}
					t := TokensOf(p.Theme())
					chartDrawHorizontalGrid(p, r, model.ticks, t)
					for i, sr := range model.series {
						tr := &model.traces[i]
						col := chartSeriesColor(sr.Color, seriesColorIdx[sr.Key], t)
						switch len(tr.xs) {
						case 0:
							continue
						case 1:
							var outer, inner ui.Path
							px, py := chart.X(r, tr.xs[0]), chart.Y(r, tr.ys[0])
							outer.Circle(px, py, 5.5)
							inner.Circle(px, py, 3.5)
							p.FillPath(&outer, t.Surface)
							p.FillPath(&inner, col)
						default:
							tr.draw(p, r, 2.2, col)
						}
					}

					if hi := hoverIdx.Peek(); hi >= 0 && hi < n {
						xPos := chart.X(r, xs[hi])
						p.Line(xPos, r.Y, xPos, r.Y+r.H, 1, t.BorderStrong)
						for _, sr := range model.series {
							v := data[hi].Values[sr.Key]
							if !isFinite(v) {
								continue
							}
							fy := model.scale.At(v)
							if !isFinite(float64(fy)) {
								continue
							}
							idx := seriesColorIdx[sr.Key]
							col := chartSeriesColor(sr.Color, idx, t)
							yPos := chart.Y(r, fy)
							var outer, inner ui.Path
							outer.Circle(xPos, yPos, 5.5)
							inner.Circle(xPos, yPos, 3.5)
							p.FillPath(&outer, t.Surface)
							p.FillPath(&inner, col)
						}
					}
				})

				ui.Effect(func() {
					tokens()
					model = plot.Get()
					hoverIdx.Get()
					area.Repaint()
				})
			}).Style(s.Width(s.Fill), s.Height(height))
		})
	})
}

// BarSeries defines one series in a multi-series or stacked BarChart.
type BarSeries struct {
	Key   string
	Label string
	Color s.Color
}

// BarDatum defines one category slot in BarChart.
type BarDatum struct {
	Label  string
	Value  float64
	Values map[string]float64
}

// BarChartOptions configures BarChart.
type BarChartOptions struct {
	Title       string
	Subtitle    string
	Label       string
	Unit        string
	Height      float32
	Stacked     bool
	ShowAverage bool
	HideLegend  bool
	Series      []BarSeries
	FormatValue func(float64) string
	OnHover     func(index int)
	Style       []s.Attr
}

// BarChart renders grouped or stacked bars using ui/chart Plot, Band,
// Linear, and Stack with top-rounded Painter.FillRadii bars, optional average line,
// and pointer/keyboard selection.
func BarChart(data []BarDatum, options BarChartOptions) ui.Element {
	tokens := CurrentTokens()
	height := options.Height
	if height <= 0 {
		height = 200
	}
	fmtVal := options.FormatValue
	if fmtVal == nil {
		fmtVal = func(v float64) string { return formatChartNumber(v, options.Unit) }
	}
	label := options.Label
	if label == "" {
		label = options.Title
		if label == "" {
			label = "Bar chart"
		}
	}

	series := options.Series
	if len(series) == 0 {
		series = []BarSeries{{Key: "_value", Label: label}}
	}
	valueAt := func(d BarDatum, key string) float64 {
		if d.Values != nil {
			return d.Values[key]
		}
		return d.Value
	}

	hidden := ui.NewSignalFunc(map[string]bool{}, nil)
	hoverIdx := ui.NewSignal(-1)
	if options.OnHover != nil {
		ui.Watch(hoverIdx.Get, func(idx, _ int) { options.OnHover(idx) })
	}

	labels := make([]string, len(data))
	for i, d := range data {
		labels[i] = d.Label
	}
	xBand := chart.NewBand(labels...).Padding(0.32, 0.1)
	xs := make([]float32, len(data))
	for i := range data {
		xs[i] = xBand.At(i)
	}
	xTicks := thinBottomTicks(xBand.Ticks(), 8)

	type barEnd uint8
	const (
		square barEnd = iota
		roundTop
		roundBottom
	)
	type barMark struct {
		end              barEnd
		category, series int
		span             chart.Span
	}
	type barPlot struct {
		series  []BarSeries
		stacked bool
		ticks   []chart.Tick
		marks   []barMark
		average float32
	}
	plot := ui.NewMemoFunc(func() barPlot {
		h := hidden.Get()
		model := barPlot{average: float32(math.NaN())}
		var rows [][]float64
		for _, sr := range series {
			if h[sr.Key] {
				continue
			}
			model.series = append(model.series, sr)
			row := make([]float64, len(data))
			for i, d := range data {
				row[i] = finiteOr(valueAt(d, sr.Key), math.NaN())
			}
			rows = append(rows, row)
		}
		model.stacked = options.Stacked && len(rows) > 1
		var stacked [][]chart.Segment
		if model.stacked {
			stacked = chart.Stack(rows, chart.StackStandard)
		}
		segment := func(j, i int) chart.Segment {
			if model.stacked {
				return stacked[j][i]
			}
			return chart.Segment{Hi: rows[j][i]}
		}
		var lo, hi, sum float64
		var count int
		for j := range rows {
			for i := range data {
				seg := segment(j, i)
				if isFinite(seg.Lo) && isFinite(seg.Hi) {
					lo, hi = min(lo, seg.Lo, seg.Hi), max(hi, seg.Lo, seg.Hi)
					if options.ShowAverage && len(rows) == 1 {
						sum += seg.Hi
						count++
					}
				}
			}
		}
		scale := axisScale(lo, hi)
		model.ticks = scale.ticks()
		if count > 0 {
			mean := sum / float64(count)
			if !isFinite(sum) {
				magnitude := max(-lo, hi)
				mean = 0
				for _, v := range rows[0] {
					if isFinite(v) {
						mean += v / magnitude
					}
				}
				mean = mean / float64(count) * magnitude
			}
			model.average = scale.At(mean)
		}
		model.marks = make([]barMark, 0, len(data)*len(rows))
		for i := range data {
			// StackStandard grows independently on either side of zero.
			top, bottom := -1, -1
			for j := range rows {
				seg := segment(j, i)
				if seg.Lo == seg.Hi || !isFinite(seg.Lo) || !isFinite(seg.Hi) {
					continue
				}
				end, outer := roundTop, &top
				if rows[j][i] < 0 {
					end, outer = roundBottom, &bottom
				}
				if model.stacked && *outer >= 0 {
					model.marks[*outer].end = square
				}
				*outer = len(model.marks)
				sp := chart.Span{Lo: scale.At(seg.Lo), Hi: scale.At(seg.Hi)}
				model.marks = append(model.marks, barMark{category: i, series: j, span: sp, end: end})
			}
		}
		return model
	}, nil)

	fmtBarVal := func(v float64) string {
		if !isFinite(v) {
			return "—"
		}
		return fmtVal(v)
	}
	describeAt := func(i int) string {
		if i < 0 || i >= len(data) {
			return ""
		}
		d := data[i]
		vis := plot.Get().series
		if len(vis) == 1 {
			return fmt.Sprintf("%s: %s", d.Label, fmtBarVal(valueAt(d, vis[0].Key)))
		}
		parts := make([]string, 0, len(vis))
		for _, sr := range vis {
			parts = append(parts, fmt.Sprintf("%s %s", sr.Label, fmtBarVal(valueAt(d, sr.Key))))
		}
		return d.Label + ": " + strings.Join(parts, " · ")
	}
	hoverSummary := func() string {
		i := hoverIdx.Get()
		if i < 0 || i >= len(data) {
			return ""
		}
		d := data[i]
		vis := plot.Get().series
		if len(vis) == 1 {
			return fmt.Sprintf("%s · %s", d.Label, fmtBarVal(valueAt(d, vis[0].Key)))
		}
		parts := make([]string, 0, len(vis))
		for _, sr := range vis {
			parts = append(parts, fmt.Sprintf("%s %s", sr.Label, fmtBarVal(valueAt(d, sr.Key))))
		}
		return d.Label + " · " + strings.Join(parts, " · ")
	}

	seriesColorIdx := make(map[string]int, len(series))
	tooltipSeries := make([]chartTooltipSeries, len(series))
	for i, sr := range series {
		idx := i
		sSpec := sr
		seriesColorIdx[sSpec.Key] = idx
		tooltipSeries[i] = chartTooltipSeries{
			Key:   sSpec.Key,
			Label: sSpec.Label,
			Color: func(t Tokens) s.Color { return chartSeriesColor(sSpec.Color, idx, t) },
		}
	}

	return chartShell(options.Title, options.Subtitle, label, nil, options.Style, tokens, func() {
		if len(data) == 0 {
			chartEmptyFrame(height, "No bar data", tokens)
			return
		}

		if !options.HideLegend && len(series) > 1 {
			items := make([]chartLegendItem, len(series))
			for i, sr := range series {
				idx := i
				sSpec := sr
				items[i] = chartLegendItem{
					Key:   sSpec.Key,
					Label: sSpec.Label,
					Color: func(t Tokens) s.Color { return chartSeriesColor(sSpec.Color, idx, t) },
				}
			}
			chartLegendRow(items, hidden, func(key string) {
				chartToggleHiddenKey(hidden, key, len(series))
			}, tokens)
		}

		chart.Plot(chart.Axes{
			Gap: 8,
			Ticks: func(side chart.Side) []chart.Tick {
				switch side {
				case chart.Left:
					return plot.Get().ticks
				case chart.Bottom:
					return xTicks
				default:
					return nil
				}
			},
			Label: func(side chart.Side, tick chart.Tick) {
				chartAxisLabel(side, tick, tokens)
			},
		}, func(area ui.Element) {
			chart.Select(area, chart.Selection{
				Index:    hoverIdx,
				Xs:       func() []float32 { return xs },
				Label:    label,
				Describe: describeAt,
			})
			TooltipWith(area, func() string {
				if s := hoverSummary(); s != "" {
					return s
				}
				return label
			}, TooltipOptions{
				FollowsPointer: true,
				FollowAxes:     []s.Axis{s.Horizontal},
				Override: chartSeriesTooltipOverride(
					hoverIdx, hidden, tooltipSeries,
					func(i int) string {
						if i < 0 || i >= len(data) {
							return ""
						}
						return data[i].Label
					},
					func(i int, key string) string {
						if i < 0 || i >= len(data) {
							return ""
						}
						return fmtBarVal(valueAt(data[i], key))
					},
					tokens,
				),
			})

			// Exit transitions can still paint after the memo owner is disposed.
			var model barPlot
			area.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || r.H <= 0 {
					return
				}
				t := TokensOf(p.Theme())
				chartDrawHorizontalGrid(p, r, model.ticks, t)
				hi := hoverIdx.Peek()
				k := len(model.series)
				const gap = 3
				for _, mark := range model.marks {
					i, j, sp := mark.category, mark.series, mark.span
					sr := model.series[j]
					band := xBand.Band(i)
					x := chart.X(r, band.Lo)
					bw := max(2, chart.X(r, band.Hi)-x)
					if !model.stacked {
						bw = max(2, (bw-gap*float32(k-1))/float32(k))
						x += float32(j) * (bw + gap)
					}
					alpha := float32(1)
					if hi >= 0 && hi != i {
						alpha = .45
					}
					yTop := chart.Y(r, max(sp.Lo, sp.Hi))
					yBot := chart.Y(r, min(sp.Lo, sp.Hi))
					col := chartSeriesColor(sr.Color, seriesColorIdx[sr.Key], t).Alpha(alpha)
					rad := min(float32(4), bw/2)
					var radii [4]float32
					switch mark.end {
					case roundBottom:
						radii = [4]float32{0, 0, rad, rad}
					case roundTop:
						radii = [4]float32{rad, rad, 0, 0}
					}
					p.FillRadii(ui.Rect{X: x, Y: yTop, W: bw, H: max(1, yBot-yTop)}, radii, col)
				}
				if isFinite(float64(model.average)) {
					avgY := chart.Y(r, model.average)
					var avgPath ui.Path
					avgPath.MoveTo(r.X, avgY).LineTo(r.X+r.W, avgY).Dash(0, 4, 4)
					p.StrokePath(&avgPath, 1.2, t.TextMuted)
				}
			})

			ui.Effect(func() {
				tokens()
				model = plot.Get()
				hoverIdx.Get()
				area.Repaint()
			})
		}).Style(s.Width(s.Fill), s.Height(height))
	})
}

// DonutSlice defines one segment in DonutChart.
type DonutSlice struct {
	Key   string
	Label string
	Value float64
	Color s.Color
}

// DonutChartOptions configures DonutChart.
type DonutChartOptions struct {
	Title       string
	Subtitle    string
	Label       string
	TotalLabel  string
	Unit        string
	Size        float32
	Thickness   float32
	HideLegend  bool
	FormatValue func(float64) string
	Style       []s.Attr
}

// DonutChart renders a proportional ring chart using beta.13 ui/chart Pie,
// Sector, and SliceAt with centered tabular-nums total/hover readout and legend.
func DonutChart(data []DonutSlice, options DonutChartOptions) ui.Element {
	tokens := CurrentTokens()
	size := options.Size
	if size <= 0 {
		size = 196
	}
	thickness := options.Thickness
	if thickness <= 0 {
		thickness = 24
	}
	totalLabel := options.TotalLabel
	if totalLabel == "" {
		totalLabel = "Total"
	}
	fmtVal := options.FormatValue
	if fmtVal == nil {
		fmtVal = func(v float64) string { return formatChartNumber(v, options.Unit) }
	}
	label := options.Label
	if label == "" {
		label = options.Title
		if label == "" {
			label = "Donut chart"
		}
	}

	hidden := ui.NewSignalFunc(map[string]bool{}, nil)
	hoverIdx := ui.NewSignal(-1)
	selectedKey := ui.NewSignal("")

	type donutVisible struct {
		vis     []DonutSlice
		origIdx []int
		total   float64
	}
	type donutComputed struct {
		vis     []DonutSlice
		origIdx []int
		sectors []chart.Slice
	}

	visibleData := func() donutVisible {
		h := hidden.Get()
		var res donutVisible
		for i, sl := range data {
			if isFinite(sl.Value) && sl.Value > 0 && !h[sl.Key] {
				res.vis = append(res.vis, sl)
				res.origIdx = append(res.origIdx, i)
				res.total += sl.Value
			}
		}
		if !isFinite(res.total) {
			res.total = 0
			for _, sl := range res.vis {
				// Fallback safe sum if slices individually overflow float64.
				if isFinite(res.total + sl.Value) {
					res.total += sl.Value
				}
			}
		}
		return res
	}

	activeSlice := func() (sl *DonutSlice, share float64, total float64) {
		vd := visibleData()
		if hi := hoverIdx.Get(); hi >= 0 && hi < len(vd.vis) {
			s := vd.vis[hi]
			if vd.total > 0 {
				share = s.Value / vd.total
			}
			return &s, share, vd.total
		}
		if sel := selectedKey.Get(); sel != "" {
			for _, s := range vd.vis {
				if s.Key == sel {
					if vd.total > 0 {
						share = s.Value / vd.total
					}
					return &s, share, vd.total
				}
			}
		}
		return nil, 0, vd.total
	}

	return chartShell(options.Title, options.Subtitle, label, nil, options.Style, tokens, func() {
		if len(data) == 0 {
			chartEmptyFrame(size, "No segments", tokens)
			return
		}

		ui.Row().BaseStyle(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Wrap(true), s.Gap(24), s.Width(s.Fill),
		).Children(func() {
			// Ring container
			ring := ui.Box().BaseStyle(
				s.Size(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			).Role(ui.RoleImage).Label(label)

			outerR := max(float32(0), size/2-6)
			innerR := min(outerR, max(min(outerR*0.45, 12), outerR-thickness))

			computeSectors := func() donutComputed {
				vd := visibleData()
				vals := make([]float64, len(vd.vis))
				for i, sl := range vd.vis {
					vals[i] = sl.Value
				}
				pad := 0.03
				if len(vd.vis) <= 1 {
					pad = 0
				}
				return donutComputed{vis: vd.vis, origIdx: vd.origIdx, sectors: chart.Pie(vals, pad)}
			}

			ring.OnPointerMove(func(x, y float32) {
				comp := ui.Untrack(computeSectors)
				b := ring.Bounds()
				cx, cy := b.W/2, b.H/2
				if idx, ok := chart.SliceAt(comp.sectors, x-cx, y-cy, innerR-4, outerR+6); ok {
					if hoverIdx.Peek() != idx {
						hoverIdx.Set(idx)
					}
				} else if hoverIdx.Peek() != -1 {
					hoverIdx.Set(-1)
				}
			})
			ring.OnHover(func(in bool) {
				if !in {
					hoverIdx.Set(-1)
				}
			})
			ring.OnClick(func() {
				if hi := hoverIdx.Peek(); hi >= 0 {
					vd := ui.Untrack(visibleData)
					if hi < len(vd.vis) {
						k := vd.vis[hi].Key
						if selectedKey.Peek() == k {
							selectedKey.Set("")
						} else {
							selectedKey.Set(k)
						}
					}
				}
			})

			ring.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || r.H <= 0 || outerR <= 0 {
					return
				}
				t := TokensOf(p.Theme())
				comp := ui.Untrack(computeSectors)
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				hi := hoverIdx.Peek()
				sel := selectedKey.Peek()
				activeVisIdx := hi
				if activeVisIdx < 0 && sel != "" {
					for i, sl := range comp.vis {
						if sl.Key == sel {
							activeVisIdx = i
							break
						}
					}
				}

				// Subtle background track
				if ringW := outerR - innerR; ringW > 0 {
					var trackPath ui.Path
					trackR := (innerR + outerR) / 2
					trackPath.Circle(cx, cy, trackR)
					p.StrokePath(&trackPath, ringW, t.SurfaceMuted)
				}

				for i, sl := range comp.sectors {
					col := chartSeriesColor(comp.vis[i].Color, comp.origIdx[i], t)
					oR := outerR
					if activeVisIdx == i {
						oR += 3
					} else if activeVisIdx >= 0 {
						col = col.Alpha(.45)
					}
					p.FillPath(chart.Sector(cx, cy, innerR, oR, sl), col)
				}
			})

			ui.Effect(func() {
				tokens()
				hidden.Get()
				hoverIdx.Get()
				selectedKey.Get()
				ring.Repaint()
			})

			ring.Children(func() {
				// Center readout
				ui.Column().BaseStyle(s.Align(s.Center), s.Justify(s.Center), s.Gap(2), s.MaxWidth(innerR*1.75)).PassThrough(true).Children(func() {
					ui.Text(func() string {
						if sl, _, _ := activeSlice(); sl != nil {
							return sl.Label
						}
						return totalLabel
					}).BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true), s.MaxLines(1)).
						Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))

					ui.Text(func() string {
						if sl, _, _ := activeSlice(); sl != nil {
							return fmtVal(sl.Value)
						}
						return fmtVal(visibleData().total)
					}).BaseStyle(s.FontSize(TypeScale.LG), s.FontWeight(TypeScale.HeadingWeight), s.FontFeatures("tnum"), s.NoWrap(true)).
						Style(s.TextColor(func() s.Color { return tokens().Foreground }))

					ui.Text(func() string {
						if sl, share, _ := activeSlice(); sl != nil {
							return fmt.Sprintf("%d%%", int(math.Round(share*100)))
						}
						if options.Unit != "" {
							return options.Unit
						}
						return " "
					}).BaseStyle(s.FontSize(11), s.FontFeatures("tnum"), s.NoWrap(true)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				})
			})

			// Vertical interactive legend list
			if !options.HideLegend {
				totAll := 0.0
				for _, sl := range data {
					if isFinite(sl.Value) && sl.Value > 0 && isFinite(totAll+sl.Value) {
						totAll += sl.Value
					}
				}
				ui.Column().Role(ui.RoleGroup).Label(label+" legend").
					BaseStyle(s.Grow(1), s.Basis(200), s.MinWidth(180), s.Gap(4)).
					Children(func() {
						for i, sl := range data {
							idx := i
							sliceItem := sl
							isHidden := func() bool { return hidden.Get()[sliceItem.Key] }
							sharePct := 0
							if totAll > 0 && isFinite(sliceItem.Value) && sliceItem.Value > 0 {
								sharePct = int(math.Round((sliceItem.Value / totAll) * 100))
							}
							headless.Button(sliceItem.Label).Role(ui.RoleButton).
								Checked(func() bool { return !isHidden() }).
								BaseStyle(
									s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
									s.Width(s.Fill), s.Padding(6, 10), s.Radius(10), s.Gap(10),
									s.Cursor(s.CursorPointer), inputMotion,
								).
								Style(s.Dynamic(func() s.Attr {
									t := tokens()
									if isHidden() {
										return s.Of(s.Background(s.Transparent), s.Opacity(.45), s.TextColor(t.TextMuted))
									}
									if selectedKey.Get() == sliceItem.Key {
										return s.Of(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground))
									}
									return s.Of(s.Background(s.Transparent), s.TextColor(t.Foreground), s.Hover(s.Background(t.SurfaceMuted)))
								})).
								OnClick(func() {
									chartToggleHiddenKey(hidden, sliceItem.Key, len(data))
								}).
								Children(func() {
									ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
										ui.Box().BaseStyle(s.Size(9), s.Radius(Radii.Pill), s.NoShrink(true)).
											Style(s.Background(func() s.Color { return chartSeriesColor(sliceItem.Color, idx, tokens()) })).
											AccessHidden(true)
										ui.Text(sliceItem.Label).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.SingleLine(true), s.MinWidth(0))
									})
									ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
										ui.Text(fmtVal(sliceItem.Value)).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum")).
											Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
										ui.Text(fmt.Sprintf("%d%%", sharePct)).BaseStyle(s.FontSize(11), s.FontFeatures("tnum")).
											Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
									})
								})
						}
					})
			}
		})
	})
}

// SparklineOptions configures Sparkline.
type SparklineOptions struct {
	Label       string
	Tone        BadgeTone
	Color       s.Color
	Width       float32
	Height      float32
	Area        bool
	Interactive bool
	Labels      []string
	FormatValue func(float64) string
	Style       []s.Attr
}

// Sparkline renders a compact inline trend curve powered by ui/chart Line/Area
// and optional chart.Select pointer/keyboard scrubbing, ideal for StatCard or tables.
func Sparkline(data []float64, options SparklineOptions) ui.Element {
	tokens := CurrentTokens()
	w := options.Width
	if w <= 0 {
		w = 150
	}
	h := options.Height
	if h <= 0 {
		h = 44
	}
	fmtVal := options.FormatValue
	if fmtVal == nil {
		fmtVal = func(v float64) string { return formatChartNumber(v, "") }
	}
	label := options.Label
	if label == "" {
		label = "Trend"
	}

	hoverIdx := ui.NewSignal(-1)
	n := len(data)
	xs := samplePositions(n)
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range data {
		if isFinite(v) {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	scale := chartScale{linear: chart.NewLinear(lo, hi), unit: 1}
	if lo > hi {
		scale.linear = chart.NewLinear(0, 1)
	} else if !isFinite(hi - lo) {
		scale = axisScale(lo, hi)
	}
	const inset = .12
	trace := newChartTrace(xs, data, scale, inset)
	trace.curve, trace.filled = chart.CurveMonotone, options.Area

	fmtSparkVal := func(v float64) string {
		if !isFinite(v) {
			return "—"
		}
		return fmtVal(v)
	}
	hoverText := func() string {
		i := hoverIdx.Get()
		if i < 0 || i >= n {
			return ""
		}
		val := fmtSparkVal(data[i])
		if i < len(options.Labels) && options.Labels[i] != "" {
			return options.Labels[i] + ": " + val
		}
		return val
	}

	canvas := ui.Box().BaseStyle(s.Width(w), s.Height(h), s.NoShrink(true)).Style(options.Style...)
	if options.Interactive && n > 0 {
		chart.Select(canvas, chart.Selection{
			Index: hoverIdx,
			Xs:    func() []float32 { return xs },
			Label: label,
			Describe: func(i int) string {
				if i < 0 || i >= n {
					return ""
				}
				return fmtSparkVal(data[i])
			},
		})
		TooltipWith(canvas, hoverText, TooltipOptions{
			FollowsPointer: true,
			FollowAxes:     []s.Axis{s.Horizontal},
		})
	} else {
		canvas.Role(ui.RoleImage).Label(label)
	}

	canvas.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 || len(trace.xs) == 0 {
			return
		}
		t := TokensOf(p.Theme())
		col := options.Color
		if !col.IsSet() {
			if options.Tone != BadgeNeutral {
				col = toneColor(t, options.Tone)
			} else {
				col = t.Tones.Sky
			}
		}
		last := len(trace.xs) - 1
		if last > 0 {
			trace.draw(p, r, 2, col)
		}

		x, y := trace.xs[last], trace.ys[last]
		if i := hoverIdx.Peek(); i >= 0 && i < n && isFinite(data[i]) {
			x, y = xs[i], inset+scale.At(data[i])*(1-2*inset)
			xPos := chart.X(r, x)
			p.Line(xPos, r.Y, xPos, r.Y+r.H, 1, t.BorderStrong)
		}
		if isFinite(float64(y)) {
			dx, dy := chart.X(r, x), chart.Y(r, y)
			var ring, dot ui.Path
			ring.Circle(dx, dy, 4.5)
			dot.Circle(dx, dy, 2.8)
			p.FillPath(&ring, t.Surface)
			p.FillPath(&dot, col)
		}
	})

	ui.Effect(func() {
		tokens()
		hoverIdx.Get()
		canvas.Repaint()
	})

	return canvas
}

// GaugeThreshold assigns a semantic tone and status label when the gauge value reaches From.
type GaugeThreshold struct {
	From  float64
	Tone  NoticeTone
	Label string
}

// GaugeOptions configures Gauge.
type GaugeOptions struct {
	Min        float64
	Max        float64
	Label      string
	Detail     string
	Unit       string
	Size       float32
	Stroke     float32
	Semicircle bool
	Tone       NoticeTone
	Thresholds []GaugeThreshold
	Style      []s.Attr
}

func appendArcCubic(path *ui.Path, cx, cy, r float32, a0Deg, a1Deg float64) {
	if math.Abs(a1Deg-a0Deg) < 0.01 {
		return
	}
	a0 := a0Deg * math.Pi / 180
	a1 := a1Deg * math.Pi / 180
	n := int(math.Ceil(math.Abs(a1-a0) / (math.Pi / 2)))
	step := (a1 - a0) / float64(n)
	k := float32(4.0 / 3 * math.Tan(step/4))
	pt := func(a float64) (float32, float32) {
		return cx + r*float32(math.Sin(a)), cy - r*float32(math.Cos(a))
	}
	sx, sy := pt(a0)
	path.MoveTo(sx, sy)
	for i := range n {
		b0, b1 := a0+float64(i)*step, a0+float64(i+1)*step
		x0, y0 := pt(b0)
		x1, y1 := pt(b1)
		t0x, t0y := float32(math.Cos(b0)), float32(math.Sin(b0))
		t1x, t1y := float32(math.Cos(b1)), float32(math.Sin(b1))
		path.CubeTo(x0+k*r*t0x, y0+k*r*t0y, x1-k*r*t1x, y1-k*r*t1y, x1, y1)
	}
}

// Gauge renders an animated 270deg (or 180deg Semicircle) vector arc gauge with
// threshold color transitions, tabular-nums readout, and ReduceMotion support.
func Gauge[Value ui.FloatValue](value Value, options GaugeOptions) ui.Element {
	tokens := CurrentTokens()
	read := readFloatValue(value)
	minV := options.Min
	if !isFinite(minV) {
		minV = 0
	}
	maxV := options.Max
	if !isFinite(maxV) || maxV <= minV {
		maxV = minV + 100
	}
	if !isFinite(maxV - minV) {
		minV, maxV = 0, 100
	}
	size := options.Size
	if size <= 0 {
		size = 168
	}
	stroke := options.Stroke
	if stroke <= 0 {
		stroke = 11
	}
	unit := options.Unit
	if unit == "" {
		unit = "%"
	}

	sortedThresholds := slices.Clone(options.Thresholds)
	slices.SortFunc(sortedThresholds, func(a, b GaugeThreshold) int {
		if a.From < b.From {
			return -1
		}
		if a.From > b.From {
			return 1
		}
		return 0
	})

	thresholdFor := func(v float64) (NoticeTone, string) {
		tone := options.Tone
		status := ""
		for _, th := range sortedThresholds {
			if v >= th.From-1e-6 {
				tone = th.Tone
				status = th.Label
			}
		}
		return tone, status
	}

	fracFor := func(v float64) float32 {
		if !isFinite(v) || !isFinite(maxV-minV) || maxV <= minV {
			return 0
		}
		return float32(clampFloat64((v-minV)/(maxV-minV), 0, 1))
	}
	var animSweep *ui.Animated
	staticFrac := fracFor(ui.Untrack(read))
	switch any(value).(type) {
	case float64, float32, int:
		// Static constant value: avoid creating a Watch with no signal dependencies.
	default:
		animSweep = ui.AnimateTo(func() float32 { return fracFor(read()) }, defaults.Spring.Smooth)
	}
	sweepGet := func() float32 {
		if animSweep != nil {
			return animSweep.Get()
		}
		return staticFrac
	}
	sweepPeek := func() float32 {
		if animSweep != nil {
			return animSweep.Peek()
		}
		return staticFrac
	}

	visH := size * 0.90
	if options.Semicircle {
		visH = size * 0.62
	}

	centerTop := size * 0.30
	if options.Semicircle {
		centerTop = visH * 0.42
	}

	return ui.Column().BaseStyle(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Style(options.Style...).Children(func() {
		safeRead := func() float64 { return clampFloat64(finiteOr(read(), minV), minV, maxV) }
		ring := ui.Box().BaseStyle(s.Width(size), s.Height(visH), s.NoShrink(true)).
			Role(ui.RoleProgress).Range(minV, maxV, safeRead)

		ring.Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			t := TokensOf(p.Theme())
			sweep := clampFloat64(finiteOr(float64(sweepPeek()), 0), 0, 1)
			curVal := minV + sweep*(maxV-minV)
			tone, _ := thresholdFor(curVal)
			arcCol := noticeToneColor(t, tone)
			trackCol := t.Surface.MixOklab(arcCol, .14)

			cx := r.X + r.W/2
			cy := r.Y + r.W/2
			arcR := min(r.W, size)/2 - stroke/2 - 4
			startDeg := -135.0
			spanDeg := 270.0
			if options.Semicircle {
				cy = r.Y + r.H - stroke/2 - 4
				arcR = min(arcR, r.H-stroke-8)
				startDeg = -90.0
				spanDeg = 180.0
			}
			if arcR <= 0 {
				return
			}

			var track ui.Path
			appendArcCubic(&track, cx, cy, arcR, startDeg, startDeg+spanDeg)
			track.Cap(ui.RoundCap)
			p.StrokePath(&track, stroke, trackCol)

			if sweep > 0.005 {
				var fg ui.Path
				appendArcCubic(&fg, cx, cy, arcR, startDeg, startDeg+spanDeg*sweep)
				fg.Cap(ui.RoundCap)
				p.StrokePath(&fg, stroke, arcCol)
			}
		})

		ui.Effect(func() {
			tokens()
			sweepGet()
			ring.Repaint()
		})

		ring.Children(func() {
			ui.Column().BaseStyle(
				s.Position(s.Absolute), s.Top(centerTop), s.Left(0), s.Right(0),
				s.Align(s.Center), s.Gap(3),
			).PassThrough(true).Children(func() {
				ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Baseline), s.Gap(2)).Children(func() {
					ui.Text(func() string {
						cur := minV + clampFloat64(finiteOr(float64(sweepGet()), 0), 0, 1)*(maxV-minV)
						return formatGroupedFloat(cur, 0, true)
					}).BaseStyle(
						s.FontSize(TypeScale.XL2), s.FontWeight(TypeScale.HeadingWeight),
						s.FontFeatures("tnum"), s.LetterSpacing(-0.6), s.NoWrap(true),
					).Style(s.TextColor(func() s.Color { return tokens().Foreground }))
					ui.Text(unit).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight)).
						Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
				})

				if len(sortedThresholds) > 0 {
					ui.Text(func() string {
						cur := minV + float64(sweepGet())*(maxV-minV)
						_, status := thresholdFor(cur)
						return status
					}).BaseStyle(s.FontSize(11), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true)).
						Style(s.TextColor(func() s.Color {
							cur := minV + float64(sweepGet())*(maxV-minV)
							tone, _ := thresholdFor(cur)
							return noticeToneColor(tokens(), tone)
						}))
				}
			})
		})

		if options.Label != "" || options.Detail != "" {
			ui.Column().BaseStyle(s.Align(s.Center), s.Gap(2)).Children(func() {
				if options.Label != "" {
					ui.Text(options.Label).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight)).
						Style(s.TextColor(func() s.Color { return tokens().Foreground }))
				}
				if options.Detail != "" {
					ui.Text(options.Detail).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum")).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				}
			})
		}
	})
}

// ActivityDay represents one date's count in ActivityHeatmap.
type ActivityDay struct {
	Date  string // YYYY-MM-DD
	Count int
}

// ActivityHeatmapOptions configures ActivityHeatmap.
type ActivityHeatmapOptions struct {
	Title        string
	Label        string
	Period       string
	Unit         string // singular noun, e.g. "contribution"
	Color        s.Color
	WeekStartsOn time.Weekday
	CellSize     float32
	Selected     *ui.Signal[string]
	OnSelect     func(date string, count int)
	Style        []s.Attr
}

type heatmapCell struct {
	date  time.Time
	iso   string
	count int
	level int
}

type heatmapMonth struct {
	col   int
	label string
}

type heatmapModel struct {
	weeks      int
	lead       int
	total      int
	cells      []heatmapCell
	months     []heatmapMonth
	thresholds [3]int
	perLevel   [5]int
}

func buildHeatmapModel(days []ActivityDay, weekStart time.Weekday) heatmapModel {
	if len(days) == 0 {
		return heatmapModel{}
	}
	parsed := make(map[string]int, len(days))
	var minDate, maxDate time.Time
	hasValid := false
	for _, d := range days {
		t, err := time.Parse("2006-01-02", d.Date)
		if err != nil {
			continue
		}
		if !hasValid || t.Before(minDate) {
			minDate = t
		}
		if !hasValid || t.After(maxDate) {
			maxDate = t
		}
		hasValid = true
		if d.Count > 0 {
			parsed[t.Format("2006-01-02")] += d.Count
		}
	}
	if !hasValid {
		return heatmapModel{}
	}

	numDays := int(maxDate.Sub(minDate).Hours()/24) + 1
	cells := make([]heatmapCell, numDays)
	maxCount := 0
	total := 0
	for i := range numDays {
		dt := minDate.AddDate(0, 0, i)
		iso := dt.Format("2006-01-02")
		cnt := parsed[iso]
		cells[i] = heatmapCell{date: dt, iso: iso, count: cnt}
		if cnt > maxCount {
			maxCount = cnt
		}
		total += cnt
	}

	th := [3]int{
		max(1, int(math.Ceil(float64(maxCount)*0.25))),
		max(2, int(math.Ceil(float64(maxCount)*0.50))),
		max(3, int(math.Ceil(float64(maxCount)*0.75))),
	}
	var perLevel [5]int
	for i := range cells {
		c := cells[i].count
		lvl := 0
		switch {
		case c <= 0:
			lvl = 0
		case c <= th[0]:
			lvl = 1
		case c <= th[1]:
			lvl = 2
		case c <= th[2]:
			lvl = 3
		default:
			lvl = 4
		}
		cells[i].level = lvl
		perLevel[lvl]++
	}

	lead := (int(minDate.Weekday()) - int(weekStart) + 7) % 7
	weeks := (lead + numDays + 6) / 7
	var months []heatmapMonth
	for i := range cells {
		dt := cells[i].date
		if i == 0 || dt.Day() == 1 {
			months = append(months, heatmapMonth{
				col:   (lead + i) / 7,
				label: dt.Format("Jan"),
			})
		}
	}
	if len(months) > 1 && months[1].col-months[0].col < 3 {
		months = months[1:]
	}

	return heatmapModel{
		weeks:      weeks,
		lead:       lead,
		total:      total,
		cells:      cells,
		months:     months,
		thresholds: th,
		perLevel:   perLevel,
	}
}

func heatmapLevelColor(level int, t Tokens, custom s.Color) s.Color {
	empty := t.Surface.MixOklab(t.Foreground, .065)
	if level <= 0 {
		return empty
	}
	peak := custom
	if !peak.IsSet() {
		peak = t.Accent
	}
	weights := [...]float32{0, .28, .52, .76, 1.0}
	if level > 4 {
		level = 4
	}
	return empty.MixOklab(peak, weights[level])
}

func heatmapNoun(count int, unit string) string {
	if unit == "" {
		unit = "contribution"
	}
	if count == 1 {
		return unit
	}
	return unit + "s"
}

// ActivityHeatmap renders a GitHub/Linear-style contribution calendar grid with
// 5-tier Oklab color scaling, month/weekday labels, hover/keyboard cell selection,
// pointer-following tooltip, and interactive Less-More intensity legend.
func ActivityHeatmap(days []ActivityDay, options ActivityHeatmapOptions) ui.Element {
	tokens := CurrentTokens()
	model := buildHeatmapModel(days, options.WeekStartsOn)
	unit := options.Unit
	if unit == "" {
		unit = "contribution"
	}
	period := options.Period
	if period == "" {
		period = "this period"
	}
	label := options.Label
	if label == "" {
		label = options.Title
		if label == "" {
			label = "Activity heatmap"
		}
	}
	cellSize := options.CellSize
	if cellSize <= 0 {
		cellSize = 12
	}
	cellGap := float32(3)
	step := cellSize + cellGap
	cellRad := max(float32(2.5), cellSize*0.26)

	selected := options.Selected
	if selected == nil {
		selected = ui.NewSignal("")
	}
	hoveredIdx := ui.NewSignal(-1)
	previewLevel := ui.NewSignal(-1)
	pinnedLevel := ui.NewSignal(-1)

	activeHighlight := func() int {
		if p := previewLevel.Get(); p >= 0 {
			return p
		}
		return pinnedLevel.Get()
	}

	hoverReadout := func() string {
		i := hoveredIdx.Get()
		if i < 0 || i >= len(model.cells) {
			return ""
		}
		c := model.cells[i]
		if c.count == 0 {
			return fmt.Sprintf("No %s · %s", heatmapNoun(0, unit), c.date.Format("Jan 2, 2006"))
		}
		return fmt.Sprintf("%s %s · %s", formatGroupedFloat(float64(c.count), 0, true), heatmapNoun(c.count, unit), c.date.Format("Jan 2, 2006"))
	}

	summaryText := fmt.Sprintf("%s %s in %s", formatGroupedFloat(float64(model.total), 0, true), heatmapNoun(model.total, unit), period)

	return chartShell(options.Title, "", label, nil, options.Style, tokens, func() {
		if len(model.cells) == 0 {
			chartEmptyFrame(136, "No activity data", tokens)
			return
		}

		// Summary line
		ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Baseline), s.Gap(4), s.Width(s.Fill)).Children(func() {
			ui.Text(formatGroupedFloat(float64(model.total), 0, true)).
				BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.FontFeatures("tnum")).
				Style(s.TextColor(func() s.Color { return tokens().Foreground }))
			ui.Text(heatmapNoun(model.total, unit) + " in " + period).
				BaseStyle(s.FontSize(TypeScale.SM)).
				Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
		})

		gridW := float32(model.weeks)*step - cellGap
		gridH := 7*step - cellGap
		weekdayW := float32(28)

		ScrollArea(ScrollAreaOptions{
			Label:       label + " grid",
			Orientation: ScrollHorizontal,
			FadeEdges:   true,
			FadeColor:   s.Palette.Surface,
			Style:       []s.Attr{s.Width(s.Fill)},
		}, func() {
			ui.Column().BaseStyle(s.Gap(6), s.Padding(2, 2)).Children(func() {
				// Month header row
				ui.Box().BaseStyle(s.Width(weekdayW+6+gridW), s.Height(15), s.NoShrink(true)).Children(func() {
					for _, m := range model.months {
						ui.Text(m.label).BaseStyle(
							s.Position(s.Absolute), s.Top(0), s.Left(weekdayW+6+float32(m.col)*step),
							s.FontSize(11), s.NoWrap(true),
						).Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
					}
				})

				// Weekday labels + Grid cells
				ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(6)).Children(func() {
					// Weekday ticks on rows 1, 3, 5
					ui.Box().BaseStyle(s.Width(weekdayW), s.Height(gridH), s.NoShrink(true)).Children(func() {
						for row := range 7 {
							if row%2 == 1 {
								wd := (time.Weekday(row) + options.WeekStartsOn) % 7
								ui.Text(wd.String()[:3]).BaseStyle(
									s.Position(s.Absolute), s.Left(0), s.Top(float32(row)*step),
									s.Height(cellSize), s.FontSize(10), s.NoWrap(true),
								).Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
							}
						}
					})

					grid := ui.Box().BaseStyle(s.Width(gridW), s.Height(gridH), s.NoShrink(true)).
						Role(ui.RoleGrid).Label(summaryText).Focusable()

					cellAtPoint := func(x, y float32) int {
						if x < 0 || y < 0 {
							return -1
						}
						col := int(x / step)
						row := int(y / step)
						if col < 0 || col >= model.weeks || row < 0 || row >= 7 {
							return -1
						}
						if x-float32(col)*step > cellSize || y-float32(row)*step > cellSize {
							return -1
						}
						idx := col*7 + row - model.lead
						if idx < 0 || idx >= len(model.cells) {
							return -1
						}
						return idx
					}

					grid.OnPointerMove(func(x, y float32) {
						idx := cellAtPoint(x, y)
						if hoveredIdx.Peek() != idx {
							hoveredIdx.Set(idx)
						}
					})
					grid.OnHover(func(in bool) {
						if !in {
							hoveredIdx.Set(-1)
						}
					})
					grid.OnClick(func() {
						idx := hoveredIdx.Peek()
						if idx >= 0 && idx < len(model.cells) {
							c := model.cells[idx]
							selected.Set(c.iso)
							if options.OnSelect != nil {
								options.OnSelect(c.iso, c.count)
							}
						}
					})
					grid.OnKey(func(k ui.KeyEvent) bool {
						if k.Mods != 0 || len(model.cells) == 0 {
							return false
						}
						cur := hoveredIdx.Peek()
						if cur < 0 {
							cur = len(model.cells) - 1
						}
						switch k.Key {
						case ui.KeyLeft:
							hoveredIdx.Set(clampInt(cur-7, 0, len(model.cells)-1))
							return true
						case ui.KeyRight:
							hoveredIdx.Set(clampInt(cur+7, 0, len(model.cells)-1))
							return true
						case ui.KeyUp:
							hoveredIdx.Set(clampInt(cur-1, 0, len(model.cells)-1))
							return true
						case ui.KeyDown:
							hoveredIdx.Set(clampInt(cur+1, 0, len(model.cells)-1))
							return true
						case ui.KeyEnter, ui.KeySpace:
							c := model.cells[cur]
							selected.Set(c.iso)
							if options.OnSelect != nil {
								options.OnSelect(c.iso, c.count)
							}
							return true
						case ui.KeyEscape:
							hoveredIdx.Set(-1)
							return true
						}
						return false
					})

					TooltipWith(grid, func() string {
						if s := hoverReadout(); s != "" {
							return s
						}
						return summaryText
					}, TooltipOptions{
						FollowsPointer: true,
					})

					grid.Draw(func(p *ui.Painter, r ui.Rect) {
						if r.W <= 0 || r.H <= 0 {
							return
						}
						t := TokensOf(p.Theme())
						var colors [5]s.Color
						for level := range colors {
							colors[level] = heatmapLevelColor(level, t, options.Color)
						}
						hl := ui.Untrack(activeHighlight)
						hi := hoveredIdx.Peek()
						sel := selected.Peek()

						for idx, c := range model.cells {
							pos := model.lead + idx
							col := pos / 7
							row := pos % 7
							cx := r.X + float32(col)*step
							cy := r.Y + float32(row)*step
							cellRect := ui.Rect{X: cx, Y: cy, W: cellSize, H: cellSize}
							fill := colors[c.level]
							if hl >= 0 && c.level != hl {
								fill = fill.Alpha(.22)
							}
							p.Fill(cellRect, fill, cellRad)
							if c.iso == sel || idx == hi {
								ringCol := t.Foreground.Alpha(.65)
								if c.iso == sel {
									ringCol = t.Foreground
								}
								p.Border(ui.Rect{X: cx - 1, Y: cy - 1, W: cellSize + 2, H: cellSize + 2}, ringCol, 1.5, cellRad+1)
							}
						}
					})

					ui.Effect(func() {
						tokens()
						hoveredIdx.Get()
						selected.Get()
						activeHighlight()
						grid.Repaint()
					})
				})
			})
		})

		// Bottom legend: caption on left, Less □□□□□ More on right
		levelRangeText := func(lvl int) string {
			a, b, c := model.thresholds[0], model.thresholds[1], model.thresholds[2]
			daysN := model.perLevel[lvl]
			dayWord := "days"
			if daysN == 1 {
				dayWord = "day"
			}
			rangeDesc := func(lo, hi int) string {
				if lo >= hi {
					return fmt.Sprintf("%d %s", lo, heatmapNoun(lo, unit))
				}
				return fmt.Sprintf("%d–%d %s", lo, hi, heatmapNoun(hi, unit))
			}
			var desc string
			switch lvl {
			case 0:
				desc = "no " + heatmapNoun(0, unit)
			case 1:
				desc = rangeDesc(1, a)
			case 2:
				desc = rangeDesc(a+1, b)
			case 3:
				desc = rangeDesc(b+1, c)
			default:
				desc = fmt.Sprintf("%d+ %s", c+1, heatmapNoun(c+1, unit))
			}
			return fmt.Sprintf("%d %s with %s", daysN, dayWord, desc)
		}

		ui.Row().BaseStyle(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
			s.Width(s.Fill), s.Gap(12),
		).Children(func() {
			ui.Text(func() string {
				if lvl := activeHighlight(); lvl >= 0 {
					return levelRangeText(lvl)
				}
				return "Hover or click cells to inspect activity"
			}).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum"), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).
				Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))

			ui.Row().Role(ui.RoleGroup).Label("Activity intensity scale").
				BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.NoShrink(true)).
				Children(func() {
					ui.Text("Less").BaseStyle(s.FontSize(11)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
					for lvl := range 5 {
						level := lvl
						isPinned := func() bool { return pinnedLevel.Get() == level }
						swatch := headless.Button(fmt.Sprintf("Activity level %d", level)).
							Checked(isPinned).
							BaseStyle(
								s.Size(14), s.Radius(3.5), s.BorderWidth(1), s.Cursor(s.CursorPointer),
							).
							Style(s.Dynamic(func() s.Attr {
								t := tokens()
								bc := s.Transparent
								if isPinned() {
									bc = t.Foreground
								}
								return s.Of(s.Background(heatmapLevelColor(level, t, options.Color)), s.BorderColor(bc))
							})).
							OnHover(func(in bool) {
								if in {
									previewLevel.Set(level)
								} else if previewLevel.Peek() == level {
									previewLevel.Set(-1)
								}
							}).
							OnClick(func() {
								if pinnedLevel.Peek() == level {
									pinnedLevel.Set(-1)
								} else {
									pinnedLevel.Set(level)
								}
							})
						TooltipWith(swatch, levelRangeText(level), TooltipOptions{})
					}
					ui.Text("More").BaseStyle(s.FontSize(11)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				})
		})
	})
}
