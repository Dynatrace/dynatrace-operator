// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/core"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/core/middleware"
	coremock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestGetNetworkZone(t *testing.T) {
	ctx := t.Context()

	params := map[string]string{
		schemaIDsQueryParam: networkZonesSchemaID,
		fieldsQueryParam:    "value",
		filterQueryParam:    "value.id='zone-1'",
	}

	t.Run("success", func(t *testing.T) {
		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().Execute(new(getNetworkZonesResponse)).Run(injectResponse(getNetworkZonesResponse{
			TotalCount: 1,
			Items: []networkZoneItem{
				{Value: NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone, Description: "my zone", AlternativeZones: []string{"zone-2"}}},
			},
		})).Return(nil).Once()
		apiClient.EXPECT().GET(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		zone, err := client.GetNetworkZone(ctx, "zone-1")
		require.NoError(t, err)
		assert.Equal(t, NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone, Description: "my zone", AlternativeZones: []string{"zone-2"}}, zone)
	})

	t.Run("error from API", func(t *testing.T) {
		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().Execute(new(getNetworkZonesResponse)).Return(errors.New("api error")).Once()
		apiClient.EXPECT().GET(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		zone, err := client.GetNetworkZone(ctx, "zone-1")
		require.Error(t, err)
		assert.Equal(t, NetworkZone{}, zone)
	})

	t.Run("network zone does not exist", func(t *testing.T) {
		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().Execute(new(getNetworkZonesResponse)).Return(nil).Once()
		apiClient.EXPECT().GET(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		zone, err := client.GetNetworkZone(ctx, "zone-1")
		require.NoError(t, err)
		assert.Equal(t, NetworkZone{}, zone)
	})

	t.Run("empty networkZoneID", func(t *testing.T) {
		apiClient := coremock.NewClient(t)

		client := NewClient(apiClient)
		zone, err := client.GetNetworkZone(ctx, "")
		require.ErrorIs(t, err, errMissingNetworkZoneID)
		assert.Equal(t, NetworkZone{}, zone)
	})

	t.Run("response is cacheable only when the zone was found", func(t *testing.T) {
		assert.True(t, (&getNetworkZonesResponse{}).IsEmpty())
		assert.False(t, (&getNetworkZonesResponse{Items: []networkZoneItem{{}}}).IsEmpty())
	})
}

func TestGetNetworkZoneCaching(t *testing.T) {
	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if strings.Contains(r.URL.RawQuery, "zone-1") {
			_, _ = w.Write([]byte(`{"totalCount":1,"items":[{"value":{"id":"zone-1","fallbackMode":"NONE"}}]}`))
		} else {
			_, _ = w.Write([]byte(`{"totalCount":0,"items":[]}`))
		}
	}))
	defer server.Close()

	baseURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	apiClient := core.NewClient(core.Config{
		BaseURL:    baseURL,
		HTTPClient: &http.Client{Transport: middleware.NewCacheRoundTripper(http.DefaultTransport, time.Minute)},
	})
	client := NewClient(apiClient)
	ctx := t.Context()

	// found is cached
	zone, err := client.GetNetworkZone(ctx, "zone-1")
	require.NoError(t, err)
	assert.Equal(t, "zone-1", zone.ID)
	assert.Equal(t, int32(1), calls.Load())

	zone, err = client.GetNetworkZone(ctx, "zone-1")
	require.NoError(t, err)
	assert.Equal(t, "zone-1", zone.ID)
	assert.Equal(t, int32(1), calls.Load(), "non-empty response must be served from cache")

	// not found is not cached
	zone, err = client.GetNetworkZone(ctx, "zone-2")
	require.NoError(t, err)
	assert.Empty(t, zone.ID)
	assert.Equal(t, int32(2), calls.Load())

	zone, err = client.GetNetworkZone(ctx, "zone-2")
	require.NoError(t, err)
	assert.Empty(t, zone.ID)
	assert.Equal(t, int32(3), calls.Load(), "empty response must not be served from cache")
}

