package db

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
)

// sqliteConnectionPragmas are connection-local. They are part of the DSN so that
// the driver applies them to every connection, including the ones database/sql
// opens to replace a connection dropped by a cancelled request.
var sqliteConnectionPragmas = []struct{ name, value string }{
	// Wait briefly for a locked database instead of failing immediately under load.
	{"busy_timeout", "5000"},
	// SQLite leaves foreign key checks off by default.
	{"foreign_keys", "1"},
	// NORMAL is the usual durability/performance tradeoff when WAL is enabled.
	{"synchronous", "NORMAL"},
}

// sqliteDSN adds Anchor's connection pragmas to dsn. Other parameters are kept;
// values already given for the same pragmas are replaced.
func sqliteDSN(dsn string) (string, error) {
	path, rawQuery, _ := strings.Cut(dsn, "?")
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", fmt.Errorf("parse sqlite dsn parameters: %w", err)
	}
	var pragmas []string
	for _, pragma := range params["_pragma"] {
		if !isSQLiteConnectionPragma(pragma) {
			pragmas = append(pragmas, pragma)
		}
	}
	for _, pragma := range sqliteConnectionPragmas {
		pragmas = append(pragmas, pragma.name+"("+pragma.value+")")
	}
	params["_pragma"] = pragmas
	return path + "?" + params.Encode(), nil
}

func isSQLiteConnectionPragma(statement string) bool {
	name := strings.ToLower(strings.TrimSpace(statement))
	if end := strings.IndexAny(name, "(= \t"); end >= 0 {
		name = name[:end]
	}
	for _, pragma := range sqliteConnectionPragmas {
		if name == pragma.name {
			return true
		}
	}
	return false
}

// enableSQLiteWAL gives better web-server concurrency because readers do not
// block the writer. The mode is stored in the database file.
func enableSQLiteWAL(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL;"); err != nil {
		return fmt.Errorf("configure sqlite: %w", err)
	}
	return nil
}

// foreignKeyViolation counts the rows of Table that reference a missing Parent.
type foreignKeyViolation struct {
	Table, Parent string
	Count         int
	RowIDs        []int64 // At most foreignKeyViolationSamples examples.
}

const foreignKeyViolationSamples = 10

func (s *Store) foreignKeyViolations(ctx context.Context) ([]foreignKeyViolation, error) {
	rows, err := s.readDB.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var violations []foreignKeyViolation
	positions := map[[2]string]int{}
	for rows.Next() {
		var (
			table, parent string
			rowID         nullableInt64 // NULL for WITHOUT ROWID tables.
			foreignKeyID  int
		)
		if err := rows.Scan(&table, &rowID, &parent, &foreignKeyID); err != nil {
			return nil, err
		}
		key := [2]string{table, parent}
		position, ok := positions[key]
		if !ok {
			position = len(violations)
			positions[key] = position
			violations = append(violations, foreignKeyViolation{Table: table, Parent: parent})
		}
		violation := &violations[position]
		violation.Count++
		if rowID.Valid && len(violation.RowIDs) < foreignKeyViolationSamples {
			violation.RowIDs = append(violation.RowIDs, rowID.Int64)
		}
	}
	return violations, rows.Err()
}

// logForeignKeyViolations reports orphan rows left by connections that ran
// without foreign key checks. They are never deleted automatically.
func (s *Store) logForeignKeyViolations(ctx context.Context) {
	violations, err := s.foreignKeyViolations(ctx)
	if err != nil {
		slog.Error("check database foreign keys", "err", err)
		return
	}
	for _, violation := range violations {
		slog.Warn("database has orphan rows; they were kept", "table", violation.Table, "missing_parent", violation.Parent, "rows", violation.Count, "sample_rowids", violation.RowIDs)
	}
}
