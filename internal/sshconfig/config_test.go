package sshconfig

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ssh-guard/internal/store"
)

func TestPreviewUsesFirstMatchAndResolvesJumpReferences(t *testing.T) {
	home := t.TempDir()
	key := filepath.Join(home, "space key")
	if err := os.WriteFile(key, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	conf := `
# Duplicate Host declarations are merged in precedence order.
Host app
  HostName=app.internal
  IdentityFile "~/space key" # inline comment
  IdentityFile ~/.ssh/missing
  IdentityFile ${UNSUPPORTED}/unsafe
  ProxyJump relay,agent@edge.example:2222
Host app
  HostName wrong.example
  User deploy
Host relay
  HostName relay.example
Host app-* !app-test app-blue app-test
  Port 2200
Host *
  User fallback
  Port 22
`
	list, err := Preview(strings.NewReader(conf), PreviewOptions{
		HomeDir: home, Username: "local",
		Hosts: []store.Host{
			{ID: 5, Name: "Edge", Address: "edge.example", Port: 2222, Username: "agent"},
			{ID: 6, Name: "app-blue", Address: "other.example", Port: 22, Username: "fallback"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 4 {
		t.Fatalf("alias count = %d", len(list))
	}
	app := list[0]
	if app.Name != "app" || app.Address != "app.internal" || app.Username != "deploy" || app.Port != 22 ||
		app.Invalid || app.RoutePending || app.Conflict != "" {
		t.Fatalf("effective app config = %+v", app)
	}
	if !slices.Equal(app.Jumps, []Jump{{Alias: "relay"}, {HostID: 5, Address: "edge.example", Port: 2222, Username: "agent"}}) {
		t.Fatalf("jump sequence = %+v", app.Jumps)
	}
	if len(app.Identities) != 3 || app.Identities[0] != (Identity{Path: key}) ||
		app.Identities[1].Issue == "" || app.Identities[2].Issue == "" {
		t.Fatalf("identities = %+v", app.Identities)
	}
	if list[2].Conflict != "app-blue" || list[2].Port != 2200 || list[3].Port != 22 {
		t.Fatalf("conflict/negation handling = %+v", list[2:])
	}
}

func TestPreviewLeavesUnsupportedAndUnresolvedRoutesPending(t *testing.T) {
	conf := `
Host first
  ProxyJump second
Host second
  ProxyJump first
Host proxy
  ProxyCommand exit 1
  Include missing/anything
Host missing
  ProxyJump missing-jump
Match exec "touch ./must-not-exist"
  HostName overridden.example
`
	list, err := Preview(strings.NewReader(conf), PreviewOptions{Username: "local"})
	if err != nil || len(list) != 4 {
		t.Fatalf("preview failed: %v", err)
	}
	for _, p := range list {
		if !p.RoutePending || len(p.Issues) == 0 || p.Address != p.Name {
			t.Fatalf("unsafe route wasn't reported: %+v", p)
		}
	}
	if !strings.Contains(strings.Join(list[0].Issues, " "), "存在环") {
		t.Fatalf("missing loop diagnostic: %+v", list[0].Issues)
	}
}

func TestPreviewMatchesWildcardsForSlashAliases(t *testing.T) {
	conf := `
Host prod/web
  HostName 10.0.0.10
Host prod/db
  HostName 10.0.0.20
Host prod/* !prod/db
  ProxyJump bastion
Host bastion
  HostName bastion.internal
Host *
  User ops
  ProxyCommand ssh -W %h:%p gateway
`
	list, err := Preview(strings.NewReader(conf), PreviewOptions{Username: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("alias count = %d, want 3", len(list))
	}
	web := list[0]
	if web.Name != "prod/web" || web.Username != "ops" || !web.RoutePending {
		t.Fatalf("prod/web did not inherit Host * ProxyCommand/User: %+v", web)
	}
	if !slices.Equal(web.Jumps, []Jump{{Alias: "bastion"}}) {
		t.Fatalf("prod/web did not inherit prod/* ProxyJump: %+v", web.Jumps)
	}
	db := list[1]
	if db.Name != "prod/db" || db.Username != "ops" || !db.RoutePending || len(db.Jumps) != 0 {
		t.Fatalf("prod/db negation or Host * inheritance mismatch: %+v", db)
	}
}