func TestCreateNetworkZone(t *testing.T) {
	ctx := t.Context()

	params := map[string]string{validateOnlyQueryParam: "false"}

	matchBody := func(expected NetworkZone) any {
		return mock.MatchedBy(func(arg any) bool {
			body, ok := arg.([]postObjectsBody[NetworkZone])

			return ok && len(body) == 1 &&
				body[0].SchemaID == networkZonesSchemaID &&
				body[0].Scope == networkZonesScope &&
				assert.ObjectsAreEqual(expected, body[0].Value)
		})
	}

	newZone := NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone, AlternativeZones: []string{}}

	t.Run("empty network zone ID", func(t *testing.T) {
		apiClient := coremock.NewClient(t)

		client := NewClient(apiClient)
		objectID, err := client.CreateNetworkZone(ctx, NetworkZone{FallbackMode: FallbackModeNone})
		require.ErrorIs(t, err, errMissingNetworkZoneID)
		assert.Empty(t, objectID)
	})

	t.Run("success", func(t *testing.T) {
		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().WithJSONBody(matchBody(newZone)).Return(request).Once()
		request.EXPECT().Execute(new([]postObjectsResponse)).Run(injectResponse([]postObjectsResponse{{ObjectID: "obj-123"}})).Return(nil).Once()
		apiClient.EXPECT().POST(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		objectID, err := client.CreateNetworkZone(ctx, NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone})
		require.NoError(t, err)
		assert.Equal(t, "obj-123", objectID)
	})

	t.Run("sends all given fields", func(t *testing.T) {
		full := NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone, Description: "my zone", AlternativeZones: []string{"zone-2", "zone-3"}}

		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().WithJSONBody(matchBody(full)).Return(request).Once()
		request.EXPECT().Execute(new([]postObjectsResponse)).Run(injectResponse([]postObjectsResponse{{ObjectID: "obj-123"}})).Return(nil).Once()
		apiClient.EXPECT().POST(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		objectID, err := client.CreateNetworkZone(ctx, full)
		require.NoError(t, err)
		assert.Equal(t, "obj-123", objectID)
	})

	t.Run("error from API", func(t *testing.T) {
		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().WithJSONBody(matchBody(newZone)).Return(request).Once()
		request.EXPECT().Execute(new([]postObjectsResponse)).Return(errors.New("api error")).Once()
		apiClient.EXPECT().POST(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		objectID, err := client.CreateNetworkZone(ctx, NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone})
		require.Error(t, err)
		assert.Empty(t, objectID)
	})

	t.Run("network zones are disabled", func(t *testing.T) {
		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().WithJSONBody(matchBody(newZone)).Return(request).Once()
		request.EXPECT().Execute(new([]postObjectsResponse)).Return(&core.HTTPError{
			ServerErrors: []core.ServerError{
				{Code: 400, ConstraintViolations: []core.ConstraintViolation{{Path: networkZonesSchemaID}}},
			},
		}).Once()
		apiClient.EXPECT().POST(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		objectID, err := client.CreateNetworkZone(ctx, NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone})
		require.ErrorIs(t, err, ErrNetworkZonesDisabled)
		assert.Empty(t, objectID)
	})

	t.Run("response not exactly one entry", func(t *testing.T) {
		apiClient := coremock.NewClient(t)
		request := coremock.NewRequest(t)
		request.EXPECT().WithQueryParams(params).Return(request).Once()
		request.EXPECT().WithJSONBody(matchBody(newZone)).Return(request).Once()
		request.EXPECT().Execute(new([]postObjectsResponse)).Return(nil).Once()
		apiClient.EXPECT().POST(ctx, ObjectsPath).Return(request).Once()

		client := NewClient(apiClient)
		objectID, err := client.CreateNetworkZone(ctx, NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone})
		require.ErrorAs(t, err, new(notSingleEntryError))
		assert.Empty(t, objectID)
	})
}

func TestNetworkZoneJSON(t *testing.T) {
	t.Run("empty description is omitted, alternative zones are an empty list", func(t *testing.T) {
		body, err := json.Marshal(NetworkZone{ID: "zone-1", FallbackMode: FallbackModeNone, AlternativeZones: []string{}})
		require.NoError(t, err)
		assert.JSONEq(t, `{"id":"zone-1","fallbackMode":"NONE","alternativeZones":[]}`, string(body))
	})

	t.Run("all fields", func(t *testing.T) {
		body, err := json.Marshal(NetworkZone{ID: "zone-1", FallbackMode: FallbackModeAnyActiveGate, Description: "my zone", AlternativeZones: []string{"zone-2"}})
		require.NoError(t, err)
		assert.JSONEq(t, `{"id":"zone-1","fallbackMode":"ANY_ACTIVE_GATE","description":"my zone","alternativeZones":["zone-2"]}`, string(body))
	})
}
