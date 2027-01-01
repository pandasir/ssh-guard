package sshconfig

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"ssh-guard/internal/store"

	textunicode "golang.org/x/text/encoding/unicode"
)

func TestClientSessionsMetadataOnly(t *testing.T) {
	const hidden = "not-for-the-inventory"
	fixtures := []struct{ client, file, group, data string }{
		{"Xshell", "Edge.xsh", "", `[CONNECTION]
Protocol=SSH
Host=example.org
Port=2222
[CONNECTION:AUTHENTICATION]
UserName=ops
Password=not-for-the-inventory`},
		{"FinalShell", "001_connect_config.json", "", `{"name":"Edge","host":"example.org","port":2222,"type":100,"user_name":"ops","password":"not-for-the-inventory"}`},
		{"SecureCRT", "Edge.ini", "", `S:"Protocol Name"=SSH2
S:"Hostname"=example.org
S:"Username"=ops
D:"[SSH2] Port"=000008ae
S:"Password V2"=not-for-the-inventory`},
		{"PuTTY", "sessions.reg", "", `Windows Registry Editor Version 5.00
[HKEY_CURRENT_USER\Software\SimonTatham\PuTTY\Sessions\Edge]
"HostName"="example.org"
"UserName"="ops"
"Protocol"="ssh"
"PortNumber"=dword:000008ae
"PublicKeyFile"="not-for-the-inventory"
[HKEY_CURRENT_USER\Software\SimonTatham\PuTTY\Sessions\Other]
"HostName"="example.net"
"Protocol"="telnet"`},
		{"MobaXterm", "sessions.mxtsessions", "Team/East", `[Bookmarks_1]
SubRep=Team\East
Edge=#109#0%example.org%2222%ops%%-1%-1%%%%%0%0%0#not-for-the-inventory
Other=#109#1%example.net%23%ops`},
		{"Tabby", "config.yaml", "Team/East", `groups:
  - id: team
    name: Team
  - id: east
    name: East
    parent: team
profiles:
  - type: local
    name: Local
  - type: ssh
    name: Edge
    group: east
    options:
      host: example.org
      port: 2222
      user: ops
      privateKeys: [not-for-the-inventory]`},
		{"WindTerm", "Sessions.wts", "Team/East", `[{"session.protocol":"SSH","session.label":"Edge","session.port":"2222","session.group":"Team>East","session.target":"ops@example.org","session.autoLogin":"not-for-the-inventory"},{"session.protocol":"Shell"}]`},
	}
	for _, f := range fixtures {
		t.Run(f.client, func(t *testing.T) {
			if !ClientFileMatches(f.client, f.file) {
				t.Fatal("session skipped by folder import")
			}
			data := []byte(f.data)
			if f.client == "PuTTY" || f.client == "Xshell" {
				var err error
				data, err = textunicode.UTF16(textunicode.LittleEndian, textunicode.UseBOM).NewEncoder().Bytes(data)
				if err != nil {
					t.Fatal(err)
				}
			}
			rows, err := ParseClientFile(f.client, f.file, data)
			if err != nil || len(rows) != 1 {
				t.Fatalf("profiles = %+v, err = %v", rows, err)
			}
			CheckClientProfiles(rows, PreviewOptions{})
			p := rows[0]
			if p.Name != "Edge" || p.Username != "ops" || p.Port != 2222 || p.Address != "example.org" || p.GroupPath != f.group || p.Invalid || p.Conflict != "" || len(p.Identities) > 0 || strings.Contains(fmt.Sprint(p), hidden) {
				t.Fatalf("unexpected imported profile %+v", p)
			}
		})
	}
}

func TestClientProfilesValidation(t *testing.T) {
	rows, err := ParseClientFile("WindTerm", "Sessions.wts", []byte(`[{"session.target":"ops@[2001:db8::1]:22"},{"session.target":"guest@x"},{"session.target":"guest@x","session.label":"other"},{"session.target":"edge","session.port":67000},{"session.target":"ssh://u:secret@example.org"}]`))
	if err != nil || len(rows) != 5 {
		t.Fatalf("profiles = %+v %v", rows, err)
	}
	CheckClientProfiles(rows, PreviewOptions{Username: "local", Hosts: []store.Host{{Name: "known", Address: "2001:db8::1", Port: 22, Username: "ops"}}})
	if rows[0].Conflict != "known" || rows[1].Conflict != "" || rows[2].Conflict != "x" || !rows[3].Invalid || !rows[4].Invalid || strings.Contains(fmt.Sprint(rows), "secret") {
		t.Fatalf("client conflicts or invalid target: %+v", rows)
	}
}

func TestClientFinalShellConnectionTypeAndTabbyProxy(t *testing.T) {
	rows, err := ParseClientFile("FinalShell", "sessions.json", []byte(`[{"host":"server","conection_type":100,"proxy_id":"1"},{"host":"rdp","conection_type":101}]`))
	if err != nil || len(rows) != 1 || rows[0].Name != "server" || !rows[0].RoutePending {
		t.Fatalf("unexpected FinalShell connection: %+v %v", rows, err)
	}
	rows, err = ParseClientFile("Tabby", "config.yaml", []byte(`profiles:
  - type: ssh
    options: {host: example.org, user: deploy, jumpHost: gateway}`))
	if err != nil || len(rows) != 1 || !rows[0].RoutePending || len(rows[0].Jumps) != 0 {
		t.Fatalf("unexpected Tabby route: %+v %v", rows, err)
	}
}

func TestClientXshellArchiveMetadataAndLimits(t *testing.T) {
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	for _, name := range []string{"生产/华北/web.XSH", "../escape.xsh", "/root.xsh", "D:/host.xsh", `..\host.xsh`, "link.xsh", "encrypted.xsh", "keys.dat"} {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if name == "link.xsh" {
			header.SetMode(fs.ModeSymlink | 0o777)
		}
		if name == "encrypted.xsh" {
			header.Flags = 1
		}
		f, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("[CONNECTION]\nHost=edge.example\nPort=2222\n[CONNECTION:AUTHENTICATION]\nUserName=ops\nPassword=ignored-secret\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var batch ClientBatch
	rows, skipped, err := batch.Parse(t.Context(), "Xshell", "export.XTS", data.Bytes())
	if err != nil || len(rows) != 1 || skipped != 6 || rows[0].Name != "web" || rows[0].GroupPath != "生产/华北" || rows[0].Username != "ops" || rows[0].Port != 2222 || rows[0].Address != "edge.example" || strings.Contains(fmt.Sprint(rows), "ignored-secret") {
		t.Fatalf("archive profiles: %+v, skipped=%d err=%v", rows, skipped, err)
	}
	for _, limited := range []ClientBatch{{expanded: MaxClientImportBytes - 1}, {entries: maxXshellEntries - 1}} {
		if rows, _, err := limited.Parse(t.Context(), "Xshell", "export.xts", data.Bytes()); !errors.Is(err, ErrClientImportLimit) || len(rows) != 0 {
			t.Fatalf("archive exceeded import limits: %+v, %v", rows, err)
		}
	}
	if _, err := ParseClientFile("Xshell", "broken.xts", []byte("invalid")); err == nil {
		t.Fatal("invalid archive accepted")
	}
}
