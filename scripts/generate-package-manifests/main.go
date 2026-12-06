package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	defaultRepo      = "pandasir/ssh-guard"
	defaultHomepage  = "https://pandasir.github.io/ssh-guard/"
	macDMGAsset      = "SSH-Guard-macOS-arm64.dmg"
	winPortableAsset = "SSH-Guard-Windows-amd64-portable.exe"
	winSetupAsset    = "SSH-Guard-Windows-amd64-installer.exe"
)

var (
	semverPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$`)
	sha256Pattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

type options struct {
	version     string
	checksums   string
	repo        string
	outDir      string
	homebrewOut string
	scoopOut    string
	wingetDir   string
}

type generatedFile struct {
	path    string
	content []byte
}

func main() {
	var opts options
	flag.StringVar(&opts.version, "version", "", "Release version (e.g. 1.3.5 or v1.3.5)")
	flag.StringVar(&opts.checksums, "checksums", "", "Path to SHA256SUMS.txt")
	flag.StringVar(&opts.repo, "repo", defaultRepo, "GitHub repository owner/name")
	flag.StringVar(&opts.outDir, "out-dir", "", "Output root directory for all package manager manifests")
	flag.StringVar(&opts.homebrewOut, "homebrew-out", "", "Output path for Homebrew Cask (Casks/ssh-guard.rb)")
	flag.StringVar(&opts.scoopOut, "scoop-out", "", "Output path for Scoop manifest (bucket/ssh-guard.json)")
	flag.StringVar(&opts.wingetDir, "winget-dir", "", "Output directory for Winget manifest files")
	flag.Parse()

	if err := run(opts); err != nil {
		fmt.Fprintf(os.Stderr, "generate-package-manifests: %v\n", err)
		os.Exit(1)
	}
}

func run(opts options) error {
	version, err := normalizeVersion(opts.version)
	if err != nil {
		return err
	}
	repo := strings.TrimSpace(opts.repo)
	if repo == "" || strings.Count(repo, "/") != 1 {
		return fmt.Errorf("invalid repo %q: expected owner/name", opts.repo)
	}
	if strings.TrimSpace(opts.checksums) == "" {
		return errors.New("missing required -checksums path")
	}

	if opts.outDir != "" {
		if opts.homebrewOut == "" {
			opts.homebrewOut = filepath.Join(opts.outDir, "homebrew", "Casks", "ssh-guard.rb")
		}
		if opts.scoopOut == "" {
			opts.scoopOut = filepath.Join(opts.outDir, "scoop", "bucket", "ssh-guard.json")
		}
		if opts.wingetDir == "" {
			opts.wingetDir = filepath.Join(opts.outDir, "winget", "manifests", "p", "pandasir", "SSH-Guard", version)
		}
	}

	if opts.homebrewOut == "" && opts.scoopOut == "" && opts.wingetDir == "" {
		return errors.New("at least one output target (-out-dir, -homebrew-out, -scoop-out, or -winget-dir) is required")
	}

	sums, err := parseChecksumsFile(opts.checksums)
	if err != nil {
		return err
	}

	var files []generatedFile

	if opts.homebrewOut != "" {
		macSHA, err := requireChecksum(sums, macDMGAsset)
		if err != nil {
			return err
		}
		files = append(files, generatedFile{
			path:    opts.homebrewOut,
			content: []byte(renderHomebrewCask(version, repo, macSHA)),
		})
	}

	if opts.scoopOut != "" {
		portableSHA, err := requireChecksum(sums, winPortableAsset)
		if err != nil {
			return err
		}
		scoopJSON, err := renderScoopManifest(version, repo, portableSHA)
		if err != nil {
			return err
		}
		files = append(files, generatedFile{
			path:    opts.scoopOut,
			content: scoopJSON,
		})
	}

	if opts.wingetDir != "" {
		setupSHA, err := requireChecksum(sums, winSetupAsset)
		if err != nil {
			return err
		}
		files = append(files,
			generatedFile{
				path:    filepath.Join(opts.wingetDir, "pandasir.SSH-Guard.yaml"),
				content: []byte(renderWingetVersionManifest(version)),
			},
			generatedFile{
				path:    filepath.Join(opts.wingetDir, "pandasir.SSH-Guard.installer.yaml"),
				content: []byte(renderWingetInstallerManifest(version, repo, setupSHA)),
			},
			generatedFile{
				path:    filepath.Join(opts.wingetDir, "pandasir.SSH-Guard.locale.en-US.yaml"),
				content: []byte(renderWingetLocaleManifest(version, repo)),
			},
		)
	}

	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return fmt.Errorf("create directory for %s: %w", f.path, err)
		}
		if err := os.WriteFile(f.path, f.content, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", f.path, err)
		}
	}

	return nil
}

func normalizeVersion(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(v, "v")
	if !semverPattern.MatchString(v) {
		return "", fmt.Errorf("invalid release version %q", raw)
	}
	return v, nil
}

func parseChecksumsFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open checksums %s: %w", path, err)
	}
	defer f.Close()

	sums := make(map[string]string)
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, fmt.Errorf("malformed checksum line %d in %s", lineNo, path)
		}
		digest := fields[0]
		if !sha256Pattern.MatchString(digest) {
			return nil, fmt.Errorf("invalid sha256 digest on line %d in %s: %q", lineNo, path, digest)
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = filepath.Base(name)
		sums[name] = strings.ToLower(digest)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read checksums %s: %w", path, err)
	}
	return sums, nil
}

func requireChecksum(sums map[string]string, asset string) (string, error) {
	digest, ok := sums[asset]
	if !ok || !sha256Pattern.MatchString(digest) {
		return "", fmt.Errorf("missing valid sha256 checksum for %s", asset)
	}
	return digest, nil
}

func releaseDownloadURL(repo, version, asset string) string {
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s/%s", repo, version, asset)
}

func renderHomebrewCask(version, repo, sha256Hex string) string {
	return fmt.Sprintf(`cask "ssh-guard" do
  arch arm: "arm64"

  version "%s"
  sha256 "%s"

  url "https://github.com/%s/releases/download/v#{version}/%s",
      verified: "github.com/%s/"
  name "SSH-Guard"
  desc "Local-first zero-trust native SSH desktop client"
  homepage "%s"

  depends_on arch: :arm64
  depends_on macos: ">= :ventura"

  app "SSH-Guard.app"

  zap trash: [
    "~/Library/Application Support/SSH-Guard",
  ]

  caveats <<~EOS
    Current open-source builds are ad-hoc signed (not Apple notarized).
    If macOS Gatekeeper blocks the first launch, clear the quarantine attribute:
      xattr -dr com.apple.quarantine /Applications/SSH-Guard.app
    Or use the repository helper:
      https://github.com/%s/blob/main/scripts/fix-mac-gatekeeper.sh
  EOS
end
`, version, sha256Hex, repo, macDMGAsset, repo, defaultHomepage, repo)
}

type scoopArch64 struct {
	URL  string `json:"url"`
	Hash string `json:"hash,omitempty"`
}

type scoopArchitecture struct {
	Bit64 scoopArch64 `json:"64bit"`
}

type scoopCheckver struct {
	GitHub string `json:"github"`
}

type scoopAutoupdate struct {
	Architecture scoopArchitecture `json:"architecture"`
}

type scoopManifest struct {
	Version      string            `json:"version"`
	Description  string            `json:"description"`
	Homepage     string            `json:"homepage"`
	License      string            `json:"license"`
	Architecture scoopArchitecture `json:"architecture"`
	Bin          string            `json:"bin"`
	Shortcuts    [][]string        `json:"shortcuts"`
	Checkver     scoopCheckver     `json:"checkver"`
	Autoupdate   scoopAutoupdate   `json:"autoupdate"`
}

func renderScoopManifest(version, repo, sha256Hex string) ([]byte, error) {
	manifest := scoopManifest{
		Version:     version,
		Description: "Local-first zero-trust native SSH desktop client",
		Homepage:    defaultHomepage,
		License:     "MIT",
		Architecture: scoopArchitecture{
			Bit64: scoopArch64{
				URL:  releaseDownloadURL(repo, version, winPortableAsset) + "#/SSH-Guard.exe",
				Hash: sha256Hex,
			},
		},
		Bin:       "SSH-Guard.exe",
		Shortcuts: [][]string{{"SSH-Guard.exe", "SSH-Guard"}},
		Checkver: scoopCheckver{
			GitHub: "https://github.com/" + repo,
		},
		Autoupdate: scoopAutoupdate{
			Architecture: scoopArchitecture{
				Bit64: scoopArch64{
					URL: fmt.Sprintf("https://github.com/%s/releases/download/v$version/%s#/SSH-Guard.exe", repo, winPortableAsset),
				},
			},
		},
	}

	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func renderWingetVersionManifest(version string) string {
	return fmt.Sprintf(`# Created with SSH-Guard release manifest generator
# yaml-language-server: $schema=https://aka.ms/winget-manifest.version.1.6.0.schema.json

PackageIdentifier: pandasir.SSH-Guard
PackageVersion: %s
DefaultLocale: en-US
ManifestType: version
ManifestVersion: 1.6.0
`, version)
}

func renderWingetInstallerManifest(version, repo, sha256Hex string) string {
	return fmt.Sprintf(`# Created with SSH-Guard release manifest generator
# yaml-language-server: $schema=https://aka.ms/winget-manifest.installer.1.6.0.schema.json

PackageIdentifier: pandasir.SSH-Guard
PackageVersion: %s
InstallerType: nullsoft
InstallerSwitches:
  Silent: /S
  SilentWithProgress: /S
Installers:
  - Architecture: x64
    InstallerUrl: %s
    InstallerSha256: %s
ManifestType: installer
ManifestVersion: 1.6.0
`, version, releaseDownloadURL(repo, version, winSetupAsset), strings.ToUpper(sha256Hex))
}

func renderWingetLocaleManifest(version, repo string) string {
	return fmt.Sprintf(`# Created with SSH-Guard release manifest generator
# yaml-language-server: $schema=https://aka.ms/winget-manifest.defaultLocale.1.6.0.schema.json

PackageIdentifier: pandasir.SSH-Guard
PackageVersion: %s
PackageLocale: en-US
Publisher: pandasir
PublisherUrl: https://github.com/pandasir
PublisherSupportUrl: https://github.com/%s/issues
PackageName: SSH-Guard
PackageUrl: %s
License: MIT
LicenseUrl: https://github.com/%s/blob/main/LICENSE
ShortDescription: Local-first zero-trust native SSH desktop client
ReleaseNotesUrl: https://github.com/%s/releases/tag/v%s
ManifestType: defaultLocale
ManifestVersion: 1.6.0
`, version, repo, defaultHomepage, repo, repo, version)
}
