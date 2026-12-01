package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"ssh-guard/internal/store"
)

const proxyCmdStderrLimit = 4 * 1024

// ValidateProxyCommand validates a controlled ProxyCommand executable and
// explicit argument array. Only %h, %p, %r, and %% placeholders are permitted.
func ValidateProxyCommand(bin string, args []string) error {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		return errors.New("ProxyCommand 可执行程序路径不能为空")
	}
	if strings.ContainsFunc(bin, func(r rune) bool { return unicode.IsControl(r) }) {
		return errors.New("ProxyCommand 可执行程序路径包含非法控制字符")
	}
	for i, arg := range args {
		if strings.ContainsFunc(arg, func(r rune) bool { return r == 0 || r == '\r' || r == '\n' }) {
			return fmt.Errorf("ProxyCommand 第 %d 个参数包含非法控制字符", i+1)
		}
		if _, err := expandProxyArg(arg, "host", "22", "user"); err != nil {
			return fmt.Errorf("ProxyCommand 第 %d 个参数无效：%w", i+1, err)
		}
	}
	return nil
}

// ExpandProxyCommandArgs substitutes only %h, %p, %r, and %% in an explicit
// argument slice without invoking a shell.
func ExpandProxyCommandArgs(args []string, host, port, user string) ([]string, error) {
	out := make([]string, len(args))
	for i, arg := range args {
		expanded, err := expandProxyArg(arg, host, port, user)
		if err != nil {
			return nil, fmt.Errorf("ProxyCommand 第 %d 个参数无效：%w", i+1, err)
		}
		out[i] = expanded
	}
	return out, nil
}

func expandProxyArg(arg, host, port, user string) (string, error) {
	var b strings.Builder
	b.Grow(len(arg))
	for i := 0; i < len(arg); i++ {
		if arg[i] != '%' {
			b.WriteByte(arg[i])
			continue
		}
		if i+1 >= len(arg) {
			return "", errors.New("参数末尾存在未闭合的 % 占位符")
		}
		i++
		switch arg[i] {
		case 'h':
			b.WriteString(host)
		case 'p':
			b.WriteString(port)
		case 'r':
			b.WriteString(user)
		case '%':
			b.WriteByte('%')
		default:
			return "", fmt.Errorf("不支持的占位符 %%%c（仅允许 %%h、%%p、%%r、%%%%）", arg[i])
		}
	}
	return b.String(), nil
}

type limitedStderr struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *limitedStderr) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buf.Len() < proxyCmdStderrLimit {
		rem := proxyCmdStderrLimit - l.buf.Len()
		if len(p) > rem {
			_, _ = l.buf.Write(p[:rem])
		} else {
			_, _ = l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedStderr) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.TrimSpace(l.buf.String())
}

type proxyCmdAddr string

func (a proxyCmdAddr) Network() string { return "proxycmd" }
func (a proxyCmdAddr) String() string  { return string(a) }

// proxyCmdConn wraps a controlled ProxyCommand subprocess's stdin/stdout as a
// net.Conn and guarantees deterministic child process termination on Close.
type proxyCmdConn struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    *limitedStderr
	remote    string
	waitDone  chan struct{}
	closeOnce sync.Once

	deadlineMu    sync.Mutex
	deadlineTimer *time.Timer
}

func dialProxyCommand(ctx context.Context, host store.Host) (net.Conn, error) {
	if err := ValidateProxyCommand(host.ProxyCmdBin, host.ProxyCmdArgs); err != nil {
		return nil, err
	}
	port := host.Port
	if port <= 0 {
		port = 22
	}
	expanded, err := ExpandProxyCommandArgs(host.ProxyCmdArgs, host.Address, strconv.Itoa(port), host.Username)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cmd := exec.Command(strings.TrimSpace(host.ProxyCmdBin), expanded...)
	prepareProxyCmdProcess(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 ProxyCommand stdin 管道失败：%w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("创建 ProxyCommand stdout 管道失败：%w", err)
	}
	stderr := &limitedStderr{}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("启动 ProxyCommand (%s) 失败：%w", host.ProxyCmdBin, err)
	}

	conn := &proxyCmdConn{
		cmd:      cmd,
		stdin:    stdin,
		stdout:   stdout,
		stderr:   stderr,
		remote:   hostEndpoint(host).String(),
		waitDone: make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(conn.waitDone)
	}()

	stop := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	if !stop() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	return conn, nil
}

func (c *proxyCmdConn) Read(p []byte) (int, error) {
	n, err := c.stdout.Read(p)
	if err != nil && n == 0 {
		if msg := c.stderr.String(); msg != "" {
			return 0, fmt.Errorf("%w (ProxyCommand stderr: %s)", err, msg)
		}
	}
	return n, err
}

func (c *proxyCmdConn) Write(p []byte) (int, error) {
	return c.stdin.Write(p)
}

func (c *proxyCmdConn) Close() error {
	c.closeOnce.Do(func() {
		c.clearDeadlineTimer()
		_ = c.stdin.Close()
		_ = c.stdout.Close()
		terminateProxyCmdProcess(c.cmd)
		select {
		case <-c.waitDone:
		case <-time.After(2 * time.Second):
		}
	})
	return nil
}

func (c *proxyCmdConn) clearDeadlineTimer() {
	c.deadlineMu.Lock()
	if c.deadlineTimer != nil {
		c.deadlineTimer.Stop()
		c.deadlineTimer = nil
	}
	c.deadlineMu.Unlock()
}

func (c *proxyCmdConn) LocalAddr() net.Addr  { return proxyCmdAddr("local-stdio") }
func (c *proxyCmdConn) RemoteAddr() net.Addr { return proxyCmdAddr(c.remote) }

func (c *proxyCmdConn) SetDeadline(t time.Time) error {
	c.clearDeadlineTimer()
	if t.IsZero() {
		return nil
	}
	d := time.Until(t)
	if d <= 0 {
		_ = c.Close()
		return nil
	}
	c.deadlineMu.Lock()
	c.deadlineTimer = time.AfterFunc(d, func() { _ = c.Close() })
	c.deadlineMu.Unlock()
	return nil
}

func (c *proxyCmdConn) SetReadDeadline(t time.Time) error  { return c.SetDeadline(t) }
func (c *proxyCmdConn) SetWriteDeadline(t time.Time) error { return c.SetDeadline(t) }
