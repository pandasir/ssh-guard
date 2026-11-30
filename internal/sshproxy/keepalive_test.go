package sshproxy

import (
	"context"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestConfiguredDirectKeepAliveAcceptsProtocolFailureReply(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
	host.KeepAliveSeconds = 1
	if err := st.UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	var err error
	host, err = st.GetHost(host.ID)
	if err != nil {
		t.Fatal(err)
	}
	server := newMockSSHServer(t, "fixture", "")
	replied := make(chan struct{}, 5)
	server.global = func(_ *ssh.ServerConn, requests <-chan *ssh.Request) {
		for req := range requests {
			_ = req.Reply(false, nil)
			if req.Type == "keepalive@openssh.com" {
				replied <- struct{}{}
			}
		}
	}
	trustFixtureHost(t, st, host, server.hostPubKey)
	live, err := DialSession(context.Background(), BridgeConfig{Host: host, Store: st, Vault: vault, DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for range 2 {
		select {
		case <-replied:
		case <-live.Done():
			t.Fatal("protocol rejection was treated like a dead connection")
		case <-time.After(2 * time.Second):
			t.Fatal("host setting did not start a heartbeat")
		}
	}
}
