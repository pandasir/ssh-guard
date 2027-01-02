package sshproxy

import (
	"errors"
	"path"
	"strings"
	"sync"
)

// The existing SFTP slot belongs to one connection. Two panes can have
// different connections (or host entries) to the same SSH file server.
type remoteWrite struct {
	server string
	paths  []string
}

var remoteWrites = struct {
	sync.Mutex
	active map[*remoteWrite]bool
}{active: make(map[*remoteWrite]bool)}

func (w *remoteWrite) reserve() bool {
	remoteWrites.Lock()
	defer remoteWrites.Unlock()
	for prior := range remoteWrites.active {
		if prior.server != w.server {
			continue
		}
		for _, current := range w.paths {
			for _, other := range prior.paths {
				if current == other || strings.HasPrefix(current, other+"/") || strings.HasPrefix(other, current+"/") {
					return false
				}
			}
		}
	}
	remoteWrites.active[w] = true
	return true
}

func (w *remoteWrite) release() {
	remoteWrites.Lock()
	delete(remoteWrites.active, w)
	remoteWrites.Unlock()
}

// WithRemediationFiles reserves the reviewed file and its main configuration
// across the last version checks and the service operation. Reads within
// action still use the session's normal audited SFTP channel.
func (s *LiveSession) WithRemediationFiles(target, main *RemoteTextRevision, action func() error) error {
	if target == nil || target.session != s || !s.canReviewRemoteFile(target.path) || action == nil {
		return ErrRemoteTextChanged
	}
	names := []string{target.path}
	if main != nil {
		if main.session != s || !s.canReviewRemoteFile(main.path) {
			return ErrRemoteTextChanged
		}
		names = append(names, main.path)
	}
	return s.withRemoteWrites(names, action)
}

func (s *LiveSession) withRemoteWrites(names []string, action func() error) error {
	w := &remoteWrite{server: s.serverFingerprint}
	if w.server == "" {
		w.server = s.SFTPEndpoint().String()
	}
	for _, name := range names {
		if name != "" {
			w.paths = append(w.paths, path.Clean(name))
		}
	}
	if !w.reserve() {
		return ErrSFTPBusy
	}
	err := action()
	// A cancelled SFTP request may outlive its caller's cleanup budget. Do
	// not allow another writer to publish while it is still draining.
	done := s.activeSFTPCleanup()
	if done == nil || err == nil || errors.Is(err, ErrSFTPBusy) {
		w.release()
		return err
	}
	select {
	case <-done:
		w.release()
	default:
		go func() {
			<-done
			w.release()
		}()
	}
	return err
}
