// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	opts := options{}
	flag.StringVar(&opts.awsDir, "aws-dir", "providers/aws", "path to the Terraformer AWS provider source directory")
	flag.StringVar(&opts.docsPath, "docs", "docs/aws.md", "path to the AWS provider docs")
	flag.StringVar(&opts.format, "format", "markdown", "output format: markdown, json or tsv")
	flag.StringVar(&opts.providerSchema, "provider-schema", "", "optional Terraform AWS provider schema JSON from terraform providers schema -json")
	flag.StringVar(&opts.providerSource, "provider-source", "", "optional terraform-provider-aws checkout matching the schema; classifies the gaps")
	flag.StringVar(&opts.skipListPath, "skip-list", "providers/aws/unsupported_resources.json", "path to the AWS unsupported resource skip-list")
	flag.Parse()

	if opts.format != "json" && opts.format != "markdown" && opts.format != "tsv" {
		fmt.Fprintf(os.Stderr, "unsupported format %q\n", opts.format)
		os.Exit(1)
	}

	if opts.format == "tsv" && opts.providerSource == "" {
		fmt.Fprintln(os.Stderr, "format tsv requires -provider-source")
		os.Exit(1)
	}

	inv, err := buildInventory(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	switch opts.format {
	case "json":
		err = writeJSON(os.Stdout, inv)
	case "markdown":
		err = writeMarkdown(os.Stdout, inv, opts.providerSchema)
	case "tsv":
		err = writeTSV(os.Stdout, inv)
	default:
		err = fmt.Errorf("unsupported format %q", opts.format)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
