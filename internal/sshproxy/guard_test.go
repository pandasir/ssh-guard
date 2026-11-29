package sshproxy

import (
	"strings"
	"testing"
)

func TestCommandGuardBlocksHighRiskCommands(t *testing.T) {
	cases := []struct {
		name    string
		cmd     string
		blocked bool
	}{
		// Safe commands
		{"safe ls", "ls -la /var/log\r", false},
		{"safe rm relative", "rm -rf ./tmp/cache\r", false},
		{"safe rm tmp subdir", "rm -rf /tmp/my-build\r", false},
		{"safe rm tmp glob", "rm -rf /tmp/*\r", false},
		{"safe rm home subdir", "rm -rf ~/tmp/cache\r", false},
		{"safe rm non-recursive", "rm /etc/hosts\r", false},
		{"safe echo dangerous text", "echo 'rm -rf /'\r", false},
		{"safe find with filter", "find /var/log -name '*.old' -delete\r", false},
		{"safe shutdown cancel", "shutdown -c\r", false},
		{"safe command -v", "command -v reboot\r", false},
		{"safe chmod non-root", "chmod -R 755 /var/www/app\r", false},

		// Core destructive rm variants
		{"rm root", "rm -rf /\r", true},
		{"rm double slash", "rm -rf //\r", true},
		{"rm root glob", "rm -rf /*\r", true},
		{"rm long flags", "rm --recursive --force /\r", true},
		{"rm no-preserve-root", "rm --no-preserve-root -r /tmp/foo\r", true},
		{"rm etc", "sudo rm -rf /etc\r", true},
		{"rm etc subdir", "rm -rf /etc/ssh\r", true},
		{"rm home tilde", "rm -rf ~\r", true},
		{"rm home tilde slash", "rm -rf ~/\r", true},
		{"rm home tilde glob", "rm -rf ~/*\r", true},
		{"rm $HOME", "rm -rf $HOME\r", true},
		{"rm ${HOME}/", "rm -rf ${HOME}/\r", true},
		{"cd root then rm glob", "cd / && rm -rf *\r", true},
		{"cd etc then rm dot", "cd /etc; rm -rf .\r", true},
		{"cd subshell restored", "(cd / && echo ok) && rm -rf ./tmp\r", false},

		// Wrappers and nested shells
		{"sudo with flags", "sudo -u root -H rm -rf /\r", true},
		{"sudo -s reboot", "sudo -s reboot\r", true},
		{"env wrapper", "env LANG=C rm -rf /\r", true},
		{"bash -c", `bash -c "rm -rf /"` + "\r", true},
		{"sh -c", "sh -c 'reboot'\r", true},
		{"eval", "eval 'rm -rf /'\r", true},
		{"su -c", "su -c 'mkfs.ext4 /dev/sda1'\r", true},

		// Disk, block devices, mv, find, permissions, power, firewall, fork bomb
		{"mkfs", "mkfs.ext4 /dev/sda1\r", true},
		{"wipefs", "wipefs -a /dev/nvme0n1\r", true},
		{"dd block dev", "dd if=/dev/zero of=/dev/nvme0n1 bs=4M\r", true},
		{"redirect to dev", "cat /dev/zero > /dev/sda\r", true},
		{"tee to dev", "echo x | tee /dev/vda\r", true},
		{"find / -delete", "find / -delete\r", true},
		{"mv /etc", "mv /etc /tmp/backup\r", true},
		{"chmod 777 /", "chmod -R 777 /\r", true},
		{"chown -R /etc", "chown -R nobody:nobody /etc\r", true},
		{"sudo reboot", "sudo reboot\r", true},
		{"systemctl reboot", "systemctl reboot\r", true},
		{"init 0", "init 0\r", true},
		{"iptables -F", "iptables -F\r", true},
		{"iptables --flush", "iptables --flush\r", true},
		{"nft flush ruleset", "nft flush ruleset\r", true},
		{"classic fork bomb", ":(){ :|:& };:\r", true},
		{"named fork bomb", "bomb(){ bomb|bomb& };bomb\r", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := NewCommandGuard(true)
			res := g.Feed([]byte(tc.cmd))
			if res.Blocked != tc.blocked {
				t.Errorf("command %q: got blocked=%v (rule=%q), want %v", tc.cmd, res.Blocked, res.Rule, tc.blocked)
			}
		})
	}
}

