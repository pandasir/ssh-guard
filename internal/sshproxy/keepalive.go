package sshproxy

import (
	"fmt"
	"time"

	"golang.org/x/crypto/ssh"
)

func (s *LiveSession) startKeepAlive(interval time.Duration, status func(string)) {
	if interval <= 0 {
		return
	}
	for i, conn := range s.routeClients {
		endpoint := s.routeHosts[i]
		var poolKey JumpPoolKey
		if i < len(s.routePoolKeys) {
			poolKey = s.routePoolKeys[i]
		}
		if s.jumpPool != nil && poolKey.HostID != 0 {
			unreg := s.jumpPool.RegisterKeepAlive(poolKey, interval, func(err error) {
				s.handleKeepAliveFailure(endpoint, poolKey, err, status)
			})
			s.keepAliveMu.Lock()
			s.keepAliveCleanups = append(s.keepAliveCleanups, unreg)
			s.keepAliveMu.Unlock()
			continue
		}
		go s.keepAlive(conn, endpoint, poolKey, interval, status)
	}
}

func (s *LiveSession) stopKeepAliveWatchers() {
	s.keepAliveMu.Lock()
	cleanups := s.keepAliveCleanups
	s.keepAliveCleanups = nil
	s.keepAliveMu.Unlock()
	for _, fn := range cleanups {
		if fn != nil {
			fn()
		}
	}
}

func (s *LiveSession) handleKeepAliveFailure(endpoint HostEndpoint, poolKey JumpPoolKey, err error, status func(string)) {
	s.keepAliveOnce.Do(func() {
		select {
		case <-s.transportDone:
			return
		default:
		}
		if status != nil {
			status(fmt.Sprintf("SSH 心跳失败 · %s (%s)：%v", endpoint.Name, endpoint, err))
		}
		if s.jumpPool != nil && poolKey.HostID != 0 {
			s.jumpPool.EvictKey(poolKey)
		}
		s.transportDropped.Store(true)
		s.Close()
	})
}

func (s *LiveSession) keepAlive(conn *ssh.Client, endpoint HostEndpoint, poolKey JumpPoolKey, interval time.Duration, status func(string)) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-s.transportDone:
			return
		case <-tick.C:
		}
		reply := make(chan error, 1)
		go func() {
			// A protocol reply, including failure, proves the peer is responsive.
			_, _, err := conn.SendRequest("keepalive@openssh.com", true, nil)
			reply <- err
		}()
		timeout := time.NewTimer(3 * interval)
		var err error
		select {
		case <-s.transportDone:
			timeout.Stop()
			return
		case err = <-reply:
		case <-timeout.C:
			err = fmt.Errorf("连续三个心跳间隔未收到回复")
		}
		timeout.Stop()
		if err != nil {
			s.handleKeepAliveFailure(endpoint, poolKey, err, status)
			return
		}
	}
}
