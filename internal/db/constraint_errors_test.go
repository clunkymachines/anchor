package db

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"anchor/internal/domain"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestUniqueConstraintErrorsAreToldApartFromOtherConstraints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTagTestStore(t)
	organisationID := testOrganisationID(t, store)
	exec := func(query string, args ...any) error {
		_, err := store.writeDB.ExecContext(ctx, query, args...)
		return err
	}
	if err := exec(`INSERT INTO tags (organisation_id, name) VALUES (?, 'beta')`, organisationID); err != nil {
		t.Fatalf("insert tag: %v", err)
	}
	for name, test := range map[string]struct {
		err  error
		want bool
	}{
		"sqlite unique":      {exec(`INSERT INTO organisations (name) SELECT name FROM organisations`), true},
		"sqlite primary key": {exec(`INSERT INTO tags (organisation_id, name) VALUES (?, 'beta')`, organisationID), true},
		"sqlite foreign key": {exec(`INSERT INTO tags (organisation_id, name) VALUES (999, 'beta')`), false},
		"sqlite not null":    {exec(`INSERT INTO organisations (name) VALUES (NULL)`), false},
		"sqlite check":       {exec(`INSERT INTO campaigns (organisation_id, name, task_type, parameters_json, task_ttl_seconds, status) VALUES (?, 'x', 'nope', '{}', 1, 'running')`, organisationID), false},
		"postgres unique":    {fmt.Errorf("save: %w", &pgconn.PgError{Code: "23505"}), true},
		"postgres foreign":   {&pgconn.PgError{Code: "23503"}, false},
		"other":              {errors.New("constraint failed"), false},
	} {
		if test.err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if got := isUniqueConstraintError(test.err); got != test.want {
			t.Errorf("%s: isUniqueConstraintError(%v) = %v, want %v", name, test.err, got, test.want)
		}
	}

	_, err := store.CreateDeviceModel(ctx, domain.DeviceModel{OrganisationID: 999, Name: "Orphan", ExpectedHeartbeatSeconds: 60, ExpectedProtocol: "mqtt"})
	if err == nil || errors.Is(err, ErrConflict) {
		t.Fatalf("a missing organisation must not be reported as a duplicate, got %v", err)
	}
}
