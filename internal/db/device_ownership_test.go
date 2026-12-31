package db

import (
	"context"
	"errors"
	"testing"

	"anchor/internal/domain"
)

func TestDeviceSavesNeverMoveADeviceAcrossOrganisations(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTagTestStore(t)
	defer store.Close()

	ownerID := testOrganisationID(t, store)
	otherID, err := store.CreateOrganisation(ctx, domain.Organisation{Name: "Other"})
	if err != nil {
		t.Fatalf("create other organisation: %v", err)
	}
	owned := domain.Device{ID: "shared", OrganisationID: ownerID, DeviceModelID: testDeviceModelID(t, store, ownerID, "Sensor"), SoftwareVersions: domain.SoftwareVersions{"firmware": "1.0.0"}, Tags: []string{"beta"}}
	if err := store.SaveDeviceWithMQTTCredential(ctx, domain.DeviceWithMQTTCredential{
		Device:     owned,
		Credential: domain.DeviceMQTTCredential{DeviceID: owned.ID, Username: "owner-user", PasswordHash: "owner-hash", Enabled: true},
	}); err != nil {
		t.Fatalf("save owned device: %v", err)
	}

	foreign := domain.Device{ID: owned.ID, OrganisationID: otherID, DeviceModelID: testDeviceModelID(t, store, otherID, "Sensor"), SoftwareVersions: domain.SoftwareVersions{}, Tags: []string{"stolen"}}
	saves := map[string]func() error{
		"api": func() error { return store.SaveDevice(ctx, foreign) },
		"mqtt": func() error {
			return store.SaveDeviceWithMQTTCredential(ctx, domain.DeviceWithMQTTCredential{
				Device:     foreign,
				Credential: domain.DeviceMQTTCredential{DeviceID: foreign.ID, Username: "attacker", PasswordHash: "attacker-hash", Enabled: true},
			})
		},
		"coap": func() error {
			_, err := store.SaveDeviceWithCoAPCredential(ctx, domain.DeviceWithCoAPCredential{Device: foreign, Credential: domain.CoAPCredential{DeviceID: foreign.ID, Enabled: true}})
			return err
		},
	}
	for name, save := range saves {
		if err := save(); !errors.Is(err, ErrConflict) {
			t.Errorf("%s save of a foreign device: expected ErrConflict, got %v", name, err)
		}
	}

	detail, err := store.DeviceDetail(ctx, owned.ID, ownerID)
	if err != nil {
		t.Fatalf("owner lost the device: %v", err)
	}
	if detail.Device.SoftwareVersions["firmware"] != "1.0.0" || len(detail.Device.Tags) != 1 || detail.Device.Tags[0] != "beta" || detail.CoAPCredential != nil {
		t.Fatalf("foreign save changed the device: %#v", detail)
	}
	credential, err := store.FindMQTTCredentialByUsername(ctx, "owner-user")
	if err != nil || credential.PasswordHash != "owner-hash" {
		t.Fatalf("foreign save changed the credential: %#v err=%v", credential, err)
	}
}

func TestCreateDeviceRefusesExistingIDInSameOrganisation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTagTestStore(t)
	defer store.Close()

	organisationID := testOrganisationID(t, store)
	device := domain.Device{ID: "device-1", OrganisationID: organisationID, DeviceModelID: testDeviceModelID(t, store, organisationID, "Sensor"), SoftwareVersions: domain.SoftwareVersions{"firmware": "1.0.0"}}
	if err := store.CreateDevice(ctx, device); err != nil {
		t.Fatalf("create device: %v", err)
	}
	device.SoftwareVersions = domain.SoftwareVersions{}
	if err := store.CreateDevice(ctx, device); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for an existing device, got %v", err)
	}
	detail, err := store.DeviceDetail(ctx, device.ID, organisationID)
	if err != nil {
		t.Fatalf("load device: %v", err)
	}
	if detail.Device.SoftwareVersions["firmware"] != "1.0.0" {
		t.Fatalf("second create reset the device: %#v", detail.Device)
	}

	// Provisioning keeps its upsert behaviour inside one organisation.
	device.SoftwareVersions = domain.SoftwareVersions{"firmware": "2.0.0"}
	if err := store.SaveDevice(ctx, device); err != nil {
		t.Fatalf("upsert device: %v", err)
	}
}
