// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"github.com/Dynatrace/dynatrace-operator/pkg/api/conversion"
)

// This file lists the fields that differ between this (latest, hub) API version and the older ones.
// They are kept in the annotations of the object that doesn't have them, so they are not lost during conversion.

const (
	AutoUpdateKey                 = conversion.Prefix + "auto-update"
	DefaultOTelColImageKey        = conversion.Prefix + "default-otelc-image"
	OperatorManagedNetworkZoneKey = conversion.Prefix + "operator-managed-network-zone"
)

// RemovedFields are fields that existed in the older versions, but were removed from the latest (hub) version.
// While converting to the latest version they are stored in the annotations of the latest object,
// so they are not lost, and restored when converting back to the older version.
// +kubebuilder:object:generate=false
type RemovedFields struct {
	AutoUpdate          conversion.Field[bool]
	DefaultOTelColImage conversion.Field[bool]
}

// NewRemovedFields expects non-nil annotations if the fields are going to be set.
func NewRemovedFields(annotations map[string]string) *RemovedFields {
	return &RemovedFields{
		AutoUpdate:          conversion.Field[bool]{Name: AutoUpdateKey, Data: annotations},
		DefaultOTelColImage: conversion.Field[bool]{Name: DefaultOTelColImageKey, Data: annotations},
	}
}

// Cleanup removes the annotations of the RemovedFields,
// it is meant to be used when converting to an older version, where the fields exist.
func (rf *RemovedFields) Cleanup() {
	rf.AutoUpdate.Set(nil)
	rf.DefaultOTelColImage.Set(nil)
}

// AddedFields are fields that exist in the latest (hub) version, but not in the older versions.
// While converting to an older version they are stored in the annotations of the older object,
// so they are not lost, and restored when converting back to the latest version.
// +kubebuilder:object:generate=false
type AddedFields struct {
	OperatorManagedNetworkZone conversion.Field[OperatorManagedNetworkZone]
}

// NewAddedFields expects non-nil annotations if the fields are going to be set.
func NewAddedFields(annotations map[string]string) *AddedFields {
	return &AddedFields{
		OperatorManagedNetworkZone: conversion.Field[OperatorManagedNetworkZone]{Name: OperatorManagedNetworkZoneKey, Data: annotations},
	}
}

// Cleanup removes the annotations of the AddedFields,
// it is meant to be used when converting to the latest version, where the fields exist.
func (af *AddedFields) Cleanup() {
	af.OperatorManagedNetworkZone.Set(nil)
}
