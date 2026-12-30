package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"golang.org/x/crypto/ssh"
)

// Buffer complete requests until the client reads. Reply newest first so both
// a sliding window and a batch must handle out-of-order acknowledgements.
type pipelinePeer struct {
	bytes.Buffer
	pending []sshfx.RequestPacket
	reply   bytes.Reader
	peak    int
	closed  string
	respond func(*sshfx.RequestPacket) sshfx.Packet

	downloaded   bytes.Buffer
	acknowledged int64
	reported     int64
}

func (p *pipelinePeer) handle() *sftpHandle {
	return &sftpHandle{protocol: &sftpProtocol{stream: p}, id: "file"}
}

func (p *pipelinePeer) Read(b []byte) (int, error) {
	if p.reply.Len() > 0 {
		return p.reply.Read(b)
	}
	for p.Len() > 0 {
		var req sshfx.RequestPacket
		if err := req.ReadFrom(&p.Buffer, nil, maxSFTPPacket); err != nil {
			return 0, err
		}
		p.pending = append(p.pending, req)
	}
	if len(p.pending) == 0 {
		return 0, io.EOF
	}
	p.peak = max(p.peak, len(p.pending))
	last := len(p.pending) - 1
	req := p.pending[last]
	p.pending = p.pending[:last]
	var response sshfx.Packet
	if closeReq, ok := req.Request.(*sshfx.ClosePacket); ok {
		p.closed = closeReq.Handle
		response = &sshfx.StatusPacket{}
	} else {
		response = p.respond(&req)
		if response == nil {
			return 0, io.EOF
		}
		if write, ok := req.Request.(*sshfx.WritePacket); ok && response.(*sshfx.StatusPacket).StatusCode == sshfx.StatusOK {
			p.acknowledged += int64(len(write.Data))
		}
	}
	packet, err := sshfx.ComposePacket(response.MarshalPacket(req.RequestID, nil))
	if err != nil {
		return 0, err
	}
	p.reply.Reset(packet)
	return p.reply.Read(b)
}

func (p *pipelinePeer) progress(t *testing.T, size int64) TransferProgress {
	return func(copied, total int64) {
		confirmed := p.acknowledged + int64(p.downloaded.Len())
		if total != size || copied < p.reported || copied > confirmed || copied > size {
			t.Fatalf("progress %d -> %d/%d with %d bytes confirmed", p.reported, copied, total, confirmed)
		}
		p.reported = copied
	}
}

func (p *pipelinePeer) checkDrained(t *testing.T, handle *sftpHandle) {
	t.Helper()
	if p.peak < 2 || p.peak > sftpWindowSize {
		t.Fatalf("peak outstanding requests = %d, want 2..%d", p.peak, sftpWindowSize)
	}
	if p.Len() != 0 || len(p.pending) != 0 || p.reply.Len() != 0 {
		t.Fatal("file transfer returned with unconsumed requests or replies")
	}
	if err := handle.Close(); err != nil || p.closed != handle.id {
		t.Fatalf("CLOSE after draining requests: handle %q, err %v", p.closed, err)
	}
}

func TestSFTPPipelineOutOfOrder(t *testing.T) {
	const size = (sftpWindowSize+3)*sftpBlockSize + 91
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(1 + i%251)
	}
	for _, direction := range []string{"download", "upload"} {
		t.Run(direction, func(t *testing.T) {
			var peer pipelinePeer
			handle := peer.handle()
			meter := &transferMeter{notify: peer.progress(t, size)}
			if direction == "download" {
				var probed, shortened bool
				peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
					r := req.Request.(*sshfx.ReadPacket)
					if r.Offset == size && r.Length == 1 {
						probed = true
						return &sshfx.StatusPacket{StatusCode: sshfx.StatusEOF}
					}
					if r.Length == 0 || r.Length > sftpBlockSize || r.Offset+uint64(r.Length) > size {
						t.Fatalf("invalid READ at %d for %d bytes", r.Offset, r.Length)
					}
					// Leave the first block in flight while the client repairs a short second block.
					if r.Offset == sftpBlockSize && r.Length == sftpBlockSize && !shortened {
						shortened = true
						r.Length = 7
					}
					return &sshfx.DataPacket{Data: data[r.Offset : r.Offset+uint64(r.Length)]}
				}
				if err := handle.download(t.Context(), &peer.downloaded, size, meter); err != nil {
					t.Fatal(err)
				}
				if !probed || !shortened || !bytes.Equal(peer.downloaded.Bytes(), data) {
					t.Fatalf("downloaded %d bytes, short read = %v, checked EOF = %v", peer.downloaded.Len(), shortened, probed)
				}
			} else {
				uploaded := make([]byte, size)
				peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
					w := req.Request.(*sshfx.WritePacket)
					if len(w.Data) != min(sftpBlockSize, size-int(w.Offset)) {
						t.Fatalf("invalid WRITE at %d for %d bytes", w.Offset, len(w.Data))
					}
					copy(uploaded[w.Offset:], w.Data)
					return &sshfx.StatusPacket{}
				}
				if err := handle.upload(t.Context(), bytes.NewReader(data), size, meter); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(uploaded, data) {
					t.Fatalf("incorrect upload with %d bytes acknowledged", peer.acknowledged)
				}
			}
			if peer.reported != size {
				t.Fatalf("final progress = %d, want %d", peer.reported, size)
			}
			peer.checkDrained(t, handle)
		})
	}
}

