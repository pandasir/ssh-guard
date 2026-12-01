package sshproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

const DefaultJumpPoolIdleGrace = 60 * time.Second

// JumpPoolKey uniquely identifies a pooled jump host connection along a specific
// upstream routing chain.
type JumpPoolKey struct {
	HostID    int64
	RouteHash string
}

type jumpPoolEntry struct {
	client    *ssh.Client
	refs      int
	idleTimer *time.Timer
	broken    atomic.Bool
	closeOnce sync.Once
}

func (e *jumpPoolEntry) closeClient() {
	e.closeOnce.Do(func() {
		if e.client != nil {
			_ = e.client.Close()
		}
	})
}

type jumpPoolCall struct {
	done chan struct{}
	err  error
}

// JumpPool maintains an in-memory, reference-counted pool of established jump
// host SSH clients (without creating local control sockets) so multiple target
// sessions through the same 2FA bastion reuse a single jump channel.
type JumpPool struct {
	mu        sync.Mutex
	idleGrace time.Duration
	epoch     uint64
	entries   map[JumpPoolKey]*jumpPoolEntry
	inflight  map[JumpPoolKey]*jumpPoolCall
}

// NewJumpPool creates a new in-memory jump connection pool. If idleGrace <= 0,
// DefaultJumpPoolIdleGrace (60s) is used.
func NewJumpPool(idleGrace time.Duration) *JumpPool {
	if idleGrace <= 0 {
		idleGrace = DefaultJumpPoolIdleGrace
	}
	return &JumpPool{
		idleGrace: idleGrace,
		entries:   make(map[JumpPoolKey]*jumpPoolEntry),
		inflight:  make(map[JumpPoolKey]*jumpPoolCall),
	}
}

// BuildJumpRouteHash hashes the ordered route prefix up to and including the
// jump host so changes in endpoint, credentials, proxy, or ProxyCommand never
// reuse a stale pooled client.
func BuildJumpRouteHash(hops []store.Host) string {
	h := sha256.New()
	for _, hop := range hops {
		fmt.Fprintf(h, "%d|%s|%d|%s|%s|%d|%s|%s|%s|%s|%s|%s|%q|%s|%s\n",
			hop.ID, hop.Address, hop.Port, hop.Username, hop.AuthType,
			hop.SSHKeyID, hop.AgentProvider, hop.AgentPipe,
			hop.ProxyKind, hop.ProxyAddress, hop.RouteMode,
			hop.ProxyCmdBin, hop.ProxyCmdArgs,
			hop.EncSecretData, hop.EncPassData,
		)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Acquire returns a pooled *ssh.Client for key or dials a fresh one using
// dialFn. Concurrent callers for the same key coalesce behind a single dial so
// 2FA challenges are not triggered multiple times.
func (p *JumpPool) Acquire(ctx context.Context, key JumpPoolKey, dialFn func(context.Context) (*ssh.Client, error)) (*ssh.Client, func(), bool, error) {
	if p == nil {
		client, err := dialFn(ctx)
		if err != nil {
			return nil, nil, false, err
		}
		var once sync.Once
		return client, func() { once.Do(func() { _ = client.Close() }) }, false, nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, false, err
		}

		p.mu.Lock()
		if entry, ok := p.entries[key]; ok {
			if !entry.broken.Load() {
				if entry.idleTimer != nil {
					entry.idleTimer.Stop()
					entry.idleTimer = nil
				}
				entry.refs++
				p.mu.Unlock()
				return entry.client, p.makeRelease(key, entry), true, nil
			}
			delete(p.entries, key)
			if entry.idleTimer != nil {
				entry.idleTimer.Stop()
				entry.idleTimer = nil
			}
		}

		if call, ok := p.inflight[key]; ok {
			p.mu.Unlock()
			select {
			case <-call.done:
				if call.err != nil {
					return nil, nil, false, call.err
				}
				continue
			case <-ctx.Done():
				return nil, nil, false, ctx.Err()
			}
		}

		call := &jumpPoolCall{done: make(chan struct{})}
		p.inflight[key] = call
		startEpoch := p.epoch
		p.mu.Unlock()

		client, err := dialFn(ctx)

		p.mu.Lock()
		delete(p.inflight, key)
		call.err = err
		close(call.done)

		if err != nil {
			p.mu.Unlock()
			return nil, nil, false, err
		}
		if p.epoch != startEpoch {
			p.mu.Unlock()
			_ = client.Close()
			return nil, nil, false, errors.New("跳板连接池已重置，请重新连接")
		}

		entry := &jumpPoolEntry{
			client: client,
			refs:   1,
		}
		p.entries[key] = entry
		p.mu.Unlock()

		go p.watchClient(key, entry)
		return entry.client, p.makeRelease(key, entry), false, nil
	}
}

func (p *JumpPool) watchClient(key JumpPoolKey, entry *jumpPoolEntry) {
	_ = entry.client.Wait()
	entry.broken.Store(true)
	p.mu.Lock()
	if cur, ok := p.entries[key]; ok && cur == entry {
		delete(p.entries, key)
		if entry.idleTimer != nil {
			entry.idleTimer.Stop()
			entry.idleTimer = nil
		}
	}
	p.mu.Unlock()
}

func (p *JumpPool) makeRelease(key JumpPoolKey, entry *jumpPoolEntry) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			entry.refs--
			if entry.refs > 0 {
				p.mu.Unlock()
				return
			}
			entry.refs = 0
			cur, inPool := p.entries[key]
			if !inPool || cur != entry || entry.broken.Load() {
				if inPool && cur == entry {
					delete(p.entries, key)
				}
				if entry.idleTimer != nil {
					entry.idleTimer.Stop()
					entry.idleTimer = nil
				}
				p.mu.Unlock()
				entry.closeClient()
				return
			}
			entry.idleTimer = time.AfterFunc(p.idleGrace, func() {
				p.expireIdle(key, entry)
			})
			p.mu.Unlock()
		})
	}
}

