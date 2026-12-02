package sshproxy

import (
	"strings"
	"testing"

	"ssh-guard/internal/store"
)

func TestOSC7BindsValidDirectoryToAuthenticatedPTY(t *testing.T) {
	calls := 0
	live := &LiveSession{
		host:               &store.Host{Address: "example.test", Name: "demo"},
		onWorkingDirectory: func() { calls++ },
	}
	var stream terminalOSC
	feed := func(values ...string) {
		for _, data := range values {
			stream.feed([]byte(data), live.observeTerminalOSC)
		}
	}
	feed("plain text", "\x1b]", "7;file://EXAMPLE.TEST/home/a%20b\x1b", "\\")
	if got := live.WorkingDirectory(); got.Path != "/home/a b" || got.Revision != 1 || calls != 1 {
		t.Fatalf("split ST directory hint: %+v calls=%d", got, calls)
	}
	for _, value := range []string{
		"file://wrong.test/etc", "file://host:22/home", "file://ops@example.test/home", "file:relative",
		"file:///tmp/%ZZ", "file:///tmp/%00", "file:///tmp/%FF", "file:///tmp/%1B",
		"file:///tmp?query", "file:///tmp/#fragment", "https://example.test/tmp",
		"file:///" + strings.Repeat("a", 4096),
	} {
		feed("\x1b]7;" + value + "\a")
	}
	feed("\x1b]7;file:///home/a%20b\a")
	if calls != 1 {
		t.Fatalf("invalid or repeated hints caused navigation: %d", calls)
	}
	feed("\x1b]7;file:///tmp/%E6%96%87\a")
	if got := live.WorkingDirectory(); got.Path != "/tmp/文" || got.Revision != 2 {
		t.Fatalf("hostless BEL directory hint: %+v", got)
	}
	live.ptyJumpMode = true
	feed("\x1b]7;file:///bootstrap\a")
	if got := live.WorkingDirectory(); got.Revision != 2 {
		t.Fatalf("PTY bootstrap updated the directory: %+v", got)
	}
	live.ptyTargetReady.Store(true)
	feed("\x1b]7;file://demo/target\a")
	if got := live.WorkingDirectory(); got.Path != "/target" || got.Revision != 3 {
		t.Fatalf("target directory hint: %+v", got)
	}
}
