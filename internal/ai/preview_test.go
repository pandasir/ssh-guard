package ai

import (
	"errors"
	"strings"
	"testing"
)

func TestPreview(t *testing.T) {
	samples := []string{
		"Authorization: Bearer sensitive", "access_token = sensitive", "password: sensitive", "--password=sensitive",
		"{\"api_key\":\"sensitive\"}", "mysql -psensitive", "Cookie: sensitive", "密码：sensitive",
		"https://usr:sensitive@example.org/", "-----BEGIN OPENSSH PRIVATE KEY-----\nsensitive\n-----END OPENSSH PRIVATE KEY-----",
	}
	names := []string{"web", "web-01", "a"}
	for _, input := range samples {
		text, err := Redact(input, names)
		if err != nil || strings.Contains(text, "sensitive") || !strings.Contains(text, masked) {
			t.Errorf("unmasked %q: %q %v", input, text, err)
		}
	}
	text, err := Redact("WEB-01 10.0.0.2:22 web-01 10.0.0.2. [2001:db8::1] find . -print", names)
	if err != nil || text != "⟦HOST_3⟧ ⟦HOST_1⟧:22 ⟦HOST_3⟧ ⟦HOST_1⟧. [⟦HOST_2⟧] find . -print" {
		t.Fatal(text, err)
	}
	if again, err := Redact(text, names); err != nil || again != text {
		t.Fatalf("preview changed: %q, %v", again, err)
	}
	for _, s := range []string{"-----BEGIN PRIVATE KEY-----\npart", "-----END RSA PRIVATE KEY-----", "\033[31mred", "\x00"} {
		if _, err := Redact(s, nil); !errors.Is(err, ErrSensitive) {
			t.Fatal("expected refusal", err)
		}
	}
	exact := strings.Repeat(" 中文 ", MaxTextBytes/8)
	if text, err := Redact(exact, nil); err != nil || text != exact {
		t.Fatal(err)
	}
	if _, err := Redact(exact+"x", nil); !errors.Is(err, ErrPreviewSize) {
		t.Fatal(err)
	}
}

func TestPreviewMasksCredentialsAndRejectsUnclearBoundaries(t *testing.T) {
	for _, line := range []string{
		"sshpass -pExample ssh server",
		"curl -ualice:Example https://example.org/",
		"https://example.org/path?key=Example", "ssh -p 22 host --pass Example",
		"--passwd Example", "--pass Example", "AWS_ACCESS_KEY_ID=Example",
		"Bearer Example", "api_key=\"Example\"", "token = '''Example'''", "secret: !!str \"Example\"",
	} {
		got, err := Redact("before\r\n"+line+"\r\nafter", nil)
		if err != nil || strings.Contains(got, "Example") || !strings.Contains(got, masked) || !strings.HasSuffix(got, "\nafter") {
			t.Errorf("credential line was not isolated: %v", err)
		}
	}
	for _, input := range []string{
		"token:\n  Example", "\"api_key\":\n  \"Example\"", "Authorization: Bearer\r\n Example",
		"Proxy-Authorization: Basic partial\n\tExample", "secret: |-\n  Example", "token=\\\nExample",
		"token=\"unclosed\\\"\nExample\"", "api\u200b_key=Example", "token=\u2028Example",
		"token = \"\"\"first\nExample\n\"\"\"", "api_key = '''\nExample\n'''",
		"secret: !!str |\n  Example", "token: &auth !!str >-\n  Example",
		"secret: !<tag:yaml.org,2002:str> &auth |2-\n  Example",
		"api_key: !!str \"open\n  Example\"", "secret: # next line\n  Example",
		"token: 'it''s\n  Example'", "secret: plain\n\n  Example",
		"  Authorization: Basic partial\n  Example",
		"-----BEGIN RSA PRIVATE KEY-----\nExample\n-----END OPENSSH PRIVATE KEY-----",
	} {
		if got, err := Redact(input, nil); got != "" || !errors.Is(err, ErrSensitive) {
			t.Errorf("ambiguous credential accepted: %v", err)
		}
	}
}

