//nolint:gosec // lint triage: legacy provider/API/security baseline is tracked in #175.
package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/build/internal/selection"
)

const filePrefix = "provider_cmd_"
const fileSuffix = ".go"
const packageCmdPath = "cmd"

type providerCommand struct {
	Name string
}

type buildTarget struct {
	Provider   providerCommand
	GOOS       string
	GOARCH     string
	BinaryName string
	OutputPath string
}

type buildOptions struct {
	RepoRoot       string
	OutputDir      string
	Arches         []string
	OSes           []string
	ProviderFilter []string
	LDFlags        string
	DryRun         bool
}

func envList(name string, defaults []string) []string {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return defaults
	}
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	items := make([]string, 0, len(fields))
	for _, field := range fields {
		item := strings.TrimSpace(field)
		if item != "" {
			items = append(items, item)
		}
	}
	return items
}

func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "y":
		return true
	default:
		return false
	}
}

func loadOptions() (buildOptions, error) {
	repoRoot, err := os.Getwd()
	if err != nil {
		return buildOptions{}, fmt.Errorf("get working directory: %w", err)
	}

	outputDir := os.Getenv("TERRAFORMER_BUILD_OUTPUT_DIR")
	if outputDir == "" {
		outputDir = "."
	}
	outputDir, err = filepath.Abs(outputDir)
	if err != nil {
		return buildOptions{}, fmt.Errorf("resolve output directory: %w", err)
	}

	return buildOptions{
		RepoRoot:       repoRoot,
		OutputDir:      outputDir,
		Arches:         envList("TERRAFORMER_BUILD_GOARCH", []string{"amd64", "arm64"}),
		OSes:           envList("TERRAFORMER_BUILD_GOOS", []string{"linux", "windows", "mac"}),
		ProviderFilter: envList("TERRAFORMER_BUILD_PROVIDERS", nil),
		LDFlags:        os.Getenv("TERRAFORMER_LDFLAGS"),
		DryRun:         envBool("TERRAFORMER_BUILD_DRY_RUN"),
	}, nil
}

func main() {
	options, err := loadOptions()
	if err != nil {
		log.Fatal("err:", err)
	}
	if err := run(options); err != nil {
		log.Fatal("err:", err)
	}
}

func run(options buildOptions) (err error) {
	if err := os.MkdirAll(options.OutputDir, os.ModePerm); err != nil {
		return fmt.Errorf("create output directory %s: %w", options.OutputDir, err)
	}

	var providers []providerCommand
	if err := timed("provider enumeration", func() error {
		var enumerateErr error
		providers, enumerateErr = enumerateProviders(filepath.Join(options.RepoRoot, packageCmdPath))
		return enumerateErr
	}); err != nil {
		return err
	}

	selectedProviders, err := selectProviders(providers, options.ProviderFilter)
	if err != nil {
		return err
	}

	targets, err := buildTargets(selectedProviders, options.OSes, options.Arches, options.OutputDir)
	if err != nil {
		return err
	}
	log.Printf("Selected %d provider command(s), %d build target(s)", len(selectedProviders), len(targets))

	if options.DryRun {
		for _, target := range targets {
			log.Printf("dry-run target provider=%s GOOS=%s GOARCH=%s output=%s", target.Provider.Name, target.GOOS, target.GOARCH, target.OutputPath)
		}
		return nil
	}

	for _, target := range targets {
		phase := fmt.Sprintf("provider build %s %s/%s", target.Provider.Name, target.GOOS, target.GOARCH)
		if err := timed(phase, func() error {
			return buildProviderBinary(options.RepoRoot, target, options.LDFlags)
		}); err != nil {
			return err
		}
	}

	return nil
}

func timed(name string, fn func() error) error {
	start := time.Now()
	err := fn()
	duration := time.Since(start).Round(time.Millisecond)
	if err != nil {
		log.Printf("timing phase=%q status=failed duration=%s", name, duration)
		return err
	}
	log.Printf("timing phase=%q status=success duration=%s", name, duration)
	return nil
}

func enumerateProviders(cmdDir string) ([]providerCommand, error) {
	files, err := os.ReadDir(cmdDir)
	if err != nil {
		return nil, fmt.Errorf("read command directory %s: %w", cmdDir, err)
	}

	providers := make([]providerCommand, 0, len(files))
	for _, f := range files {
		name := f.Name()
		if !f.Type().IsRegular() || !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, fileSuffix) || strings.HasSuffix(name, "_test.go") {
			continue
		}
		providerName := strings.TrimSuffix(strings.TrimPrefix(name, filePrefix), fileSuffix)
		providers = append(providers, providerCommand{Name: providerName})
	}
	if len(providers) == 0 {
		return nil, fmt.Errorf("no provider command files found in %s", cmdDir)
	}
	return providers, nil
}

func selectProviders(providers []providerCommand, filter []string) ([]providerCommand, error) {
	if len(filter) == 0 {
		return providers, nil
	}

	requested := make(map[string]bool, len(filter))
	for _, provider := range filter {
		requested[provider] = true
	}

	selected := make([]providerCommand, 0, len(filter))
	found := make(map[string]bool, len(filter))
	for _, provider := range providers {
		if requested[provider.Name] {
			selected = append(selected, provider)
			found[provider.Name] = true
		}
	}

	missing := make([]string, 0)
	for provider := range requested {
		if !found[provider] {
			missing = append(missing, provider)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("provider command filter includes unknown provider(s): %s", strings.Join(missing, ", "))
	}

	return selected, nil
}

func buildTargets(providers []providerCommand, oses []string, arches []string, outputDir string) ([]buildTarget, error) {
	targets := make([]buildTarget, 0, len(providers)*len(oses)*len(arches))
	for _, arch := range arches {
		for _, osName := range oses {
			for _, provider := range providers {
				target, err := newBuildTarget(provider, osName, arch, outputDir)
				if err != nil {
					return nil, err
				}
				targets = append(targets, target)
			}
		}
	}
	return targets, nil
}

func newBuildTarget(provider providerCommand, osName string, arch string, outputDir string) (buildTarget, error) {
	goos := ""
	binaryName := ""
	switch osName {
	case "linux":
		goos = "linux"
		binaryName = "terraformer-" + provider.Name + "-linux-" + arch
	case "windows":
		goos = "windows"
		binaryName = "terraformer-" + provider.Name + "-windows-" + arch + ".exe"
	case "darwin", "mac":
		goos = "darwin"
		binaryName = "terraformer-" + provider.Name + "-darwin-" + arch
	default:
		return buildTarget{}, fmt.Errorf("unsupported TERRAFORMER_BUILD_GOOS value: %s", osName)
	}

	return buildTarget{
		Provider:   provider,
		GOOS:       goos,
		GOARCH:     arch,
		BinaryName: binaryName,
		OutputPath: filepath.Join(outputDir, binaryName),
	}, nil
}

func buildProviderBinary(root string, target buildTarget, ldflags string) error {
	tags, err := selection.Tags(root, []string{target.Provider.Name})
	if err != nil {
		return err
	}
	args := []string{"build", "-tags", tags, "-o", target.OutputPath}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS="+target.GOOS, "GOARCH="+target.GOARCH)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s: %w", target.BinaryName, err)
	}
	return nil
}
