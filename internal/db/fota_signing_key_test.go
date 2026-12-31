package db

import (
	"bytes"
	"context"
	"path/filepath"
	"sync"
	"testing"
)

func TestFOTASigningKeyIsCreatedOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	config := Config{Dialect: DialectSQLite, DSN: filepath.Join(t.TempDir(), "anchor.db")}
	store, err := Open(ctx, config)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	// Go back to a database written by the previous version.
	for _, statement := range []string{`DROP TABLE fota_signing_key`, `DELETE FROM schema_migrations WHERE id = 5`} {
		if _, err := store.writeDB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	store.Close()

	var keys [6][]byte
	for round := range 2 {
		store, err = Open(ctx, config)
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		var wait sync.WaitGroup
		for i := range 3 {
			wait.Add(1)
			go func() {
				defer wait.Done()
				key, err := store.FOTASigningKey(ctx)
				if err != nil {
					t.Errorf("load key: %v", err)
				}
				keys[round*3+i] = key
			}()
		}
		wait.Wait()
		store.Close()
	}
	for _, key := range keys {
		if len(key) != fotaSigningKeySize || !bytes.Equal(key, keys[0]) {
			t.Fatalf("the key changed: %x", keys)
		}
	}
	if bytes.Equal(keys[0], make([]byte, fotaSigningKeySize)) {
		t.Fatal("the key is empty")
	}
}
