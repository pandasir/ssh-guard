package desktopui

import (
	"context"
	"errors"
	"slices"
	"strings"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
)

// A tree lives only while the vault is unlocked. Only explicit local choices
// (bookmarks, aliases and manual targets) survive a new SSH menu session.
type jumpServerTree struct {
	host      store.Host
	bookmarks []store.JumpServerBookmark
	assets    []sshproxy.JumpServerAsset
	rows      []jumpAssetRow
	filter    string
	filtered  []jumpAssetRow
	expanded  bool
	collapsed map[string]bool
	loaded    bool
	load      *jumpServerLoad
	loadError string
	reveal    bool
}

type jumpServerLoad struct {
	hostID          int64
	cancel          context.CancelFunc
	hardwareWaiting bool
}

type jumpAssetRow struct {
	asset       sshproxy.JumpServerAsset
	bookmark    store.JumpServerBookmark
	unavailable bool
	label       string
}

func (r jumpAssetRow) name() string {
	if r.bookmark.Alias != "" {
		return r.bookmark.Alias
	}
	if r.asset.Name != "" {
		return r.asset.Name
	}
	return r.asset.Address
}

func (r jumpAssetRow) matches(query string) bool {
	return query == "" || strings.Contains(strings.ToLower(r.bookmark.Alias), query) ||
		strings.Contains(strings.ToLower(r.asset.Address), query) || strings.Contains(strings.ToLower(r.asset.Name), query) ||
		strings.Contains(strings.ToLower(r.asset.Group), query)
}

func (tree *jumpServerTree) visibleAssets(query string) []jumpAssetRow {
	if tree == nil {
		return nil
	}
	if query == "" {
		return tree.rows
	}
	if tree.filter != query {
		tree.filter = query
		tree.filtered = tree.filtered[:0]
		for _, row := range tree.rows {
			if row.matches(query) {
				tree.filtered = append(tree.filtered, row)
			}
		}
	}
	return tree.filtered
}

func (tree *jumpServerTree) sameHost(h *store.Host) bool {
	return h != nil && h.IsJumpServer && tree.host.ID == h.ID && tree.host.Address == h.Address &&
		tree.host.Port == h.Port && tree.host.Username == h.Username
}

func (a *App) syncJumpServers(bookmarks []store.JumpServerBookmark) {
	trees := make(map[int64]*jumpServerTree)
	for _, h := range a.hosts {
		if !h.IsJumpServer {
			continue
		}
		tree := a.jumpServers[h.ID]
		if tree == nil || !tree.sameHost(&h) {
			tree = &jumpServerTree{collapsed: make(map[string]bool)}
		}
		tree.host = h
		tree.bookmarks = nil
		trees[h.ID] = tree
	}
	for id, old := range a.jumpServers {
		if trees[id] != old {
			a.cancelJumpServerLoad(old)
		}
	}
	a.jumpServers = trees
	for _, b := range bookmarks {
		if tree := trees[b.BastionID]; tree != nil {
			tree.bookmarks = append(tree.bookmarks, b)
		}
	}
	for _, tree := range trees {
		tree.rebuildRows()
	}
}

func (a *App) hasJumpServerBookmarks(id int64) bool {
	tree := a.jumpServers[id]
	return tree != nil && len(tree.bookmarks) > 0
}

func (tree *jumpServerTree) bookmarkForAsset(asset sshproxy.JumpServerAsset) store.JumpServerBookmark {
	for _, r := range tree.rows {
		if r.asset == asset {
			return r.bookmark
		}
	}
	return store.JumpServerBookmark{BastionID: tree.host.ID, Name: asset.Name, Address: asset.Address, Group: asset.Group}
}

func bookmarkedAsset(b store.JumpServerBookmark) sshproxy.JumpServerAsset {
	return sshproxy.JumpServerAsset{Name: b.Name, Address: b.Address, Group: b.Group}
}

// A menu's numeric IDs change on every page. Match only stable fields. A
// manual address can share a row with exactly one matching discovered asset.
func (tree *jumpServerTree) rebuildRows() {
	rows := make([]jumpAssetRow, 0, len(tree.assets)+len(tree.bookmarks))
	byKey := make(map[sshproxy.JumpServerAsset]int, len(tree.assets))
	unique := make(map[string]int, len(tree.assets))
	for _, asset := range tree.assets {
		if _, exists := byKey[asset]; exists {
			continue
		}
		byKey[asset] = len(rows)
		for _, word := range []string{asset.Name, asset.Address} {
			if prev, exists := unique[word]; exists && prev != len(rows) {
				unique[word] = -1
			} else {
				unique[word] = len(rows)
			}
		}
		rows = append(rows, jumpAssetRow{asset: asset, bookmark: store.JumpServerBookmark{
			BastionID: tree.host.ID, Name: asset.Name, Address: asset.Address, Group: asset.Group,
		}})
	}
	// Bind exact saved pairs first. A separate manual name or address
	// that would collide with a saved pair keeps its own editable row.
	bound := make(map[int]bool, len(tree.bookmarks))
	for _, b := range tree.bookmarks {
		if idx, ok := byKey[bookmarkedAsset(b)]; ok {
			rows[idx].bookmark = b
			bound[idx] = true
		}
	}
	for _, b := range tree.bookmarks {
		asset := bookmarkedAsset(b)
		if _, ok := byKey[asset]; ok {
			continue
		}
		if idx, ok := unique[b.Address]; b.Name == "" && ok && idx >= 0 && !bound[idx] {
			rows[idx].bookmark = b
			bound[idx] = true
			continue
		}
		// A refresh can remove an asset or reveal that an address was reused.
		// Keep a missing favorite removable without silently retargeting it.
		if b.Manual || b.Favorite {
			rows = append(rows, jumpAssetRow{bookmark: b, unavailable: tree.loaded && !b.Manual, asset: asset})
		}
	}
	names := make(map[string]int, len(rows))
	type endpoint struct{ label, address string }
	endpoints := make(map[endpoint]int, len(rows))
	for i := range rows {
		rows[i].label = rows[i].name()
		names[rows[i].label]++
		endpoints[endpoint{rows[i].label, rows[i].asset.Address}]++
	}
	for i := range rows {
		row := &rows[i]
		if endpoints[endpoint{row.label, row.asset.Address}] > 1 && row.asset.Group != "" {
			row.label += " · " + row.asset.Group
		} else if names[row.label] > 1 {
			row.label += " · " + row.asset.Address
		}
	}
	slices.SortStableFunc(rows, func(x, y jumpAssetRow) int {
		if cmp := strings.Compare(x.asset.Group, y.asset.Group); cmp != 0 {
			return cmp
		}
		return strings.Compare(x.label, y.label)
	})
	tree.rows = rows
	tree.filtered, tree.filter = nil, ""
}

