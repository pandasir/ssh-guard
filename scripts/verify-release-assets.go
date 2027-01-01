package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type releaseConfig struct {
	Slug    string
	Version string
	Updates struct {
		GitHub    string
		PublicKey string
	}
}

type signedAsset struct {
	URL       string
	Size      int64
	Signature string
}

type releaseManifest struct {
	signedAsset
	Version string
	Notes   string
	Deltas  []signedAsset
}

func main() {
	var target string
	switch {
	case len(os.Args) == 4: // Verify the entire release.
	case len(os.Args) == 5 && (os.Args[4] == "darwin-arm64" || os.Args[4] == "darwin-amd64"):
		target = os.Args[4]
	default:
		fmt.Fprintln(os.Stderr, "usage: go run scripts/verify-release-assets.go mygo.json release-assets v<version> [darwin-arm64|darwin-amd64]")
		os.Exit(2)
	}
	if err := verifyRelease(os.Args[1], os.Args[2], os.Args[3], target); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func verifyRelease(configPath, dir, tag, macTarget string) error {
	var config releaseConfig
	if err := readJSON(configPath, &config); err != nil {
		return err
	}
	if tag != "v"+config.Version {
		return fmt.Errorf("release tag %q does not match version %q", tag, config.Version)
	}
	publicKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(config.Updates.PublicKey))
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid release public key")
	}
	changelog, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), "CHANGELOG.md"))
	if err != nil {
		return err
	}
	notes := releaseNotes(string(changelog), config.Version)
	if notes == "" {
		return fmt.Errorf("missing changelog section for %s", tag)
	}
	required := make(map[string]bool)
	targets := []string{"darwin-arm64", "darwin-amd64", "windows-amd64", "linux-amd64", "linux-arm64"}
	if macTarget != "" {
		targets = []string{macTarget}
	}
	for _, target := range targets {
		platform, arch, _ := strings.Cut(target, "-")
		switch platform {
		case "darwin":
			required["SSH-Guard-macOS-"+arch+".dmg"] = true
		case "windows":
			required["SSH-Guard-Windows-amd64-installer.exe"] = true
			required["SSH-Guard-Windows-amd64-portable.exe"] = true
		case "linux":
			required[fmt.Sprintf("%s_%s_%s.deb", config.Slug, debianVersion(config.Version), arch)] = true
		}
		manifestName := "update-" + target + ".json"
		var manifest releaseManifest
		if err := readJSON(filepath.Join(dir, manifestName), &manifest); err != nil {
			return err
		}
		required[manifestName] = true
		archive := config.Slug + "-" + config.Version + "-" + target + ".tar.gz"
		if manifest.Version != config.Version {
			return fmt.Errorf("%s: unexpected version %q", manifestName, manifest.Version)
		}
		if manifest.Notes != notes {
			return fmt.Errorf("%s: notes differ from CHANGELOG.md for %s", manifestName, tag)
		}
		origin := "https://github.com/" + config.Updates.GitHub + "/releases/download/" + url.PathEscape(tag) + "/"
		if err := verifyAsset(dir, origin, archive, manifest.signedAsset, publicKey); err != nil {
			return err
		}
		required[archive] = true
		for _, delta := range manifest.Deltas {
			name := filepath.Base(delta.URL)
			if !strings.HasSuffix(name, "-"+target+".delta") || required[name] {
				return fmt.Errorf("%s: unexpected delta %q", manifestName, name)
			}
			if err := verifyAsset(dir, origin, name, delta, publicKey); err != nil {
				return err
			}
			required[name] = true
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !required[entry.Name()] || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("unexpected or invalid release asset %q", entry.Name())
		}
		delete(required, entry.Name())
	}
	if len(required) != 0 {
		return fmt.Errorf("release is missing required assets: %v", required)
	}
	return nil
}

// Match the DEB filename and control version produced by MyGo's cmd/mygo/deb.go.
func debianVersion(version string) string {
	version = strings.TrimPrefix(version, "v")
	if base, suffix, ok := strings.Cut(version, "-"); ok {
		version = base + "~" + strings.ReplaceAll(suffix, "-", ".")
	}
	return strings.ReplaceAll(version, "+", "~")
}

func releaseNotes(changelog, version string) string {
	var notes []string
	inRelease := false
	for _, line := range strings.Split(strings.ReplaceAll(changelog, "\r\n", "\n"), "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			if inRelease {
				break
			}
			fields := strings.Fields(heading)
			if len(fields) == 0 {
				continue
			}
			name := fields[0]
			if bracketed, ok := strings.CutPrefix(name, "["); ok {
				name, _, _ = strings.Cut(bracketed, "]")
			}
			inRelease = strings.TrimPrefix(name, "v") == version
			continue
		}
		if inRelease {
			notes = append(notes, line)
		}
	}
	return strings.TrimSpace(strings.Join(notes, "\n"))
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func verifyAsset(dir, origin, name string, asset signedAsset, key ed25519.PublicKey) error {
	if asset.URL != origin+url.PathEscape(name) {
		return fmt.Errorf("unexpected download URL for %s", name)
	}
	blob, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer blob.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, blob)
	if err != nil {
		return err
	}
	signature, err := base64.StdEncoding.DecodeString(asset.Signature)
	if err != nil || n <= 0 || n != asset.Size || !ed25519.Verify(key, hash.Sum(nil), signature) {
		return fmt.Errorf("invalid size or Ed25519 signature for %s", name)
	}
	return nil
}
