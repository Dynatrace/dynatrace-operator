// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemovedFields(t *testing.T) {
	rf := NewRemovedFields(map[string]string{})

	rf.AutoUpdate.Set(new(true))
	require.NotNil(t, rf.AutoUpdate.Get())
	assert.True(t, *rf.AutoUpdate.Get())

	rf.AutoUpdate.Set(new(false))
	require.NotNil(t, rf.AutoUpdate.Get())
	assert.False(t, *rf.AutoUpdate.Get())

	rf.AutoUpdate.Set(nil)
	assert.Nil(t, rf.AutoUpdate.Get())
}

func TestRemovedFieldsWithAnnotation(t *testing.T) {
	t.Run("true", func(t *testing.T) {
		rf := NewRemovedFields(map[string]string{
			AutoUpdateKey: "true",
		})

		require.NotNil(t, rf.AutoUpdate.Get())
		assert.True(t, *rf.AutoUpdate.Get())
	})

	t.Run("false", func(t *testing.T) {
		rf := NewRemovedFields(map[string]string{
			AutoUpdateKey: "false",
		})

		require.NotNil(t, rf.AutoUpdate.Get())
		assert.False(t, *rf.AutoUpdate.Get())
	})

	t.Run("invalid bool value", func(t *testing.T) {
		rf := NewRemovedFields(map[string]string{
			AutoUpdateKey: "invalid-bool",
		})

		assert.Nil(t, rf.AutoUpdate.Get())
	})
}

func TestRemovedFieldsMutability(t *testing.T) {
	annotations := map[string]string{
		AutoUpdateKey: "true",
	}

	rf := NewRemovedFields(annotations)

	require.NotNil(t, rf.AutoUpdate.Get())
	assert.True(t, *rf.AutoUpdate.Get())

	rf.AutoUpdate.Set(new(false))
	require.NotNil(t, rf.AutoUpdate.Get())
	assert.False(t, *rf.AutoUpdate.Get())

	value, exists := annotations[AutoUpdateKey]
	assert.True(t, exists)

	assert.Equal(t, "false", value)
}

func TestRemovedFieldsCleanup(t *testing.T) {
	annotations := map[string]string{"other": "annotation"}
	rf := NewRemovedFields(annotations)

	rf.AutoUpdate.Set(new(true))
	rf.DefaultOTelColImage.Set(new(true))

	rf.Cleanup()

	assert.Equal(t, map[string]string{"other": "annotation"}, annotations)
}

func TestAddedFields(t *testing.T) {
	annotations := map[string]string{"other": "annotation"}
	af := NewAddedFields(annotations)

	assert.Nil(t, af.OperatorManagedNetworkZone.Get())

	zone := OperatorManagedNetworkZone{ID: "zone", FallbackMode: NZFallbackModeNone}
	af.OperatorManagedNetworkZone.Set(&zone)
	require.NotNil(t, af.OperatorManagedNetworkZone.Get())
	assert.Equal(t, zone, *af.OperatorManagedNetworkZone.Get())
	assert.JSONEq(t, `{"id":"zone","fallbackMode":"none"}`, annotations[OperatorManagedNetworkZoneKey])

	af.Cleanup()
	assert.Equal(t, map[string]string{"other": "annotation"}, annotations)
}
