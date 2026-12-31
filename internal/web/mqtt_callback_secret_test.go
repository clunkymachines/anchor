package web

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestMQTTCallbacksCanRequireASecret(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, _ := testAPIStore(t, ctx)
	defer store.Close()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	saveTestMQTTDevice(t, store, organisationID, "device-1", "user-1", string(hash), false)
	const secret = "0123456789abcdef0123456789abcdef"
	accepted := func(handler http.Handler, path string) bool {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"username":"user-1","password":"secret"}`))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code/100 == 2
	}

	protected := NewServer(store, ServerConfig{MQTTCallbackSecret: secret})
	for path, want := range map[string]bool{
		"/mqtt/" + secret + "/auth":                  true,
		"/mqtt/auth":                                 false,
		"/mqtt/wrong/auth":                           false,
		"/mqtt/" + secret + "0/auth":                 false,
		"/mqtt/" + secret[1:] + "/auth":              false,
		"/mqtt//auth":                                false,
		"/mqtt/" + strings.ToUpper(secret) + "/auth": false,
	} {
		if got := accepted(protected, path); got != want {
			t.Errorf("with a secret, %s: accepted = %v, want %v", path, got, want)
		}
	}
	for _, path := range []string{"/mqtt/acl", "/mqtt/superuser", "/mqtt/wrong/acl"} {
		res := httptest.NewRecorder()
		protected.ServeHTTP(res, httptest.NewRequest(http.MethodPost, path, strings.NewReader("username=user-1&topic=x&acc=1")))
		if res.Code != http.StatusNotFound && res.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s still reaches the callback: %d", path, res.Code)
		}
	}

	open := NewServer(store, ServerConfig{})
	if !accepted(open, "/mqtt/auth") {
		t.Error("without a secret, the current callback path must keep working")
	}
	if accepted(open, "/mqtt/anything/auth") {
		t.Error("without a secret, no other path must be accepted")
	}
}

func TestMQTTCallbackSecretRules(t *testing.T) {
	t.Parallel()

	for value, valid := range map[string]bool{
		"":                                 true,
		"0123456789abcdef0123456789abcdef": true,
		"abcdefghijklmnop_-ABCDEF":         true,
		"too-short":                        false,
		"0123456789abcdef0123456789abcde/": false,
		"0123456789abcdef0123456789abcd%2": false,
		"0123456789abcdef 123456789abcdef": false,
	} {
		if err := ValidateMQTTCallbackSecret(value); (err == nil) != valid {
			t.Errorf("%q: valid = %v, err = %v", value, valid, err)
		}
	}
}

func TestMissingMQTTCallbackSecretIsLogged(t *testing.T) {
	t.Parallel()

	for secret, want := range map[string]bool{"": true, "0123456789abcdef0123456789abcdef": false} {
		var output bytes.Buffer
		server := &Server{mqttCallbackSecret: secret, logger: slog.New(slog.NewTextHandler(&output, nil))}
		server.registerMQTTCallbacks(http.NewServeMux())
		if got := strings.Contains(output.String(), "ANCHOR_MQTT_CALLBACK_SECRET"); got != want {
			t.Errorf("secret %q: warned = %v, want %v", secret, got, want)
		}
		if secret != "" && strings.Contains(output.String(), secret) {
			t.Error("the secret was logged")
		}
	}
}
