package sshproxy

import (
	"context"
	"errors"
	"io"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

var errTransferSizeChanged = errors.New("源文件大小在传输期间发生变化")

// Upload reuses one block. Once send returns, SSH owns the bytes and only
// the length of each unacknowledged WRITE needs to stay in the window.
func (f *sftpHandle) upload(ctx context.Context, src io.Reader, size int64, meter *transferMeter) error {
	return f.uploadFrom(ctx, src, 0, size, meter)
}

func (f *sftpHandle) uploadFrom(ctx context.Context, src io.Reader, offset, size int64, meter *transferMeter) (result error) {
	if offset < 0 || offset > size {
		return errTransferSizeChanged
	}
	w := f.protocol.window(sshfx.PacketTypeStatus)
	defer func() { w.drain(result, meter) }()
	buf := make([]byte, min(size, sftpBlockSize))
	defer clear(buf)
	for offset < size || len(w.pending) != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		for offset < size && len(w.pending) < sftpWindowSize {
			if err := ctx.Err(); err != nil {
				return err
			}
			block := buf[:min(size-offset, sftpBlockSize)]
			if _, err := io.ReadFull(src, block); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					return errTransferSizeChanged
				}
				return err
			}
			req := &sshfx.WritePacket{Handle: f.id, Offset: uint64(offset), Data: block}
			if err := w.send(ctx, req, len(block)); err != nil {
				return err
			}
			offset += int64(len(block))
		}
		n, _, err := w.receive()
		if err != nil {
			return err
		}
		meter.add(ctx, n, size)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The source may have grown while the last acknowledgements were in flight.
	var extra [1]byte
	n, err := src.Read(extra[:])
	clear(extra[:])
	if n != 0 || err == nil {
		return errTransferSizeChanged
	}
	if !errors.Is(err, io.EOF) {
		return err
	}
	if size == 0 {
		meter.add(ctx, 0, 0)
	}
	return ctx.Err()
}

type sftpReadBlock struct {
	offset    int64 // next unread byte, including after a short DATA reply
	remaining int
	buffer    []byte // allocated only for short or out-of-order responses
}

func (b *sftpReadBlock) accept(data []byte, inOrder bool) error {
	if len(data) == 0 || len(data) > b.remaining {
		return errors.New("服务器返回无效的 SFTP 数据块")
	}
	if !inOrder || len(data) < b.remaining || len(b.buffer) != 0 {
		if b.buffer == nil {
			b.buffer = make([]byte, 0, b.remaining)
		}
		b.buffer = append(b.buffer, data...)
	}
	b.offset += int64(len(data))
	b.remaining -= len(data)
	return nil
}

func (f *sftpHandle) download(ctx context.Context, dst io.Writer, size int64, meter *transferMeter) error {
	return f.downloadFrom(ctx, dst, 0, size, meter)
}

func (f *sftpHandle) downloadFrom(ctx context.Context, dst io.Writer, start, size int64, meter *transferMeter) error {
	if err := f.readRange(ctx, dst, start, size, meter); err != nil {
		return err
	}
	// Probe after all ranges have arrived, without writing beyond the size
	// approved by the caller (in particular the bounded text editor).
	probe := &sshfx.ReadPacket{Handle: f.id, Offset: uint64(size), Length: 1}
	_, err := f.protocol.request(probe, sshfx.PacketTypeData)
	clear(f.protocol.input[:])
	if err == nil {
		return errTransferSizeChanged
	}
	if !errors.Is(err, sshfx.StatusEOF) {
		return err
	}
	if size == 0 {
		meter.add(ctx, 0, 0)
	}
	return ctx.Err()
}

// Read [start, size) in file order, including prefixes that end before EOF.
// A completed block waiting behind a gap still occupies its window slot.
func (f *sftpHandle) readRange(ctx context.Context, dst io.Writer, start, size int64, meter *transferMeter) (result error) {
	if start < 0 || start > size {
		return errTransferSizeChanged
	}
	w := f.protocol.window(sshfx.PacketTypeData)
	// Packet type, request ID, string length and payload.
	w.scratch = make([]byte, 9+min(size, sftpBlockSize))
	defer clear(w.scratch)
	defer func() { w.drain(result, nil) }()
	var blocks [sftpWindowSize]sftpReadBlock
	defer func() {
		for _, block := range blocks {
			clear(block.buffer[:cap(block.buffer)])
		}
	}()
	send := func(i int) error {
		b := &blocks[i]
		return w.send(ctx, &sshfx.ReadPacket{Handle: f.id, Offset: uint64(b.offset), Length: uint32(b.remaining)}, i)
	}
	next, copied := start, start
	var head, used int
	for copied < size {
		if err := ctx.Err(); err != nil {
			return err
		}
		for used < len(blocks) && next < size {
			i := (head + used) % len(blocks)
			block := &blocks[i]
			block.offset = next
			block.remaining = int(min(size-next, sftpBlockSize))
			if err := send(i); err != nil {
				return err
			}
			next += int64(block.remaining)
			used++
		}
		i, packet, err := w.receive()
		if errors.Is(err, sshfx.StatusEOF) {
			return errTransferSizeChanged
		}
		if err != nil {
			return err
		}
		data := packet.(*sshfx.DataPacket).Data
		block := &blocks[i]
		if err := block.accept(data, i == head); err != nil {
			return err
		}
		if block.remaining > 0 {
			if err := send(i); err != nil {
				return err
			}
			continue
		}
		// The head can be written directly from scratch. Every subsequent
		// completed block must have arrived early and owns its buffered data.
		for used > 0 && blocks[head].remaining == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			front := &blocks[head]
			if len(front.buffer) > 0 {
				data = front.buffer
			}
			n, err := dst.Write(data)
			copied += int64(n)
			meter.add(ctx, n, size)
			if err != nil {
				return err
			}
			if n != len(data) {
				return io.ErrShortWrite
			}
			front.buffer = front.buffer[:0]
			head = (head + 1) % len(blocks)
			used--
		}
	}
	return ctx.Err()
}
