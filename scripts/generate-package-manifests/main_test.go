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
	fixtureIntelSHA    = "3333333333333333333333333333333333333333333333333333333333333333"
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
		fixtureIntelSHA + "  SSH-Guard-macOS-amd64.dmg",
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
		`arch arm: "arm64", intel: "amd64"`,
		`version "1.3.5"`,
		`sha256 arm:   "` + fixtureMacSHA + `",`,
		`intel: "` + fixtureIntelSHA + `"`,
		`url "https://github.com/pandasir/ssh-guard/releases/download/v#{version}/SSH-Guard-macOS-#{arch}.dmg"`,
		`depends_on macos: :ventura`,
		`app "SSH-Guard.app"`,
		`"~/Library/Application Support/SSH-Guard"`,
		`xattr -dr com.apple.quarantine /Applications/SSH-Guard.app`,
	} {
		if !strings.Contains(cask, want) {
			t.Errorf("homebrew cask missing %q\n%s", want, cask)
		}
	}

	if strings.Contains(cask, "depends_on arch:") {
		t.Errorf("dual-architecture cask restricts CPU architecture\n%s", cask)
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

	// The WinGet metadata must match the NSIS uninstall entry in HKCU.
	var config struct {
		Publisher  string
		Identifier string
		Windows    struct {
			DisplayName    string
			InstallDirName string
		}
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	wingetDir := filepath.Join(outDir, "winget", "manifests", "p", "pandasir", "SSH-Guard", "1.3.5")
	checkManifest := func(filename, kind string, fields ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(wingetDir, filename))
		if err != nil {
			t.Fatal(err)
		}
		manifest := string(data)
		fields = append(fields,
			"# yaml-language-server: $schema=https://aka.ms/winget-manifest."+kind+".1.9.0.schema.json",
			"PackageIdentifier: pandasir.SSH-Guard",
			"PackageVersion: 1.3.5",
			"ManifestType: "+kind,
			"ManifestVersion: 1.9.0",
		)
		for _, want := range fields {
			if !strings.Contains(manifest, "\n"+want+"\n") {
				t.Errorf("%s missing %q\n%s", filename, want, manifest)
			}
		}
		return manifest
	}
	checkManifest("pandasir.SSH-Guard.yaml", "version", "DefaultLocale: en-US")
	checkManifest("pandasir.SSH-Guard.locale.en-US.yaml", "defaultLocale",
		"PackageLocale: en-US",
		"Publisher: "+config.Publisher,
		"PackageName: "+config.Windows.DisplayName,
	)
	installer := checkManifest("pandasir.SSH-Guard.installer.yaml", "installer",
		"MinimumOSVersion: 10.0.17763.0",
		"InstallerType: nullsoft",
		"Scope: user",
		"  Silent: /S",
		"  SilentWithProgress: /S",
		"  InstallLocation: /D=<INSTALLPATH>",
		"UpgradeBehavior: install",
		"ProductCode: "+config.Identifier,
		"  DefaultInstallLocation: '%LOCALAPPDATA%\\Programs\\"+config.Windows.InstallDirName+"'",
		"  - Architecture: x64",
		"    InstallerUrl: https://github.com/pandasir/ssh-guard/releases/download/v1.3.5/SSH-Guard-Windows-amd64-installer.exe",
		"    InstallerSha256: "+strings.ToUpper(fixtureSetupSHA),
	)
	if strings.Count(installer, "InstallerUrl:") != 1 || strings.Contains(installer, winPortableAsset) {
		t.Errorf("WinGet must target only the x64 NSIS installer\n%s", installer)
	}
}

func TestHomebrewForAppleSiliconOnlyRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssh-guard.rb")
	err := run(options{
		version:     "1.3.5",
		checksums:   writeFixtureChecksums(t, fixtureMacSHA+"  SSH-Guard-macOS-arm64.dmg\n"),
		repo:        defaultRepo,
		homebrewOut: path,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cask := string(raw)
	for _, want := range []string{
		`sha256 "` + fixtureMacSHA + `"`,
		`url "https://github.com/pandasir/ssh-guard/releases/download/v#{version}/SSH-Guard-macOS-arm64.dmg"`,
		`depends_on arch: :arm64`,
	} {
		if !strings.Contains(cask, want) {
			t.Errorf("legacy cask missing %q\n%s", want, cask)
		}
	}
	if strings.Contains(cask, "intel:") {
		t.Errorf("legacy cask advertises an Intel DMG\n%s", cask)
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
	checksums := writeFixtureChecksums(t, fixtureMacSHA+"  SSH-Guard-macOS-arm64.dmg\n"+
		"not-a-sha256  SSH-Guard-macOS-amd64.dmg\n")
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
