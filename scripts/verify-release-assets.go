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
	Deltas  []signedAsset
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: go run scripts/verify-release-assets.go mygo.json release-assets v<version>")
		os.Exit(2)
	}
	if err := verifyRelease(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func verifyRelease(configPath, dir, tag string) error {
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
	required := map[string]bool{
		"SSH-Guard-macOS-arm64.dmg":             true,
		"SSH-Guard-Windows-amd64-installer.exe": true,
		"SSH-Guard-Windows-amd64-portable.exe":  true,
	}
	for _, target := range []string{"darwin-arm64", "windows-amd64", "linux-amd64", "linux-arm64"} {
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
