package coapcontrol

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"anchor/internal/coapapi"
	"anchor/internal/domain"
	"anchor/internal/fota"
)

func TestDispatchedFOTATaskHasASignedURL(t *testing.T) {
	t.Parallel()

	var received coapapi.TaskProjection
	frontend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode dispatch: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer frontend.Close()
	task := domain.DeviceTask{ID: 7, DeviceID: "device-1", Type: domain.TaskTypeFOTA, ParametersJSON: `{"release_id":9}`, ExpiresAt: "2026-06-13T08:00:00Z"}

	manager, err := New(Config{BaseURL: frontend.URL, BearerToken: "token", FOTAURLs: fota.New("https://anchor.example.com", []byte("key"))})
	if err != nil {
		t.Fatalf("create manager: %v", err)
	}
	if err := manager.PublishDeviceTask(context.Background(), task, 42); err != nil {
		t.Fatalf("publish task: %v", err)
	}
	if !strings.HasPrefix(received.ArtifactURL, "https://anchor.example.com/org/42/releases/9/binary?exp=1781337600&sig=") {
		t.Fatalf("unexpected artifact URL %q", received.ArtifactURL)
	}

	// CoAP devices cannot use a relative URL.
	manager.config.FOTAURLs = fota.New("", []byte("key"))
	if err := manager.PublishDeviceTask(context.Background(), task, 42); err == nil {
		t.Fatal("published a relative firmware URL")
	}
}
