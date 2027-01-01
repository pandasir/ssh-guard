package desktopui

import (
	"github.com/egoist/mygo/ui"
)

// Select the palette from the view's theme. Independent windows and headless
// views can draw different appearances without changing shared color state.
type desktopColors struct {
	CanvasBg, SidebarBg, TopBarBg, CardBg, CardBgHover             ui.Color
	ModalBg, InputBg, SurfaceBtn, SurfaceBtnHover, SurfaceBtnPress ui.Color
	Divider, Border, BorderStrong                                  ui.Color
	TextPrimary, TextSecondary, TextMuted, TextDim                 ui.Color
	Accent, AccentLight, AccentDark, AccentText, Selection         ui.Color
	Success, SuccessBg, SuccessBorder                              ui.Color
	Warn, WarnBg, WarnBorder                                       ui.Color
	Danger, DangerDot, DangerBg, DangerBgHov, DangerBorder         ui.Color
}

var darkColors = desktopColors{
	CanvasBg:        ui.Hex("#15191F"),
	SidebarBg:       ui.Hex("#1C2129"),
	TopBarBg:        ui.Hex("#1D232B"),
	CardBg:          ui.Hex("#202630"),
	CardBgHover:     ui.Hex("#272E38"),
	ModalBg:         ui.Hex("#222832"),
	InputBg:         ui.Hex("#161A21"),
	SurfaceBtn:      ui.Hex("#2D343E"),
	SurfaceBtnHover: ui.Hex("#38424F"),
	SurfaceBtnPress: ui.Hex("#262D37"),
	Divider:         ui.Hex("#2B323C"),
	Border:          ui.Hex("#343D48"),
	BorderStrong:    ui.Hex("#465261"),
	TextPrimary:     ui.Hex("#EAF0F7"),
	TextSecondary:   ui.Hex("#C3CDDA"),
	TextMuted:       ui.Hex("#A3B0C1"),
	TextDim:         ui.Hex("#8796AA"),
	Accent:          ui.Hex("#087A69"),
	AccentLight:     ui.Hex("#0C8A77"),
	AccentDark:      ui.Hex("#056255"),
	AccentText:      ui.Hex("#84BDFF"),
	Selection:       ui.RGBA(76, 157, 255, 0.20),
	Success:         ui.Hex("#67DEC0"),
	SuccessBg:       ui.RGBA(91, 210, 182, 0.12),
	SuccessBorder:   ui.RGBA(91, 210, 182, 0.55),
	Warn:            ui.Hex("#FFC16D"),
	WarnBg:          ui.RGBA(255, 165, 56, 0.13),
	WarnBorder:      ui.RGBA(255, 165, 56, 0.45),
	Danger:          ui.Hex("#FF9393"),
	DangerDot:       ui.Hex("#FF706D"),
	DangerBg:        ui.RGBA(255, 92, 90, 0.12),
	DangerBgHov:     ui.RGBA(255, 92, 90, 0.21),
	DangerBorder:    ui.RGBA(255, 92, 90, 0.42),
}

