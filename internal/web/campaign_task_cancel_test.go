package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"anchor/internal/db"
	"anchor/internal/domain"
)

func TestCampaignTaskCancelReachesEveryTask(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, organisationID, modelID := testAPIStore(t, ctx)
	defer store.Close()
	const devices = 105
	deviceIDs := make([]string, 0, devices)
	for i := range devices {
		id := "device-" + strconv.Itoa(1000+i)
		deviceIDs = append(deviceIDs, id)
		if err := store.SaveDevice(ctx, domain.Device{ID: id, OrganisationID: organisationID, DeviceModelID: modelID, SoftwareVersions: domain.SoftwareVersions{}}); err != nil {
			t.Fatalf("save device: %v", err)
		}
	}
	campaign := func(name string) int64 {
		result, err := store.CreateCampaign(ctx, db.CampaignCreate{OrganisationID: organisationID, Name: name, TaskType: domain.TaskTypeRead, ParametersJSON: `{"paths":["battery"]}`, TTLSeconds: 3600, DeviceIDs: deviceIDs})
		if err != nil {
			t.Fatalf("create campaign: %v", err)
		}
		return result.Campaign.ID
	}
	campaignID, otherCampaignID := campaign("First"), campaign("Second")
	page, err := store.ListCampaignTasks(ctx, db.CampaignTaskQuery{OrganisationID: organisationID, CampaignID: campaignID, Page: 2, PageSize: 100})
	if err != nil || len(page.Rows) == 0 {
		t.Fatalf("list last tasks: %v", err)
	}
	last := page.Rows[len(page.Rows)-1].Task

	server := testServerWithTemplates(t, store)
	user := testMember(t, store, organisationID, "member@example.com")
	cancel := func(campaignID int64) int {
		req := formRequest(http.MethodPost, "/campaigns/tasks/cancel", url.Values{"organisation_id": {strconv.FormatInt(organisationID, 10)}}, user)
		req.SetPathValue("campaignID", strconv.FormatInt(campaignID, 10))
		req.SetPathValue("taskID", strconv.FormatInt(last.ID, 10))
		res := httptest.NewRecorder()
		server.campaignTaskCancelPost(res, req)
		return res.Code
	}
	if code := cancel(otherCampaignID); code != http.StatusNotFound {
		t.Fatalf("task cancelled through another campaign: %d", code)
	}
	if code := cancel(campaignID); code != http.StatusSeeOther {
		t.Fatalf("expected redirect after cancelling task %d of %d, got %d", devices, devices, code)
	}
	task, err := store.DeviceTaskForDevice(ctx, last.ID, last.DeviceID, organisationID)
	if err != nil || task.Status != db.DeviceTaskStatusCanceled {
		t.Fatalf("task was not cancelled: %#v err=%v", task, err)
	}
}
