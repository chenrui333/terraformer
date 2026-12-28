// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || (tfm_aws && !tfm_aws_core)

package cmd

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The commands in the guide must have valid flags, codes and services. They end
// before the first request, because the context is cancelled.
func TestDocumentedCommands(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	text := strings.ReplaceAll(string(savedFile(t, "../docs/import-outcome.md")), "\\\n", " ")
	commands := 0
	for line := range strings.Lines(text) {
		args := strings.Fields(line)
		if len(args) < 4 || args[0] != "terraformer" {
			continue
		}
		commands++
		run := &importRun{}
		root := newCmdRoot(run)
		root.SetErr(io.Discard)
		root.SetArgs(append(args[1:], "--report="+filepath.Join(t.TempDir(), "outcome.json")))
		if err := run.execute(ctx, root); !errors.Is(err, context.Canceled) || run.cmd == nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		i := slices.IndexFunc(providers, func(p providerDescriptor) bool { return p.key == args[2] })
		services, err := run.cmd.Flags().GetStringSlice("resources")
		if i < 0 || err != nil || len(services) == 0 {
			t.Errorf("%s: %v selects %v", line, err, services)
			continue
		}
		known := providerServices(providers[i].create())
		for _, service := range services {
			if !slices.Contains(known, service) {
				t.Errorf("%s: unknown service %s", line, service)
			}
		}
	}
	if commands != 2 {
		t.Errorf("found %d commands, want 2", commands)
	}
}
