package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	fixtureMacSHA      = "1111111111111111111111111111111111111111111111111111111111111111"
	fixturePortableSHA = "2222222222222222222222222222222222222222222222222222222222222222"
	fixtureSetupSHA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func writeFixtureChecksums(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "SHA256SUMS.txt")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture checksums: %v", err)
	}
	return path
}

func TestGenerateAllManifests(t *testing.T) {
	checksums := writeFixtureChecksums(t, strings.Join([]string{
		fixtureMacSHA + "  SSH-Guard-macOS-arm64.dmg",
		fixturePortableSHA + " *SSH-Guard-Windows-amd64-portable.exe",
		fixtureSetupSHA + "  SSH-Guard-Windows-amd64-installer.exe",
	}, "\n")+"\n")

	outDir := t.TempDir()
	err := run(options{
		version:   "v1.3.5",
		checksums: checksums,
		repo:      "pandasir/ssh-guard",
		outDir:    outDir,
	})
	if err != nil {
		t.Fatalf("run() failed: %v", err)
	}

	// Verify Homebrew Cask.
	caskPath := filepath.Join(outDir, "homebrew", "Casks", "ssh-guard.rb")
	caskRaw, err := os.ReadFile(caskPath)
	if err != nil {
		t.Fatalf("read cask: %v", err)
	}
	cask := string(caskRaw)
	for _, want := range []string{
		`cask "ssh-guard" do`,
		`arch arm: "arm64"`,
		`version "1.3.5"`,
		`sha256 "` + fixtureMacSHA + `"`,
		`url "https://github.com/pandasir/ssh-guard/releases/download/v#{version}/SSH-Guard-macOS-arm64.dmg"`,
		`depends_on arch: :arm64`,
		`depends_on macos: ">= :ventura"`,
		`app "SSH-Guard.app"`,
		`"~/Library/Application Support/SSH-Guard"`,
		`xattr -dr com.apple.quarantine /Applications/SSH-Guard.app`,
	} {
		if !strings.Contains(cask, want) {
			t.Errorf("homebrew cask missing %q\n%s", want, cask)
		}
	}

	// Verify Scoop manifest JSON.
	scoopPath := filepath.Join(outDir, "scoop", "bucket", "ssh-guard.json")
	scoopRaw, err := os.ReadFile(scoopPath)
	if err != nil {
		t.Fatalf("read scoop manifest: %v", err)
	}
	var scoop scoopManifest
	if err := json.Unmarshal(scoopRaw, &scoop); err != nil {
		t.Fatalf("invalid scoop JSON: %v\n%s", err, string(scoopRaw))
	}
	if scoop.Version != "1.3.5" {
		t.Errorf("scoop version = %q, want 1.3.5", scoop.Version)
	}
	wantScoopURL := "https://github.com/pandasir/ssh-guard/releases/download/v1.3.5/SSH-Guard-Windows-amd64-portable.exe#/SSH-Guard.exe"
	if scoop.Architecture.Bit64.URL != wantScoopURL {
		t.Errorf("scoop 64bit url = %q, want %q", scoop.Architecture.Bit64.URL, wantScoopURL)
	}
	if scoop.Architecture.Bit64.Hash != fixturePortableSHA {
		t.Errorf("scoop 64bit hash = %q, want %q", scoop.Architecture.Bit64.Hash, fixturePortableSHA)
	}
	if scoop.Bin != "SSH-Guard.exe" {
		t.Errorf("scoop bin = %q, want SSH-Guard.exe", scoop.Bin)
	}
	if len(scoop.Shortcuts) != 1 || len(scoop.Shortcuts[0]) != 2 || scoop.Shortcuts[0][0] != "SSH-Guard.exe" || scoop.Shortcuts[0][1] != "SSH-Guard" {
		t.Errorf("unexpected scoop shortcuts: %+v", scoop.Shortcuts)
	}

	// Verify Winget manifests.
	wingetDir := filepath.Join(outDir, "winget", "manifests", "p", "pandasir", "SSH-Guard", "1.3.5")
	installerRaw, err := os.ReadFile(filepath.Join(wingetDir, "pandasir.SSH-Guard.installer.yaml"))
	if err != nil {
		t.Fatalf("read winget installer manifest: %v", err)
	}
	installer := string(installerRaw)
	for _, want := range []string{
		"PackageIdentifier: pandasir.SSH-Guard",
		"PackageVersion: 1.3.5",
		"InstallerType: nullsoft",
		"Silent: /S",
		"Architecture: x64",
		"InstallerUrl: https://github.com/pandasir/ssh-guard/releases/download/v1.3.5/SSH-Guard-Windows-amd64-installer.exe",
		"InstallerSha256: " + strings.ToUpper(fixtureSetupSHA),
	} {
		if !strings.Contains(installer, want) {
			t.Errorf("winget installer manifest missing %q\n%s", want, installer)
		}
	}

	for _, name := range []string{"pandasir.SSH-Guard.yaml", "pandasir.SSH-Guard.locale.en-US.yaml"} {
		if _, err := os.Stat(filepath.Join(wingetDir, name)); err != nil {
			t.Errorf("expected winget manifest %s: %v", name, err)
		}
	}
}

func TestMissingChecksumWritesNoPartialFiles(t *testing.T) {
	checksums := writeFixtureChecksums(t, fixtureMacSHA+"  SSH-Guard-macOS-arm64.dmg\n")
	outDir := t.TempDir()

	err := run(options{
		version:   "1.3.5",
		checksums: checksums,
		repo:      "pandasir/ssh-guard",
		outDir:    outDir,
	})
	if err == nil {
		t.Fatal("expected error when Windows checksums are missing, got nil")
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("read outDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected no partial files written on error, found %d entries", len(entries))
	}
}

func TestMalformedChecksumRejected(t *testing.T) {
	checksums := writeFixtureChecksums(t, "not-a-sha256  SSH-Guard-macOS-arm64.dmg\n")
	outDir := t.TempDir()

	err := run(options{
		version:     "1.3.5",
		checksums:   checksums,
		repo:        "pandasir/ssh-guard",
		homebrewOut: filepath.Join(outDir, "ssh-guard.rb"),
	})
	if err == nil {
		t.Fatal("expected error for malformed sha256 digest, got nil")
	}
	if _, statErr := os.Stat(filepath.Join(outDir, "ssh-guard.rb")); !os.IsNotExist(statErr) {
		t.Errorf("expected no output file on malformed checksum")
	}
}
