package web

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"anchor/internal/domain"
)

type failingTaskPublisher struct{}

func (failingTaskPublisher) PublishDeviceTask(context.Context, domain.DeviceTask, int64) error {
	return errors.New("broker is down")
}

func (failingTaskPublisher) PublishPendingDeviceTasks(context.Context, string, int64) error {
	return errors.New("broker is down")
}

func TestTaskPublishErrorsAreLogged(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	server := &Server{taskPublisher: failingTaskPublisher{}, logger: slog.New(slog.NewTextHandler(&output, nil))}
	server.publishDeviceTask(context.Background(), domain.DeviceTask{ID: 7, DeviceID: "device-1"}, 42)
	for _, want := range []string{"level=WARN", "task_id=7", "device_id=device-1", "organisation_id=42", "broker is down"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("expected %q in the log, got %q", want, output.String())
		}
	}
}
