// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package deploymentproperties

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/stretchr/testify/assert"
)

func TestBuildContent(t *testing.T) {
	t.Run("nil map produces empty string", func(t *testing.T) {
		content := BuildContent(&dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				ResourceAttributes: nil,
			},
		})
		assert.Empty(t, content)
	})

	t.Run("empty map produces empty string", func(t *testing.T) {
		content := BuildContent(&dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				ResourceAttributes: map[string]string{},
			},
		})
		assert.Empty(t, content)
	})

	t.Run("single entry", func(t *testing.T) {
		content := BuildContent(&dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				ResourceAttributes: map[string]string{"foo": "bar"},
			},
		})
		assert.Equal(t, "[resource_attributes]\nfoo = bar\n", content)
	})

	t.Run("multiple entries are sorted by key", func(t *testing.T) {
		attrs := map[string]string{
			"zzz": "last",
			"aaa": "first",
			"mmm": "middle",
		}
		content := BuildContent(&dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				ResourceAttributes: attrs,
			},
		})
		assert.Equal(t, "[resource_attributes]\naaa = first\nmmm = middle\nzzz = last\n", content)
	})

	t.Run("keys keep their case", func(t *testing.T) {
		content := BuildContent(&dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				ResourceAttributes: map[string]string{"My.Key": "Value"},
			},
		})
		assert.Equal(t, "[resource_attributes]\nMy.Key = Value\n", content)
	})

	t.Run("no-proxy value", func(t *testing.T) {
		content := BuildContent(&dynakube.DynaKube{
			Annotations: map[string]string{
				exp.NoProxyKey: "1.2.3.4",
			},
			Spec: dynakube.DynaKubeSpec{
				Proxy: &types.ValueSource{
					Value: "1.1.1.1",
				},
			},
		})
		assert.Equal(t, "[http.client.internal]\nproxy-non-proxy-hosts = 1.2.3.4\n", content)
	})

	t.Run("resource attributes and no-proxy", func(t *testing.T) {
		content := BuildContent(&dynakube.DynaKube{
			Annotations: map[string]string{
				exp.NoProxyKey: "1.2.3.4",
			},
			Spec: dynakube.DynaKubeSpec{
				ResourceAttributes: map[string]string{
					"foo": "bar",
				},
				Proxy: &types.ValueSource{
					Value: "1.1.1.1",
				},
			},
		})
		assert.Equal(t, "[resource_attributes]\nfoo = bar\n[http.client.internal]\nproxy-non-proxy-hosts = 1.2.3.4\n", content)
	})
}
