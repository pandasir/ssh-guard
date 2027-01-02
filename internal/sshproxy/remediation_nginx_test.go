package sshproxy

import (
	"strings"
	"testing"
)

func TestRemediationUpstreamExactChange(t *testing.T) {
	config := "upstream api {\r\n  server 127.0.0.1:8002; # service=api-a\r\n  server [::1]:8002 weight=2; # service=api-b\r\n}\r\n"
	changed, err := RemediationUpstream([]byte(config), "api-b.service", 8002, 8102)
	if err != nil || string(changed) != strings.Replace(config, "]:8002", "]:8102", 1) {
		t.Fatal(string(changed), err)
	}
	for _, bad := range []string{strings.Replace(config, "api-a", "api-b", 1), strings.Replace(config, "api-b", "app", 1), strings.Replace(config, "[::1]", "remote", 1), strings.Replace(config, "]:8002", "]:9000", 1)} {
		if _, err := RemediationUpstream([]byte(bad), "api-b", 8002, 8102); err == nil {
			t.Fatal("unbound edit accepted")
		}
	}
	main := []byte("# include /etc/other/*.conf;\nhttp {\ninclude /etc/nginx/conf.d/*.conf;\n}\n")
	if !RemediationIncludes(main, "/etc/nginx/conf.d/x.conf") || RemediationIncludes(main, "/etc/other/a.conf") || RemediationIncludes(main, "/etc/nginx/conf.d/another/x.conf") {
		t.Fatal("incorrect include binding")
	}
}
