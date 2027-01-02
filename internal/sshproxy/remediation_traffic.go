package sshproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"ssh-guard/internal/store"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

// TrafficScope identifies one access log, business route and local upstream.
// Service, when set, is the backend's label rather than the proxy's unit.
type TrafficScope struct {
	Path, Route, Service string
	Port, MinRequests    int
	Window               time.Duration
}

func (s TrafficScope) Valid() bool {
	return validAgentPath(s.Path) && s.Path != "/" && store.ValidRemediationRoute(s.Route) &&
		!probeRoute(s.Route) && (s.Service == "" || agentServiceName.MatchString(s.Service)) &&
		s.Port > 0 && s.Port <= 65535 && s.MinRequests > 0 && s.MinRequests <= 1000 &&
		s.Window > 0 && s.Window <= 5*time.Minute
}

func probeRoute(route string) bool {
	switch strings.ToLower(path.Base(route)) {
	case "health", "healthz", "healthcheck", "ping", "live", "livez", "liveness", "ready", "readyz", "readiness", "metrics":
		return true
	}
	return false
}

type TrafficResult struct {
	Status, Reason               string
	Requests, Failures, Excluded int
	Started, Ended               time.Time
}

type TrafficCheck struct {
	live     *LiveSession
	scope    TrafficScope
	baseline trafficCursor
	used     atomic.Bool
}

// SFTP v3 does not expose inode numbers. Compare the tail preceding the
// cursor on every read as well as the size to detect truncation and rotation.
type trafficCursor struct {
	offset     int64
	anchor     [sha256.Size]byte
	skipLine   bool
	incomplete bool
}

var (
	errTrafficRotation = errors.New("access log changed")
	errTrafficLimit    = errors.New("access log sample exceeded the approved limit")
)

// StartTrafficCheck takes a baseline before the service action. No terminal
// input, model request or synthetic probe is used for business verification.
func (s *LiveSession) StartTrafficCheck(ctx context.Context, scope TrafficScope, validate func() error) (*TrafficCheck, error) {
	if !s.canReviewRemoteFile(scope.Path) || s.session == nil || !scope.Valid() || validate == nil {
		return nil, ErrDiagnosticInvalid
	}
	check := &TrafficCheck{live: s, scope: scope}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := s.auditSFTP(ctx, "SFTP_DOWNLOAD", scope.Path, "", "", nil, func(meter *transferMeter) error {
		cursor, _, err := check.read(ctx, nil, meter, validate)
		check.baseline = cursor
		return err
	})
	if err != nil {
		return nil, err
	}
	return check, nil
}

