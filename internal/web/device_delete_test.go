package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"anchor/internal/db"
	"anchor/internal/domain"
)

func TestDeviceDeletePreservesTaskHistory(t *testing.T) {
	for _, kind := range []string{"standalone", "campaign", "canceled campaign"} {
		t.Run(kind, func(t *testing.T) {
			server, user, orgID, _ := campaignWorkflowFixture(t)
			ctx := context.Background()
			if kind == "standalone" {
				_, err := server.store.CreateDeviceTask(ctx, domain.DeviceTask{DeviceID: "beta-a", Type: "read", ParametersJSON: `{"path":"/version"}`}, orgID)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				result, err := server.store.CreateCampaign(ctx, db.CampaignCreate{OrganisationID: orgID, Name: "Read versions", TaskType: "read", ParametersJSON: `{"path":"/version"}`, TTLSeconds: 3600, DeviceIDs: []string{"beta-a"}})
				if err != nil {
					t.Fatal(err)
				}
				if kind == "canceled campaign" {
					if _, err := server.store.CancelCampaign(ctx, orgID, result.Campaign.ID, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
			}
			before, err := server.store.ListActiveAndRecentDeviceTasks(ctx, "beta-a", orgID, 10)
			if err != nil || len(before) != 1 {
				t.Fatalf("tasks before delete: %v, %v", before, err)
			}
			if err := server.store.DeleteDevice(ctx, "beta-a", orgID); !errors.Is(err, db.ErrDeviceHasTasks) {
				t.Fatalf("expected history conflict, got %v", err)
			}
			// A different organisation must neither delete the device nor learn its history.
			if err := server.store.DeleteDevice(ctx, "beta-a", orgID+1000); err != nil {
				t.Fatalf("foreign organisation: %v", err)
			}
			res := httptest.NewRecorder()
			server.deviceDeletePost(res, formRequest(http.MethodPost, "/devices/delete", url.Values{"organisation_id": {strconv.FormatInt(orgID, 10)}, "device_id": {"beta-a"}}, user))
			if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "task history") {
				t.Fatalf("got %d: %s", res.Code, res.Body.String())
			}
			after, err := server.store.ListActiveAndRecentDeviceTasks(ctx, "beta-a", orgID, 10)
			if err != nil || len(after) != 1 || !reflect.DeepEqual(after, before) {
				t.Fatalf("history changed: %v, %v", after, err)
			}
			exists, err := server.store.DeviceExistsInOrganisation(ctx, "beta-a", orgID)
			if err != nil || !exists {
				t.Fatalf("device lost: %v", err)
			}
			res = httptest.NewRecorder()
			server.deviceDeletePost(res, formRequest(http.MethodPost, "/devices/delete", url.Values{"organisation_id": {strconv.FormatInt(orgID, 10)}, "device_id": {"prod-a"}}, user))
			if res.Code != http.StatusSeeOther {
				t.Fatalf("delete without history: %d: %s", res.Code, res.Body.String())
			}
		})
	}
}
