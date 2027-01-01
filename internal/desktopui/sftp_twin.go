package desktopui

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ssh-guard/internal/sshproxy"
)

// The right pane is the tab's usual SFTP drawer. The left pane has its own
// location and selection, even if another tab shows that same server.
type twinPaneState struct {
	left                remoteFilePanel
	peerID              int
	peerSession         string
	leftRoot, rightRoot string
}

func (p *remoteFilePanel) twinVisible() bool {
	return p.twin != nil && p.preview == nil
}

func (p *remoteFilePanel) closeTwin() {
	if p.twin != nil && p.twin.left.cancel != nil {
		p.twin.left.cancel()
	}
	p.twin = nil
}

func (a *App) selectTwinPeer(tab *SessionTab, p *remoteFilePanel, peer *SessionTab) {
	if !p.targetFilesAvailable() || !a.remotePanelConnected(tab, p) || p.busy || p.blocksWorkspace() {
		return
	}
	twin := &twinPaneState{}
	dir := ""
	if peer != nil {
		if peer == tab || !peer.supportsSSHChannels() || peer.closing || peer.status != "connected" || peer.conn == nil {
			return
		}
		live := peer.conn.liveSession()
		if live == nil || live.IsPTYJump() || live.TransfersClosed() {
			return
		}
		twin.peerID, twin.peerSession = peer.id, live.SessionID()
		if peer.remoteFiles != nil && peer.remoteFiles.live == live {
			dir = peer.remoteFiles.list.Path
		}
	}
	p.closeTwin()
	p.twin = twin
	a.loadTwinDirectory(tab, p, dir)
}

// Nil plus true means local disk. Never turn a lost SSH peer into a local
// destination or silently bind a pending drag to its replacement session.
func (a *App) twinPeer(twin *twinPaneState) (*sshproxy.LiveSession, bool) {
	if twin == nil {
		return nil, false
	}
	if twin.peerID == 0 {
		return nil, true
	}
	peer := a.findTabByID(twin.peerID)
	if peer == nil || peer.closing || peer.status != "connected" || peer.conn == nil {
		return nil, false
	}
	live := peer.conn.liveSession()
	return live, live != nil && !live.IsPTYJump() && !live.TransfersClosed() && live.SessionID() == twin.peerSession
}

func readTwinDirectory(ctx context.Context, live *sshproxy.LiveSession, name, root string) (sshproxy.RemoteDirectory, error) {
	if live != nil {
		return live.ListRemoteFiles(ctx, name)
	}
	var listing sshproxy.RemoteDirectory
	if name == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return listing, err
		}
		name = home
	}
	if !filepath.IsAbs(name) {
		return listing, os.ErrInvalid
	}
	name = filepath.Clean(name)
	if root == "" {
		root = name
	}
	// A directory selected by browsing the other host must stay beneath the
	// local root chosen when linking panes, including through symlinks.
	dir, err := os.OpenRoot(root)
	if err != nil {
		return listing, err
	}
	defer dir.Close()
	relative, err := filepath.Rel(root, name)
	if err != nil {
		return listing, err
	}
	file, err := dir.Open(relative)
	if err != nil {
		return listing, err
	}
	defer file.Close()
	const limit = 2000
	entries, err := file.Readdir(limit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return listing, err
	}
	listing.Path, listing.Truncated = name, len(entries) > limit
	listing.Entries = entries[:min(len(entries), limit)]
	return listing, ctx.Err()
}

func (t *twinPaneState) linked() bool { return t != nil && t.leftRoot != "" && t.rightRoot != "" }

func (t *twinPaneState) unlink() {
	t.leftRoot, t.rightRoot = "", ""
}

// Map only descendants of the two directories selected by the user. A
// Windows drive, UNC prefix or separator must never come from a server name.
func (t *twinPaneState) counterpart(target string, fromLeft bool) (string, bool) {
	from, to := t.rightRoot, t.leftRoot
	if fromLeft {
		from, to = t.leftRoot, t.rightRoot
	}
	if target == from {
		return to, true
	}
	var relative string
	if fromLeft && t.peerID == 0 {
		rel, err := filepath.Rel(from, target)
		if err != nil || !filepath.IsLocal(rel) {
			return "", false
		}
		relative = filepath.ToSlash(rel)
	} else {
		prefix := strings.TrimSuffix(from, "/") + "/"
		if !strings.HasPrefix(target, prefix) {
			return "", false
		}
		relative = strings.TrimPrefix(target, prefix)
	}
	for _, part := range strings.Split(relative, "/") {
		if sshproxy.ValidateRemoteEntryName(part) != nil {
			return "", false
		}
	}
	if !fromLeft && t.peerID == 0 {
		name, err := filepath.Localize(relative)
		if err != nil {
			return "", false
		}
		return filepath.Join(to, name), true
	}
	return path.Join(to, relative), true
}