var lightColors = desktopColors{
	CanvasBg:        ui.Hex("#EDF1F6"),
	SidebarBg:       ui.Hex("#E8EDF4"),
	TopBarBg:        ui.Hex("#F7F9FC"),
	CardBg:          ui.Hex("#F6F8FB"),
	CardBgHover:     ui.Hex("#DCE4EF"),
	ModalBg:         ui.Hex("#F9FAFC"),
	InputBg:         ui.Hex("#FFFFFF"),
	SurfaceBtn:      ui.Hex("#FFFFFF"),
	SurfaceBtnHover: ui.Hex("#DEE6F0"),
	SurfaceBtnPress: ui.Hex("#CED9E9"),
	Divider:         ui.Hex("#D4DBE5"),
	Border:          ui.Hex("#CCD4DE"),
	BorderStrong:    ui.Hex("#BEC9D6"),
	TextPrimary:     ui.Hex("#1C2738"),
	TextSecondary:   ui.Hex("#364359"),
	TextMuted:       ui.Hex("#55637A"),
	TextDim:         ui.Hex("#627086"),
	Accent:          ui.Hex("#0966D6"),
	AccentLight:     ui.Hex("#1274E1"),
	AccentDark:      ui.Hex("#0754B3"),
	AccentText:      ui.Hex("#045ABA"),
	Selection:       ui.RGBA(41, 128, 255, 0.15),
	Success:         ui.Hex("#057663"),
	SuccessBg:       ui.RGBA(0, 139, 114, 0.1),
	SuccessBorder:   ui.RGBA(0, 139, 114, 0.52),
	Warn:            ui.Hex("#995203"),
	WarnBg:          ui.RGBA(227, 128, 6, 0.1),
	WarnBorder:      ui.RGBA(200, 113, 8, 0.48),
	Danger:          ui.Hex("#AC252C"),
	DangerDot:       ui.Hex("#DE3C40"),
	DangerBg:        ui.RGBA(215, 49, 54, 0.08),
	DangerBgHov:     ui.RGBA(215, 49, 54, 0.14),
	DangerBorder:    ui.RGBA(215, 49, 54, 0.4),
}

func colors(c *ui.Context) *desktopColors {
	if c.Theme().Dark {
		return &darkColors
	}
	return &lightColors
}

func newDesktopTheme(light bool) *ui.Theme {
	base, palette := ui.DarkTheme(), &darkColors
	if light {
		base, palette = ui.LightTheme(), &lightColors
	}
	t := base.WithAccent(palette.Accent)
	t.Background = palette.CanvasBg
	t.Surface = palette.InputBg
	t.SurfaceHover = palette.SurfaceBtnHover
	t.SurfacePressed = palette.SurfaceBtnPress
	t.Border = palette.BorderStrong
	t.Text = palette.TextPrimary
	t.TextMuted = palette.TextMuted
	t.AccentHover = palette.AccentLight
	t.AccentPressed = palette.AccentDark
	t.AccentText = ui.Hex("#ffffff")
	t.Danger = palette.Danger
	t.Warning = palette.Warn
	t.Success = palette.Success
	t.Inverse = palette.TextPrimary
	t.InverseText = palette.CanvasBg
	t.Radius = 6
	t.FontSize = 13
	return t
}

