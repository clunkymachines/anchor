package web

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"anchor/internal/domain"

	"golang.org/x/crypto/bcrypt"
)

func TestDeviceCannotImpersonateInternalMQTTClient(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	hash, err := bcrypt.GenerateFromPassword([]byte("device-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	// Written straight to the store, as an existing database could hold it.
	saveTestMQTTDevice(t, store, organisationID, "device-1", "anchor-ingest", string(hash), true)
	ownTopic := "dev/" + strconv.FormatInt(organisationID, 10) + "/device-1/task"

	configured := func(enabled bool) *recordingMQTTIntegrationRuntime {
		return &recordingMQTTIntegrationRuntime{applied: []domain.MQTTIntegrationConfig{{Enabled: enabled, Username: "anchor-ingest", Password: "internal-password"}}}
	}
	for name, test := range map[string]struct {
		runtime      *recordingMQTTIntegrationRuntime
		internalAuth int
	}{
		"active":         {configured(true), http.StatusNoContent},
		"inactive":       {configured(false), http.StatusUnauthorized},
		"not configured": {&recordingMQTTIntegrationRuntime{}, http.StatusUnauthorized},
	} {
		server := &Server{store: store, mqttIntegrationRuntime: test.runtime}
		if code := mqttCallback(t, server.mqttAuth, map[string]any{"username": "anchor-ingest", "password": "device-password"}); code != http.StatusUnauthorized {
			t.Errorf("%s: device password accepted for the internal name, got %d", name, code)
		}
		if code := mqttCallback(t, server.mqttAuth, map[string]any{"username": "anchor-ingest", "password": "internal-password"}); code != test.internalAuth {
			t.Errorf("%s: internal password: got %d, want %d", name, code, test.internalAuth)
		}
		if code := mqttCallback(t, server.mqttACL, map[string]any{"username": "anchor-ingest", "topic": ownTopic, "acc": 4}); code != http.StatusUnauthorized {
			t.Errorf("%s: device topic allowed for the internal name, got %d", name, code)
		}
	}
}

func TestReservedMQTTUsernameIsRefusedForDevices(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, modelID := testAPIStore(t, ctx)
	defer store.Close()
	server := testServerWithTemplates(t, store)
	server.mqttIntegrationRuntime = &recordingMQTTIntegrationRuntime{applied: []domain.MQTTIntegrationConfig{{Username: "ingest-custom", Password: "internal-password"}}}

	res := httptest.NewRecorder()
	server.devicesPost(res, formRequest(http.MethodPost, "/devices", url.Values{
		"organisation_id": {strconv.FormatInt(organisationID, 10)},
		"device_id":       {"form-device"},
		"device_model_id": {strconv.FormatInt(modelID, 10)},
		"mqtt_username":   {"ingest-custom"},
		"mqtt_password":   {"device-password"},
	}, testMember(t, store, organisationID, "member@example.com")))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "This MQTT username is reserved.") {
		t.Errorf("form: expected a reserved username error, got %d", res.Code)
	}

	credential, err := store.CreateOrganisationAPICredential(ctx, organisationID, "Provisioning")
	if err != nil {
		t.Fatalf("create api credential: %v", err)
	}
	handler := server.requireAPIAuth(http.HandlerFunc(server.apiDeviceBulkUpsert))
	apiRes := doAPIRequest(t, handler, credential.Token, `{"devices":[{"id":"api-device","device_model_id":`+strconv.FormatInt(modelID, 10)+`,"mqtt_username":"ingest-custom","mqtt_password":"device-password"}]}`)
	var decoded apiBulkUpsertResponse
	if err := json.NewDecoder(apiRes.Body).Decode(&decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(decoded.Results) != 1 || decoded.Results[0].Error == nil || decoded.Results[0].Error.Code != "mqtt_username_reserved" {
		t.Errorf("api: expected mqtt_username_reserved, got %#v", decoded.Results)
	}
}

func TestIntegrationUsernameMustNotBelongToADevice(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	saveTestMQTTDevice(t, store, organisationID, "device-1", "taken", "hash", false)
	runtime := &recordingMQTTIntegrationRuntime{}
	server := testServerWithTemplates(t, store)
	server.mqttIntegrationRuntime = runtime
	admin := testMember(t, store, organisationID, "admin@example.com")
	admin.IsAdmin = true

	res := httptest.NewRecorder()
	server.mqttIntegrationPost(res, formRequest(http.MethodPost, "/integrations/mqtt", url.Values{
		"enabled":    {"1"},
		"broker_url": {"mqtt://broker.example.com:1883"},
		"client_id":  {"anchor-ingest"},
		"username":   {"taken"},
		"password":   {"secret"},
		"qos":        {"0"},
	}, admin))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "already used by a device") {
		t.Fatalf("expected the form with an error, got %d", res.Code)
	}
	if len(runtime.applied) != 0 {
		t.Fatalf("refused configuration was applied: %#v", runtime.applied)
	}
}

func TestReservedMQTTUsernameWarningNamesTheDevice(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	server := &Server{store: store}
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))

	server.warnReservedMQTTUsername(ctx, logger)
	if output.Len() != 0 {
		t.Fatalf("unexpected warning without a conflicting device: %s", output.String())
	}
	saveTestMQTTDevice(t, store, organisationID, "device-1", "anchor-ingest", "hash", false)
	server.warnReservedMQTTUsername(ctx, logger)
	if !strings.Contains(output.String(), "level=WARN") || !strings.Contains(output.String(), "device_id=device-1") {
		t.Fatalf("expected a warning naming the device, got %q", output.String())
	}
}
