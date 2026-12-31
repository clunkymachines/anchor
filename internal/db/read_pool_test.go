package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"anchor/internal/domain"
)

// runConcurrentReaders fails instead of hanging when readers wait for each
// other's connections.
func runConcurrentReaders(t *testing.T, name string, read func(context.Context) error) {
	t.Helper()
	const readers = 32
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := make(chan struct{})
	errs := make(chan error, readers)
	var wait sync.WaitGroup
	for range readers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			for range 5 {
				if err := read(ctx); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	close(start)
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("%s: %v", name, err)
	}
}

func TestListsDoNotDeadlockTheReadPool(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTagTestStore(t)
	organisationID := testOrganisationID(t, store)
	modelID := testDeviceModelID(t, store, organisationID, "Sensor")
	const devices = 40
	for i := range devices {
		if err := store.SaveDevice(ctx, domain.Device{ID: fmt.Sprintf("device-%02d", i), OrganisationID: organisationID, DeviceModelID: modelID, SoftwareVersions: domain.SoftwareVersions{}, Tags: []string{"all", fmt.Sprintf("tag-%02d", i)}}); err != nil {
			t.Fatalf("save device: %v", err)
		}
	}
	const campaigns = 20
	for i := range campaigns {
		target, _ := json.Marshal([]string{fmt.Sprintf("device-%02d", i)})
		if _, err := store.writeDB.ExecContext(ctx, `INSERT INTO campaigns (organisation_id, name, task_type, parameters_json, task_ttl_seconds, status, created_at, target_type, target_device_ids, target_tag) VALUES (?, ?, 'read', '{}', 3600, 'running', '2026-01-01T00:00:00Z', 'explicit', ?, 'beta')`, organisationID, fmt.Sprintf("campaign-%02d", i), string(target)); err != nil {
			t.Fatalf("insert campaign: %v", err)
		}
	}

	runConcurrentReaders(t, "device list", func(ctx context.Context) error {
		page, err := store.ListDevicePage(ctx, DeviceListQuery{OrganisationID: organisationID, Page: 1, PageSize: 50})
		if err != nil {
			return err
		}
		if len(page.Rows) != devices {
			return fmt.Errorf("got %d devices", len(page.Rows))
		}
		for i, row := range page.Rows {
			if want := fmt.Sprintf("tag-%02d", i); len(row.Device.Tags) != 2 || row.Device.Tags[0] != "all" || row.Device.Tags[1] != want {
				return fmt.Errorf("device %s has tags %v", row.Device.ID, row.Device.Tags)
			}
		}
		return nil
	})
	runConcurrentReaders(t, "campaign list", func(ctx context.Context) error {
		list, err := store.ListCampaigns(ctx, organisationID)
		if err != nil {
			return err
		}
		if len(list) != campaigns {
			return fmt.Errorf("got %d campaigns", len(list))
		}
		// Newest first, so the last campaign targets the first device.
		if last := list[len(list)-1]; last.TargetType != "explicit" || len(last.TargetDeviceIDs) != 1 || last.TargetDeviceIDs[0] != "device-00" || last.TargetTag != "beta" {
			return errors.New("campaign target was not loaded")
		}
		return nil
	})
}
