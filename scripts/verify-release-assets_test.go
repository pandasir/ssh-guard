package main

import "testing"

func TestDebianVersionMatchesMyGoPackageNames(t *testing.T) {
	for version, want := range map[string]string{
		"1.7.0":              "1.7.0",
		"1.8.0-rc-1+build.2": "1.8.0~rc.1~build.2",
		"v1.8.0-beta.1":      "1.8.0~beta.1",
		"1.8.0+build.2":      "1.8.0~build.2",
	} {
		if got := debianVersion(version); got != want {
			t.Errorf("debianVersion(%q) = %q, want %q", version, got, want)
		}
	}
}
