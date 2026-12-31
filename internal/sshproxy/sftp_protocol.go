package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"github.com/pkg/sftp/v2/encoding/ssh/filexfer/openssh"
)

const (
	maxSFTPPacket  = 256 * 1024
	sftpBlockSize  = sshfx.DefaultMaxDataLength
	sftpWindowSize = 16
)

// One goroutine owns the operation's SSH channel and all request IDs. Only
// independent data blocks and batch metadata lookups share a request window.
type sftpProtocol struct {
	stream io.ReadWriter
	nextID uint32
	op     *sftpOperation
	input  [128]byte
	header [128]byte
	err    error // Framing or ID errors make further requests unsafe on this channel.
}

func (p *sftpProtocol) handshake() (map[string]string, error) {
	request, err := (&sshfx.InitPacket{Version: 3}).MarshalBinary()
	if err != nil {
		return nil, err
	}
	if err := writeSFTPPacket(p.stream, request); err != nil {
		return nil, err
	}
	var version sshfx.VersionPacket
	if err := version.ReadFrom(p.stream, nil, maxSFTPPacket); err != nil {
		return nil, err
	}
	if version.Version != 3 {
		return nil, fmt.Errorf("服务器返回不支持的 SFTP 版本 %d", version.Version)
	}
	extensions := make(map[string]string)
	for _, extension := range version.Extensions {
		extensions[extension.Name] = extension.Data
	}
	return extensions, nil
}

func writeSFTPPacket(w io.Writer, chunk []byte) error {
	n, err := w.Write(chunk)
	if err == nil && n != len(chunk) {
		return io.ErrShortWrite
	}
	return err
}

func (p *sftpProtocol) send(req sshfx.PacketMarshaller) error {
	if p.err != nil {
		return p.err
	}
	p.nextID++
	header, payload, err := req.MarshalPacket(p.nextID, p.header[:0])
	if err != nil {
		return err
	}
	p.err = writeSFTPPacket(p.stream, header)
	if p.err == nil && len(payload) > 0 {
		p.err = writeSFTPPacket(p.stream, payload)
	}
	return p.err
}

// receive borrows scratch for DATA until the next read. Other decoded packet
// bodies own their contents. A transport EOF is never an SFTP status reply.
func (p *sftpProtocol) receive(expected sshfx.PacketType, scratch []byte) (uint32, sshfx.Packet, error) {
	var response sshfx.RawPacket
	if err := response.ReadFrom(p.stream, scratch, maxSFTPPacket); err != nil {
		p.err = fmt.Errorf("未收到完整的 SFTP 响应: %w", err)
		return 0, nil, p.err
	}
	packet, err := decodeSFTPResponse(response, expected)
	return response.RequestID, packet, err
}

func decodeSFTPResponse(response sshfx.RawPacket, expected sshfx.PacketType) (sshfx.Packet, error) {
	if response.PacketType == sshfx.PacketTypeData && expected == sshfx.PacketTypeData {
		data := response.Data.ConsumeBytes()
		if response.Data.Err != nil || response.Data.Len() != 0 {
			return nil, errors.New("服务器返回无效的 SFTP 数据块")
		}
		return &sshfx.DataPacket{Data: data}, nil
	}
	if response.PacketType != expected && response.PacketType != sshfx.PacketTypeStatus {
		return nil, fmt.Errorf("预期 SFTP 响应 %s，收到 %s", expected, response.PacketType)
	}
	if err := validateSFTPAttributeCounts(response); err != nil {
		return nil, err
	}
	packet, err := response.PacketBody()
	if err != nil {
		return nil, err
	}
	if status, isStatus := packet.(*sshfx.StatusPacket); isStatus {
		if status.StatusCode != sshfx.StatusOK {
			return nil, status
		}
		if expected != sshfx.PacketTypeStatus {
			return nil, errors.New("SFTP 未返回预期的响应数据")
		}
	}
	return packet, nil
}

func (p *sftpProtocol) mismatchedID() error {
	p.err = errors.New("SFTP 响应与请求不匹配")
	return p.err
}

func (p *sftpProtocol) request(req sshfx.PacketMarshaller, expected sshfx.PacketType) (sshfx.Packet, error) {
	if err := p.send(req); err != nil {
		return nil, err
	}
	id, reply, err := p.receive(expected, p.input[:])
	if p.err == nil && id != p.nextID {
		return nil, p.mismatchedID()
	}
	return reply, err
}

