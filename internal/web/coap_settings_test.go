package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"anchor/internal/domain"
)

// The race detector is what makes this test useful.
func TestCoAPSettingsCanChangeWhileRequestsAreServed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	if err := store.SaveCoAPIntegration(ctx, domain.CoAPIntegrationConfig{Enabled: true, FrontendURL: "http://127.0.0.1:1", BearerToken: "token"}); err != nil {
		t.Fatalf("save CoAP integration: %v", err)
	}
	server := testServerWithTemplates(t, store)
	admin := testMember(t, store, organisationID, "admin@example.com")
	admin.IsAdmin = true
	save := func() {
		res := httptest.NewRecorder()
		server.coAPIntegrationPost(res, formRequest(http.MethodPost, "/integrations/coap", url.Values{"enabled": {"1"}, "frontend_url": {"http://127.0.0.1:1"}, "bearer_token": {"token"}}, admin))
		if res.Code != http.StatusSeeOther {
			t.Errorf("save settings: got %d", res.Code)
		}
	}
	save()
	resolve := server.requireCoAPInternalAuth(http.HandlerFunc(server.coAPResolveCredentials))

	var wait sync.WaitGroup
	for range 4 {
		wait.Add(2)
		go func() {
			defer wait.Done()
			save()
		}()
		go func() {
			defer wait.Done()
			for range 20 {
				req := httptest.NewRequest(http.MethodPost, "/internal/coap/v1/credentials/resolve", strings.NewReader(`{"psk_identity":"unknown"}`))
				req.Header.Set("Authorization", "Bearer token")
				res := httptest.NewRecorder()
				resolve.ServeHTTP(res, req)
				if !strings.Contains(res.Body.String(), "Credential rejected") {
					t.Errorf("internal API refused a valid token: %d %s", res.Code, res.Body.String())
				}
			}
		}()
	}
	wait.Wait()
}
