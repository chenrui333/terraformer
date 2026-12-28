// SPDX-License-Identifier: Apache-2.0

package providerwrapper

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/internal/provideraddr"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

const registryHost = "registry.terraform.io"

func lockedVersion(source string) (string, error) {
	const path = ".terraform.lock.hcl"
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	file, diag := hclsyntax.ParseConfig(data, path, hcl.InitialPos)
	if diag.HasErrors() {
		return "", diag
	}
	var version string
	for _, block := range file.Body.(*hclsyntax.Body).Blocks {
		if block.Type != "provider" || len(block.Labels) != 1 || !strings.EqualFold(block.Labels[0], registryHost+"/"+source) {
			continue
		}
		attr := block.Body.Attributes["version"]
		if version != "" || attr == nil {
			return "", fmt.Errorf("expected one version for %s in %s", source, path)
		}
		v, diags := attr.Expr.Value(nil)
		if diags.HasErrors() || v.Type() != cty.String || v.IsNull() || !v.IsKnown() || v.AsString() == "" {
			return "", fmt.Errorf("invalid version for %s in %s", source, path)
		}
		version = v.AsString()
	}
	return version, nil
}

func getProviderFileName(name string) (string, error) {
	source := provideraddr.Source(name)
	namespace, typ, _ := strings.Cut(source, "/")
	if !filepath.IsLocal(typ) || filepath.Base(typ) != typ || !filepath.IsLocal(namespace) || namespace == "." || typ == "." {
		return "", fmt.Errorf("invalid provider source %q", source)
	}
	locked, err := lockedVersion(source)
	if err != nil {
		return "", err
	}
	dataDir := os.Getenv("TF_DATA_DIR")
	if dataDir == "" {
		dataDir = DefaultDataDir
	}
	roots := []string{filepath.Join(dataDir, "providers", registryHost)}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, filepath.Join(home, ".terraform.d", "plugins", registryHost))
	}
	var readErr error
	for _, root := range roots {
		file, err := findPackage(root, namespace, typ, locked)
		if _, ok := errors.AsType[*os.PathError](err); ok {
			readErr = errors.Join(readErr, err)
			continue
		}
		if err != nil || file != "" {
			return file, err
		}
	}
	missing := fmt.Errorf("provider %q not found for %s (locked version %q) in %s; run terraform init", name, source, locked, strings.Join(roots, ", "))
	return "", errors.Join(missing, readErr)
}

func findPackage(root, namespace, typ, locked string) (string, error) {
	publishers, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var selected string
	for _, publisher := range publishers {
		if !strings.EqualFold(publisher.Name(), namespace) {
			continue
		}
		dir := filepath.Join(root, publisher.Name(), typ)
		versions, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		for _, version := range versions {
			if !version.IsDir() || (locked != "" && version.Name() != locked) {
				continue
			}
			platform := filepath.Join(dir, version.Name(), runtime.GOOS+"_"+runtime.GOARCH)
			files, err := os.ReadDir(platform)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", err
			}
			for _, file := range files {
				if file.IsDir() || !matchesProviderBinary(file.Name(), typ, version.Name()) {
					continue
				}
				if selected != "" {
					return "", fmt.Errorf("multiple matching binaries for %s/%s in %s; select one with terraform init and a lock file", namespace, typ, root)
				}
				selected = filepath.Join(platform, file.Name())
			}
		}
	}
	return selected, nil
}

func matchesProviderBinary(file, typ, version string) bool {
	if runtime.GOOS == "windows" {
		file = strings.TrimSuffix(file, ".exe")
	}
	base := "terraform-provider-" + typ
	if file == base {
		return true
	}
	prefix := base + "_v" + version
	return file == prefix || file == prefix+"_x5" || file == prefix+"_x6"
}

// GetProviderVersion reports the same installed package selected for refresh.
func GetProviderVersion(name string) string {
	path, err := getProviderFileName(name)
	if err != nil {
		log.Printf("Cannot determine provider version: %v", err)
		return ""
	}
	return "~> " + packageVersion(path)
}

// Constraint is what output needs whose arguments were converted with a version
// of the provider. The defaults that a conversion writes belong to its minor
// version, so it refuses an installed plugin that the constraint excludes.
// Without a version it follows the installed plugin.
func Constraint(name, converted string) (string, error) {
	installed := GetProviderVersion(name)
	if converted == "" {
		return installed, nil
	}
	if have := strings.TrimPrefix(installed, "~> "); have != "" && !Accepts(converted, have) {
		return "", fmt.Errorf("the configuration was made with version %s of provider %s, but %s is installed; install the same minor version with that patch or a later one, or regenerate the plan", converted, name, have)
	}
	return "~> " + converted, nil
}

// Accepts tells if "~> version" selects another version. It is strict about
// prereleases.
func Accepts(version, other string) bool {
	at := strings.LastIndexByte(version, '.') + 1
	minor, patch := version[:at], version[at:]
	want, err := strconv.Atoi(patch)
	have, otherErr := strconv.Atoi(strings.TrimPrefix(other, minor))
	return version == other || minor != "" && strings.HasPrefix(other, minor) && err == nil && otherErr == nil && have >= want
}

// A package is in VERSION/PLATFORM/FILE.
func packageVersion(path string) string { return filepath.Base(filepath.Dir(filepath.Dir(path))) }
