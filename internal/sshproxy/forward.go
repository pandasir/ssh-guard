package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"ssh-guard/internal/store"
)

type activeForward struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	listener net.Listener
	conns    map[net.Conn]struct{}
}

func ValidateForwardRule(rule store.ForwardRule) error {
	_, err := forwardListenAddress(rule.Listen)
	if err != nil {
		return err
	}
	switch rule.Kind {
	case store.ForwardLocal, store.ForwardRemote:
		if !validTCPAddress(rule.Target) {
			return errors.New("转发目标必须包含主机和端口")
		}
	case store.ForwardDynamic:
		if rule.Target != "" {
			return errors.New("动态转发的目标由 SOCKS5 请求指定")
		}
	default:
		return errors.New("未知转发类型")
	}
	return nil
}

func forwardListenAddress(address string) (*net.TCPAddr, error) {
	host, rawPort, err := net.SplitHostPort(address)
	ip, ipErr := netip.ParseAddr(host)
	port, portErr := strconv.Atoi(rawPort)
	if err != nil || ipErr != nil || !ip.IsLoopback() || ip.Zone() != "" || portErr != nil || port < 0 || port > 65535 {
		return nil, errors.New("监听仅允许回环 IP 和有效端口，例如 127.0.0.1:8080")
	}
	return &net.TCPAddr{IP: ip.Unmap().AsSlice(), Port: port}, nil
}

func (s *LiveSession) StartForward(rule store.ForwardRule) (string, error) {
	if err := ValidateForwardRule(rule); err != nil {
		return "", err
	}
	if rule.ID == 0 || rule.HostID != s.host.ID {
		return "", errors.New("转发规则与当前 SSH 会话不匹配")
	}
	s.forwardMu.Lock()
	if s.forwardClosed || s.forwards[rule.ID] != nil {
		s.forwardMu.Unlock()
		return "", errors.New("会话已断开或该转发规则正在运行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &activeForward{ctx: ctx, cancel: cancel, conns: make(map[net.Conn]struct{})}
	if s.forwards == nil {
		s.forwards = make(map[int64]*activeForward)
	}
	s.forwards[rule.ID] = f
	s.forwardMu.Unlock()

	address, _ := forwardListenAddress(rule.Listen)
	var listener net.Listener
	var err error
	if rule.Kind == store.ForwardRemote {
		listener, err = s.client.ListenTCP(address)
	} else {
		listener, err = (&net.ListenConfig{}).Listen(ctx, "tcp", address.String())
	}
	if err != nil {
		cancel()
		s.removeForward(rule.ID, f)
		return "", fmt.Errorf("无法监听 %s：%w", rule.Listen, err)
	}
	f.mu.Lock()
	if ctx.Err() != nil {
		f.mu.Unlock()
		listener.Close()
		s.removeForward(rule.ID, f)
		return "", ctx.Err()
	}
	f.listener = listener
	f.mu.Unlock()
	go s.serveForward(f, rule, listener)
	return listener.Addr().String(), nil
}

func (s *LiveSession) ActiveForward(ruleID int64) (string, bool) {
	s.forwardMu.Lock()
	f := s.forwards[ruleID]
	s.forwardMu.Unlock()
	if f == nil {
		return "", false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listener != nil && f.ctx.Err() == nil {
		return f.listener.Addr().String(), true
	}
	return "", true
}

// ForwardDone signals listener failure or cancellation independently of the SSH transport.
func (s *LiveSession) ForwardDone(ruleID int64) <-chan struct{} {
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()
	if f := s.forwards[ruleID]; f != nil {
		return f.ctx.Done()
	}
	done := make(chan struct{})
	close(done)
	return done
}

func (s *LiveSession) ActiveForwardCount() int {
	if s == nil {
		return 0
	}
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()
	count := 0
	for _, f := range s.forwards {
		if f != nil {
			count++
		}
	}
	return count
}

func (s *LiveSession) StopForward(ruleID int64) {
	s.forwardMu.Lock()
	f := s.forwards[ruleID]
	s.forwardMu.Unlock()
	if f != nil {
		f.cancel()
		f.closeListener()
		s.removeForward(ruleID, f)
	}
}

func (s *LiveSession) removeForward(ruleID int64, f *activeForward) {
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()
	if s.forwards[ruleID] == f {
		delete(s.forwards, ruleID)
	}
}

func (s *LiveSession) cancelForwards() map[int64]*activeForward {
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()
	s.forwardClosed = true
	forwards := s.forwards
	s.forwards = nil
	for _, f := range forwards {
		f.cancel()
	}
	return forwards
}

func (f *activeForward) closeListener() {
	f.mu.Lock()
	listener, conns := f.listener, f.conns
	f.listener, f.conns = nil, nil
	f.mu.Unlock()
	for conn := range conns {
		conn.Close()
	}
	if listener != nil {
		listener.Close()
	}
}

func (f *activeForward) track(conn net.Conn) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx.Err() != nil || f.conns == nil {
		conn.Close()
		return false
	}
	f.conns[conn] = struct{}{}
	return true
}

func (f *activeForward) untrack(conn net.Conn) {
	f.mu.Lock()
	delete(f.conns, conn)
	f.mu.Unlock()
	conn.Close()
}

func (s *LiveSession) serveForward(f *activeForward, rule store.ForwardRule, listener net.Listener) {
	defer s.removeForward(rule.ID, f)
	defer f.closeListener()
	defer f.cancel()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		if f.track(conn) {
			go s.forwardConnection(f, rule, conn)
		}
	}
}

func (s *LiveSession) forwardConnection(f *activeForward, rule store.ForwardRule, source net.Conn) {
	defer f.untrack(source)
	ctx, cancel := context.WithTimeout(f.ctx, sshDialTimeout)
	defer cancel()
	target := rule.Target
	if rule.Kind == store.ForwardDynamic {
		_ = source.SetDeadline(time.Now().Add(sshDialTimeout))
		var err error
		target, err = readSOCKS5Target(source)
		if err != nil {
			return
		}
	}
	var dest net.Conn
	var err error
	if rule.Kind == store.ForwardRemote {
		dest, err = (&net.Dialer{}).DialContext(ctx, "tcp", target)
	} else {
		dest, err = s.client.DialContext(ctx, "tcp", target)
	}
	if rule.Kind == store.ForwardDynamic {
		code := byte(0)
		if err != nil {
			code = 5
		}
		if replyErr := writeSOCKS5Status(source, code); replyErr != nil && err == nil {
			dest.Close()
			return
		}
		_ = source.SetDeadline(time.Time{})
	}
	if err != nil || !f.track(dest) {
		return
	}
	defer f.untrack(dest)
	cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		copyForward(dest, source)
	}()
	copyForward(source, dest)
	<-done
}

func copyForward(dst, src net.Conn) {
	_, _ = io.Copy(dst, src)
	if halfCloser, ok := dst.(interface{ CloseWrite() error }); ok {
		_ = halfCloser.CloseWrite()
	} else {
		_ = dst.Close()
	}
}
