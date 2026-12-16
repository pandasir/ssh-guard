package desktopui

import "ssh-guard/internal/sshproxy"

// recordingSession returns the connected SSH session of the tab when its
// recorder can be paused, or nil for local tabs, disconnected tabs and hosts
// whose recording was disabled.
func recordingSession(tab *SessionTab) *sshproxy.LiveSession {
	if tab == nil || tab.kind != tabKindSSH || tab.status != "connected" || tab.conn == nil {
		return nil
	}
	live := tab.conn.liveSession()
	if live == nil || !live.RecordingAvailable() {
		return nil
	}
	return live
}

// activeRecordingSession is the active pane variant used by the menu bar.
func (a *App) activeRecordingSession() *sshproxy.LiveSession {
	return recordingSession(a.activeSessionTab())
}

// toggleActiveRecording pauses or resumes capture for the active pane. The
// recorder stays open so a resumed session continues the same encrypted file.
func (a *App) toggleActiveRecording() {
	live := a.activeRecordingSession()
	if live == nil {
		return
	}
	paused := !live.RecordingPaused()
	if !live.SetRecordingPaused(paused) {
		return
	}
	a.touchActivity()
	if paused {
		a.pushToast("已暂停会话录制", "恢复前不会写入新的终端输出", "info")
		return
	}
	a.pushToast("已恢复会话录制", "", "info")
}
