package desktopui

import "ssh-guard/internal/sshproxy"

// A manual SFTP draft belongs to its original connection, even after its
// memory-based review is revoked. Keep no plan or authorization with it.
type returnedMemoryDraft struct {
	editor         *remoteTextEditor
	live           *sshproxy.LiveSession
	epoch, attempt uint64
}

func (a *App) returnMemoryDraft(p *SessionTab) {
	if p == nil || p.repair == nil || p.conn == nil || !a.unlocked || p.closing || p.status != "connected" {
		return
	}
	r := p.repair
	e := r.editor
	if !e.dirty() || e.revision == nil || e.ctx.Err() != nil || e.saving || e.loading || e.review != nil ||
		r.source == nil || len(r.source.live) != 1 {
		return
	}
	target := r.source.live[0]
	if target.epoch != a.unlockEpoch.Load() || target.host.ID != p.host.ID || target.conn != p.conn || target.attempt != p.dialAttempt ||
		target.live == nil || target.live != p.conn.liveSession() || !target.live.TransportOpen() {
		return
	}
	r.editor = nil
	p.returnedDrafts = append(p.returnedDrafts, returnedMemoryDraft{editor: e, live: target.live, epoch: target.epoch, attempt: target.attempt})
	a.resumeMemoryDraft(p)
}

// Wait for any other editor, transfer or modal to finish. Reuse the original
// editor and revision so undo and ordinary save conflict checks still apply.
func (a *App) resumeMemoryDraft(p *SessionTab) {
	if p == nil || len(p.returnedDrafts) == 0 || p != a.activeSessionTab() {
		return
	}
	d := p.returnedDrafts[0]
	if !a.unlocked || p.closing || p.status != "connected" || p.conn == nil ||
		d.epoch != a.unlockEpoch.Load() || d.attempt != p.dialAttempt || p.conn.liveSession() != d.live || !d.live.TransportOpen() {
		p.discardMemoryDrafts()
		return
	}
	if a.hasBlockingModal(p) {
		return
	}
	panel := p.remoteFiles
	if panel == nil {
		panel = &remoteFilePanel{live: d.live}
		p.remoteFiles = panel
	}
	if panel.live != d.live || panel.busy || panel.picking || panel.task != nil || panel.editor != nil {
		return
	}
	p.returnedDrafts[0] = returnedMemoryDraft{}
	p.returnedDrafts = p.returnedDrafts[1:]
	panel.closePreview()
	panel.releaseKeyboardFocus()
	panel.editor = d.editor
	panel.editor.message = a.tr("变更审阅已失效，请核对草稿。", "Change review expired. Check the draft.")
	a.stopPaneMonitor(p)
}

func (p *SessionTab) discardMemoryDrafts() {
	for _, d := range p.returnedDrafts {
		d.editor.release()
	}
	p.returnedDrafts = nil
}
