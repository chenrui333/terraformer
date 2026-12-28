// SPDX-License-Identifier: Apache-2.0

package providerwrapper

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProviderMirrorAfterUnreadableDataDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TF_DATA_DIR", "file")
	if err := os.WriteFile("file", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := writeProviderBinary(t, filepath.Join(home, ".terraform.d", "plugins", registryHost, "hashicorp", "aws", "1.0.0", runtime.GOOS+"_"+runtime.GOARCH), "terraform-provider-aws_v1.0.0")
	if got, err := getProviderFileName("aws"); err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestResolveProviderPackage(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TF_DATA_DIR", ".terraform")
	install := func(namespace, version, file string) string {
		return writeProviderBinary(t, filepath.Join(".terraform", "providers", "registry.terraform.io", namespace, "datadog", version, runtime.GOOS+"_"+runtime.GOARCH), file)
	}
	want := install("datadog", "1.10.0", "terraform-provider-datadog_v1.10.0_x5")
	install("z-other", "9.0.0", "terraform-provider-datadog_v9.0.0")
	install("datadog", "1.10.0", "terraform-provider-datadog-extra_v1.10.0")
	install("datadog", "1.10.0", "terraform-provider-datadog_v1.10.0.zip")
	check := func() {
		t.Helper()
		if got, err := getProviderFileName("datadog"); err != nil || got != want {
			t.Errorf("selected %q (%v), want %q", got, err, want)
		}
	}
	check()
	install("datadog", "1.9.0", "terraform-provider-datadog_v1.9.0")
	if _, err := getProviderFileName("datadog"); err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Errorf("ambiguous installations: %v", err)
	}
	lock := func(version string) {
		t.Helper()
		if err := os.WriteFile(".terraform.lock.hcl", []byte(`provider "registry.terraform.io/DataDog/datadog" { version = "`+version+`" }`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lock("1.10.0")
	check()
	if got := GetProviderVersion("datadog"); got != "~> 1.10.0" {
		t.Errorf("version = %q", got)
	}
	lock("2.0.0")
	if got, err := getProviderFileName("datadog"); err == nil || got != "" {
		t.Fatalf("missing locked package fell back to %q (%v)", got, err)
	}
}

func TestConstraintOfConvertedOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TF_DATA_DIR", ".terraform")
	check := func(converted, want string) {
		t.Helper()
		got, err := Constraint("datadog", converted)
		if got != want || (err != nil) != (want == "" && converted != "") {
			t.Errorf("%q: got %q, %v; want %q", converted, got, err, want)
		}
	}
	check("", "") // No plugin is installed.
	check("1.10.0", "~> 1.10.0")
	writeProviderBinary(t, filepath.Join(".terraform", "providers", registryHost, "datadog", "datadog", "1.10.2", runtime.GOOS+"_"+runtime.GOARCH), "terraform-provider-datadog_v1.10.2")
	check("", "~> 1.10.2")
	check("1.10.0", "~> 1.10.0")
	check("1.10.2", "~> 1.10.2")
	check("1.10.3", "")
	check("1.1.2", "")
	check("1.9.0", "")
	check("2.10.0", "")
	check("1.10.0-beta1", "")

	folder := filepath.Join(".terraform", "providers", registryHost, "datadog", "datadog")
	lock := func(text string) {
		t.Helper()
		if err := os.WriteFile(".terraform.lock.hcl", []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	locked := func(version string) string {
		return `provider "registry.terraform.io/datadog/datadog" { version = "` + version + `" }`
	}
	// Terraform could select either one.
	writeProviderBinary(t, filepath.Join(folder, "2.0.0", runtime.GOOS+"_"+runtime.GOARCH), "terraform-provider-datadog_v2.0.0")
	check("1.10.0", "")
	if got, err := Constraint("datadog", ""); err == nil {
		t.Errorf("two plugins: got %q", got)
	}
	lock(locked("1.10.2"))
	check("1.10.0", "~> 1.10.0")
	lock("provider {")
	check("1.10.0", "")
	// The locked plugin is not installed, but Terraform would install it.
	lock(locked("1.10.4"))
	check("1.10.0", "~> 1.10.0")
	lock(locked("3.0.0"))
	check("1.10.0", "")
	// Terraform matches a prerelease only exactly.
	lock(locked("1.2.3-beta.2"))
	check("1.2.3-beta.2", "1.2.3-beta.2")
	check("1.2.3-beta.1", "")
	check("1.2.3", "")
}

// A folder that cannot be read could hold the plugin that Terraform selects.
func TestConstraintWithUnreadableFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TF_DATA_DIR", ".terraform")
	// A file instead of a folder fails for every user, also for root.
	parent := filepath.Join(".terraform", "providers", registryHost, "datadog")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "datadog"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, converted := range []string{"1.2.3", ""} {
		if got, err := Constraint("datadog", converted); err == nil {
			t.Errorf("%q: got %q without an error", converted, got)
		}
	}
}
