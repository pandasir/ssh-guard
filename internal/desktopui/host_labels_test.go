package desktopui

import (
	"slices"
	"testing"

	"ssh-guard/internal/store"
)

func testCredentialWriter(t *testing.T, app *App) *store.CredentialWriter {
	t.Helper()
	writer, err := app.store.NewCredentialWriter(app.vault)
	if err != nil {
		t.Fatal(err)
	}
	return writer
}

func TestHostOrganizationAndCombinedFilters(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.hostLabels.name = "Production"
	app.saveHostLabel()
	if len(app.hostGroups) != 1 {
		t.Fatalf("group count = %d", len(app.hostGroups))
	}
	group := app.hostGroups[0]
	app.hostLabels.kind = store.TagLabel
	for _, name := range []string{"Ops", "Web"} {
		app.hostLabels.name = name
		app.saveHostLabel()
	}
	if len(app.hostTags) != 2 {
		t.Fatalf("tag count = %d", len(app.hostTags))
	}
	ops, web := app.hostTags[0], app.hostTags[1]
	host := store.Host{
		Name: "Frankfurt", Address: "prod.example", Port: 22, Username: "ops", AuthType: store.AuthPassword,
		EncSecretDEK: "wrapped-test-dek", EncSecretData: "encrypted-test-value",
	}
	id, err := testCredentialWriter(t, app).CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testCredentialWriter(t, app).CreateHost(&store.Host{
		Name: "Zurich", Address: "stage.example", Port: 22, Username: "ops", AuthType: store.AuthPassword,
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	app.groupFilter = ungroupedHostFilter
	if got := app.filteredHosts(); len(got) != 2 {
		t.Fatalf("ungrouped hosts = %d", len(got))
	}
	saved, err := app.store.GetHost(id)
	if err != nil {
		t.Fatal(err)
	}
	pane := &SessionTab{id: 1, kind: tabKindSSH, host: *saved}
	previous := &SessionTab{id: 2, kind: tabKindSSH, host: *saved}
	previous.host.Address = "previous.example"
	app.tabs = []*SessionTab{pane, previous}
	app.openEditHostModal(*saved)
	app.hostModal.groupID = group.ID
	app.hostModal.tagIDs = []int64{ops.ID, web.ID}
	app.saveHostForm()
	if app.hostOpen {
		t.Fatal(app.hostModal.errMsg)
	}
	if pane.host.GroupID != group.ID || !slices.Equal(pane.host.TagIDs, []int64{ops.ID, web.ID}) || previous.host.GroupID != 0 || len(previous.host.TagIDs) != 0 {
		t.Fatal("editing a host did not refresh only panes with the same endpoint")
	}

	app.groupFilter = group.ID
	app.tagFilter = web.ID
	app.hostQuery = "FRANK"
	if got := app.filteredHosts(); len(got) != 1 || got[0].ID != id {
		t.Fatalf("combined filter = %+v", got)
	}
	app.hostQuery = "zurich"
	if got := app.filteredHosts(); len(got) != 0 {
		t.Fatalf("group and tag didn't combine with search: %+v", got)
	}

	app.hostLabels.selectLabel(web.ID, "Frontend")
	app.saveHostLabel()
	if app.hostTags[0].Name != "Frontend" || app.hostTags[0].ID != web.ID {
		t.Fatalf("tag rename didn't preserve ID: %+v", app.hostTags)
	}
	app.hostLabels.deleting = app.hostTags[0]
	app.deleteHostLabel()
	app.hostLabels.kind = store.GroupLabel
	app.hostLabels.deleting = group
	app.deleteHostLabel()
	result, err := app.store.GetHost(id)
	if err != nil {
		t.Fatal(err)
	}
	if result.GroupID != 0 || !slices.Equal(result.TagIDs, []int64{ops.ID}) || result.EncSecretData != host.EncSecretData {
		t.Fatalf("deleting labels changed the host or its credentials: %+v", result)
	}
	if pane.host.GroupID != result.GroupID || !slices.Equal(pane.host.TagIDs, result.TagIDs) {
		t.Fatal("open pane still references a deleted group or tag")
	}
	if app.groupFilter != 0 || app.tagFilter != 0 {
		t.Fatal("filter still refers to a deleted label")
	}
}

func TestHostModalValidationPreservesSecretsAndClearsStalePassphrase(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "initial-fixture", "initial-fixture"
	app.submitUnlock()

	app.openAddHostModal()
	app.hostModal.name = "prod"
	app.hostModal.address = "10.0.0.1"
	app.hostModal.username = "ops"
	app.hostModal.port = "99999"
	app.hostModal.authType = store.AuthPrivateKey
	app.hostModal.privateKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nkey1\n-----END OPENSSH PRIVATE KEY-----"
	app.hostModal.passphrase = "old-pass"
	app.saveHostForm()
	if !app.hostOpen || app.hostModal.errMsg == "" {
		t.Fatal("expected port validation error")
	}
	if app.hostModal.privateKey == "" || app.hostModal.passphrase == "" {
		t.Fatal("validation error wiped pasted secrets")
	}

	app.hostModal.port = "22"
	app.saveHostForm()
	if app.hostOpen {
		t.Fatalf("save failed: %s", app.hostModal.errMsg)
	}
	saved, err := app.store.GetHost(app.hosts[0].ID)
	if err != nil || saved.EncPassData == "" {
		t.Fatalf("expected encrypted passphrase to be stored: %v %+v", err, saved)
	}

	app.openEditHostModal(*saved)
	app.hostModal.privateKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nkey2\n-----END OPENSSH PRIVATE KEY-----"
	app.hostModal.passphrase = ""
	app.saveHostForm()
	if app.hostOpen {
		t.Fatalf("update failed: %s", app.hostModal.errMsg)
	}
	updated, err := app.store.GetHost(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.EncPassDEK != "" || updated.EncPassData != "" {
		t.Fatalf("stale passphrase remained after replacing private key: %+v", updated)
	}
}

func TestHostModalPrivateKeyPickerIgnoresStaleCallback(t *testing.T) {
	done := make(chan struct{})
	release := make(chan struct{})
	app, err := NewApp(Options{
		DataDir:    t.TempDir(),
		SkipLoadVT: true,
		PickKeyFn: func() (string, error) {
			<-release
			return "stale-secret-key", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "initial-fixture", "initial-fixture"
	app.submitUnlock()

	app.openAddHostModal()
	app.triggerPickPrivateKey()
	app.closeHostModal()
	close(release)
	go func() {
		app.runUI(func() {})
		close(done)
	}()
	<-done
	if app.hostModal.privateKey != "" {
		t.Fatalf("stale picker populated closed host modal: %q", app.hostModal.privateKey)
	}
}
