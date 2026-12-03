package main

import "github.com/egoist/mygo/ui"

// The icons of the bottom bar and the buttons, drawn with paths so that a
// scale is sharp at any screen density.

func strokeIcon(path func(p *ui.Path, r ui.Rect)) func(p *ui.Painter, r ui.Rect, color ui.Color) {
	return func(p *ui.Painter, r ui.Rect, color ui.Color) {
		var l ui.Path
		path(&l, r)
		p.StrokePath(&l, 2, color)
	}
}

// ledgerIcon is three lines, as a list.
var ledgerIcon = strokeIcon(func(p *ui.Path, r ui.Rect) {
	p.MoveTo(r.X+4, r.Y+6).LineTo(r.X+20, r.Y+6)
	p.MoveTo(r.X+4, r.Y+12).LineTo(r.X+20, r.Y+12)
	p.MoveTo(r.X+4, r.Y+18).LineTo(r.X+13, r.Y+18)
})

// statsIcon is three bars of a chart.
var statsIcon = func(p *ui.Painter, r ui.Rect, color ui.Color) {
	p.Fill(ui.Rect{X: r.X + 3, Y: r.Y + 12, W: 4, H: 9}, color, 2)
	p.Fill(ui.Rect{X: r.X + 10, Y: r.Y + 7, W: 4, H: 14}, color, 2)
	p.Fill(ui.Rect{X: r.X + 17, Y: r.Y + 3, W: 4, H: 18}, color, 2)
}

// meIcon is a head and shoulders.
var meIcon = func(p *ui.Painter, r ui.Rect, color ui.Color) {
	p.Fill(ui.Rect{X: r.X + 8, Y: r.Y + 3, W: 8, H: 8}, color, 4)
	var l ui.Path
	l.MoveTo(r.X+5, r.Y+21).QuadTo(r.X+12, r.Y+12, r.X+19, r.Y+21)
	p.FillPath(&l, color)
}

// plusIcon is the plus of the floating button.
var plusIcon = func(p *ui.Painter, r ui.Rect, color ui.Color) {
	var l ui.Path
	l.MoveTo(r.X+12, r.Y+3).LineTo(r.X+12, r.Y+21)
	l.MoveTo(r.X+3, r.Y+12).LineTo(r.X+21, r.Y+12)
	p.StrokePath(&l, 2, color)
}

// chevron is a right-pointing caret of a row that goes somewhere.
var chevron = strokeIcon(func(p *ui.Path, r ui.Rect) {
	p.MoveTo(r.X+9, r.Y+6).LineTo(r.X+16, r.Y+12).LineTo(r.X+9, r.Y+18)
})
