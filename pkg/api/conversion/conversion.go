// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package conversion

import (
	"encoding/json"
)

// Prefix is the prefix of the annotations that are used to keep the fields that don't exist in a given API version.
const Prefix = "conversion.internal.dynatrace.com/"

type Field[T any] struct {
	Data map[string]string
	Name string
}

func (f Field[T]) Get() *T {
	raw, exists := f.Data[f.Name]
	if !exists {
		return nil
	}

	var value T
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil
	}

	return &value
}

func (f Field[T]) Set(value *T) {
	if value == nil {
		delete(f.Data, f.Name)

		return
	}

	raw, _ := json.Marshal(*value)
	f.Data[f.Name] = string(raw)
}
