package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"anchor/internal/db"
	"anchor/internal/domain"
)

func testRelease(t *testing.T, store *db.Store, organisationID int64, modelID int64, version string) int64 {
	t.Helper()
	releaseID, err := store.CreateSoftwareRelease(context.Background(), domain.SoftwareRelease{OrganisationID: organisationID, DeviceModelID: modelID, Version: version, ArtifactPath: version + "/firmware.bin", ArtifactFilename: "firmware.bin", ArtifactContentType: "application/octet-stream", ArtifactSizeBytes: 4})
	if err != nil {
		t.Fatalf("create release: %v", err)
	}
	return releaseID
}

func TestDeviceFOTAOnlyAcceptsReleasesOfItsModel(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, modelID := testAPIStore(t, ctx)
	defer store.Close()
	matchingID := testRelease(t, store, organisationID, modelID, "1.0.0-match")
	otherID := testRelease(t, store, organisationID, testDeviceModelID(t, store, organisationID, "Other"), "2.0.0-other")
	if err := store.SaveDevice(ctx, domain.Device{ID: "device-1", OrganisationID: organisationID, DeviceModelID: modelID, SoftwareVersions: domain.SoftwareVersions{}}); err != nil {
		t.Fatalf("save device: %v", err)
	}
	server := testServerWithTemplates(t, store)
	user := testMember(t, store, organisationID, "member@example.com")
	post := func(releaseID int64) *httptest.ResponseRecorder {
		req := formRequest(http.MethodPost, "/devices/device-1/tasks", url.Values{
			"organisation_id": {strconv.FormatInt(organisationID, 10)},
			"task_type":       {domain.TaskTypeFOTA},
			"release_id":      {strconv.FormatInt(releaseID, 10)},
			"ttl_days":        {"7"},
		}, user)
		req.SetPathValue("deviceID", "device-1")
		res := httptest.NewRecorder()
		server.deviceTaskPost(res, req)
		return res
	}

	res := post(otherID)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "made for another device model") {
		t.Fatalf("expected the form with an error, got %d", res.Code)
	}
	if strings.Contains(res.Body.String(), "2.0.0-other") || !strings.Contains(res.Body.String(), "1.0.0-match") {
		t.Fatal("the form must only offer releases of the device's model")
	}
	if tasks, err := store.ListActiveAndRecentDeviceTasks(ctx, "device-1", organisationID, 3); err != nil || len(tasks) != 0 {
		t.Fatalf("a refused release created a task: %#v err=%v", tasks, err)
	}
	if res := post(matchingID); res.Code != http.StatusSeeOther {
		t.Fatalf("matching release refused: %d", res.Code)
	}
}
