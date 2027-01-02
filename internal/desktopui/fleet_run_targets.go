package desktopui

import (
	"context"
	"slices"
	"sync/atomic"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
)

// A saved target either uses the exact selected transport or a dedicated
// background connection. Losing a selected terminal never changes that choice.
type fleetTarget struct {
	alias         string
	host          store.Host
	route         []store.Host
	groupNames    map[int64]string
	keys          map[int64]store.SSHKey
	epoch         uint64
	vaultRevision uint64
	live          *sshproxy.LiveSession
	conn          *TabConn
	attempt       uint64
	sessionID     string
}

func sameFleetHost(first, current store.Host) bool {
	return first.SameSSHRoute(current) && first.Name == current.Name && first.GroupID == current.GroupID &&
		first.AuthType == current.AuthType && first.SSHKeyID == current.SSHKeyID && first.AgentProvider == current.AgentProvider &&
		first.AgentPipe == current.AgentPipe && first.KeyboardInteractive == current.KeyboardInteractive &&
		first.ForwardAgent == current.ForwardAgent && first.PTYJumpConfig == current.PTYJumpConfig && first.RoutePending == current.RoutePending
}

func sameFleetCredentials(first, current store.Host) bool {
	return first.EncSecretDEK == current.EncSecretDEK && first.EncSecretData == current.EncSecretData &&
		first.EncPassDEK == current.EncPassDEK && first.EncPassData == current.EncPassData &&
		first.EncPTYSecretDEK == current.EncPTYSecretDEK && first.EncPTYSecretData == current.EncPTYSecretData &&
		first.EncPTYTOTPDEK == current.EncPTYTOTPDEK && first.EncPTYTOTPData == current.EncPTYTOTPData
}

// A single inventory snapshot also binds the identities behind a batch
// preview. No terminal or inventory outside the requested routes is retained.
func (a *App) fleetInventory(selection []*scriptTarget) (*store.RouteInventory, error) {
	ids := make([]int64, 0, len(selection))
	for _, selected := range selection {
		if selected.selected {
			ids = append(ids, selected.host.ID)
		}
	}
	return a.store.ReadRouteInventory(context.Background(), ids)
}

func (a *App) bindFleetSource(inv *store.RouteInventory, alias string, host store.Host, live *sshproxy.LiveSession) (fleetTarget, error) {
	if !a.unlocked || host.ID <= 0 || alias == "" {
		return fleetTarget{}, sshproxy.ErrDiagnosticInvalid
	}
	revision, err := a.vault.Revision()
	if err != nil {
		return fleetTarget{}, err
	}
	route, err := inv.ResolveRoute(host.ID)
	if err != nil {
		return fleetTarget{}, sshproxy.ErrDiagnosticInvalid
	}
	current := route[len(route)-1]
	// ListHosts omits credential envelopes. Full rows must match both.
	if !sameFleetHost(host, current) || host.KnownHostFP != "" && host.KnownHostFP != current.KnownHostFP ||
		host.EncSecretDEK != "" && !sameFleetCredentials(host, current) {
		return fleetTarget{}, sshproxy.ErrDiagnosticInvalid
	}
	t := fleetTarget{alias: alias, host: current, route: route, epoch: a.unlockEpoch.Load(), vaultRevision: revision, live: live}
	for _, hop := range route {
		if hop.GroupID != 0 {
			if inv.Groups[hop.GroupID] == "" {
				return fleetTarget{}, sshproxy.ErrDiagnosticInvalid
			}
			if t.groupNames == nil {
				t.groupNames = make(map[int64]string)
			}
			t.groupNames[hop.GroupID] = inv.Groups[hop.GroupID]
		}
		if hop.SSHKeyID != 0 {
			key, ok := inv.Keys[hop.SSHKeyID]
			if !ok {
				return fleetTarget{}, sshproxy.ErrDiagnosticInvalid
			}
			if t.keys == nil {
				t.keys = make(map[int64]store.SSHKey)
			}
			t.keys[hop.SSHKeyID] = key
		}
	}
	if live != nil {
		for _, p := range a.tabs {
			if p.host.ID == host.ID && p.conn != nil && !p.closing && p.conn.liveSession() == live {
				t.conn, t.attempt, t.sessionID = p.conn, p.dialAttempt, live.SessionID()
				break
			}
		}
		if t.conn == nil || t.sessionID == "" || supportsBackground(t.host) && !live.MatchesDiagnosticInventory(route, inv) {
			return fleetTarget{}, sshproxy.ErrDiagnosticInvalid
		}
	}
	return t, nil
}

// Only called on the UI thread. Workers use the synchronized transport state.
func (a *App) fleetAttemptCurrent(t *fleetTarget) bool {
	if t.live == nil {
		return true
	}
	return slices.ContainsFunc(a.tabs, func(p *SessionTab) bool {
		return p.conn == t.conn && !p.closing && p.dialAttempt == t.attempt && p.conn.liveSession() == t.live
	})
}