type sftpWindow struct {
	client   *sftpProtocol
	expected sshfx.PacketType
	pending  map[uint32]int // request ID to caller's slot or acknowledged length
	scratch  []byte
}

func (p *sftpProtocol) window(expected sshfx.PacketType) *sftpWindow {
	return &sftpWindow{client: p, expected: expected, pending: make(map[uint32]int, sftpWindowSize), scratch: p.input[:]}
}

func (w *sftpWindow) send(ctx context.Context, req sshfx.PacketMarshaller, slot int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(w.pending) >= sftpWindowSize {
		return errors.New("SFTP 请求数量超出窗口限制")
	}
	if err := w.client.send(req); err != nil {
		return err
	}
	w.pending[w.client.nextID] = slot
	return nil
}

func (w *sftpWindow) receive() (int, sshfx.Packet, error) {
	id, packet, err := w.client.receive(w.expected, w.scratch)
	if w.client.err != nil {
		return 0, nil, w.client.err
	}
	slot, ok := w.pending[id]
	if !ok {
		return 0, nil, w.client.mismatchedID()
	}
	delete(w.pending, id)
	return slot, packet, err
}

// On failure, drain outstanding replies before CLOSE and staging cleanup
// reuse the stream. The operation owner bounds all three steps together.
func (w *sftpWindow) drain(failure error, upload *transferMeter) {
	if failure == nil {
		return
	}
	if op := w.client.op; op != nil && !errors.Is(failure, context.Canceled) && !errors.Is(failure, context.DeadlineExceeded) {
		op.failed <- failure
	}
	for len(w.pending) > 0 && w.client.err == nil {
		slot, _, err := w.receive()
		if err == nil && upload != nil {
			upload.copied.Add(int64(slot))
		}
	}
}

// The codec allocates slices from the advertised entry counts. Validate
// those counts against the bounded packet before letting it allocate.
func validateSFTPAttributeCounts(response sshfx.RawPacket) error {
	buf := response.Data
	var entries uint32
	switch response.PacketType {
	case sshfx.PacketTypeName:
		entries = buf.ConsumeUint32()
		if uint64(entries)*12 > uint64(buf.Len()) {
			return errors.New("无效的 SFTP 目录条目数量")
		}
	case sshfx.PacketTypeAttrs:
		entries = 1
	default:
		return nil
	}
	for range entries {
		if response.PacketType == sshfx.PacketTypeName {
			buf.ConsumeBytes() // filename
			buf.ConsumeBytes() // longname
		}
		flags := buf.ConsumeUint32()
		if flags&sshfx.AttrSize != 0 {
			buf.ConsumeUint64()
		}
		if flags&sshfx.AttrUIDGID != 0 {
			buf.ConsumeUint64()
		}
		if flags&sshfx.AttrPermissions != 0 {
			buf.ConsumeUint32()
		}
		if flags&sshfx.AttrACModTime != 0 {
			buf.ConsumeUint64()
		}
		if flags&sshfx.AttrExtended != 0 {
			count := buf.ConsumeUint32()
			if uint64(count)*8 > uint64(buf.Len()) {
				return errors.New("无效的 SFTP 扩展属性数量")
			}
			for range count {
				buf.ConsumeBytes()
				buf.ConsumeBytes()
			}
		}
		if buf.Err != nil {
			return buf.Err
		}
	}
	return buf.Err
}

func (p *sftpProtocol) status(req sshfx.PacketMarshaller) error {
	_, err := p.request(req, sshfx.PacketTypeStatus)
	return err
}

func (p *sftpProtocol) realPath(name string) (string, error) {
	response, err := p.request(&sshfx.RealPathPacket{Path: name}, sshfx.PacketTypeName)
	if err != nil {
		return "", err
	}
	names := response.(*sshfx.NamePacket).Entries
	if len(names) != 1 {
		return "", errors.New("服务器没有返回唯一的远程路径")
	}
	return names[0].Filename, nil
}

func (p *sftpProtocol) lstat(name string) (fs.FileInfo, error) {
	return p.attributes(&sshfx.LStatPacket{Path: name}, name)
}

