// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dttoken

import (
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"regexp"
	"strings"
)

const (
	publicPortionSize  = 24
	privatePortionSize = 64
)

// https://docs.dynatrace.com/docs/dynatrace-api/basics/dynatrace-api-authentication

const PlatformPrefix = "dt0s16"

// Detect Dynatrace tokens in the format of <prefix>.<public>.<private>:
//   - Prefix is expected to have at least 5 alphanum characters.
//   - Public part can either have 8 or 24 base32 characters.
//   - Private part is 64 base32 characters.
const tokenPattern = `([a-z0-9]{5,}\.(?:[A-Z0-7]{8}|[A-Z0-7]{24}))\.[A-Z0-7]{64}`

var (
	// embeddedTokenRegex finds tokens anywhere in a text.
	embeddedTokenRegex = regexp.MustCompile(tokenPattern)
	// exactTokenRegex only matches if the whole value is a token.
	exactTokenRegex = regexp.MustCompile(`^` + tokenPattern + `$`)
)

// Token represents a legacy Dynatrace access token.
//
// The format is <prefix>.<24-character-public-portion>.<64-character-private-portion>.
type Token struct {
	prefix  string
	public  string
	private string
}

func (t Token) String() string {
	return fmt.Sprintf("%s.%s.%s", t.prefix, t.public, t.private)
}

func New(prefix string) (*Token, error) {
	public, err := generateRandom(publicPortionSize)
	if err != nil {
		return nil, err
	}

	private, err := generateRandom(privatePortionSize)
	if err != nil {
		return nil, err
	}

	return &Token{prefix: prefix, public: public, private: private}, nil
}

// generate base32 encoded random string using base32.StdEncoding
func generateRandom(size int) (string, error) {
	b := make([]byte, size)

	_, err := rand.Read(b)
	if err != nil {
		return "", err
	}

	return base32.StdEncoding.EncodeToString(b)[:size], nil
}

func IsPlatform(token string) bool {
	return strings.HasPrefix(token, PlatformPrefix)
}

// MaskPrivate replaces the private portion of every Dynatrace token found in text with "***",
// keeping the public ID visible.
func MaskPrivate(text string) string {
	return embeddedTokenRegex.ReplaceAllString(text, "${1}.***")
}

// PublicID takes a Dynatrace token as input and returns the non-sensitive identifier (<prefix>.<public>) of a Dynatrace token.
// It returns an empty string if the input is not a well-formed Dynatrace token.
func PublicID(token string) string {
	matches := exactTokenRegex.FindStringSubmatch(strings.TrimSpace(token))
	if matches == nil {
		return ""
	}

	return matches[1]
}