func (a *App) clearJumpServers() {
	for _, tree := range a.jumpServers {
		a.cancelJumpServerLoad(tree)
	}
	a.jumpServers = nil
	a.jumpEditor = nil
}

func (a *App) invalidateJumpServerAssets(id int64) {
	for _, tree := range a.jumpServers {
		if tree.host.ID == id || slices.Contains(tree.host.JumpIDs, id) {
			a.cancelJumpServerLoad(tree)
			delete(a.jumpServers, tree.host.ID)
		}
	}
}

func (a *App) cancelJumpServerLoad(tree *jumpServerTree) {
	if req := tree.load; req != nil {
		tree.load = nil
		req.cancel()
		a.removeJumpAuth(req)
		a.removeTofuForLoad(req)
	}
}

func (a *App) currentJumpServerLoad(req *jumpServerLoad) bool {
	tree := a.jumpServers[req.hostID]
	return a.unlocked && tree != nil && tree.load == req
}

func (a *App) openJumpServerAssets(id int64) {
	tree := a.jumpServers[id]
	if !a.unlocked || tree == nil {
		return
	}
	a.showHostInventory()
	a.resetInventoryFilters()
	delete(a.collapsedGroups, tree.host.GroupID)
	a.sidebar.selectedHost = id
	a.sidebar.selectedAsset = jumpAssetKey{}
	tree.reveal = true
	a.refreshJumpServer(tree)
}

func (a *App) currentJumpServer(tree *jumpServerTree) (*store.Host, error) {
	if !a.unlocked || tree == nil || tree != a.jumpServers[tree.host.ID] {
		return nil, store.ErrNotFound
	}
	h, err := a.store.GetHost(tree.host.ID)
	if err != nil {
		return nil, err
	}
	if !tree.sameHost(h) || !canConnectHost(h) {
		return nil, errors.New(a.tr("堡垒机配置已更改，请重新选择", "Bastion configuration changed. Select it again."))
	}
	return h, nil
}

func (a *App) refreshJumpServer(tree *jumpServerTree) {
	if tree.load != nil || !a.unlocked {
		return
	}
	a.touchActivity()
	tree.expanded = true
	host, err := a.currentJumpServer(tree)
	if err != nil {
		tree.loadError = err.Error()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	req := &jumpServerLoad{hostID: host.ID, cancel: cancel}
	tree.load, tree.loadError = req, ""
	epoch := a.unlockEpoch.Load()
	cfg := sshproxy.BridgeConfig{
		Host: host, Store: a.store, Vault: a.vault, ClientIP: "desktop-local", JumpPool: a.jumpPool, DialConn: a.dialConnFn,
		OnChallenge: func(ctx context.Context, challenge sshproxy.AuthChallenge) ([]string, error) {
			return a.waitForAuthDialog(ctx, 0, 0, &authChallengeDialog{load: req, challenge: challenge})
		},
		OnHardwareSign: func(_ string, waiting bool) {
			go a.runUIEpoch(epoch, func() {
				if a.currentJumpServerLoad(req) {
					req.hardwareWaiting = waiting
				}
			})
		},
	}
	// The worker releases its transport before dispatching to the UI. Locking
	// the vault can therefore wait for it while holding the UI thread.
	a.teardownWG.Add(1)
	go func() {
		assets, err := sshproxy.ListJumpServerAssets(ctx, cfg)
		cancel()
		a.teardownWG.Done()
		a.runUIEpoch(epoch, func() {
			if !a.currentJumpServerLoad(req) {
				return
			}
			if item := tofuForError(err); item != nil {
				item.load = req
				a.enqueueTofu(item)
				return
			}
			tree.load = nil
			if err != nil {
				tree.loadError = err.Error()
				return
			}
			tree.assets, tree.loaded = assets, true
			tree.rebuildRows()
		})
	}()
}

func (a *App) connectJumpAsset(tree *jumpServerTree, row jumpAssetRow) {
	if row.unavailable {
		return
	}
	bastion, err := a.currentJumpServer(tree)
	if err == nil {
		err = a.openJumpAsset(*bastion, row)
	}
	if err != nil {
		a.pushToast(a.tr("连接失败", "Connection failed"), err.Error(), "error")
	}
}

func (a *App) openJumpAsset(bastion store.Host, row jumpAssetRow) error {
	target, err := sshproxy.JumpServerAssetHost(bastion, row.asset)
	if err != nil {
		return err
	}
	target.Name = row.name()
	if row.label != "" {
		target.Name = row.label
	}
	return a.openEphemeralHostTab(target, nil)
}
