package sshproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"path"
	"time"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

func observationGap(reason string) ObservationSample {
	return ObservationSample{Status: "unavailable", Reason: reason, Truncated: reason == "truncated", Err: ErrDiagnosticUnavailable}
}

func (s *LiveSession) observeFile(ctx context.Context, scope ObservationScope, check string, a ObservationApproval, prior, next *ObservationCursor, validate func() error) (ObservationSample, bool) {
	name := scope.ConfigPath
	if check == "http" {
		name = scope.LogPath
	}
	// A cancelled SFTP operation can still be cleaning up. Only transfer
	// ownership of a fully collected, validated snapshot on success.
	ready := make(chan ObservationSample, 1)
	var submitted bool
	var meter *transferMeter
	err := s.auditSFTP(ctx, "SFTP_DOWNLOAD", name, "", "", nil, func(progress *transferMeter) error {
		if err := validate(); err != nil {
			return err
		}
		submitted = true
		meter = progress
		return s.withSFTP(ctx, func(ctx context.Context, access *sftpAccess) error {
			p := access.client
			p.stream = &agentSFTPStream{Reader: io.LimitReader(p.stream, 2<<20), writer: p.stream, ctx: ctx, remaining: 1024, validate: validate}
			var result ObservationSample
			var err error
			if check == "http" {
				result, err = readObservedHTTP(ctx, p, scope, a, prior, next, progress)
			} else {
				result, err = readObservedConfig(ctx, p, scope, progress)
			}
			if err != nil {
				return err
			}
			if err := validate(); err != nil {
				return err
			}
			ready <- result
			return ctx.Err()
		})
	})
	var result ObservationSample
	if err == nil {
		result = <-ready
	} else {
		result = observationFailure(agentFileFailure(ctx, err))
		if errors.Is(err, errTrafficRotation) || errors.Is(err, errTransferSizeChanged) || errors.Is(err, ErrRemoteTextChanged) || prior != nil && errors.Is(err, fs.ErrNotExist) {
			result.Reason = "rotated"
		}
	}
	if meter != nil {
		result.Bytes = int(meter.copied.Load())
	}
	return result, submitted
}

func readObservedConfig(ctx context.Context, p *sftpProtocol, scope ObservationScope, progress *transferMeter) (ObservationSample, error) {
	result, err := agentFileSnapshot(ctx, p, scope.ConfigPath, scope.Service, "config", progress)
	if err != nil {
		if errors.Is(err, ErrRemoteTextUnsupported) {
			if info, statErr := p.lstat(scope.ConfigPath); statErr == nil && IsRegularTransferFile(info) && info.Size() > agentSnapshotBytes {
				return observationGap("truncated"), nil
			}
		}
		return ObservationSample{}, err
	}
	port := result.Facts["config_port"]
	if result.Status != "success" || result.Facts["instance_match"] != 1 || result.Facts["partial"] != 0 || port < 1 || port > 65535 {
		return observationGap("incomplete"), nil
	}
	return ObservationSample{Status: "success", Facts: map[string]int64{"config_port": port}}, nil
}

const observationOverlap = 128