type sftpStatResult struct {
	info fs.FileInfo
	err  error
}

func (p *sftpProtocol) lstatBatch(ctx context.Context, paths []string) (_ []sftpStatResult, result error) {
	w := p.window(sshfx.PacketTypeAttrs)
	defer func() { w.drain(result, nil) }()
	for i, name := range paths {
		if err := w.send(ctx, &sshfx.LStatPacket{Path: name}, i); err != nil {
			return nil, err
		}
	}
	results := make([]sftpStatResult, len(paths))
	for len(w.pending) != 0 {
		i, packet, err := w.receive()
		if err != nil {
			var status *sshfx.StatusPacket
			if !errors.As(err, &status) || status.StatusCode == sshfx.StatusConnectionLost || status.StatusCode == sshfx.StatusNoConnection {
				return nil, err
			}
			results[i].err = err
			continue
		}
		results[i].info = &sshfx.NameEntry{Filename: paths[i], Attrs: packet.(*sshfx.AttrsPacket).Attrs}
	}
	return results, ctx.Err()
}

func (p *sftpProtocol) attributes(req sshfx.PacketMarshaller, name string) (fs.FileInfo, error) {
	response, err := p.request(req, sshfx.PacketTypeAttrs)
	if err != nil {
		return nil, err
	}
	return &sshfx.NameEntry{Filename: name, Attrs: response.(*sshfx.AttrsPacket).Attrs}, nil
}

func (p *sftpProtocol) list(ctx context.Context, name string, limit int) (entries []fs.FileInfo, truncated bool, result error) {
	response, err := p.request(&sshfx.OpenDirPacket{Path: name}, sshfx.PacketTypeHandle)
	if err != nil {
		return nil, false, err
	}
	handle := response.(*sshfx.HandlePacket).Handle
	defer func() { result = errors.Join(result, p.status(&sshfx.ClosePacket{Handle: handle})) }()
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		response, err := p.request(&sshfx.ReadDirPacket{Handle: handle}, sshfx.PacketTypeName)
		if errors.Is(err, sshfx.StatusEOF) {
			return entries, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		for _, entry := range response.(*sshfx.NamePacket).Entries {
			if !validRemoteName(entry.Filename) {
				continue
			}
			if len(entries) == limit {
				return entries, true, nil
			}
			entries = append(entries, entry)
		}
	}
}

func (p *sftpProtocol) open(name string, createPrivate bool) (*sftpHandle, error) {
	req := &sshfx.OpenPacket{Filename: name, PFlags: sshfx.FlagRead}
	if createPrivate {
		req.PFlags = sshfx.FlagWrite | sshfx.FlagCreate | sshfx.FlagExclusive
		req.Attrs.SetPermissions(0o600)
	}
	return p.openHandle(req)
}

func (p *sftpProtocol) openHandle(req *sshfx.OpenPacket) (*sftpHandle, error) {
	response, err := p.request(req, sshfx.PacketTypeHandle)
	if err != nil {
		return nil, err
	}
	return &sftpHandle{protocol: p, id: response.(*sshfx.HandlePacket).Handle, name: req.Filename}, nil
}

func (p *sftpProtocol) remove(name string) error {
	return p.status(&sshfx.RemovePacket{Path: name})
}

func (p *sftpProtocol) mkdir(name string) error {
	return p.status(&sshfx.MkdirPacket{Path: name})
}

func (p *sftpProtocol) rename(oldPath, newPath string) error {
	return p.status(&sshfx.RenamePacket{OldPath: oldPath, NewPath: newPath})
}

func (p *sftpProtocol) publish(staging, target string, overwrite bool) error {
	if overwrite {
		return p.status(&openssh.POSIXRenameExtendedPacket{OldPath: staging, NewPath: target})
	}
	return p.status(&openssh.HardlinkExtendedPacket{OldPath: staging, NewPath: target})
}

type sftpHandle struct {
	protocol *sftpProtocol
	id, name string
}

func (f *sftpHandle) Close() error {
	return f.protocol.status(&sshfx.ClosePacket{Handle: f.id})
}

func (f *sftpHandle) Stat() (fs.FileInfo, error) {
	return f.protocol.attributes(&sshfx.FStatPacket{Handle: f.id}, f.name)
}
