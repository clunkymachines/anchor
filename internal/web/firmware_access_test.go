package web

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"anchor/internal/coapapi"
	"anchor/internal/db"
	"anchor/internal/domain"
	"anchor/internal/fota"
)

type firmwareFixture struct {
	store          *db.Store
	organisationID int64
	modelID        int64
	releaseID      int64
	urls           *fota.URLs
	config         ServerConfig
}

func newFirmwareFixture(t *testing.T) firmwareFixture {
	t.Helper()
	ctx := context.Background()
	store, organisationID, modelID := testAPIStore(t, ctx)
	t.Cleanup(func() { store.Close() })
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.0.0", "firmware.bin"), []byte("firmware-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := store.FOTASigningKey(ctx)
	if err != nil {
		t.Fatalf("load signing key: %v", err)
	}
	urls := fota.New("https://anchor.example.com", key)
	return firmwareFixture{
		store:          store,
		organisationID: organisationID,
		modelID:        modelID,
		releaseID:      testRelease(t, store, organisationID, modelID, "1.0.0"),
		urls:           urls,
		config:         ServerConfig{ReleaseStorageDir: dir, FOTAURLs: urls},
	}
}

func (f firmwareFixture) unsignedURL() string {
	return "/org/" + strconv.FormatInt(f.organisationID, 10) + "/releases/" + strconv.FormatInt(f.releaseID, 10) + "/binary"
}

func (f firmwareFixture) signedURL(t *testing.T, expiresIn time.Duration) string {
	t.Helper()
	raw, err := f.urls.ForTask(f.organisationID, domain.DeviceTask{ParametersJSON: `{"release_id":` + strconv.FormatInt(f.releaseID, 10) + `}`, ExpiresAt: time.Now().Add(expiresIn).UTC().Format(time.RFC3339)})
	if err != nil {
		t.Fatalf("sign URL: %v", err)
	}
	return strings.TrimPrefix(raw, "https://anchor.example.com")
}

