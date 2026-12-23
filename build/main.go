// SPDX-License-Identifier: Apache-2.0
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/build/internal/selection"
)

func main() {
	profile := flag.String("profile", "", "local-state profile: infra or cluster")
	with := flag.String("with", "", "optional profile providers: vault,okta")
	awsCore := flag.Bool("aws-core", false, "restrict the infra profile to core AWS services")
	output := flag.String("o", "", "output file (default: terraformer-<selection>)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: go run ./build [-o file] (provider[,provider...] | -profile infra|cluster [-with vault,okta] [-aws-core])")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *profile == "" && *with == "" && !*awsCore && flag.NArg() == 1 {
		if err := selection.Build(".", strings.Split(flag.Arg(0), ","), runtime.GOOS, runtime.GOARCH, *output, ""); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *profile == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	providers, name, err := operationsProfile(*profile, *with, *awsCore)
	if err != nil {
		log.Fatal(err)
	}
	if *output == "" {
		*output = name
		if runtime.GOOS == "windows" {
			*output += ".exe"
		}
	}
	if err := selection.BuildLocal(".", providers, *output, *awsCore); err != nil {
		log.Fatal(err)
	}
}

func operationsProfile(profile, with string, awsCore bool) ([]string, string, error) {
	var providers []string
	switch profile {
	case "infra":
		providers = []string{"aws", "github", "datadog", "cloudflare"}
	case "cluster":
		providers = []string{"kubernetes", "helm"}
	default:
		return nil, "", fmt.Errorf("unknown profile %q; choose infra or cluster", profile)
	}
	name := "terraformer-" + profile
	if awsCore {
		if profile != "infra" {
			return nil, "", fmt.Errorf("-aws-core requires -profile infra")
		}
		name += "-core"
	}
	if with != "" {
		extras := strings.Split(with, ",")
		slices.Sort(extras)
		for _, key := range extras {
			if key != "vault" && key != "okta" {
				return nil, "", fmt.Errorf("unknown optional provider %q; choose vault or okta", key)
			}
			providers = append(providers, key)
			name += "-" + key
		}
	}
	return providers, name, nil
}
