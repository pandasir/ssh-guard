package desktopui

import (
	"fmt"
	goruntime "runtime"
	"strings"

	"github.com/egoist/mygo"
)

const (
	LangZhCN = "zh-CN"
	LangEn   = "en"
)

// normalizeLanguage maps user or persisted locale identifiers to a supported UI language.
func normalizeLanguage(lang string) string {
	lower := strings.ToLower(strings.TrimSpace(lang))
	if lower == "en" || strings.HasPrefix(lower, "en-") || strings.HasPrefix(lower, "en_") {
		return LangEn
	}
	return LangZhCN
}

func (a *App) language() string {
	if a.lang == LangEn {
		return LangEn
	}
	return LangZhCN
}

func (a *App) isEnglish() bool {
	return a.lang == LangEn
}

func (a *App) tr(zh, en string) string {
	if a.lang == LangEn {
		return en
	}
	return zh
}

func (a *App) trf(zhFmt, enFmt string, args ...any) string {
	if a.lang == LangEn {
		return fmt.Sprintf(enFmt, args...)
	}
	return fmt.Sprintf(zhFmt, args...)
}

func (a *App) setLanguage(lang string) {
	norm := normalizeLanguage(lang)
	if a.lang == norm {
		return
	}
	a.lang = norm
	a.saveUIPrefs()
	goos := a.platform
	if a.win != nil {
		goos = goruntime.GOOS
	}
	if goos == "" {
		goos = goruntime.GOOS
	}
	if a.appMenu != nil || a.win != nil {
		a.appMenu = a.buildAppMenu(goos)
		a.menuStateReady = false
		a.syncAppMenu()
		if a.win != nil {
			mygo.App.SetMenu(a.appMenu)
		}
	}
}

// paletteShortcut displays the key combination used by this platform.
func (a *App) paletteShortcut(macAccel, otherAccel string) string {
	return menuShortcut(a.platform, macAccel, otherAccel)
}
