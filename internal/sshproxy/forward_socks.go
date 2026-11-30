package sshproxy

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
)

func readSOCKS5Target(conn io.ReadWriter) (string, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(conn, prefix[:2]); err != nil || prefix[0] != 5 || prefix[1] == 0 {
		return "", errors.New("无效的 SOCKS5 握手")
	}
	methods := make([]byte, int(prefix[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return "", err
	}
	if !strings.ContainsRune(string(methods), 0) {
		_, _ = conn.Write([]byte{5, 255})
		return "", errors.New("SOCKS5 客户端未提供无需认证的模式")
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(conn, prefix[:]); err != nil {
		return "", err
	}
	if prefix[0] != 5 || prefix[1] != 1 || prefix[2] != 0 {
		_ = writeSOCKS5Status(conn, 7)
		return "", errors.New("SOCKS5 仅支持 TCP CONNECT")
	}
	var n int
	switch prefix[3] {
	case 1:
		n = net.IPv4len
	case 4:
		n = net.IPv6len
	case 3:
		if _, err := io.ReadFull(conn, prefix[:1]); err != nil {
			return "", err
		}
		n = int(prefix[0])
	default:
		_ = writeSOCKS5Status(conn, 8)
		return "", errors.New("不支持的 SOCKS5 地址")
	}
	data := make([]byte, n+2)
	if _, err := io.ReadFull(conn, data); err != nil {
		return "", err
	}
	host := string(data[:n])
	if prefix[3] != 3 {
		host = net.IP(data[:n]).String()
	}
	target := net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(data[n:]))))
	if !validTCPAddress(target) {
		_ = writeSOCKS5Status(conn, 8)
		return "", errors.New("无效的 SOCKS5 目标")
	}
	return target, nil
}

func writeSOCKS5Status(w io.Writer, code byte) error {
	_, err := w.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}
