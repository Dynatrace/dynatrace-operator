// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dttoken

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	t.Run("generate token but always new one", func(t *testing.T) {
		tokenA, err := New("test")
		require.NoError(t, err)
		tokenB, err := New("test")
		require.NoError(t, err)

		assert.NotEqual(t, tokenA, tokenB)
	})
	t.Run("string representation of token", func(t *testing.T) {
		tokenA, err := New("test")
		require.NoError(t, err)

		tokenParts := strings.Split(tokenA.String(), ".")
		assert.Len(t, tokenParts, 3)
		assert.Equal(t, "test", tokenParts[0])
		assert.Len(t, tokenParts[1], publicPortionSize)
		assert.Len(t, tokenParts[2], privatePortionSize)
	})
	t.Run("string prefix including space", func(t *testing.T) {
		token, err := New("EEC dt0x01")
		require.NoError(t, err)

		require.Equal(t, "EEC dt0x01", token.prefix)
		require.NotEmpty(t, token.private)
		require.NotEmpty(t, token.public)
	})
}

func Test_generateRandom(t *testing.T) {
	t.Run("check random length", func(t *testing.T) {
		ten, err := generateRandom(10)
		require.NoError(t, err)
		assert.Len(t, ten, 10)
	})
	t.Run("error", func(t *testing.T) {
		r, err := generateRandom(32)
		require.NoError(t, err)
		require.Len(t, r, 32)
	})
}

func TestIsPlatform(t *testing.T) {
	token, _ := New("dt0s02")
	assert.False(t, IsPlatform(token.String()))
	token, _ = New("dt0s16")
	assert.True(t, IsPlatform(token.String()))
}

func TestPublicID(t *testing.T) {
	private := strings.Repeat("A", 64)

	tests := []struct {
		name  string
		token string
		want  string
	}{
		{"classic token with 24 char public part", "dt0c01.ABCDEFGHIJKLMNOPQRSTUVWX." + private, "dt0c01.ABCDEFGHIJKLMNOPQRSTUVWX"},
		{"token with 8 char public part", "dt0c01.ABCD2345." + private, "dt0c01.ABCD2345"},
		{"platform token", PlatformPrefix + ".ABCD2345." + private, PlatformPrefix + ".ABCD2345"},
		{"surrounding whitespace is ignored", "  dt0c01.ABCD2345." + private + "\n", "dt0c01.ABCD2345"},
		{"empty", "", ""},
		{"arbitrary value", "not-a-token", ""},
		{"private part too short", "dt0c01.ABCD2345." + strings.Repeat("A", 63), ""},
		{"private part too long", "dt0c01.ABCD2345." + strings.Repeat("A", 65), ""},
		{"invalid public part length", "dt0c01.ABCD234." + private, ""},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := PublicID(tt.token)
			assert.Equal(t, tt.want, got)
			assert.NotContains(t, got, private)
		})
	}

	t.Run("generated token", func(t *testing.T) {
		token, err := New("dt0c01")
		require.NoError(t, err)

		got := PublicID(token.String())
		assert.Equal(t, "dt0c01."+token.public, got)
		assert.NotContains(t, got, token.private)
	})
}

func TestMaskPrivate(t *testing.T) {
	private := strings.Repeat("A", 64)

	assert.JSONEq(t,
		`{"token":"dt0c01.ABCD2345.***","other":"dt0c01.ABCDEFGHIJKLMNOPQRSTUVWX.***"}`,
		MaskPrivate(`{"token":"dt0c01.ABCD2345.`+private+`","other":"dt0c01.ABCDEFGHIJKLMNOPQRSTUVWX.`+private+`"}`))
	assert.Equal(t, "Api-Token dt0c01.ABCD2345.***", MaskPrivate("Api-Token dt0c01.ABCD2345."+private))
	assert.Equal(t, "no token here", MaskPrivate("no token here"))
}
