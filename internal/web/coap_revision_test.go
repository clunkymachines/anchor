package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"anchor/internal/coapapi"
	"anchor/internal/domain"
)

func TestCoAPCallsCheckTheCredentialRevision(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	modelID := testProtocolModel(t, store, organisationID, "coap")
	if _, err := store.SaveDeviceWithCoAPCredential(ctx, domain.DeviceWithCoAPCredential{
		Device:     domain.Device{ID: "device-1", OrganisationID: organisationID, DeviceModelID: modelID, SoftwareVersions: domain.SoftwareVersions{}},
		Credential: domain.CoAPCredential{DeviceID: "device-1", PSKIdentity: "device-1", PSK: []byte("0123456789abcdef"), Enabled: true},
	}); err != nil {
		t.Fatalf("save device: %v", err)
	}
	handler := NewServer(store, ServerConfig{CoAPInternalToken: "token", CoAPIntegrationEnabled: true})
	call := func(method, path, revision, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, coapapi.VersionPrefix+"/devices/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer token")
		if revision != "" {
			req.Header.Set(coapapi.CredentialRevisionHeader, revision)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	activity := func(revision string) int { return call(http.MethodPost, "device-1/activity", revision, `{}`).Code }

	// "" is a frontend that is not up to date.
	for revision, want := range map[string]int{"1": http.StatusNoContent, "": http.StatusNoContent, "2": http.StatusForbidden, "0": http.StatusForbidden, "x": http.StatusBadRequest} {
		if got := activity(revision); got != want {
			t.Errorf("revision %q: got %d, want %d", revision, got, want)
		}
	}
	if err := store.EnableCoAPCredential(ctx, "device-1", organisationID, false); err != nil {
		t.Fatalf("disable credential: %v", err)
	}
	for _, revision := range []string{"1", "2"} {
		if got := activity(revision); got != http.StatusForbidden {
			t.Errorf("disabled credential, revision %s: got %d", revision, got)
		}
	}
	// Every call made for a device is covered.
	for path, method := range map[string]string{"device-1/activity": http.MethodPost, "device-1/telemetry": http.MethodPost, "device-1/tasks/1/operations": http.MethodPost, "device-1/tasks/1/status": http.MethodPut, "device-1/tasks/pending": http.MethodGet, "missing/activity": http.MethodPost} {
		res := call(method, path, "1", `{}`)
		if res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), coapapi.CredentialRevokedCode) {
			t.Errorf("%s: got %d %s", path, res.Code, res.Body.String())
		}
	}
}