// Read the recent history for a first or manually realigned interval. For
// adjacent samples read only appended bytes and a short overlap to detect a
// replaced file. Preserve the first line after the cutoff for the next read.
func readObservedHTTP(ctx context.Context, p *sftpProtocol, scope ObservationScope, a ObservationApproval, prior, next *ObservationCursor, progress *transferMeter) (sample ObservationSample, err error) {
	name := scope.LogPath
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return sample, err
	}
	info, err := p.lstat(name)
	if err != nil {
		return sample, err
	}
	attrs, ok := info.Sys().(*sshfx.Attributes)
	if !ok || !attrs.HasSize() || !attrs.HasACModTime() || info.Size() < 0 || !IsRegularTransferFile(info) {
		return sample, ErrRemoteTextUnsupported
	}
	if info.ModTime().After(time.Now().Add(2 * time.Second)) {
		return observationGap("clock_skew"), nil
	}
	start := max(int64(0), info.Size()-MaxDiagnosticOutputBytes)
	if prior != nil {
		if prior.log.offset > info.Size() {
			return sample, errTrafficRotation
		}
		overlap := prior.log.offset - int64(prior.anchorBytes)
		if overlap < start {
			return observationGap("truncated"), nil
		}
		if prior.until.Equal(a.From) {
			start = overlap
		}
	}
	file, err := p.open(name, false)
	if err != nil {
		return sample, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	opened, err := file.Stat()
	if err != nil {
		return sample, err
	}
	if !sameTrafficLog(info, opened) {
		return sample, errTrafficRotation
	}
	raw := make([]byte, info.Size()-start)
	defer clear(raw)
	if err := file.readRange(ctx, bytes.NewBuffer(raw[:0]), start, info.Size(), progress); err != nil {
		return sample, err
	}
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return sample, err
	}
	current, err := p.lstat(name)
	if err != nil {
		return sample, err
	}
	if !sameTrafficLog(info, current) {
		return sample, errTrafficRotation
	}
	return observedHTTP(raw, start, scope, a, prior, next, time.Now()), nil
}

func observedHTTP(raw []byte, start int64, scope ObservationScope, a ObservationApproval, prior, next *ObservationCursor, now time.Time) ObservationSample {
	result := ObservationSample{Status: "success", At: now, Facts: map[string]int64{"requests": 0, "http_5xx": 0, "http_502": 0}}
	var index int
	adjacent := prior != nil && prior.until.Equal(a.From)
	if prior != nil {
		end := int(prior.log.offset - start)
		if end < prior.anchorBytes || end > len(raw) || sha256.Sum256(raw[end-prior.anchorBytes:end]) != prior.log.anchor {
			return observationGap("rotated")
		}
		if adjacent {
			index = end
		}
	}
	if !adjacent && start > 0 {
		index = bytes.IndexByte(raw, '\n') + 1
		if index == 0 {
			return observationGap("truncated")
		}
	}
	covered := start == 0 || adjacent
	result.Offset = start + int64(index)
	var previous time.Time
	for index < len(raw) {
		n := bytes.IndexByte(raw[index:], '\n')
		if n < 0 {
			return observationGap("incomplete")
		}
		line := string(raw[index : index+n])
		at, status, address, service, ok := agentLogRecord(line)
		if !ok {
			return observationGap("incomplete")
		}
		if at.After(now.Add(2*time.Second)) || !previous.IsZero() && at.Before(previous) {
			return observationGap("clock_skew")
		}
		previous = at
		if !at.Before(a.Until) {
			break
		}
		index += n + 1
		if at.Before(a.From) {
			if adjacent {
				return observationGap("clock_skew")
			}
			covered = true
			result.Offset = start + int64(index)
			continue
		}
		if service == "" {
			return observationGap("incomplete")
		}
		if agentUnit(service) != agentUnit(scope.Service) {
			continue
		}
		route, valid := trafficRoute(line)
		if !valid {
			return observationGap("incomplete")
		}
		if route != scope.Route {
			continue
		}
		if scope.Port != 0 {
			port, ok := agentLocalPort(address)
			if !ok {
				return observationGap("incomplete")
			}
			if port != int64(scope.Port) {
				continue
			}
		}
		result.Facts["requests"]++
		if status >= 500 {
			result.Facts["http_5xx"]++
			if result.FirstError.IsZero() {
				result.FirstError = at
			}
			if status == 502 {
				result.Facts["http_502"]++
			}
		}
	}
	if !covered {
		return observationGap("truncated")
	}
	result.EndOffset = start + int64(index)
	next.anchorBytes = min(index, observationOverlap)
	next.log = trafficCursor{offset: result.EndOffset, anchor: sha256.Sum256(raw[index-next.anchorBytes : index])}
	result.Next = next
	return result
}
