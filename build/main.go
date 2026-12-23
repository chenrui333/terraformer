// SPDX-License-Identifier: Apache-2.0
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/build/internal/selection"
)

func main() {
	profile := flag.String("profile", "", "local-state profile: infra or cluster")
	with := flag.String("with", "", "optional profile providers: vault,okta")
	output := flag.String("o", "", "output file (default: terraformer-<selection>)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: go run ./build [-o file] (provider[,provider...] | -profile infra|cluster [-with vault,okta])")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *profile == "" && *with == "" && flag.NArg() == 1 {
		if err := selection.Build(".", strings.Split(flag.Arg(0), ","), runtime.GOOS, runtime.GOARCH, *output, ""); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *profile == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	tags, name, err := operationsProfile(".", *profile, *with)
	if err != nil {
		log.Fatal(err)
	}
	if *output == "" {
		*output = name
		if runtime.GOOS == "windows" {
			*output += ".exe"
		}
	}
	cmd := exec.Command("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
		"-tags="+tags, "-ldflags=-s -w", "-o", *output, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatal(err)
	}
}

func operationsProfile(root, profile, with string) (string, string, error) {
	var providers []string
	switch profile {
	case "infra":
		providers = []string{"aws", "github", "datadog", "cloudflare"}
	case "cluster":
		providers = []string{"kubernetes", "helm"}
	default:
		return "", "", fmt.Errorf("unknown profile %q; choose infra or cluster", profile)
	}
	name := "terraformer-" + profile
	if with != "" {
		extras := strings.Split(with, ",")
		slices.Sort(extras)
		for _, key := range extras {
			if key != "vault" && key != "okta" {
				return "", "", fmt.Errorf("unknown optional provider %q; choose vault or okta", key)
			}
			providers = append(providers, key)
			name += "-" + key
		}
	}
	tags, _, err := selection.Profile(root, providers)
	if err != nil {
		return "", "", err
	}
	return tags + ",tfm_local", name, nil
}