func TestCommandGuardHandlesEditingAndControlKeys(t *testing.T) {
	t.Run("Ctrl+C clears buffer", func(t *testing.T) {
		g := NewCommandGuard(true)
		if res := g.Feed([]byte("rm -rf /")); res.Blocked {
			t.Fatal("should not block before Enter")
		}
		if res := g.Feed([]byte{0x03}); res.Blocked {
			t.Fatal("Ctrl+C should clear line buffer")
		}
		if res := g.Feed([]byte("echo hello\r")); res.Blocked {
			t.Fatal("safe command after Ctrl+C should not be blocked")
		}
	})

	t.Run("left arrow and delete reconstructs rm -rf /", func(t *testing.T) {
		g := NewCommandGuard(true)
		// Type "rm -rf /tmp/x", move left 5 (before "tmp/x"), delete 5 chars -> "rm -rf /"
		input := "rm -rf /tmp/x" +
			strings.Repeat("\x1b[D", 5) +
			strings.Repeat("\x1b[3~", 5) +
			"\r"
		res := g.Feed([]byte(input))
		if !res.Blocked {
			t.Fatalf("expected block after cursor edit to rm -rf /, got %+v", res)
		}
	})

	t.Run("Ctrl+A and insert fixes safe to dangerous", func(t *testing.T) {
		g := NewCommandGuard(true)
		// Type "rf /", Ctrl+A, insert "rm -", Enter
		res := g.Feed([]byte("rf /\x01rm -\r"))
		if !res.Blocked {
			t.Fatalf("expected block after Ctrl+A edit, got %+v", res)
		}
	})

	t.Run("Ctrl+W kills last word", func(t *testing.T) {
		g := NewCommandGuard(true)
		// "rm -rf /tmp/x" -> Ctrl+W -> "rm -rf " -> "/" -> Enter
		res := g.Feed([]byte("rm -rf /tmp/x\x17/\r"))
		if !res.Blocked {
			t.Fatalf("expected block after Ctrl+W edit, got %+v", res)
		}
	})

	t.Run("SS3 arrow keys do not leak characters into buffer", func(t *testing.T) {
		g := NewCommandGuard(true)
		// Type "rm -rf /x", SS3 Left (\x1bOD), Delete (\x1b[3~) -> "rm -rf /"
		res := g.Feed([]byte("rm -rf /x\x1bOD\x1b[3~\r"))
		if !res.Blocked {
			t.Fatalf("expected block after SS3 left + delete, got %+v", res)
		}

		// SS3 Up (\x1bOA) marks history recall unknown, does not append 'A'
		g2 := NewCommandGuard(true)
		g2.Feed([]byte("ls\x1bOA"))
		if string(g2.line) != "ls" {
			t.Fatalf("expected line to remain %q, got %q", "ls", string(g2.line))
		}
		if !g2.unknown {
			t.Fatal("expected SS3 Up arrow to mark line unknown")
		}
	})

	t.Run("Tab completion partial mode", func(t *testing.T) {
		g := NewCommandGuard(true)
		res := g.Feed([]byte("rm -rf /e\t\r"))
		if !res.Blocked {
			t.Fatal("expected rm -rf /e<Tab> to be blocked conservatively")
		}
		if !strings.Contains(res.Rule, "Tab") {
			t.Errorf("expected partial suffix in rule, got %q", res.Rule)
		}

		// Tab completing inside /tmp/foo should NOT false-positive
		g2 := NewCommandGuard(true)
		if res := g2.Feed([]byte("rm -rf /tmp/foo\t\r")); res.Blocked {
			t.Fatalf("unexpected block on /tmp/foo<Tab>: %+v", res)
		}
	})
}

func TestCommandGuardHeredocAndMultiline(t *testing.T) {
	t.Run("cat heredoc with reboot text is not blocked", func(t *testing.T) {
		g := NewCommandGuard(true)
		for _, line := range []string{"cat <<EOF\r", "reboot\r", "rm -rf /\r", "EOF\r"} {
			if res := g.Feed([]byte(line)); res.Blocked {
				t.Fatalf("heredoc line %q should not be blocked: %+v", line, res)
			}
		}
	})

	t.Run("bash heredoc with rm -rf / is blocked on terminator", func(t *testing.T) {
		g := NewCommandGuard(true)
		if res := g.Feed([]byte("bash <<EOF\r")); res.Blocked {
			t.Fatalf("header should not block: %+v", res)
		}
		if res := g.Feed([]byte("rm -rf /\r")); res.Blocked {
			t.Fatalf("incomplete heredoc body should not block before EOF: %+v", res)
		}
		if res := g.Feed([]byte("EOF\r")); !res.Blocked {
			t.Fatal("expected bash heredoc with rm -rf / to block on EOF")
		}
	})

	t.Run("multi-line paste forwards preceding safe commands", func(t *testing.T) {
		g := NewCommandGuard(true)
		payload := "echo hello\rrm -rf /\r"
		res := g.Feed([]byte(payload))
		if !res.Blocked {
			t.Fatal("expected second line to be blocked")
		}
		wantForward := len("echo hello\r")
		if res.Forward != wantForward {
			t.Fatalf("got Forward=%d (%q), want %d (%q)", res.Forward, payload[:res.Forward], wantForward, payload[:wantForward])
		}
	})

	t.Run("bracketed paste blocks dangerous command on Enter", func(t *testing.T) {
		g := NewCommandGuard(true)
		if res := g.Feed([]byte("\x1b[200~rm -rf /\x1b[201~")); res.Blocked {
			t.Fatal("bracketed paste without Enter should not block yet")
		}
		if res := g.Feed([]byte("\r")); !res.Blocked {
			t.Fatal("expected Enter after bracketed paste to block")
		}
	})
}

func TestCommandGuardAltScreenSuspendsInEditors(t *testing.T) {
	g := NewCommandGuard(true)

	// Split alternate screen enter sequence across two reads.
	g.ObserveOutput([]byte("starting vim \x1b[?10"))
	g.ObserveOutput([]byte("49hhello"))

	// Typing reboot + Enter inside vim must NOT be blocked.
	if res := g.Feed([]byte("reboot\r")); res.Blocked {
		t.Fatalf("should not block while in alternate screen: %+v", res)
	}

	// Exit alternate screen.
	g.ObserveOutput([]byte("\x1b[?1049l$ "))

	// Now reboot + Enter in the shell must be blocked again.
	if res := g.Feed([]byte("reboot\r")); !res.Blocked {
		t.Fatal("expected guard to resume after exiting alternate screen")
	}
}

func TestCommandGuardDisabledPassesEverythingThrough(t *testing.T) {
	g := NewCommandGuard(false)
	payload := []byte("rm -rf /\r")
	res := g.Feed(payload)
	if res.Blocked || res.Forward != len(payload) {
		t.Fatalf("disabled guard should pass through all bytes, got %+v", res)
	}
}
