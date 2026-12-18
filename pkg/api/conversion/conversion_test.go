// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package conversion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestField(t *testing.T) {
	annotations := map[string]string{}
	field := Field[bool]{Name: Prefix + "test", Data: annotations}

	assert.Nil(t, field.Get())

	field.Set(new(true))
	require.NotNil(t, field.Get())
	assert.True(t, *field.Get())

	field.Set(nil)
	assert.Nil(t, field.Get())
	assert.Empty(t, annotations)

	annotations[field.Name] = "invalid-bool"
	assert.Nil(t, field.Get())
}
