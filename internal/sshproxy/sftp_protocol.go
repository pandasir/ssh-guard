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

const maxSFTPPacket = 256 * 1024

// sftpProtocol runs one request at a time on the operation's SSH channel.
// The codec handles SFTP packet framing and payloads. A lost response returns
// directly from the transport, without an asynchronous request pool to drain.
type sftpProtocol struct {
	stream io.ReadWriter
	nextID uint32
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

func (p *sftpProtocol) request(req sshfx.PacketMarshaller, expected sshfx.PacketType) (sshfx.Packet, error) {
	p.nextID++
	header, payload, err := req.MarshalPacket(p.nextID, nil)
	if err != nil {
		return nil, err
	}
	if err := writeSFTPPacket(p.stream, header); err != nil {
		return nil, err
	}
	if len(payload) > 0 {
		if err := writeSFTPPacket(p.stream, payload); err != nil {
			return nil, err
		}
	}
	var response sshfx.RawPacket
	if err := response.ReadFrom(p.stream, nil, maxSFTPPacket); err != nil {
		return nil, fmt.Errorf("未收到完整的 SFTP 响应: %w", err)
	}
	if response.RequestID != p.nextID {
		return nil, errors.New("SFTP 响应与请求不匹配")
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
		if errors.Is(err, io.EOF) {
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
	response, err := p.request(req, sshfx.PacketTypeHandle)
	if err != nil {
		return nil, err
	}
	return &sftpHandle{protocol: p, id: response.(*sshfx.HandlePacket).Handle, name: name}, nil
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
	offset   uint64
}

func (f *sftpHandle) Close() error {
	return f.protocol.status(&sshfx.ClosePacket{Handle: f.id})
}

func (f *sftpHandle) Stat() (fs.FileInfo, error) {
	return f.protocol.attributes(&sshfx.FStatPacket{Handle: f.id}, f.name)
}

func (f *sftpHandle) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	response, err := f.protocol.request(&sshfx.ReadPacket{Handle: f.id, Offset: f.offset, Length: uint32(len(b))}, sshfx.PacketTypeData)
	if err != nil {
		return 0, err
	}
	data := response.(*sshfx.DataPacket).Data
	if len(data) == 0 || len(data) > len(b) {
		return 0, errors.New("服务器返回无效的 SFTP 数据块")
	}
	f.offset += uint64(len(data))
	return copy(b, data), nil
}

func (f *sftpHandle) Write(b []byte) (int, error) {
	if err := f.protocol.status(&sshfx.WritePacket{Handle: f.id, Offset: f.offset, Data: b}); err != nil {
		return 0, err
	}
	f.offset += uint64(len(b))
	return len(b), nil
}
