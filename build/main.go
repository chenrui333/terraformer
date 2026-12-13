// SPDX-License-Identifier: Apache-2.0
package main

import (
	"log"
	"os"
	"os/exec"
	"strings"

	"github.com/chenrui333/terraformer/build/internal/selection"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run build/main.go provider[,provider...]")
	}
	names := strings.Split(os.Args[1], ",")
	tags, err := selection.Tags(".", names)
	if err != nil {
		log.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-tags", tags, "-o", "terraformer-"+strings.Join(names, "-"), ".")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatal(err)
	}
}
