package main

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Compare the entire rendered configuration, including release metadata,
// installer checksums, file modes, Go flags and archive contents.
func TestShippingPlatforms(t *testing.T) {
	data, err := os.ReadFile("../../../.goreleaser.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		platform, goos string
		arches         []string
	}{
		{"linux", "linux", []string{"386", "arm", "amd64", "arm64"}},
		{"macos", "darwin", []string{"amd64", "arm64"}},
		{"windows", "windows", []string{"386", "amd64", "arm64"}},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			filtered, err := platformConfig(data, tc.platform)
			if err != nil {
				t.Fatal(err)
			}
			var full, got map[string]any
			if err := yaml.Unmarshal(data, &full); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal(filtered, &got); err != nil {
				t.Fatal(err)
			}
			for field, keep := range map[string]bool{
				"nfpms":          tc.platform == "linux",
				"homebrew_casks": tc.platform == "linux" || tc.platform == "macos",
				"notarize":       tc.platform == "macos",
			} {
				if full[field] == nil {
					t.Fatalf("missing shipping configuration for %s", field)
				}
				if !keep {
					delete(full, field)
				}
			}
			for section, id := range map[string]string{"builds": tc.platform, "archives": tc.platform + "-archive"} {
				var matches []any
				for _, item := range full[section].([]any) {
					if item.(map[string]any)["id"] == id {
						matches = append(matches, item)
					}
				}
				if len(matches) != 1 {
					t.Fatalf("expected one %s entry named %s", section, id)
				}
				full[section] = matches
			}
			if !reflect.DeepEqual(got, full) {
				t.Fatal("platform snapshot diverged from the shipping configuration")
			}
			var targets struct {
				Builds []struct{ Goos, Goarch []string }
			}
			if err := yaml.Unmarshal(filtered, &targets); err != nil {
				t.Fatal(err)
			}
			build := targets.Builds[0]
			if !reflect.DeepEqual(build.Goos, []string{tc.goos}) || !reflect.DeepEqual(build.Goarch, tc.arches) {
				t.Fatalf("unexpected targets: %+v", build)
			}
		})
	}
}

func TestIncompleteOrAmbiguousPlatformsFail(t *testing.T) {
	const config = `builds: [{id: linux}, {id: macos}, {id: windows}]
archives: [{ids: [windows]}, {ids: [linux]}, {ids: [macos]}]`
	for _, tc := range []struct{ name, platform, from, to string }{
		{"unknown request", "android", "", ""},
		{"unknown build", "linux", "id: windows", "id: android"},
		{"duplicate build", "linux", "id: windows", "id: macos"},
		{"missing archive", "linux", ", {ids: [macos]}", ""},
		{"shared archive", "linux", "ids: [macos]", "ids: [linux, macos]"},
		{"duplicate archive", "macos", "ids: [windows]", "ids: [linux]"},
		{"no archives", "linux", "archives:", "other:"},
		{"no builds", "windows", "builds:", "other:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := platformConfig([]byte(strings.Replace(config, tc.from, tc.to, 1)), tc.platform); err == nil {
				t.Fatal("partial snapshot should have failed")
			}
		})
	}
}
