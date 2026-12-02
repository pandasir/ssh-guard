//go:build !darwin

package desktopui

func newQuickUnlockPlatform() quickUnlockPlatform { return nil }
