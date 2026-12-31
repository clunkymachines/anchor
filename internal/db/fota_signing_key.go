package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
)

const fotaSigningKeySize = 32

// FOTASigningKey returns the key that signs firmware URLs. The first call
// creates it; it then stays the same, because devices hold signed URLs.
func (s *Store) FOTASigningKey(ctx context.Context) ([]byte, error) {
	key, err := s.loadFOTASigningKey(ctx)
	if !errors.Is(err, sql.ErrNoRows) {
		return key, err
	}
	candidate := make([]byte, fotaSigningKeySize)
	if _, err := rand.Read(candidate); err != nil {
		return nil, err
	}
	query := `INSERT INTO fota_signing_key (id, signing_key) VALUES (1, ?) ON CONFLICT (id) DO NOTHING`
	if s.isPostgres() {
		query = numberedPlaceholders(query)
	}
	if _, err := s.writeDB.ExecContext(ctx, query, candidate); err != nil {
		return nil, err
	}
	// Another instance may have created the key first.
	return s.loadFOTASigningKey(ctx)
}

func (s *Store) loadFOTASigningKey(ctx context.Context) ([]byte, error) {
	var key []byte
	if err := s.writeDB.QueryRowContext(ctx, `SELECT signing_key FROM fota_signing_key WHERE id = 1`).Scan(&key); err != nil {
		return nil, err
	}
	if len(key) != fotaSigningKeySize {
		return nil, fmt.Errorf("stored firmware signing key has %d bytes, want %d", len(key), fotaSigningKeySize)
	}
	return key, nil
}
