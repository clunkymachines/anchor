package db

import (
	"context"
	"path/filepath"
	"testing"

	"anchor/internal/domain"
)

func TestDeviceFleetMetricsCountsAvailableUpdates(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(ctx, Config{Dialect: DialectSQLite, DSN: filepath.Join(t.TempDir(), "anchor.db")})
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer store.Close()
	organisationID := testOrganisationID(t, store)

	createModel := func(name string) int64 {
		id, err := store.CreateDeviceModel(ctx, domain.DeviceModel{OrganisationID: organisationID, Name: name, ExpectedHeartbeatSeconds: 60, ExpectedProtocol: "api"})
		if err != nil {
			t.Fatalf("create model %s: %v", name, err)
		}
		return id
	}
	createRelease := func(modelID int64, version string) int64 {
		id, err := store.CreateSoftwareRelease(ctx, domain.SoftwareRelease{OrganisationID: organisationID, DeviceModelID: modelID, Version: version, ArtifactPath: "firmware-" + version, ArtifactFilename: "firmware.bin", ArtifactContentType: "application/octet-stream", ArtifactSizeBytes: 1})
		if err != nil {
			t.Fatalf("create release %s: %v", version, err)
		}
		return id
	}
	createDevice := func(id string, modelID int64, versions domain.SoftwareVersions) {
		if err := store.CreateDevice(ctx, domain.Device{ID: id, OrganisationID: organisationID, DeviceModelID: modelID, SoftwareVersions: versions}); err != nil {
			t.Fatalf("create device %s: %v", id, err)
		}
	}
	updates := func() int {
		metrics, err := store.DeviceFleetMetrics(ctx, organisationID, 1)
		if err != nil {
			t.Fatalf("fleet metrics: %v", err)
		}
		return metrics.UpdatesAvailable
	}

	gateway, sensor := createModel("Gateway"), createModel("Sensor")
	createDevice("outdated-1", gateway, domain.SoftwareVersions{"firmware": "1.0.0"})
	createDevice("outdated-2", gateway, domain.SoftwareVersions{"firmware": "1.1.0"})
	createDevice("current", gateway, domain.SoftwareVersions{"firmware": "2.0.0"})
	createDevice("never-reported", gateway, domain.SoftwareVersions{})
	createDevice("empty-version", gateway, domain.SoftwareVersions{"firmware": ""})
	createDevice("no-expected-release", sensor, domain.SoftwareVersions{"firmware": "0.1.0"})
	if got := updates(); got != 0 {
		t.Fatalf("updates without an expected release=%d, want 0", got)
	}

	expected := createRelease(gateway, "2.0.0")
	if err := store.UpdateDeviceModelExpectedRelease(ctx, organisationID, gateway, &expected); err != nil {
		t.Fatalf("set expected release: %v", err)
	}
	if got := updates(); got != 2 {
		t.Fatalf("updates=%d, want the 2 outdated devices", got)
	}

	// Older versions of Anchor accepted the release of another model.
	if err := store.UpdateDeviceModelExpectedRelease(ctx, organisationID, sensor, &expected); err != nil {
		t.Fatalf("set a release of another model: %v", err)
	}
	if got := updates(); got != 2 {
		t.Fatalf("updates=%d, devices cannot run the release of another model", got)
	}
}
