package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"anchor/internal/domain"
)

func TestSessionTokensAreNotStored(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTagTestStore(t)
	userID, err := store.CreateUser(ctx, domain.User{Email: "session@example.com", Name: "Session", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	now := time.Now()
	for _, token := range []string{"token-current", "token-other"} {
		if err := store.CreateSession(ctx, domain.Session{ID: token, UserID: userID, ExpiresAt: formatTime(now.Add(time.Hour))}); err != nil {
			t.Fatalf("create session: %v", err)
		}
	}
	signedIn := func(token string) bool {
		user, err := store.UserBySession(ctx, token, now)
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatalf("load session: %v", err)
		}
		return err == nil && user.ID == userID
	}
	if !signedIn("token-current") || !signedIn("token-other") {
		t.Fatal("a session token no longer works")
	}

	rows, err := store.readDB.QueryContext(ctx, `SELECT id FROM sessions`)
	if err != nil {
		t.Fatalf("read sessions: %v", err)
	}
	var stored []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan session: %v", err)
		}
		stored = append(stored, id)
	}
	rows.Close()
	for _, id := range stored {
		if len(id) != 64 || signedIn(id) {
			t.Fatalf("the database holds a usable session token: %q", id)
		}
	}

	if err := store.UpdateUserPassword(ctx, userID, "new-hash", "token-current"); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if !signedIn("token-current") || signedIn("token-other") {
		t.Fatal("changing the password must keep the current session and revoke the others")
	}
	if err := store.DeleteSession(ctx, "token-current"); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if signedIn("token-current") {
		t.Fatal("signing out kept the session")
	}
}

func TestMigrationRemovesSessionsStoredInClear(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	config := Config{Dialect: DialectSQLite, DSN: filepath.Join(t.TempDir(), "anchor.db")}
	store, err := Open(ctx, config)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	userID, err := store.CreateUser(ctx, domain.User{Email: "old@example.com", Name: "Old", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	// Go back to a database written by the previous version.
	for _, statement := range []string{
		`DELETE FROM schema_migrations WHERE id = 4`,
		`INSERT INTO sessions (id, user_id, expires_at) SELECT 'clear-token', id, '2099-01-01T00:00:00Z' FROM app_users`,
	} {
		if _, err := store.writeDB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	store.Close()

	store, err = Open(ctx, config)
	if err != nil {
		t.Fatalf("upgrade store: %v", err)
	}
	defer store.Close()
	var sessions int
	if err := store.readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("expected no session after the upgrade, got %d err=%v", sessions, err)
	}
	if user, err := store.FindUserByEmail(ctx, "old@example.com"); err != nil || user.ID != userID {
		t.Fatalf("accounts must survive the upgrade: %#v err=%v", user, err)
	}
}