func TestSFTPPipelineDrainsOnError(t *testing.T) {
	const size = 2 * sftpWindowSize * sftpBlockSize
	for _, reason := range []string{"cancel download", "cancel upload", "write failure"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var peer pipelinePeer
			handle := peer.handle()
			var count, initial int
			peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
				count++
				if count == 1 {
					initial = peer.peak
					if reason == "write failure" {
						return &sshfx.StatusPacket{StatusCode: sshfx.StatusFailure}
					}
					cancel()
				}
				if read, ok := req.Request.(*sshfx.ReadPacket); ok {
					return &sshfx.DataPacket{Data: make([]byte, read.Length)}
				}
				return &sshfx.StatusPacket{}
			}
			meter := &transferMeter{notify: peer.progress(t, size)}
			var err error
			if reason == "cancel download" {
				err = handle.download(ctx, &peer.downloaded, size, meter)
				if peer.downloaded.Len() != 0 {
					t.Fatal("committed data after cancellation")
				}
			} else {
				err = handle.upload(ctx, bytes.NewReader(make([]byte, size)), size, meter)
			}
			want := context.Canceled
			if reason == "write failure" {
				want = sshfx.StatusFailure
			}
			if !errors.Is(err, want) || count != initial {
				t.Fatalf("got %v and %d responses, want %v and %d", err, count, want, initial)
			}
			if meter.copied.Load() != peer.acknowledged || peer.reported != 0 {
				t.Fatalf("audit bytes %d, confirmed %d, UI progress after cancellation or failure %d", meter.copied.Load(), peer.acknowledged, peer.reported)
			}
			peer.checkDrained(t, handle)
		})
	}
}

func TestSFTPPipelineRejectsInvalidResponses(t *testing.T) {
	for _, reason := range []string{"wrong ID", "early EOF", "missing EOF", "extra byte", "empty DATA", "oversized DATA"} {
		t.Run(reason, func(t *testing.T) {
			var peer pipelinePeer
			peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
				probe := req.Request.(*sshfx.ReadPacket).Offset != 0
				switch {
				case probe && reason == "missing EOF":
					return nil // Transport EOF is not an SSH_FX_EOF response.
				case reason == "early EOF" || (probe && reason != "extra byte"):
					return &sshfx.StatusPacket{StatusCode: sshfx.StatusEOF}
				case reason == "wrong ID":
					req.RequestID++
				case reason == "empty DATA":
					return &sshfx.DataPacket{}
				case reason == "oversized DATA":
					return &sshfx.DataPacket{Data: []byte("xx")}
				}
				return &sshfx.DataPacket{Data: []byte("x")}
			}
			if err := peer.handle().download(t.Context(), io.Discard, 1, nil); err == nil {
				t.Fatal("accepted invalid download")
			}
		})
	}
}

func TestSFTPPipelineRejectsDuplicateAcknowledgement(t *testing.T) {
	var peer pipelinePeer
	var firstID uint32
	peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
		if firstID == 0 {
			firstID = req.RequestID
		}
		req.RequestID = firstID
		return &sshfx.StatusPacket{}
	}
	handle := peer.handle()
	data := make([]byte, 2*sftpBlockSize)
	var meter transferMeter
	err := handle.upload(t.Context(), bytes.NewReader(data), int64(len(data)), &meter)
	if err == nil || meter.copied.Load() != sftpBlockSize {
		t.Fatalf("duplicate ACK: %d bytes, err=%v", meter.copied.Load(), err)
	}
	if err := handle.Close(); err == nil || peer.closed != "" {
		t.Fatal("used a desynchronized channel for CLOSE")
	}
}

func TestSFTPPipelineStalledDrainPreservesFailure(t *testing.T) {
	// Refuse the first WRITE and leave the second one unanswered. Keep the
	// server channel open until the client aborts the operation.
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		var init sshfx.InitPacket
		if err := init.ReadFrom(ch, nil, maxSFTPPacket); err != nil {
			return
		}
		version, _ := (&sshfx.VersionPacket{Version: 3}).MarshalBinary()
		if _, err := ch.Write(version); err != nil {
			return
		}
		var first, second sshfx.RequestPacket
		if first.ReadFrom(ch, nil, maxSFTPPacket) != nil || second.ReadFrom(ch, nil, maxSFTPPacket) != nil {
			return
		}
		status := &sshfx.StatusPacket{StatusCode: sshfx.StatusFailure}
		packet, _ := sshfx.ComposePacket(status.MarshalPacket(first.RequestID, nil))
		_, _ = ch.Write(packet)
		_, _ = io.Copy(io.Discard, ch)
	}, false)
	ctx, cancel := context.WithTimeout(t.Context(), SFTPCleanupBudget+3*time.Second)
	defer cancel()
	err := live.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) error {
		a.operation.setStaging("/fixture/partial")
		handle := &sftpHandle{protocol: a.client, id: "test"}
		data := make([]byte, 2*sftpBlockSize)
		return handle.upload(ctx, bytes.NewReader(data), int64(len(data)), nil)
	})
	var cleanup *StagingCleanupError
	if ctx.Err() != nil || !errors.Is(err, sshfx.StatusFailure) || !errors.As(err, &cleanup) || cleanup.Path != "/fixture/partial" {
		t.Fatalf("lost original failure or staging path: %v", err)
	}
	if _, err := live.Write([]byte("echo test\n")); err != nil {
		t.Fatalf("file channel abort interrupted the SSH session: %v", err)
	}
}

func TestSFTPPipelineRejectsChangedUploadSize(t *testing.T) {
	for _, size := range []int{sftpBlockSize - 1, sftpBlockSize + 1} {
		peer := pipelinePeer{respond: func(*sshfx.RequestPacket) sshfx.Packet { return &sshfx.StatusPacket{} }}
		src := bytes.NewReader(make([]byte, size))
		if err := peer.handle().upload(t.Context(), src, sftpBlockSize, nil); !errors.Is(err, errTransferSizeChanged) {
			t.Fatalf("got %v for a %d-byte source, want a size mismatch", err, size)
		}
	}
}