// Verify consumes this baseline once. A retry needs a fresh read approval and
// a new baseline so old requests cannot certify a later deployment.
func (c *TrafficCheck) Verify(ctx context.Context, since time.Time, validate func() error) (TrafficResult, error) {
	result := TrafficResult{Started: since, Status: "unverified"}
	if c == nil || c.live == nil || since.IsZero() || since.After(time.Now()) || validate == nil || !c.used.CompareAndSwap(false, true) {
		return result, ErrDiagnosticInvalid
	}
	end := since.Add(c.scope.Window)
	if !time.Now().Before(end) {
		result.Ended, result.Reason = end, "insufficient"
		return result, nil
	}
	window, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	err := c.live.auditSFTP(window, "SFTP_DOWNLOAD", c.scope.Path, "", "", nil, func(meter *transferMeter) error {
		cursor := c.baseline
		interval := min(time.Second, c.scope.Window/4)
		// Reserve enough time for another measured read plus scheduling
		// jitter, so slow SFTP links need not routinely overrun the cutoff.
		reserve := 50 * time.Millisecond
		for {
			before := time.Now()
			updated, data, err := c.read(window, &cursor, meter, validate)
			if err != nil {
				return err
			}
			cursor = updated
			result.observe(data, c.scope, time.Now())
			clear(data)
			if result.Failures > 0 {
				return nil
			}
			reserve = max(reserve, 2*time.Since(before))
			remaining := time.Until(end)
			if remaining <= reserve {
				if cursor.incomplete {
					return errTrafficLimit
				}
				return window.Err()
			}
			wait := min(interval, remaining-reserve)
			select {
			case <-window.Done():
				return window.Err()
			case <-time.After(wait):
			}
		}
	})
	result.Ended = time.Now()
	if result.Ended.After(end) {
		result.Ended = end
	}
	switch {
	case errors.Is(err, errBeginSFTPAudit), errors.Is(err, errFinishSFTPAudit):
		result.Reason = "unavailable"
	case ctx.Err() != nil:
		result.Reason, err = "cancelled", ctx.Err()
	case errors.Is(err, errTrafficRotation), errors.Is(err, errTransferSizeChanged), errors.Is(err, sshfx.StatusNoSuchFile):
		result.Reason, err = "rotated", nil
	case errors.Is(err, errTrafficLimit):
		result.Reason, err = "truncated", nil
		result.Excluded++
	case err != nil:
		result.Reason = "unavailable"
	case result.Failures > 0:
		result.Status, result.Reason = "failed", "unexpected_status"
	case result.Requests >= c.scope.MinRequests:
		result.Status = "success"
	case result.Requests > 0:
		result.Reason = "insufficient"
	case result.Excluded > 0:
		result.Reason = "excluded"
	default:
		result.Reason = "no_traffic"
	}
	return result, err
}

// Read a fixed prefix of the new data. A later append can wait for the next
// interval. Never follow a symlink or search rotated siblings of the log.
func (c *TrafficCheck) read(ctx context.Context, previous *trafficCursor, meter *transferMeter, validate func() error) (trafficCursor, []byte, error) {
	var zero trafficCursor
	if err := ctx.Err(); err != nil {
		return zero, nil, err
	}
	if err := validate(); err != nil {
		return zero, nil, err
	}
	var cursor trafficCursor
	var data []byte
	err := c.live.withSFTP(ctx, func(ctx context.Context, access *sftpAccess) error {
		p := access.client
		p.stream = &agentSFTPStream{Reader: io.LimitReader(p.stream, 2<<20), writer: p.stream, ctx: ctx, remaining: 1024, validate: validate}
		var err error
		cursor, data, err = readTrafficRange(ctx, p, c.scope.Path, previous, meter)
		return err
	})
	if err != nil {
		// A cancelled SFTP operation can still be draining replies. Do not read
		// its destination slices until the operation has completed normally.
		return zero, nil, err
	}
	if err := ctx.Err(); err != nil {
		clear(data)
		return zero, nil, err
	}
	if err := validate(); err != nil {
		clear(data)
		return zero, nil, err
	}
	return cursor, data, nil
}

