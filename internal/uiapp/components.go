package uiapp

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

type BadgeTone uint8

const (
	ToneNeutral BadgeTone = iota
	ToneAccent
	ToneSuccess
	ToneWarning
	ToneDanger
)

// Ring returns the theme focus ring color at standard strength.
func focusRing(theme gfx.Theme) gfx.Color {
	return theme.Ring.WithAlpha(0.5)
}

// Interactive decorates a clickable Box with hover, press and focus looks.
func Interactive(box ui.Box, theme gfx.Theme) ui.Box {
	return box.Transition().
		Hover(ui.Look{}.Background(theme.Hover)).
		Pressed(ui.Look{}.Background(theme.Muted)).
		Focus(ui.Look{}.Ring(3, focusRing(theme)))
}

// Badge paints a compact rounded status pill using theme colors.
func Badge(theme gfx.Theme, tone BadgeTone, label string) ui.Box {
	bg, fg := theme.Secondary, theme.SecondaryForeground
	switch tone {
	case ToneAccent:
		bg, fg = theme.Primary, theme.PrimaryForeground
	case ToneSuccess:
		bg, fg = theme.Success.WithAlpha(0.14), theme.Success
	case ToneWarning:
		w := theme.WarningColor()
		bg, fg = w.WithAlpha(0.15), w
	case ToneDanger:
		bg, fg = theme.Danger.WithAlpha(0.14), theme.Danger
	}
	return ui.Text(label).
		FontSize(theme.Metrics.FontSizeS).
		Weight(gfx.WeightMedium).
		Color(fg).
		Background(bg).
		PadX(8).
		PadY(2).
		Radius(gfx.RadiusFull).
		Shrink(0)
}

// StatCard paints a KPI tile with a top gradient accent bar.
func StatCard(theme gfx.Theme, label, value, sub string, from, to gfx.Color) ui.Box {
	card := ui.Column().Grow(1).Pad(16).Gap(4).
		Radius(theme.Metrics.RadiusSurface).
		Background(theme.Card).
		Border(1, theme.Border).
		Shadow(gfx.ShadowXS)
	return card.Children(func() {
		ui.Row().Height(4).Width(28).Radius(2).Gradient(ui.ToRight, from, to).MarginBottom(4)
		ui.Text(label).Muted().FontSize(theme.Metrics.FontSizeS)
		ui.Text(value).FontSize(theme.Metrics.ScaledText(22)).Weight(gfx.WeightSemibold).Ellipsis()
		if sub != "" {
			ui.Text(sub).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
		}
	})
}

// CardSurface paints a standard bordered surface card with consistent padding.
func CardSurface(theme gfx.Theme, content func()) ui.Box {
	return ui.Column().FillWidth().Pad(16).Gap(12).
		Radius(theme.Metrics.RadiusSurface).
		Background(theme.Card).
		Border(1, theme.Border).
		Shadow(gfx.ShadowXS).
		Children(content)
}

// SectionHeader renders a page title and brief subtitle.
func SectionHeader(theme gfx.Theme, title, subtitle string) {
	ui.Column().FillWidth().Gap(4).Children(func() {
		ui.Text(title).FontSize(theme.Metrics.ScaledText(22)).Weight(gfx.WeightSemibold)
		ui.Text(subtitle).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
	})
}

// NoticeBanner renders a subtle tinted info/warning banner.
func NoticeBanner(theme gfx.Theme, tone BadgeTone, message string, actionLabel string, onAction func()) {
	NoticeBannerState(theme, tone, message, actionLabel, false, onAction)
}

// NoticeBannerState renders a tinted banner with an optional disabled state on the action button.
func NoticeBannerState(theme gfx.Theme, tone BadgeTone, message string, actionLabel string, actionDisabled bool, onAction func()) {
	accent := theme.InfoColor()
	switch tone {
	case ToneSuccess:
		accent = theme.Success
	case ToneWarning:
		accent = theme.WarningColor()
	case ToneDanger:
		accent = theme.Danger
	}
	ui.Row().FillWidth().PadX(12).PadY(8).Gap(12).Items(ui.Center).
		Radius(theme.Metrics.RadiusControl).
		Background(accent.WithAlpha(0.10)).
		Border(1, accent.WithAlpha(0.32)).
		Children(func() {
			ui.Paragraph(message, 2).Grow(1).FontSize(theme.Metrics.FontSizeS).Color(theme.Foreground)
			if actionLabel != "" && onAction != nil {
				btn := ui.Button(actionLabel).Outline().Shrink(0)
				if actionDisabled {
					btn = btn.Disabled(true)
				}
				if btn.Clicked() && !actionDisabled {
					onAction()
				}
			}
		})
}

// EmptyState paints a clean empty-list callout.
func EmptyState(theme gfx.Theme, title, desc string) {
	ui.Column().FillWidth().PadY(24).PadX(16).Center().Gap(4).
		Radius(theme.Metrics.RadiusControl).
		Background(theme.Muted.WithAlpha(0.35)).
		Children(func() {
			ui.Text(title).Weight(gfx.WeightMedium)
			ui.Text(desc).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
		})
}

// NavItem paints a sidebar navigation button.
func NavItem(theme gfx.Theme, key, label, hint string, active bool) ui.Box {
	ui.Key(key)
	row := ui.Row().FillWidth().PadX(12).PadY(8).Gap(8).Items(ui.Center).
		Radius(theme.Metrics.RadiusControl).
		Hit(ui.ID(), label)
	if active {
		row.Background(theme.Primary.WithAlpha(0.12))
	} else {
		row = Interactive(row, theme)
	}
	return row.Children(func() {
		barColor := gfx.Color{}
		if active {
			barColor = theme.Primary
		}
		ui.Row().Width(4).Height(16).Radius(2).Background(barColor).Shrink(0)
		ui.Column().Grow(1).Gap(2).Children(func() {
			t := ui.Text(label).Weight(gfx.WeightMedium).Ellipsis()
			if active {
				t.Color(theme.Primary)
			}
			if hint != "" {
				ui.Text(hint).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
			}
		})
	})
}

// ProgressRow renders a labeled horizontal progress bar with optional cancel button.
// Passing a negative frac renders an indeterminate sliding bar.
func ProgressRow(theme gfx.Theme, phase, detail string, frac float32, onCancel func()) {
	ui.Column().FillWidth().Pad(12).Gap(8).
		Radius(theme.Metrics.RadiusControl).
		Background(theme.Muted.WithAlpha(0.5)).
		Border(1, theme.Border).
		Children(func() {
			ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Spinner().Shrink(0)
				ui.Text(phase).Weight(gfx.WeightMedium).Shrink(0)
				ui.Text(detail).Muted().FontSize(theme.Metrics.FontSizeS).Grow(1).Ellipsis()
				if onCancel != nil {
					if ui.Button("取消").Outline().Shrink(0).Clicked() {
						onCancel()
					}
				}
			})
			if frac < 0 {
				ui.Progress(0).Indeterminate().FillWidth().Height(8).Label(phase)
			} else {
				if frac > 1 {
					frac = 1
				}
				ui.Progress(frac).FillWidth().Height(8).Label(phase)
			}
		})
}
