package sshproxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ssh-guard/internal/store"

	"golang.org/x/net/proxy"
)

func ValidateUpstreamProxy(kind store.ProxyKind, address string) error {
	switch kind {
	case store.ProxyDirect:
		return nil
	case store.ProxyHTTP, store.ProxySOCKS5:
		if !validTCPAddress(address) {
			return fmt.Errorf("代理地址必须包含主机和端口，例如 127.0.0.1:1080")
		}
		return nil
	default:
		return fmt.Errorf("不支持的代理类型")
	}
}

func validTCPAddress(address string) bool {
	host, portText, err := net.SplitHostPort(address)
	if err != nil || host == "" || strings.ContainsAny(host, "/\\@") ||
		strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	port, err := strconv.Atoi(portText)
	return err == nil && port > 0 && port <= 65535
}

type proxyDialer struct{ dial transportDialer }

func (d proxyDialer) Dial(network, addr string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, addr)
}

func (d proxyDialer) DialContext(ctx context.Context, _ string, addr string) (net.Conn, error) {
	if d.dial != nil {
		return d.dial(ctx, addr)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
}

func upstreamTransport(kind store.ProxyKind, address string, fallback transportDialer) (transportDialer, error) {
	if err := ValidateUpstreamProxy(kind, address); err != nil {
		return nil, err
	}
	if kind == store.ProxyDirect {
		return fallback, nil
	}
	base := proxyDialer{fallback}
	var dial transportDialer
	if kind == store.ProxySOCKS5 {
		socks, err := proxy.SOCKS5("tcp", address, nil, base)
		if err != nil {
			return nil, err
		}
		socksContext := socks.(proxy.ContextDialer)
		dial = func(ctx context.Context, target string) (net.Conn, error) {
			return socksContext.DialContext(ctx, "tcp", target)
		}
	} else {
		dial = func(ctx context.Context, target string) (net.Conn, error) {
			return connectHTTPProxy(ctx, base, address, target)
		}
	}
	return func(ctx context.Context, target string) (net.Conn, error) {
		conn, err := dial(ctx, target)
		if err != nil {
			return nil, fmt.Errorf("%s 代理 %s：%w", kind, address, err)
		}
		return conn, nil
	}, nil
}

func connectHTTPProxy(ctx context.Context, dial proxyDialer, address, target string) (net.Conn, error) {
	if !validTCPAddress(target) {
		return nil, fmt.Errorf("无效的 SSH 目标地址")
	}
	conn, err := dial.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	success := false
	defer func() {
		stop()
		if !success {
			conn.Close()
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return nil, err
	}
	input := &io.LimitedReader{R: conn, N: 32 << 10}
	reader := bufio.NewReader(input)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("CONNECT 请求被拒绝（HTTP %d）", response.StatusCode)
	}
	if !stop() {
		return nil, ctx.Err()
	}
	conn.SetDeadline(time.Time{})
	input.N = math.MaxInt64
	success = true
	return bufferedProxyConn{Conn: conn, reader: reader}, nil
}

type bufferedProxyConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c bufferedProxyConn) Read(p []byte) (int, error) { return c.reader.Read(p) }
