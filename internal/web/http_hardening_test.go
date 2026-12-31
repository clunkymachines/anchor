package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestCrossOriginRequestsCannotChangeAnything(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, _, _ := testAPIStore(t, ctx)
	defer store.Close()
	handler := NewServer(store, ServerConfig{})
	send := func(method, path string, headers map[string]string) int {
		req := httptest.NewRequest(method, "http://anchor.example"+path, strings.NewReader(url.Values{"email": {"a@b.c"}, "username": {"x"}, "password": {"x"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code
	}

	for name, headers := range map[string]map[string]string{
		"cross-site":  {"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
		"same-site":   {"Sec-Fetch-Site": "same-site", "Origin": "https://other.anchor.example"},
		"old browser": {"Origin": "https://evil.example"},
	} {
		for _, path := range []string{"/login", "/logout", "/devices/delete"} {
			if code := send(http.MethodPost, path, headers); code != http.StatusForbidden {
				t.Errorf("%s POST %s: got %d, want 403", name, path, code)
			}
		}
		if code := send(http.MethodGet, "/login", headers); code != http.StatusOK {
			t.Errorf("%s: following a link to the login page returned %d", name, code)
		}
	}

	// The browser on our own pages, and clients that are not browsers.
	for name, headers := range map[string]map[string]string{
		"same origin":                {"Sec-Fetch-Site": "same-origin", "Origin": "http://anchor.example"},
		"same origin, plain http":    {"Origin": "http://anchor.example"},
		"tls proxy with other host":  {"Sec-Fetch-Site": "same-origin", "Origin": "https://public.example"},
		"device, broker or frontend": {},
	} {
		if code := send(http.MethodPost, "/login", headers); code != http.StatusOK {
			t.Errorf("%s: login returned %d", name, code)
		}
	}
}

func TestSecurityHeadersAreOnEveryResponse(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, _, _ := testAPIStore(t, ctx)
	defer store.Close()
	handler := NewServer(store, ServerConfig{})
	for _, path := range []string{"/login", "/static/app.css", "/static/app.js", "/logo.png", "/missing", "/devices"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		for name, want := range map[string]string{
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "same-origin",
			"Content-Security-Policy": "frame-ancestors 'none'",
		} {
			if got := res.Header().Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", path, name, got, want)
			}
		}
	}
	// nosniff makes browsers refuse assets without the right type.
	for path, want := range map[string]string{"/static/app.css": "text/css", "/static/app.js": "javascript", "/logo.png": "image/png"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if got := res.Header().Get("Content-Type"); !strings.Contains(got, want) {
			t.Errorf("%s is served as %q", path, got)
		}
	}
}

func TestMQTTCallbackBodyIsLimited(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	saveTestMQTTDevice(t, store, organisationID, "device-1", "user-1", string(hash), false)
	handler := NewServer(store, ServerConfig{})
	send := func(padding int) int {
		body := `{"username":"user-1","password":"secret","padding":"` + strings.Repeat("a", padding) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/mqtt/auth", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code
	}
	if code := send(100); code/100 != 2 {
		t.Fatalf("normal callback refused: %d", code)
	}
	if code := send(mqttCallbackMaxBytes); code/100 == 2 {
		t.Fatalf("oversized callback accepted: %d", code)
	}
}

// Server-sent events need a ResponseWriter that can flush.
func TestDeviceEventsStillStream(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	server, login := loginTestServer(t)
	cookie := login("user@example.com", "right-password", "203.0.113.1:1").Result().Cookies()[0]
	user, err := server.store.FindUserByEmail(ctx, "user@example.com")
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	organisations, err := server.store.ListOrganisationsForUser(ctx, user)
	if err != nil || len(organisations) == 0 {
		t.Fatalf("list organisations: %v", err)
	}
	saveTestMQTTDevice(t, server.store, organisations[0].ID, "device-1", "user-1", "hash", false)

	listener := httptest.NewServer(NewServer(server.store, ServerConfig{}))
	defer listener.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listener.URL+"/devices/device-1/events", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected stream response %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if _, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil {
		t.Fatalf("nothing was flushed: %v", err)
	}
}
