package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"anchor/internal/db"
	"anchor/internal/domain"
)

// testMember creates a user who belongs to organisationID and nothing else
// besides their personal organisation.
func testMember(t *testing.T, store *db.Store, organisationID int64, email string) domain.User {
	t.Helper()
	ctx := context.Background()
	userID, err := store.CreateUser(ctx, domain.User{Email: email, Name: email, PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := store.AddUserToOrganisation(ctx, domain.OrganisationMembership{UserID: userID, OrganisationID: organisationID, Role: db.OrganisationRoleMember}); err != nil {
		t.Fatalf("add user to organisation: %v", err)
	}
	return domain.User{ID: userID, Email: email}
}

func testProtocolModel(t *testing.T, store *db.Store, organisationID int64, protocol string) int64 {
	t.Helper()
	modelID, err := store.CreateDeviceModel(context.Background(), domain.DeviceModel{OrganisationID: organisationID, Name: protocol + " model", ExpectedHeartbeatSeconds: 60, ExpectedProtocol: protocol})
	if err != nil {
		t.Fatalf("create %s model: %v", protocol, err)
	}
	return modelID
}

func TestDevicesPostNeverChangesAnExistingDevice(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, ownerID, ownerModelID := testAPIStore(t, ctx)
	defer store.Close()
	attackerOrgID, err := store.CreateOrganisation(ctx, domain.Organisation{Name: "Attacker Org"})
	if err != nil {
		t.Fatalf("create organisation: %v", err)
	}
	owned := domain.Device{ID: "shared", OrganisationID: ownerID, DeviceModelID: ownerModelID, SoftwareVersions: domain.SoftwareVersions{"firmware": "1.0.0"}, Tags: []string{"beta"}}
	if err := store.SaveDeviceWithMQTTCredential(ctx, domain.DeviceWithMQTTCredential{
		Device:     owned,
		Credential: domain.DeviceMQTTCredential{DeviceID: owned.ID, Username: "owner-user", PasswordHash: "owner-hash", Enabled: true},
	}); err != nil {
		t.Fatalf("save owned device: %v", err)
	}
	if _, err := store.CreateQueuedDeviceTask(ctx, ownerID, db.CreateDeviceTaskOptions{Task: domain.DeviceTask{DeviceID: owned.ID, Type: domain.TaskTypeRead, ParametersJSON: `{"paths":["battery"]}`}, TTLSeconds: 3600}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	type snapshot struct {
		Detail     domain.DeviceDetail
		Credential domain.DeviceMQTTCredential
		Tasks      []domain.DeviceTask
	}
	load := func() snapshot {
		t.Helper()
		detail, err := store.DeviceDetail(ctx, owned.ID, ownerID)
		if err != nil {
			t.Fatalf("owner lost the device: %v", err)
		}
		credential, err := store.FindMQTTCredentialByUsername(ctx, "owner-user")
		if err != nil {
			t.Fatalf("owner lost the credential: %v", err)
		}
		tasks, err := store.ListPendingDeviceTasks(ctx, owned.ID, ownerID)
		if err != nil {
			t.Fatalf("list tasks: %v", err)
		}
		return snapshot{detail, credential, tasks}
	}
	before := load()

	server := testServerWithTemplates(t, store)
	for _, organisationID := range []int64{attackerOrgID, ownerID} {
		user := testMember(t, store, organisationID, "member-"+strconv.FormatInt(organisationID, 10)+"@example.com")
		for _, protocol := range []string{"mqtt", "coap", "api"} {
			form := url.Values{
				"organisation_id": {strconv.FormatInt(organisationID, 10)},
				"device_id":       {owned.ID},
				"device_model_id": {strconv.FormatInt(testProtocolModel(t, store, organisationID, protocol), 10)},
				"tags":            {"stolen"},
			}
			if protocol == "mqtt" {
				form.Set("mqtt_username", "attacker")
				form.Set("mqtt_password", "attacker-password")
			}
			res := httptest.NewRecorder()
			server.devicesPost(res, formRequest(http.MethodPost, "/devices", form, user))
			if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "This device ID is already in use.") {
				t.Errorf("organisation %d %s: expected the form with an error, got %d", organisationID, protocol, res.Code)
			}
			if after := load(); !reflect.DeepEqual(before, after) {
				t.Fatalf("organisation %d %s: device changed\nbefore %#v\nafter  %#v", organisationID, protocol, before, after)
			}
		}
	}
}
