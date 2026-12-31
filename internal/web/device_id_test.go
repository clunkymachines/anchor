package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"anchor/internal/db"
	"anchor/internal/domain"
)

func mqttCallback(t *testing.T, handler http.HandlerFunc, body map[string]any) int {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode callback: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mqtt/callback", strings.NewReader(string(encoded)))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	handler(res, req)
	return res.Code
}

func saveTestMQTTDevice(t *testing.T, store *db.Store, organisationID int64, deviceID string, username string, passwordHash string, isGateway bool) {
	t.Helper()
	if err := store.SaveDeviceWithMQTTCredential(context.Background(), domain.DeviceWithMQTTCredential{
		Device:     domain.Device{ID: deviceID, OrganisationID: organisationID, DeviceModelID: testDeviceModelID(t, store, organisationID, "MQTT "+deviceID), SoftwareVersions: domain.SoftwareVersions{}, IsGateway: isGateway},
		Credential: domain.DeviceMQTTCredential{DeviceID: deviceID, Username: username, PasswordHash: passwordHash, Enabled: true},
	}); err != nil {
		t.Fatalf("save device %q: %v", deviceID, err)
	}
}

func TestMQTTACLRefusesWildcardsForExistingDevices(t *testing.T) {
	t.Parallel()

	store, organisationID, _ := testAPIStore(t, context.Background())
	defer store.Close()
	publisher := newRecordingTaskPublisher()
	server := &Server{store: store, taskPublisher: publisher}
	organisation := strconv.FormatInt(organisationID, 10)

	for _, deviceID := range []string{"+", "#"} {
		saveTestMQTTDevice(t, store, organisationID, deviceID, "user-"+deviceID, "hash", true)
		for _, access := range []int{1, 2, 3, 4} {
			for _, kind := range []string{"task", "data"} {
				topic := "dev/" + organisation + "/" + deviceID + "/" + kind
				if code := mqttCallback(t, server.mqttACL, map[string]any{"username": "user-" + deviceID, "topic": topic, "acc": access}); code != http.StatusUnauthorized {
					t.Errorf("topic %q acc %d: expected refusal, got %d", topic, access, code)
				}
			}
		}
	}
	select {
	case pending := <-publisher.pending:
		t.Fatalf("refused subscription published pending tasks: %#v", pending)
	default:
	}
}

func TestDeviceIDIsValidatedOnlyForNewDevices(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	modelID := testProtocolModel(t, store, organisationID, "api")
	credential, err := store.CreateOrganisationAPICredential(ctx, organisationID, "Provisioning")
	if err != nil {
		t.Fatalf("create api credential: %v", err)
	}
	server := testServerWithTemplates(t, store)
	handler := server.requireAPIAuth(http.HandlerFunc(server.apiDeviceBulkUpsert))
	upsert := func(deviceID string) apiBulkUpsertDeviceResult {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"devices": []map[string]any{{"id": deviceID, "device_model_id": modelID}}})
		res := doAPIRequest(t, handler, credential.Token, string(body))
		var decoded apiBulkUpsertResponse
		if err := json.NewDecoder(res.Body).Decode(&decoded); err != nil || len(decoded.Results) != 1 {
			t.Fatalf("decode upsert of %q: %v %#v", deviceID, err, decoded)
		}
		return decoded.Results[0]
	}

	if result := upsert("+"); result.Error == nil || result.Error.Code != "invalid_device_id" {
		t.Fatalf("expected invalid_device_id, got %#v", result)
	}
	if err := store.SaveDevice(ctx, domain.Device{ID: "old id/+", OrganisationID: organisationID, DeviceModelID: modelID, SoftwareVersions: domain.SoftwareVersions{}}); err != nil {
		t.Fatalf("save old device: %v", err)
	}
	if result := upsert("old id/+"); result.Error != nil || !result.Updated {
		t.Fatalf("an existing device must stay editable, got %#v", result)
	}

	user := testMember(t, store, organisationID, "member@example.com")
	res := httptest.NewRecorder()
	server.devicesPost(res, formRequest(http.MethodPost, "/devices", url.Values{
		"organisation_id": {strconv.FormatInt(organisationID, 10)},
		"device_id":       {"a/b"},
		"device_model_id": {strconv.FormatInt(modelID, 10)},
	}, user))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Device ID cannot contain") {
		t.Fatalf("expected the form with a validation error, got %d", res.Code)
	}
	if _, err := store.DeviceOrganisationID(ctx, "a/b"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("invalid device was created: %v", err)
	}
}

func TestDeviceDetailURLEscapesDeviceID(t *testing.T) {
	t.Parallel()

	if got, want := deviceDetailURL("a/b?c#d", 7), "/devices/a%2Fb%3Fc%23d?organisation_id=7"; got != want {
		t.Fatalf("deviceDetailURL = %q, want %q", got, want)
	}
}