func (p *JumpPool) expireIdle(key JumpPoolKey, entry *jumpPoolEntry) {
	p.mu.Lock()
	if cur, ok := p.entries[key]; !ok || cur != entry || entry.refs > 0 {
		p.mu.Unlock()
		return
	}
	delete(p.entries, key)
	entry.idleTimer = nil
	entry.broken.Store(true)
	p.mu.Unlock()
	entry.closeClient()
}

// Evict removes and closes a pooled jump entry immediately (e.g. after keepalive
// failure or explicit host edit/delete).
func (p *JumpPool) Evict(key JumpPoolKey) {
	if p == nil {
		return
	}
	p.mu.Lock()
	entry, ok := p.entries[key]
	if ok {
		delete(p.entries, key)
		if entry.idleTimer != nil {
			entry.idleTimer.Stop()
			entry.idleTimer = nil
		}
		entry.broken.Store(true)
	}
	p.mu.Unlock()
	if ok {
		entry.closeClient()
	}
}

// EvictHost removes and closes all pooled entries associated with hostID.
func (p *JumpPool) EvictHost(hostID int64) {
	if p == nil || hostID == 0 {
		return
	}
	p.mu.Lock()
	var victims []*jumpPoolEntry
	for k, entry := range p.entries {
		if k.HostID == hostID {
			delete(p.entries, k)
			if entry.idleTimer != nil {
				entry.idleTimer.Stop()
				entry.idleTimer = nil
			}
			entry.broken.Store(true)
			victims = append(victims, entry)
		}
	}
	p.mu.Unlock()
	for _, entry := range victims {
		entry.closeClient()
	}
}

// DrainAll immediately cancels all idle timers, clears the pool, and closes all
// pooled jump connections. Invoked on LockVault and Shutdown.
func (p *JumpPool) DrainAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.epoch++
	victims := make([]*jumpPoolEntry, 0, len(p.entries))
	for k, entry := range p.entries {
		delete(p.entries, k)
		if entry.idleTimer != nil {
			entry.idleTimer.Stop()
			entry.idleTimer = nil
		}
		entry.broken.Store(true)
		victims = append(victims, entry)
	}
	p.mu.Unlock()
	for _, entry := range victims {
		entry.closeClient()
	}
}

// ActiveCount returns the number of currently pooled jump connections.
func (p *JumpPool) ActiveCount() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}
