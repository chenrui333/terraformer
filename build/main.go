// SPDX-License-Identifier: Apache-2.0
package main

import (
	"log"
	"os"
	"runtime"
	"strings"

	"github.com/chenrui333/terraformer/build/internal/selection"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run build/main.go provider[,provider...]")
	}
	if err := selection.Build(".", strings.Split(os.Args[1], ","), runtime.GOOS, runtime.GOARCH, "", ""); err != nil {
		log.Fatal(err)
	}
}
