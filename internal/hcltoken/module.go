// SPDX-License-Identifier: Apache-2.0

//go:build disable_grpc_modules

package hcltoken

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

type (
	Token     = hclsyntax.Token
	TokenType = hclsyntax.TokenType
)

const (
	TokenAnd             = hclsyntax.TokenAnd
	TokenBang            = hclsyntax.TokenBang
	TokenCBrace          = hclsyntax.TokenCBrace
	TokenCBrack          = hclsyntax.TokenCBrack
	TokenCHeredoc        = hclsyntax.TokenCHeredoc
	TokenCParen          = hclsyntax.TokenCParen
	TokenCQuote          = hclsyntax.TokenCQuote
	TokenColon           = hclsyntax.TokenColon
	TokenComma           = hclsyntax.TokenComma
	TokenComment         = hclsyntax.TokenComment
	TokenDot             = hclsyntax.TokenDot
	TokenEOF             = hclsyntax.TokenEOF
	TokenEqual           = hclsyntax.TokenEqual
	TokenEqualOp         = hclsyntax.TokenEqualOp
	TokenGreaterThan     = hclsyntax.TokenGreaterThan
	TokenGreaterThanEq   = hclsyntax.TokenGreaterThanEq
	TokenIdent           = hclsyntax.TokenIdent
	TokenLessThan        = hclsyntax.TokenLessThan
	TokenLessThanEq      = hclsyntax.TokenLessThanEq
	TokenMinus           = hclsyntax.TokenMinus
	TokenNewline         = hclsyntax.TokenNewline
	TokenNotEqual        = hclsyntax.TokenNotEqual
	TokenNumberLit       = hclsyntax.TokenNumberLit
	TokenOBrace          = hclsyntax.TokenOBrace
	TokenOBrack          = hclsyntax.TokenOBrack
	TokenOHeredoc        = hclsyntax.TokenOHeredoc
	TokenOParen          = hclsyntax.TokenOParen
	TokenOQuote          = hclsyntax.TokenOQuote
	TokenOr              = hclsyntax.TokenOr
	TokenPercent         = hclsyntax.TokenPercent
	TokenPlus            = hclsyntax.TokenPlus
	TokenQuestion        = hclsyntax.TokenQuestion
	TokenQuotedLit       = hclsyntax.TokenQuotedLit
	TokenSlash           = hclsyntax.TokenSlash
	TokenStar            = hclsyntax.TokenStar
	TokenTemplateControl = hclsyntax.TokenTemplateControl
	TokenTemplateInterp  = hclsyntax.TokenTemplateInterp
	TokenTemplateSeqEnd  = hclsyntax.TokenTemplateSeqEnd
)

// Lex returns the tokens of a configuration file, and whether HCL allows all of
// them. Only a parser can detect every syntax error.
func Lex(src []byte) ([]Token, bool) {
	tokens, diags := hclsyntax.LexConfig(src, "", hcl.InitialPos)
	return tokens, !diags.HasErrors()
}

// ValidIdentifier tests if the given string could be a valid identifier in
// a native syntax expression.
func ValidIdentifier(s string) bool { return hclsyntax.ValidIdentifier(s) }
