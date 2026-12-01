// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

const (
	// kubectl apply stores the object in the last-applied-configuration annotation, which is limited to 256KiB
	annotationSizeLimit = 262144
	// fail early, so the limit is not hit by the next added field
	crdSizeLimit = annotationSizeLimit / 10 * 9

	crdDirectory = "../../config/crd/bases"
)

// A CRD that is too big for the last-applied-configuration annotation can't be installed with client-side `kubectl apply` (also the default of ArgoCD).
// If this test fails, reduce the CRD size, e.g. by stripping descriptions (see CRD_STRIP_DESC in hack/make/manifests/config.mk).
func TestCRDsFitIntoLastAppliedConfiguration(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(crdDirectory, "dynatrace.com_*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			content, err := os.ReadFile(file)
			require.NoError(t, err)

			var crd map[string]any
			require.NoError(t, yaml.Unmarshal(content, &crd))

			compact, err := json.Marshal(crd)
			require.NoError(t, err)

			assert.LessOrEqual(t, len(compact), crdSizeLimit, "CRD is %d bytes, the limit is %d (hard limit: %d)", len(compact), crdSizeLimit, annotationSizeLimit)
		})
	}
}