func (a *App) currentFleetRoutes(targets []fleetTarget, inv *store.RouteInventory) bool {
	revision, err := a.vault.Revision()
	if err != nil || len(targets) == 0 {
		return false
	}
	for _, t := range targets {
		if a.unlockEpoch.Load() != t.epoch || revision != t.vaultRevision {
			return false
		}
		route, err := inv.ResolveRoute(t.host.ID)
		if err != nil || len(route) != len(t.route) {
			return false
		}
		for i, hop := range route {
			bound := t.route[i]
			if !sameFleetHost(bound, hop) || !sameFleetCredentials(bound, hop) || bound.KnownHostFP != hop.KnownHostFP || inv.Groups[hop.GroupID] != t.groupNames[hop.GroupID] {
				return false
			}
		}
		for id, key := range t.keys {
			current, ok := inv.Keys[id]
			if !ok || key.Secret != current.Secret || key.Pass != current.Pass || key.Certificate != current.Certificate {
				return false
			}
		}
		if t.live != nil && (t.conn.liveSession() != t.live || t.live.SessionID() != t.sessionID ||
			supportsBackground(t.host) && !t.live.MatchesDiagnosticInventory(route, inv)) {
			return false
		}
	}
	return true
}

// The full check is shared by every item of an immutable task or plan. Only
// inventory changes require re-reading other hosts. The SSH layer still checks
// the exact selected route, credentials and guard before each submission.
type fleetSources struct {
	revoked         atomic.Bool
	comparisons     []*fleetSources
	memory          *store.HostMemory // Set only for a reviewed single-host reference.
	origins         []ai.MemoryMeta
	targets         []fleetTarget
	ids             []int64
	live            []*fleetTarget
	revision        int64
	localComparison bool
	inventory       atomic.Int64
}

func newFleetSources(targets []fleetTarget, revision int64) *fleetSources {
	s := &fleetSources{targets: targets, revision: revision, ids: make([]int64, len(targets))}
	for i := range targets {
		s.ids[i] = targets[i].host.ID
		if targets[i].live != nil {
			s.live = append(s.live, &targets[i])
		}
	}
	return s
}

func (a *App) validateFleetPolicy(ctx context.Context, s *fleetSources) error {
	route := make([]store.Host, 0, len(s.targets))
	for _, target := range s.targets {
		route = append(route, target.route...)
	}
	settings, groups, err := a.store.AISettingsForRoute(ctx, a.vault, route)
	if err != nil || settings.Revision != s.revision || settings.Model == "" {
		return store.ErrAISettingsChanged
	}
	canonical, local, err := ai.NormalizeBaseURL(settings.BaseURL)
	if err != nil || canonical != settings.BaseURL {
		return store.ErrAISettingsChanged
	}
	policy := ai.EffectivePolicy(settings, false, route, groups)
	if policy == ai.Disabled || policy == ai.LocalOnly && !local {
		return store.ErrAISettingsChanged
	}
	return nil
}

func (a *App) verifyFleetSources(ctx context.Context, s *fleetSources) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.revoked.Load() || len(s.targets) == 0 || a.unlockEpoch.Load() != s.targets[0].epoch {
		return sshproxy.ErrDiagnosticInvalid
	}
	for _, source := range s.comparisons {
		if err := a.verifyFleetSources(ctx, source); err != nil {
			return err
		}
		if err := a.validateFleetPolicy(ctx, source); err != nil {
			return err
		}
	}
	cached := s.inventory.Load()
	current, err := a.store.InventoryRevision(ctx)
	if err != nil {
		return err
	}
	if current != cached {
		inv, err := a.store.ReadRouteInventory(ctx, s.ids)
		if err != nil || !a.currentFleetRoutes(s.targets, inv) {
			return sshproxy.ErrDiagnosticInvalid
		}
		if !s.localComparison {
			if err := a.validateFleetPolicy(ctx, s); err != nil {
				return err
			}
		}
		if s.memory != nil && !a.memoryOriginsCurrent(ctx, s) {
			return store.ErrHostMemoryChanged
		}
		// Do not acknowledge a change committed during the full check.
		current, err = a.store.InventoryRevision(ctx)
		if err != nil || current != inv.Revision {
			return sshproxy.ErrDiagnosticInvalid
		}
		s.inventory.CompareAndSwap(cached, inv.Revision)
	}
	if s.memory != nil {
		if len(s.live) != 1 || len(s.targets) != 1 || s.memory.HostID != s.live[0].host.ID {
			return store.ErrHostMemoryChanged
		}
		if err := a.store.CheckHostMemory(ctx, a.vault, *s.memory); err != nil {
			return err
		}
	}
	if err := a.store.CheckAIRevision(ctx, a.vault, s.revision); err != nil {
		return err
	}
	if _, err := a.vault.MetadataAt(s.targets[0].vaultRevision); err != nil {
		return err
	}
	for _, target := range s.live {
		if target.conn.liveSession() != target.live || !target.live.TransportOpen() {
			return sshproxy.ErrDiagnosticInvalid
		}
	}
	return ctx.Err()
}