func readTrafficRange(ctx context.Context, p *sftpProtocol, name string, previous *trafficCursor, meter *transferMeter) (cursor trafficCursor, data []byte, err error) {
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return cursor, nil, err
	}
	info, err := p.lstat(name)
	if err != nil {
		return cursor, nil, err
	}
	attrs, ok := info.Sys().(*sshfx.Attributes)
	if !ok || !attrs.HasSize() || info.Size() < 0 || !IsRegularTransferFile(info) {
		return cursor, nil, ErrRemoteTextUnsupported
	}
	offset := info.Size()
	if previous != nil {
		offset = previous.offset
		if info.Size() < offset {
			return cursor, nil, errTrafficRotation
		}
	}
	const overlap = 128
	start := max(int64(0), offset-overlap)
	if info.Size()-start > MaxDiagnosticOutputBytes-meter.copied.Load() {
		return cursor, nil, errTrafficLimit
	}
	f, err := p.open(name, false)
	if err != nil {
		return cursor, nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	opened, err := f.Stat()
	if err != nil {
		return cursor, nil, err
	}
	if !sameTrafficLog(info, opened) {
		return cursor, nil, errTrafficRotation
	}
	raw := make([]byte, info.Size()-start)
	defer clear(raw)
	if err := f.readRange(ctx, bytes.NewBuffer(raw[:0]), start, info.Size(), meter); err != nil {
		return cursor, nil, err
	}
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return cursor, nil, err
	}
	current, err := p.lstat(name)
	if err != nil {
		return cursor, nil, err
	}
	if !sameTrafficLog(info, current) {
		return cursor, nil, errTrafficRotation
	}
	anchor := raw[:offset-start]
	if previous == nil {
		return trafficCursor{offset: offset, anchor: sha256.Sum256(anchor), skipLine: len(anchor) > 0 && anchor[len(anchor)-1] != '\n'}, nil, nil
	}
	if sha256.Sum256(anchor) != previous.anchor {
		return cursor, nil, errTrafficRotation
	}
	appended := raw[len(anchor):]
	last := bytes.LastIndexByte(appended, '\n')
	if last < 0 {
		cursor = *previous
		cursor.incomplete = len(appended) > 0
		return cursor, nil, nil
	}
	cursor.offset = offset + int64(last+1)
	cursor.incomplete = last+1 != len(appended)
	end := cursor.offset - start
	cursor.anchor = sha256.Sum256(raw[max(int64(0), end-overlap):end])
	data = appended[:last+1]
	if previous.skipLine {
		_, data, _ = bytes.Cut(data, []byte{'\n'})
	}
	return cursor, bytes.Clone(data), nil
}

func sameTrafficLog(first, next fs.FileInfo) bool {
	return IsRegularTransferFile(next) && sameReviewedPermissions(first, next) && next.Size() >= first.Size() && !next.ModTime().Before(first.ModTime())
}

func (r *TrafficResult) observe(data []byte, scope TrafficScope, now time.Time) {
	for len(data) > 0 {
		var raw []byte
		raw, data, _ = bytes.Cut(data, []byte{'\n'})
		line := string(raw)
		at, status, address, service, ok := agentLogRecord(line)
		port, local := agentLocalPort(address)
		if !ok || !local || port != int64(scope.Port) || at.Before(r.Started) || !at.Before(r.Started.Add(scope.Window)) || at.After(now) ||
			scope.Service != "" && agentUnit(scope.Service) != agentUnit(service) || !trafficRouteMatches(line, scope.Route) {
			r.Excluded++
			continue
		}
		r.Requests++
		if status < 200 || status >= 300 {
			r.Failures++
		}
	}
}

func trafficRouteMatches(line, expected string) bool {
	route, valid := trafficRoute(line)
	return valid && route != "" && route == expected
}

// A recognized probe has no business route. A missing or ambiguous route
// instead leaves the request denominator unknown for an interval sample.
func trafficRoute(line string) (string, bool) {
	_, fields, _ := strings.Cut(line, " ")
	var route string
	if m := agentAccessLog.FindStringSubmatch(line); m != nil {
		_, request, _ := strings.Cut(line, "\"")
		request, _, _ = strings.Cut(request, "\"")
		parts := strings.Fields(request)
		if len(parts) != 3 {
			return "", false
		}
		if parts[0] == "HEAD" || parts[0] == "OPTIONS" {
			return "", true
		}
		route, _, _ = strings.Cut(parts[1], "?")
		fields = m[3]
	}
	for _, f := range strings.Fields(fields) {
		key, value, ok := strings.Cut(f, "=")
		if !ok || strings.ContainsAny(f, ",;") {
			return "", false
		}
		switch key {
		case "route", "uri":
			if route != "" || value == "" {
				return "", false
			}
			route = value
		case "probe", "healthcheck":
			if value != "0" && value != "false" {
				return "", true
			}
		case "method":
			if value == "HEAD" || value == "OPTIONS" {
				return "", true
			}
		}
	}
	return route, route != ""
}
