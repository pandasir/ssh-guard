package ai

import (
	"strings"
	"testing"
)

func TestConfigReplacement(t *testing.T) {
	if text, ok := ConfigReplacement(`{"replacement":"\t# 说明\r\nport = 8080\n"}`); !ok || text != "\t# 说明\nport = 8080\n" {
		t.Fatal("valid replacement rejected")
	}
	for _, raw := range []string{
		`{"replacement":"incomplete"`, `{"replacement":null}`, `{}`,
		`{"replacement":"first","replacement":"second"}`, `{"replacement":"value","path":"other"}`,
		`{"offset":0,"replacement":"x"}`, `{"replacement":"value"}{}`,
		`{"replacement":"⟦REDACTED⟧"}`, `{"replacement":"⟦HOST_1⟧"}`,
		`{"replacement":"\u001b[0m"}`, `{"replacement":"\u202e"}`, `{"replacement":"\u0000"}`,
		`{"replacement":"` + strings.Repeat("x", MaxTextBytes) + `"}`,
	} {
		if _, ok := ConfigReplacement(raw); ok {
			t.Fatal("accepted an incomplete, ambiguous, redacted or unsafe replacement")
		}
	}
}
