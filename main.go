// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/chenrui333/terraformer/cmd"
)

type TerraformerWriter struct {
	io.Writer
}

func (t TerraformerWriter) Write(p []byte) (n int, err error) {
	if !strings.Contains(string(p), "[TRACE]") && !strings.Contains(string(p), "[DEBUG]") { // hide TF GRPC client log messages
		return os.Stderr.Write(p)
	}
	return len(p), nil
}

func main() {
	log.SetOutput(TerraformerWriter{})
	code, err := cmd.ExitStatus(cmd.Execute())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if code != 0 {
		os.Exit(code)
	}
}
