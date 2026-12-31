package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"anchor/internal/domain"
)

func assertSQLiteSettings(t *testing.T, name string, pool *sql.DB, connections int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Hold every connection at once so each one is really checked.
	for i := range connections {
		conn, err := pool.Conn(ctx)
		if err != nil {
			t.Fatalf("%s connection %d: %v", name, i, err)
		}
		defer conn.Close()
		for pragma, want := range map[string]string{"foreign_keys": "1", "busy_timeout": "5000", "synchronous": "1", "journal_mode": "wal"} {
			var got string
			if err := conn.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
				t.Fatalf("%s connection %d: read %s: %v", name, i, pragma, err)
			}
			if got != want {
				t.Errorf("%s connection %d: %s = %s, want %s", name, i, pragma, got, want)
			}
		}
	}
}

func TestSQLiteSettingsApplyToEveryConnection(t *testing.T) {
	t.Parallel()

	for name, suffix := range map[string]string{"plain path": "", "path with parameters": "?_txlock=immediate&_pragma=foreign_keys(off)&_pragma=cache_size(-4000)"} {
		for _, prefix := range []string{"", "file:"} {
			dsn := prefix + filepath.Join(t.TempDir(), "anchor.db") + suffix
			store, err := Open(context.Background(), Config{Dialect: DialectSQLite, DSN: dsn})
			if err != nil {
				t.Fatalf("%s %q: open: %v", name, prefix, err)
			}
			defer store.Close()

			// A cancelled write makes database/sql replace the connection.
			for range 12 {
				ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
				_, _ = store.writeDB.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 200000) INSERT INTO tags (organisation_id, name) SELECT i, 'x' FROM n WHERE i < 0`)
				cancel()
			}
			assertSQLiteSettings(t, name+" write", store.writeDB, 1)
			assertSQLiteSettings(t, name+" read", store.readDB, sqliteReadMaxOpenConns)
		}
	}
}

func TestForeignKeyViolationsAreReportedAndKept(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTagTestStore(t)
	organisationID := testOrganisationID(t, store)
	if err := store.SaveDevice(ctx, domain.Device{ID: "device-1", OrganisationID: organisationID, DeviceModelID: testDeviceModelID(t, store, organisationID, "Sensor"), SoftwareVersions: domain.SoftwareVersions{}}); err != nil {
		t.Fatalf("save device: %v", err)
	}
	if violations, err := store.foreignKeyViolations(ctx); err != nil || len(violations) != 0 {
		t.Fatalf("expected a clean database, got %#v err=%v", violations, err)
	}

	conn, err := store.writeDB.Conn(ctx)
	if err != nil {
		t.Fatalf("write connection: %v", err)
	}
	for _, statement := range []string{
		`PRAGMA foreign_keys = OFF`,
		`INSERT INTO mqtt_credentials (device_id, username, password_hash, enabled) VALUES ('gone-1', 'gone-1', 'hash', 1), ('gone-2', 'gone-2', 'hash', 1)`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	conn.Close()

	violations, err := store.foreignKeyViolations(ctx)
	if err != nil {
		t.Fatalf("check foreign keys: %v", err)
	}
	if len(violations) != 1 || violations[0].Table != "mqtt_credentials" || violations[0].Parent != "devices" || violations[0].Count != 2 {
		t.Fatalf("unexpected violations: %#v", violations)
	}
	store.logForeignKeyViolations(ctx)
	var kept int
	if err := store.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM mqtt_credentials`).Scan(&kept); err != nil || kept != 2 {
		t.Fatalf("orphan rows must be kept, got %d err=%v", kept, err)
	}
}
