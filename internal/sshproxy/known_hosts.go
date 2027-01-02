package sshproxy

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

// HostKeyUntrustedError is returned on first connection when TOFU approval is required.
type HostEndpoint struct {
	ID          int64
	Name        string
	Address     string
	Port        int
	identity    [32]byte
	fingerprint string
	recordingID [32]byte
}

func (e HostEndpoint) String() string {
	return net.JoinHostPort(e.Address, strconv.Itoa(e.Port))
}

func hostEndpoint(host store.Host) HostEndpoint {
	return HostEndpoint{ID: host.ID, Name: host.Name, Address: host.Address, Port: host.Port}
}

type HostKeyUntrustedError struct {
	Endpoint        HostEndpoint
	KeyType         string
	Fingerprint     string
	PublicKeyBase64 string
}

func (e *HostKeyUntrustedError) Error() string {
	return fmt.Sprintf("untrusted host key at %s: %s (%s)", e.Endpoint, e.Fingerprint, e.KeyType)
}

// HostKeyMismatchError is returned when a host's public key has changed (potential MITM).
type HostKeyMismatchError struct {
	Endpoint        HostEndpoint
	ExpectedFP      string
	ActualFP        string
	ActualKeyType   string
	ActualPubKeyB64 string
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("HOST KEY MISMATCH at %s: expected %s, got %s", e.Endpoint, e.ExpectedFP, e.ActualFP)
}

// NewStrictHostKeyCallback enforces TOFU + strict fingerprint matching.
// It NEVER silently accepts unknown or changed host keys.
func NewStrictHostKeyCallback(st *store.Store, host store.Host) ssh.HostKeyCallback {
	return newStrictHostKeyCallbackWithEphemeral(st, host, nil)
}

func newStrictHostKeyCallbackWithEphemeral(st *store.Store, host store.Host, ephemeralTrust *store.KnownHost) ssh.HostKeyCallback {
	return strictHostKeyCallback(context.Background(), st, host, ephemeralTrust)
}

func strictHostKeyCallback(ctx context.Context, st *store.Store, host store.Host, ephemeralTrust *store.KnownHost) ssh.HostKeyCallback {
	var trusted atomic.Bool
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		actualFP := ssh.FingerprintSHA256(key)
		actualType := key.Type()
		actualPubB64 := base64.StdEncoding.EncodeToString(key.Marshal())

		var (
			kh  *store.KnownHost
			err error
		)
		if host.ID == 0 {
			if ephemeralTrust == nil || ephemeralTrust.Address != host.Address || ephemeralTrust.Port != host.Port {
				err = store.ErrNotFound
			} else {
				kh = ephemeralTrust
			}
		} else {
			lookup := ctx
			if trusted.Load() {
				// SSH can verify the host again during rekey, long after the
				// initial handshake and its cancellation scope have ended.
				lookup = context.Background()
			}
			kh, err = st.GetKnownHostContext(lookup, host.ID)
		}
		if errors.Is(err, store.ErrNotFound) || (err == nil && (kh.Address != host.Address || kh.Port != host.Port)) {
			return &HostKeyUntrustedError{
				Endpoint:        hostEndpoint(host),
				KeyType:         actualType,
				Fingerprint:     actualFP,
				PublicKeyBase64: actualPubB64,
			}
		}
		if err != nil {
			return fmt.Errorf("lookup known host: %w", err)
		}

		if kh.Fingerprint != actualFP || kh.PublicKeyBase64 != actualPubB64 {
			return &HostKeyMismatchError{
				Endpoint:        hostEndpoint(host),
				ExpectedFP:      kh.Fingerprint,
				ActualFP:        actualFP,
				ActualKeyType:   actualType,
				ActualPubKeyB64: actualPubB64,
			}
		}
		trusted.Store(true)
		return nil
	}
}
