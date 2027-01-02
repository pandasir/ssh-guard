package sshproxy

import "testing"

func TestHistoryRequiresPromptAndConfirmation(t *testing.T) {
	h := &shellHistory{writes: make(chan historyWrite, 8)}
	h.editor.enabled = true
	send := func(line string) { h.input([]byte(line+"\r"), false) }
	output := func(data string) { h.observeOutput([]byte(data), false) }
	output("Password: ")
	send("never retained")
	output("\r\nops$ ")
	send("stty -echo")
	output("\r\nops$ ")
	send("uname -a")
	output("uname -a\r\nlinux\nops$ ")
	if len(h.writes) != 1 || string((<-h.writes).command) != "uname -a" {
		t.Fatal("expected only echoed command")
	}
	output("\r\nops$")
	output(" \x1b[?20")
	output("04h")
	send("uptime")
	output("uptime\r\nops$ ")
	if len(h.writes) != 1 || string((<-h.writes).command) != "uptime" {
		t.Fatal("missed split plain shell prompt")
	}
	h.input([]byte("partial"), false)
	h.observeOutput([]byte("\x1b[?1049h"), true)
	send("vim input")
	output("vim input\r\n")
	h.observeMarker([]byte("133;A"), false, nil)
	h.observeMarker([]byte("133;B"), true, nil)
	h.input([]byte("blocked\r"), true)
	h.observeMarker([]byte("133;C"), false, nil)
	h.observeMarker([]byte("133;B"), true, nil)
	send("typed without confirmation")
	h.observeMarker([]byte("133;A"), false, nil)
	if len(h.writes) != 0 {
		t.Fatal("accepted unconfirmed, alternate-screen or blocked input")
	}
}