// Static vector icons parsed once at package initialization (zero per-frame allocation).
var (
	iconFingerprintSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 10a2 2 0 0 0-2 2c0 1.02-.1 2.51-.26 4"/><path d="M14 13.12c0 2.38 0 6.38-1 8.88"/><path d="M17.29 21.02c.12-.6.43-2.3.5-3.02"/><path d="M2 12a10 10 0 0 1 18-6"/><path d="M2 16h.01"/><path d="M21.8 16c.2-2 .131-5.354 0-6"/><path d="M5 19.5C5.5 18 6 15 6 12a6 6 0 0 1 .34-2"/><path d="M8.65 22c.21-.66.45-1.32.57-2"/><path d="M9 6.8a6 6 0 0 1 9 5.2v2"/></svg>`))

	iconLockSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="11" width="16" height="10" rx="2.5"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/><circle cx="12" cy="16" r="1.2" fill="currentColor" stroke="none"/></svg>`))

	iconShieldLockSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/><rect x="9" y="11" width="6" height="5" rx="1"/><path d="M10.5 11V9.5a1.5 1.5 0 0 1 3 0V11"/></svg>`))

	// SFTP drawer vector icons (parsed once at package init, zero per-frame allocation).
	iconFolderSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6.5A2.5 2.5 0 0 1 5.5 4h4.2l2 2.4h6.8A2.5 2.5 0 0 1 21 8.9v8.6a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 17.5z"/></svg>`))

	iconFileSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6.5A2.5 2.5 0 0 0 4 4.5v15A2.5 2.5 0 0 0 6.5 22h11a2.5 2.5 0 0 0 2.5-2.5V8z"/><path d="M14 2v6h6"/></svg>`))

	iconSymlinkSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M10 13a5 5 0 0 0 7.07 0l2.83-2.83a5 5 0 0 0-7.07-7.07L11 4.93"/><path d="M14 11a5 5 0 0 0-7.07 0L4.1 13.83a5 5 0 0 0 7.07 7.07L13 19.07"/></svg>`))

	iconSpecialFileSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 8v4"/><path d="M12 16h.01"/></svg>`))

	iconUploadSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg>`))

	iconDownloadSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>`))

	iconNewFolderSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6.5A2.5 2.5 0 0 1 5.5 4h4.2l2 2.4h6.8A2.5 2.5 0 0 1 21 8.9v8.6a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 17.5z"/><line x1="12" y1="11" x2="12" y2="16"/><line x1="9.5" y1="13.5" x2="14.5" y2="13.5"/></svg>`))

	iconRefreshSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><polyline points="21 3 21 9 15 9"/></svg>`))

	iconHomeSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 10.5 12 3l9 7.5"/><path d="M5 9.5V20a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V9.5"/></svg>`))

	iconParentDirSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><polyline points="18 15 12 9 6 15"/></svg>`))

	iconRenameSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>`))

	iconCopySVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>`))

	iconEditPathSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M17 3a2.83 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z"/></svg>`))

	// Compact sidebar host list icons.
	iconMoreSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" stroke="none"><circle cx="5" cy="12" r="2"/><circle cx="12" cy="12" r="2"/><circle cx="19" cy="12" r="2"/></svg>`))

	iconChevronDownSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="6 9 12 15 18 9"/></svg>`))

	iconChevronRightSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="9 6 15 12 9 18"/></svg>`))

	iconKeySVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="7.5" cy="15.5" r="4.5"/><path d="m21 2-9.6 9.6"/><path d="m15.5 7.5 3 3L22 7l-3-3"/></svg>`))

	iconJumpSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><polyline points="16 3 21 3 21 8"/><line x1="4" y1="20" x2="21" y2="3"/><polyline points="21 16 21 21 16 21"/><line x1="15" y1="15" x2="21" y2="21"/><line x1="4" y1="4" x2="9" y2="9"/></svg>`))

	iconSplitRightSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><line x1="12" y1="4" x2="12" y2="20"/></svg>`))

	iconSplitDownSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><line x1="3" y1="12" x2="21" y2="12"/></svg>`))

	iconFollowSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M12 2v4"/><path d="M12 18v4"/><path d="M2 12h4"/><path d="M18 12h4"/></svg>`))
)

// Primary actions share a solid accent across dialogs and the workspace.
func glowPrimaryButton(c *ui.Context, label string, padV, padH float32) ui.Element {
	palette := colors(c)
	btn := ui.ButtonBase(c).Label(label).Padding(padV, padH).Radius(6).Cursor(ui.CursorPointer)
	bg := palette.Accent
	if btn.Pressed() {
		bg = palette.AccentDark
	} else if btn.Hovered() {
		bg = palette.AccentLight
	}
	btn.Background(bg).Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(ui.Hex("#ffffff")).SingleLine()
	})
	return btn
}

func subtleButton(c *ui.Context, label string, padV, padH float32) ui.Element {
	palette := colors(c)
	btn := ui.ButtonBase(c).Label(label).Padding(padV, padH).Radius(6).Cursor(ui.CursorPointer)
	bg := palette.SurfaceBtn
	if btn.Pressed() {
		bg = palette.SurfaceBtnPress
	} else if btn.Hovered() {
		bg = palette.SurfaceBtnHover
	}
	btn.Background(bg).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(palette.TextPrimary).SingleLine()
	})
	return btn
}