func TestPreviewPreservesServiceNamesAndPorts(t *testing.T) {
	const commands = "journalctl -u nginx\nssh -p 22 host\nsudo docker run -p 8080:80 nginx"
	if got, err := Redact(commands, nil); err != nil || got != commands {
		t.Fatalf("unexpected command changes: %q, %v", got, err)
	}
}

func TestPreviewKeepsAddressAliasesStable(t *testing.T) {
	input := "ip:2001:db8::1 [::ffff:192.0.2.1]:443\n[2001:0db8::1] ::ffff:192.0.2.1\nreserved ⟦HOST_1⟧ api.internal"
	names := []string{"api.internal"}
	got, err := Redact(input, names)
	want := "ip:⟦HOST_2⟧ [⟦HOST_3⟧]:443\n[⟦HOST_2⟧] ⟦HOST_3⟧\nreserved ⟦HOST_1⟧ ⟦HOST_4⟧"
	if err != nil || got != want {
		t.Fatalf("unexpected aliases: %q, %v", got, err)
	}
	if next, err := Redact(got, names); err != nil || next != got {
		t.Fatalf("second preview changed: %q, %v", next, err)
	}
	if text, err := Redact("12:45:00:192.0.2.1", nil); err != nil || text != "12:45:00:⟦HOST_1⟧" {
		t.Fatalf("address following timestamp: %q, %v", text, err)
	}
}

func TestAliasRedactorKeepsAssignedIPsAndRealNamesDistinct(t *testing.T) {
	redact := AliasRedactor(map[string]string{
		"192.0.2.10": "H1", "h1": "H2", "H2": "", "H1.example": "H3",
		"2001:0db8::1": "H4", "Ops": "H3", "ops": "H4",
	})
	input := "192.0.2.10 H1 h2 h1.example [2001:DB8::1] 12:45:00:192.0.2.10 OPS 203.0.113.2"
	want := "H1 H2 ⟦REDACTED⟧ H3 [H4] 12:45:00:H1 ⟦REDACTED⟧ ⟦REDACTED⟧"
	if got, err := redact(input); err != nil || got != want {
		t.Fatalf("a replacement was reinterpreted as an identity: %q, %v", got, err)
	}
}

func TestPreviewAppliesSizeLimitAfterMasking(t *testing.T) {
	big := strings.Repeat("x", MaxTextBytes)
	if got, err := Redact("api_key="+big+"\nend", nil); err != nil || got != masked+"\nend" {
		t.Fatalf("masked field: %v", err)
	}
	if got, err := Redact(big+"\n", nil); got != "" || !errors.Is(err, ErrPreviewSize) {
		t.Fatal("trailing newline not counted")
	}
	if got, err := Redact(strings.Repeat("x\n", MaxTextBytes), []string{"x"}); got != "" || !errors.Is(err, ErrPreviewSize) {
		t.Fatal("alias expansion not counted")
	}
}

func TestCandidateAndDisplay(t *testing.T) {
	const good = "```sh\necho 你好\n```"
	if body, command := ParseReply("说明\n" + good + "\n完成"); command != "echo 你好" || body != "说明\n完成" {
		t.Fatal("valid candidate rejected")
	}
	if body, command := ParseReply(strings.ReplaceAll(good, "\n", "\r\n")); body != "" || command != "echo 你好" {
		t.Fatal("CRLF changed the candidate")
	}
	for _, s := range []string{good + "\n" + good, good[:len(good)-1], "echo hello", "```sh\nls\ndf\n```", "```bash\nls ⟦HOST_2⟧\n```", "```bash\necho \u202ex\n```", "```sh\necho \033[32m\n```", "```sh\n" + strings.Repeat("a", 16385) + "\n```"} {
		if _, command := ParseReply(s); command != "" {
			t.Fatal("ambiguous or unsafe command accepted")
		}
	}
	if VisibleText("a\n\x1b[33m\u202e") != "a\n⟨U+001B⟩[33m⟨U+202E⟩" {
		t.Fatal("controls not rendered visibly")
	}
	for _, command := range []string{"echo abc \\", "echo 'unterminated", "echo test |"} {
		if _, candidate := ParseReply("```sh\n" + command + "\n```"); candidate != "" {
			t.Errorf("incomplete command accepted: %q", command)
		}
	}
}