func (a *App) loadTwinDirectory(tab *SessionTab, p *remoteFilePanel, target string) {
	twin := p.twin
	if twin == nil || twin.left.busy || !a.remotePanelConnected(tab, p) || p.busy || p.blocksWorkspace() {
		return
	}
	live, ready := a.twinPeer(twin)
	if !ready {
		return
	}
	a.touchActivity()
	left := &twin.left
	left.editingPath = false
	if live == nil && target != "" && !filepath.IsAbs(target) {
		left.status = a.tr("请输入本地绝对路径", "Enter an absolute local path")
		return
	}
	if twin.linked() && target != left.list.Path {
		if right, ok := twin.counterpart(target, true); ok {
			a.loadRemoteFiles(tab, p, right)
			return
		}
		twin.unlink()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	left.cancel, left.busy, left.status = cancel, true, ""
	epoch := a.unlockEpoch.Load()
	go func() {
		listing, err := readTwinDirectory(ctx, live, target, "")
		cancel()
		a.runUIEpoch(epoch, func() {
			if !a.hasRemotePanel(tab, p) || p.twin != twin {
				return
			}
			left.busy, left.cancel = false, nil
			if err != nil {
				left.status = err.Error()
				return
			}
			left.replaceDirectory(listing)
			peer := a.copySession(live)
			if peer == nil || peer.remoteFiles == nil {
				return
			}
			other := peer.remoteFiles
			if other.live == live && other.list.Path == listing.Path && !other.busy && !other.blocksWorkspace() && !other.batchMode && other.preview == nil {
				other.list, other.listGen = listing, other.listGen+1
			}
		})
	}()
}

type twinDrag struct {
	owner             *twinPaneState
	fromLeft          bool
	name              string
	leftGen, rightGen uint64
}

func (p *remoteFilePanel) twinDrag(name string, fromLeft bool) twinDrag {
	return twinDrag{p.twin, fromLeft, name, p.twin.left.listGen, p.listGen}
}

// An empty name is the batch arrow. A drag outside the checked set targets
// only the explicitly dragged row. Both paths use the current visible rows.
func (p *remoteFilePanel) transferSelected(entry fs.FileInfo, name string) bool {
	if !entry.IsDir() && !sshproxy.IsRegularTransferFile(entry) {
		return false
	}
	if p.batchMode && (name == "" || p.batchSelected[name]) {
		return p.batchSelected[entry.Name()]
	}
	return entry.Name() == name
}

func (p *remoteFilePanel) transferNames(name string) []string {
	var names []string
	for _, entry := range p.visibleEntries() {
		if p.transferSelected(entry, name) {
			names = append(names, entry.Name())
		}
	}
	if name != "" && !slices.Contains(names, name) {
		return nil
	}
	slices.Sort(names)
	return names
}

func (a *App) transferTwinSelection(tab *SessionTab, p *remoteFilePanel, drag twinDrag) {
	if !p.targetFilesAvailable() || !p.twinVisible() || p.twin != drag.owner || p.busy || p.blocksWorkspace() || p.picking || p.twin.left.busy ||
		tab != a.activeSessionTab() || !a.remotePanelConnected(tab, p) || p.listGen != drag.rightGen || p.twin.left.listGen != drag.leftGen {
		return
	}
	left, right := &p.twin.left, p
	peer, ready := a.twinPeer(p.twin)
	if !ready || left.list.Path == "" || right.list.Path == "" {
		return
	}
	source, destination := right, left
	sourceLive, destinationLive := p.live, peer
	if drag.fromLeft {
		source, destination = left, right
		sourceLive, destinationLive = peer, p.live
	}
	names := source.transferNames(drag.name)
	if len(names) == 0 {
		return
	}
	if peer != nil {
		a.startRemoteCopy(tab, p, sourceLive, source.list.Path, names, destinationLive, destination.list.Path)
		return
	}
	selection := sshproxy.SFTPBatchSelection{RemoteDir: right.list.Path}
	if drag.fromLeft {
		for _, name := range names {
			if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
				return
			}
			selection.LocalSources = append(selection.LocalSources, filepath.Join(left.list.Path, name))
		}
	} else {
		selection.RemoteNames, selection.LocalDestination = names, left.list.Path
	}
	b := &sftpBatchDialog{open: true, upload: drag.fromLeft, dir: right.list.Path, gen: right.listGen, approved: make(map[string]bool),
		route: source.list.Path + " → " + destination.list.Path}
	p.batch = b
	a.planSFTPBatch(tab, p, b, selection)
}
