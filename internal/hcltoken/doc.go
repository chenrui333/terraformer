// SPDX-License-Identifier: Apache-2.0

// Package hcltoken splits HCL into tokens, in one of two ways.
//
// The review binary has a copy of the scanner of github.com/hashicorp/hcl/v2/hclsyntax,
// without source positions. That package also initializes the whole expression
// language and its functions, which would be a tenth of that binary.
//
// Everything else links that package anyway, and a second scanner would only
// make it larger. So builds with the release tags use the one of the module. The
// build constraint is disable_grpc_modules, because every release and every
// documented build of the full command line already sets it.
package hcltoken
