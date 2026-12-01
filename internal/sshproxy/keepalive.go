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
		go s.keepAlive(conn, s.routeHosts[i], interval, status)
	}
}

func (s *LiveSession) keepAlive(conn *ssh.Client, endpoint HostEndpoint, interval time.Duration, status func(string)) {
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
			s.keepAliveOnce.Do(func() {
				select {
				case <-s.transportDone:
					return
				default:
				}
				if status != nil {
					status(fmt.Sprintf("SSH 心跳失败 · %s (%s)：%v", endpoint.Name, endpoint, err))
				}
				if s.jumpPool != nil && endpoint.ID != 0 {
					s.jumpPool.EvictHost(endpoint.ID)
				}
				s.Close()
			})
			return
		}
	}
}
