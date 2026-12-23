// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/core"
)

var _ core.Cacheable = &getNetworkZonesResponse{}

const (
	networkZonesSchemaID      = "builtin:networkzones.zones"
	networkZonesSchemaVersion = "1.0.1"
	networkZonesScope         = "environment"
)

// Allowed values of NetworkZone.FallbackMode, see the FallbackMode enum of the `builtin:networkzones.zones` schema.
const (
	FallbackModeAnyActiveGate   = "ANY_ACTIVE_GATE"
	FallbackModeOnlyDefaultZone = "ONLY_DEFAULT_ZONE"
	FallbackModeNone            = "NONE"
)

var ErrNetworkZonesDisabled = errors.New("not allowed because network zones are disabled")

var errMissingNetworkZoneID = errors.New("no network zone ID given")

// NetworkZone is the relevant info of a `builtin:networkzones.zones` settings object.
type NetworkZone struct {
	ID               string   `json:"id"`
	FallbackMode     string   `json:"fallbackMode"`
	Description      string   `json:"description,omitempty"`
	AlternativeZones []string `json:"alternativeZones"`
}

// NetworkZoneFallbackMode maps the given API NZ fallback mode to the string that the Dynatrace API can understand.
func NetworkZoneFallbackMode(mode dynakube.NZFallbackMode) string {
	switch mode {
	case dynakube.NZFallbackModeAny:
		return FallbackModeAnyActiveGate
	case dynakube.NZFallbackModeDefault:
		return FallbackModeOnlyDefaultZone
	case dynakube.NZFallbackModeNone:
		return FallbackModeNone
	default:
		return ""
	}
}

type getNetworkZonesResponse struct {
	Items      []networkZoneItem `json:"items"`
	TotalCount int               `json:"totalCount"`
}

type networkZoneItem struct {
	Value NetworkZone `json:"value"`
}

// IsEmpty reports whether the zone was not found. Such responses are not cached, so a zone created
// right after a "not found" lookup is seen on the next reconcile instead of after the cache TTL.
func (r *getNetworkZonesResponse) IsEmpty() bool {
	return len(r.Items) == 0
}

// GetNetworkZone returns the network zone with the given ID, or an empty object if it does not exist.
func (c *ClientImpl) GetNetworkZone(ctx context.Context, networkZoneID string) (NetworkZone, error) {
	if networkZoneID == "" {
		return NetworkZone{}, errMissingNetworkZoneID
	}

	var response getNetworkZonesResponse

	err := c.apiClient.GET(ctx, ObjectsPath).
		WithQueryParams(map[string]string{
			schemaIDsQueryParam: networkZonesSchemaID,
			fieldsQueryParam:    "value",
			filterQueryParam:    fmt.Sprintf("value.id='%s'", networkZoneID),
		}).
		Execute(&response)
	if err != nil {
		return NetworkZone{}, fmt.Errorf("get network zone object: %w", err)
	}

	if len(response.Items) == 0 {
		return NetworkZone{}, nil
	}

	return response.Items[0].Value, nil
}

// CreateNetworkZone returns the object ID of the created network zone.
// All fields are sent as given, so the caller must provide the full desired object.
// The Settings API upserts: an existing zone with the same ID is replaced.
func (c *ClientImpl) CreateNetworkZone(ctx context.Context, zone NetworkZone) (string, error) {
	if zone.ID == "" {
		return "", errMissingNetworkZoneID
	}

	if zone.AlternativeZones == nil {
		zone.AlternativeZones = []string{}
	}

	body := newPostObjectsBody(
		networkZonesSchemaID,
		networkZonesSchemaVersion,
		networkZonesScope,
		zone,
	)

	var response []postObjectsResponse

	err := c.apiClient.POST(ctx, ObjectsPath).
		WithQueryParams(map[string]string{
			validateOnlyQueryParam: "false",
		}).
		WithJSONBody(body).
		Execute(&response)
	if err != nil {
		if isNetworkZoneDisabledError(err) {
			return "", ErrNetworkZonesDisabled
		}

		return "", fmt.Errorf("create network zone object: %w", err)
	}

	return getObjectID(response)
}

func isNetworkZoneDisabledError(err error) bool {
	httpErr := new(core.HTTPError)

	// The caller shouldn't really have to know about these details so handle them here.
	return errors.As(err, &httpErr) &&
		len(httpErr.ServerErrors) == 1 &&
		httpErr.ServerErrors[0].Code == http.StatusBadRequest &&
		len(httpErr.ServerErrors[0].ConstraintViolations) == 1 &&
		httpErr.ServerErrors[0].ConstraintViolations[0].Path == networkZonesSchemaID
}