// dangerActionButton renders a subtle crimson-tinted destructive button.
func dangerActionButton(c *ui.Context, label string, padV, padH float32) ui.Element {
	palette := colors(c)
	btn := ui.ButtonBase(c).Label(label).Padding(padV, padH).Radius(6).Cursor(ui.CursorPointer)
	bg := palette.DangerBg
	border := palette.DangerBorder
	txt := palette.Danger
	if btn.Pressed() {
		bg = ui.RGBA(255, 69, 58, 0.28)
	} else if btn.Hovered() {
		bg = palette.DangerBgHov
		border = ui.RGBA(255, 69, 58, 0.55)
	}
	btn.Background(bg).Border(1, border).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(txt).SingleLine()
	})
	return btn
}

// applyDisabledButton applies consistent visual dimming and cursor reset when disabled.
func applyDisabledButton(btn ui.Element, disabled bool) ui.Element {
	if disabled {
		return btn.Disabled(true).Opacity(0.45).Cursor(ui.CursorDefault)
	}
	return btn
}

// styleModalPanel applies the same elevated surface to native dialogs.
func styleModalPanel(c *ui.Context, backdrop, panel ui.Element, w float32) {
	backdrop.Background(ui.RGBA(0, 0, 0, 0.48))
	panel.Width(w).Padding(22).Gap(12).Radius(12).
		Background(colors(c).ModalBg).Border(1, colors(c).BorderStrong).
		Shadow(0, 14, 40, 0, ui.RGBA(0, 0, 0, 0.42))
}

// modalHeader renders a consistent modal title row with a compact close button.
func modalHeader(c *ui.Context, title string, onClose func(), closeDisabled ...bool) {
	dialogTitle(c, title, "关闭", onClose, closeDisabled...)
}

func (a *App) modalHeader(c *ui.Context, title string, onClose func()) {
	dialogTitle(c, title, a.tr("关闭", "Close"), onClose)
}

func dialogTitle(c *ui.Context, title, closeLabel string, onClose func(), closeDisabled ...bool) {
	disabled := len(closeDisabled) > 0 && closeDisabled[0]
	ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(16).Bold().TextColor(colors(c).TextPrimary).SingleLine().Shrink(1)
		if onClose != nil {
			if applyDisabledButton(subtleButton(c, "×", 2, 8).Label(closeLabel).Tooltip(closeLabel), disabled).Clicked() {
				onClose()
			}
		}
	})
}

// errorBanner renders a consistent styled inline danger message box.
func errorBanner(c *ui.Context, msg string) {
	palette := colors(c)
	if msg == "" {
		return
	}
	ui.Box(c).Padding(8, 10).Radius(6).
		Background(palette.DangerBg).Border(1, palette.DangerBorder).
		Children(func() {
			ui.Text(c, msg).FontSize(12).TextColor(palette.Danger)
		})
}

// iconToolButton renders a compact square icon-only button for toolbars and row hover actions.
func iconToolButton(c *ui.Context, icon *ui.SVG, label string, active bool, disabled ...bool) ui.Element {
	return iconToolButtonWithTip(c, icon, label, label, active, disabled...)
}

// MyGo draws a new overlay on each Tooltip call. Attach only one tip even
// when the tooltip includes a shortcut or extra details for the action.
func iconToolButtonWithTip(c *ui.Context, icon *ui.SVG, label, tip string, active bool, disabled ...bool) ui.Element {
	palette := colors(c)
	isDisabled := len(disabled) > 0 && disabled[0]
	btn := ui.ButtonBase(c).Label(label).Tooltip(tip).Size(26, 26).Center().Radius(6)
	fg := palette.TextSecondary
	if isDisabled {
		applyDisabledButton(btn, true)
	} else {
		btn.Cursor(ui.CursorPointer)
		switch {
		case active:
			btn.Background(palette.Selection)
			fg = palette.AccentText
		case btn.Pressed():
			btn.Background(palette.SurfaceBtnPress)
			fg = palette.TextPrimary
		case btn.Hovered():
			btn.Background(palette.SurfaceBtnHover)
			fg = palette.TextPrimary
		}
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(fg)
	})
	return btn
}
