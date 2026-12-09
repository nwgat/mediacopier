package main

import (
	"github.com/gogpu/ui/core/listview"
	"github.com/gogpu/ui/geometry"
	"github.com/gogpu/ui/theme/fluent"
	"github.com/gogpu/ui/widget"
)

// fluentListViewPainter renders list views using Windows Fluent Design tokens.
type fluentListViewPainter struct {
	theme *fluent.Theme
}

func (p fluentListViewPainter) resolveColors() listview.ListColorScheme {
	t := p.theme
	if t == nil {
		t = fluent.NewTheme()
	}
	cs := t.Colors
	return listview.ListColorScheme{
		DividerColor:      cs.StrokeDefault,
		SelectionColor:    cs.AccentLight,
		HoverColor:        cs.FillSecond,
		FocusColor:        cs.StrokeFocus,
		EmptyTextColor:    cs.OnSurfaceSecond,
		ItemBackground:    widget.ColorTransparent,
		ItemBackgroundAlt: widget.ColorTransparent,
	}
}

func (p fluentListViewPainter) PaintDivider(canvas widget.Canvas, ds listview.DividerState) {
	if ds.Bounds.IsEmpty() {
		return
	}
	if ds.ColorScheme == (listview.ListColorScheme{}) {
		ds.ColorScheme = p.resolveColors()
	}
	listview.DefaultPainter{}.PaintDivider(canvas, ds)
}

func (p fluentListViewPainter) PaintEmptyState(canvas widget.Canvas, bounds geometry.Rect) {
	if bounds.IsEmpty() {
		return
	}
	colors := p.resolveColors()
	canvas.DrawText("No items", bounds, 13, colors.EmptyTextColor, false, widget.TextAlignCenter)
}

func (p fluentListViewPainter) PaintItemBackground(canvas widget.Canvas, ips listview.ItemPaintState) {
	if ips.Bounds.IsEmpty() {
		return
	}
	if ips.ColorScheme == (listview.ListColorScheme{}) {
		ips.ColorScheme = p.resolveColors()
	}
	listview.DefaultPainter{}.PaintItemBackground(canvas, ips)
}

func (p fluentListViewPainter) PaintSelection(canvas widget.Canvas, ips listview.ItemPaintState) {
	if ips.Bounds.IsEmpty() || !ips.Selected {
		return
	}
	if ips.ColorScheme == (listview.ListColorScheme{}) {
		ips.ColorScheme = p.resolveColors()
	}
	listview.DefaultPainter{}.PaintSelection(canvas, ips)
}

var _ listview.Painter = fluentListViewPainter{}
