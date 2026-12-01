// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const input = `properties:
  keep:
    description: kept
    type: string
  volumes:
    description: single line
    items:
      properties:
        description:
          description: |-
            block scalar

            with blank line
          type: string
        name:
          description: plain scalar that
            continues here
          type: string
    type: array
  other:
    description: kept too
    type: string
`

const expected = `properties:
  keep:
    description: kept
    type: string
  volumes:
    description: single line
    items:
      properties:
        description:
          type: string
        name:
          type: string
    type: array
  other:
    description: kept too
    type: string
`

func TestStripDescriptions(t *testing.T) {
	t.Run("strips descriptions only below the given properties and keeps their own", func(t *testing.T) {
		result, err := stripDescriptions([]byte(input), []string{"volumes"})
		require.NoError(t, err)
		assert.Equal(t, expected, string(result))
	})
	t.Run("nothing to strip", func(t *testing.T) {
		result, err := stripDescriptions([]byte(input), []string{"unknown"})
		require.NoError(t, err)
		assert.Equal(t, input, string(result))
	})
	t.Run("invalid yaml", func(t *testing.T) {
		_, err := stripDescriptions([]byte("a: b: c"), []string{"volumes"})
		require.Error(t, err)
	})
}