func getFirmware(handler http.Handler, target string, user *domain.User, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if user != nil {
		req = req.WithContext(context.WithValue(req.Context(), userContextKey, *user))
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func TestFirmwareIsNotPublic(t *testing.T) {
	t.Parallel()

	fixture := newFirmwareFixture(t)
	handler := NewServer(fixture.store, fixture.config)
	member := testMember(t, fixture.store, fixture.organisationID, "member@example.com")
	otherOrganisationID, err := fixture.store.CreateOrganisation(context.Background(), domain.Organisation{Name: "Other"})
	if err != nil {
		t.Fatalf("create organisation: %v", err)
	}
	stranger := testMember(t, fixture.store, otherOrganisationID, "stranger@example.com")
	valid := fixture.signedURL(t, time.Hour)

	for name, test := range map[string]struct {
		target string
		user   *domain.User
		want   int
	}{
		"anonymous":                      {fixture.unsignedURL(), nil, http.StatusForbidden},
		"signed":                         {valid, nil, http.StatusOK},
		"expired":                        {fixture.signedURL(t, -time.Minute), nil, http.StatusForbidden},
		"signature of another release":   {strings.Replace(valid, "/releases/", "/releases/9", 1), nil, http.StatusForbidden},
		"unknown release, anonymous":     {"/org/1/releases/999/binary", nil, http.StatusForbidden},
		"member":                         {fixture.unsignedURL(), &member, http.StatusOK},
		"member with an expired link":    {fixture.signedURL(t, -time.Minute), &member, http.StatusOK},
		"member of another organisation": {fixture.unsignedURL(), &stranger, http.StatusForbidden},
	} {
		res := getFirmware(handler, test.target, test.user)
		if res.Code != test.want {
			t.Errorf("%s: got %d, want %d", name, res.Code, test.want)
		}
		if test.want == http.StatusOK && (res.Body.String() != "firmware-bytes" || res.Header().Get("Cache-Control") != "private") {
			t.Errorf("%s: unexpected download %q %v", name, res.Body.String(), res.Header())
		}
	}

	partial := getFirmware(handler, valid, nil, "Range", "bytes=9-")
	if partial.Code != http.StatusPartialContent || partial.Body.String() != "bytes" {
		t.Fatalf("Range request failed: %d %q", partial.Code, partial.Body.String())
	}
}

func TestUnsignedFirmwareCanBeAllowedDuringAnUpgrade(t *testing.T) {
	t.Parallel()

	fixture := newFirmwareFixture(t)
	var output bytes.Buffer
	server := &Server{store: fixture.store, releaseStorageDir: fixture.config.ReleaseStorageDir, fotaURLs: fixture.urls, allowUnsignedFirmware: true, logger: slog.New(slog.NewTextHandler(&output, nil))}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /org/{organisationID}/releases/{releaseID}/binary", server.releaseBinary)

	if res := getFirmware(mux, fixture.signedURL(t, time.Hour), nil); res.Code != http.StatusOK || output.Len() != 0 {
		t.Fatalf("signed download: %d, log %q", res.Code, output.String())
	}
	if res := getFirmware(mux, fixture.unsignedURL(), nil); res.Code != http.StatusOK {
		t.Fatalf("unsigned download refused: %d", res.Code)
	}
	if !strings.Contains(output.String(), "unsigned URL") || !strings.Contains(output.String(), "release_id="+strconv.FormatInt(fixture.releaseID, 10)) {
		t.Fatalf("the unsigned download was not logged: %q", output.String())
	}
	if res := getFirmware(mux, fixture.signedURL(t, -time.Minute), nil); res.Code != http.StatusForbidden {
		t.Fatalf("expired URL accepted: %d", res.Code)
	}
}

// The URL a device receives must be the one the server accepts.
func TestFirmwareURLsSentToDevicesWork(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixture := newFirmwareFixture(t)
	fixture.config.CoAPInternalToken, fixture.config.CoAPIntegrationEnabled = "internal", true
	handler := NewServer(fixture.store, fixture.config)
	credential, err := fixture.store.CreateOrganisationAPICredential(ctx, fixture.organisationID, "test")
	if err != nil {
		t.Fatalf("create API credential: %v", err)
	}
	download := func(protocol, rawURL string) {
		t.Helper()
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Host != "anchor.example.com" {
			t.Fatalf("%s: unexpected firmware URL %q", protocol, rawURL)
		}
		if res := getFirmware(handler, parsed.RequestURI(), nil); res.Code != http.StatusOK || res.Body.String() != "firmware-bytes" {
			t.Fatalf("%s: the device cannot download %q: %d", protocol, rawURL, res.Code)
		}
	}
	launch := func(protocol string) string {
		t.Helper()
		modelID := testProtocolModel(t, fixture.store, fixture.organisationID, protocol)
		deviceID := protocol + "-device"
		if err := fixture.store.SaveDevice(ctx, domain.Device{ID: deviceID, OrganisationID: fixture.organisationID, DeviceModelID: modelID, SoftwareVersions: domain.SoftwareVersions{}}); err != nil {
			t.Fatalf("save device: %v", err)
		}
		if _, err := fixture.store.CreateQueuedDeviceTask(ctx, fixture.organisationID, db.CreateDeviceTaskOptions{
			Task:        domain.DeviceTask{DeviceID: deviceID, Type: domain.TaskTypeFOTA, ParametersJSON: `{"release_id":` + strconv.FormatInt(fixture.releaseID, 10) + `}`},
			TTLSeconds:  3600,
			CreatedTime: time.Now().UTC(),
		}); err != nil {
			t.Fatalf("create task: %v", err)
		}
		return deviceID
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/devices/"+launch("api")+"/check-in", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+credential.Token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	var checkIn struct {
		Task struct {
			Parameters struct{ URL string } `json:"parameters"`
		} `json:"task"`
	}
	if strings.Contains(res.Body.String(), `\u0026`) {
		t.Fatalf("the URL is escaped: %s", res.Body.String())
	}
	if err := json.Unmarshal(res.Body.Bytes(), &checkIn); err != nil {
		t.Fatalf("decode check-in %q: %v", res.Body.String(), err)
	}
	download("api", checkIn.Task.Parameters.URL)

	req = httptest.NewRequest(http.MethodGet, coapapi.VersionPrefix+"/devices/"+launch("coap")+"/tasks/pending", nil)
	req.Header.Set("Authorization", "Bearer internal")
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	var pending coapapi.TaskProjection
	if err := json.Unmarshal(res.Body.Bytes(), &pending); err != nil {
		t.Fatalf("decode pending task %d %q: %v", res.Code, res.Body.String(), err)
	}
	download("coap", pending.ArtifactURL)
}
