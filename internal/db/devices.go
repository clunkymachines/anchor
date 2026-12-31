package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"anchor/internal/domain"
)

func (s *Store) ListDevices(ctx context.Context) ([]domain.Device, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT d.id, d.organisation_id, d.device_model_id, m.name, m.expected_heartbeat_seconds,
			d.last_seen_ms, d.software_versions, d.is_gateway
		FROM devices d
		JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
		ORDER BY m.name, d.id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var devices []domain.Device
	for rows.Next() {
		var (
			device   domain.Device
			versions softwareVersionsValue
		)
		if err := rows.Scan(
			&device.ID,
			&device.OrganisationID,
			&device.DeviceModelID,
			&device.ModelName,
			&device.ExpectedHeartbeatSeconds,
			&device.LastSeenMS,
			&versions,
			&device.IsGateway,
		); err != nil {
			return nil, err
		}
		device.SoftwareVersions = domain.SoftwareVersions(versions)
		device.LastEventReceivedMS = device.LastSeenMS
		devices = append(devices, device)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return devices, nil
}

func (s *Store) ListDevicesWithMQTT(ctx context.Context, organisationID int64) ([]domain.DeviceWithMQTT, error) {
	query := `
		SELECT d.id, d.organisation_id, d.device_model_id, m.name, m.expected_heartbeat_seconds,
			d.last_seen_ms, d.software_versions, d.is_gateway, mc.username, mc.enabled
		FROM devices d
		JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
		LEFT JOIN mqtt_credentials mc ON mc.device_id = d.id
		WHERE d.organisation_id = ?
		ORDER BY m.name, d.id
	`
	args := []any{organisationID}
	if s.dialect == DialectPostgres || s.dialect == DialectPostgreSQL {
		query = `
			SELECT d.id, d.organisation_id, d.device_model_id, m.name, m.expected_heartbeat_seconds,
				d.last_seen_ms, d.software_versions, d.is_gateway, mc.username, mc.enabled
			FROM devices d
			JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
			LEFT JOIN mqtt_credentials mc ON mc.device_id = d.id
			WHERE d.organisation_id = $1
			ORDER BY m.name, d.id
		`
	}

	rows, err := s.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var devices []domain.DeviceWithMQTT
	for rows.Next() {
		var (
			device   domain.Device
			versions softwareVersionsValue
			username nullableString
			enabled  nullableBool
		)
		if err := rows.Scan(
			&device.ID,
			&device.OrganisationID,
			&device.DeviceModelID,
			&device.ModelName,
			&device.ExpectedHeartbeatSeconds,
			&device.LastSeenMS,
			&versions,
			&device.IsGateway,
			&username,
			&enabled,
		); err != nil {
			return nil, err
		}
		device.SoftwareVersions = domain.SoftwareVersions(versions)
		device.LastEventReceivedMS = device.LastSeenMS

		deviceWithMQTT := domain.DeviceWithMQTT{Device: device}
		if username.Valid {
			deviceWithMQTT.MQTTCredential = &domain.DeviceMQTTCredential{
				DeviceID: device.ID,
				Username: username.String,
				Enabled:  enabled.Bool,
			}
		}
		devices = append(devices, deviceWithMQTT)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return devices, nil
}

func (s *Store) DeviceDetail(ctx context.Context, deviceID string, organisationID int64) (domain.DeviceDetail, error) {
	var (
		device   domain.Device
		versions softwareVersionsValue
		username nullableString
		enabled  nullableBool
	)

	query := `
		SELECT d.id, d.organisation_id, d.device_model_id, m.name, m.expected_heartbeat_seconds, m.expected_protocol,
			d.last_seen_ms, d.software_versions, d.is_gateway, d.support_note, mc.username, mc.enabled
		FROM devices d
		JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
		LEFT JOIN mqtt_credentials mc ON mc.device_id = d.id
		WHERE d.id = ? AND d.organisation_id = ?
	`
	args := []any{deviceID, organisationID}
	if s.dialect == DialectPostgres || s.dialect == DialectPostgreSQL {
		query = `
			SELECT d.id, d.organisation_id, d.device_model_id, m.name, m.expected_heartbeat_seconds, m.expected_protocol,
				d.last_seen_ms, d.software_versions, d.is_gateway, d.support_note, mc.username, mc.enabled
			FROM devices d
			JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
			LEFT JOIN mqtt_credentials mc ON mc.device_id = d.id
			WHERE d.id = $1 AND d.organisation_id = $2
		`
	}

	err := s.readDB.QueryRowContext(ctx, query, args...).Scan(
		&device.ID,
		&device.OrganisationID,
		&device.DeviceModelID,
		&device.ModelName,
		&device.ExpectedHeartbeatSeconds,
		&device.ExpectedProtocol,
		&device.LastSeenMS,
		&versions,
		&device.IsGateway,
		&device.SupportNote,
		&username,
		&enabled,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DeviceDetail{}, ErrNotFound
	}
	if err != nil {
		return domain.DeviceDetail{}, err
	}
	device.SoftwareVersions = domain.SoftwareVersions(versions)
	device.LastEventReceivedMS = device.LastSeenMS

	detail := domain.DeviceDetail{Device: device}
	detail.Device.Tags, err = s.DeviceTags(ctx, deviceID, organisationID)
	if err != nil {
		return domain.DeviceDetail{}, err
	}
	if username.Valid {
		detail.MQTTCredential = &domain.DeviceMQTTCredential{
			DeviceID: device.ID,
			Username: username.String,
			Enabled:  enabled.Bool,
		}
	}
	coAPCredential, err := s.LoadCoAPCredentialSummary(ctx, deviceID, organisationID)
	if err == nil {
		detail.CoAPCredential = &coAPCredential
	} else if !errors.Is(err, ErrNotFound) {
		return domain.DeviceDetail{}, err
	}

	return detail, nil
}

// deviceWriter writes the devices row inside a save transaction. It returns
// ErrConflict when the ID is taken by a device the caller must not touch.
type deviceWriter func(ctx context.Context, tx txRunner, device domain.Device) error

// SaveDeviceWithMQTTCredential creates a device or updates it within its own
// organisation. It returns ErrConflict when another organisation owns the ID.
func (s *Store) SaveDeviceWithMQTTCredential(ctx context.Context, cfg domain.DeviceWithMQTTCredential) error {
	return s.saveDeviceWithMQTTCredential(ctx, cfg, s.upsertDevice)
}

// CreateDeviceWithMQTTCredential returns ErrConflict when the ID already exists
// in any organisation.
func (s *Store) CreateDeviceWithMQTTCredential(ctx context.Context, cfg domain.DeviceWithMQTTCredential) error {
	return s.saveDeviceWithMQTTCredential(ctx, cfg, s.insertDevice)
}

func (s *Store) saveDeviceWithMQTTCredential(ctx context.Context, cfg domain.DeviceWithMQTTCredential, writeDevice deviceWriter) error {
	var normalizedTags []string
	var err error
	if cfg.Device.Tags != nil {
		normalizedTags, err = NormalizeTags(cfg.Device.Tags)
		if err != nil {
			return err
		}
	}
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := writeDevice(ctx, tx, cfg.Device); err != nil {
		return err
	}
	if err := s.upsertMQTTCredential(ctx, tx, cfg.Credential); err != nil {
		return err
	}
	if err := deleteDeviceCredentialTx(ctx, tx, s.dialect, "coap_credentials", cfg.Device.ID); err != nil {
		return err
	}
	if err := s.refreshDeviceSearchTextTx(ctx, tx, cfg.Device.OrganisationID, cfg.Device.ID); err != nil {
		return err
	}
	if cfg.Device.Tags != nil {
		if err := s.replaceDeviceTagsTx(ctx, tx, cfg.Device.ID, cfg.Device.OrganisationID, normalizedTags); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// SaveDevice writes a credential-free device and removes transport credentials.
// It returns ErrConflict when another organisation owns the ID.
func (s *Store) SaveDevice(ctx context.Context, device domain.Device) error {
	return s.saveDevice(ctx, device, s.upsertDevice)
}

// CreateDevice writes a credential-free device and returns ErrConflict when the
// ID already exists in any organisation.
func (s *Store) CreateDevice(ctx context.Context, device domain.Device) error {
	return s.saveDevice(ctx, device, s.insertDevice)
}

func (s *Store) saveDevice(ctx context.Context, device domain.Device, writeDevice deviceWriter) error {
	var normalizedTags []string
	var err error
	if device.Tags != nil {
		normalizedTags, err = NormalizeTags(device.Tags)
		if err != nil {
			return err
		}
	}
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeDevice(ctx, tx, device); err != nil {
		return err
	}
	if err := deleteDeviceCredentialTx(ctx, tx, s.dialect, "mqtt_credentials", device.ID); err != nil {
		return err
	}
	if err := deleteDeviceCredentialTx(ctx, tx, s.dialect, "coap_credentials", device.ID); err != nil {
		return err
	}
	if err := s.refreshDeviceSearchTextTx(ctx, tx, device.OrganisationID, device.ID); err != nil {
		return err
	}
	if device.Tags != nil {
		if err := s.replaceDeviceTagsTx(ctx, tx, device.ID, device.OrganisationID, normalizedTags); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func deleteDeviceCredentialTx(ctx context.Context, tx txRunner, dialect Dialect, table, deviceID string) error {
	// table is selected only by internal callers above.
	query := "DELETE FROM " + table + " WHERE device_id = ?"
	if dialect == DialectPostgres || dialect == DialectPostgreSQL {
		query = "DELETE FROM " + table + " WHERE device_id = $1"
	}
	_, err := tx.ExecContext(ctx, query, deviceID)
	return err
}

// ErrDeviceHasTasks reports that deleting a device would erase task history.
var ErrDeviceHasTasks = errors.New("device has task history")

func (s *Store) DeleteDevice(ctx context.Context, deviceID string, organisationID int64) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Lock the parent on Postgres so a concurrent task insert cannot race the
	// history check. SQLite serializes writers through the write connection.
	lookup := `SELECT id FROM devices WHERE id = ? AND organisation_id = ?`
	if s.isPostgres() {
		lookup = `SELECT id FROM devices WHERE id = $1 AND organisation_id = $2 FOR UPDATE`
	}
	var id string
	if err := tx.QueryRowContext(ctx, lookup, deviceID, organisationID).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	historyQuery := `SELECT EXISTS (SELECT 1 FROM device_tasks WHERE device_id = ?)`
	if s.isPostgres() {
		historyQuery = `SELECT EXISTS (SELECT 1 FROM device_tasks WHERE device_id = $1)`
	}
	var hasTasks bool
	if err := tx.QueryRowContext(ctx, historyQuery, deviceID).Scan(&hasTasks); err != nil {
		return err
	}
	if hasTasks {
		return ErrDeviceHasTasks
	}
	query := `DELETE FROM devices WHERE id = ? AND organisation_id = ?`
	args := []any{deviceID, organisationID}
	if s.dialect == DialectPostgres || s.dialect == DialectPostgreSQL {
		query = `DELETE FROM devices WHERE id = $1 AND organisation_id = $2`
	}

	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	if err := s.cleanupUnusedTagsTx(ctx, tx, organisationID); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateDeviceSupportNote replaces the support-maintained note for a device.
func (s *Store) UpdateDeviceSupportNote(ctx context.Context, deviceID string, organisationID int64, note string) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	query := `UPDATE devices SET support_note = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND organisation_id = ?`
	args := []any{note, deviceID, organisationID}
	if s.isPostgres() {
		query = `UPDATE devices SET support_note = $1, updated_at = NOW() WHERE id = $2 AND organisation_id = $3`
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrNotFound
	}
	if err := s.refreshDeviceSearchTextTx(ctx, tx, organisationID, deviceID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FindMQTTCredentialByUsername(ctx context.Context, username string) (domain.DeviceMQTTCredential, error) {
	query := `SELECT device_id, username, password_hash, enabled FROM mqtt_credentials WHERE username = ?`
	if s.dialect == DialectPostgres || s.dialect == DialectPostgreSQL {
		query = `SELECT device_id, username, password_hash, enabled FROM mqtt_credentials WHERE username = $1`
	}

	var credential domain.DeviceMQTTCredential
	err := s.readDB.QueryRowContext(ctx, query, username).Scan(
		&credential.DeviceID,
		&credential.Username,
		&credential.PasswordHash,
		&credential.Enabled,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DeviceMQTTCredential{}, ErrNotFound
	}
	return credential, err
}

func (s *Store) FindMQTTPrincipalByUsername(ctx context.Context, username string) (domain.MQTTPrincipal, error) {
	query := `
		SELECT d.id, d.organisation_id, d.is_gateway, c.enabled
		FROM mqtt_credentials c
		JOIN devices d ON d.id = c.device_id
		WHERE c.username = ?
	`
	args := []any{username}
	if s.dialect == DialectPostgres || s.dialect == DialectPostgreSQL {
		query = `
			SELECT d.id, d.organisation_id, d.is_gateway, c.enabled
			FROM mqtt_credentials c
			JOIN devices d ON d.id = c.device_id
			WHERE c.username = $1
		`
	}

	var principal domain.MQTTPrincipal
	err := s.readDB.QueryRowContext(ctx, query, args...).Scan(
		&principal.DeviceID,
		&principal.OrganisationID,
		&principal.IsGateway,
		&principal.Enabled,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.MQTTPrincipal{}, ErrNotFound
	}
	return principal, err
}

func (s *Store) DeviceExistsInOrganisation(ctx context.Context, deviceID string, organisationID int64) (bool, error) {
	query := `SELECT 1 FROM devices WHERE id = ? AND organisation_id = ?`
	args := []any{deviceID, organisationID}
	if s.dialect == DialectPostgres || s.dialect == DialectPostgreSQL {
		query = `SELECT 1 FROM devices WHERE id = $1 AND organisation_id = $2`
	}

	var found int
	err := s.readDB.QueryRowContext(ctx, query, args...).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) DeviceOrganisationID(ctx context.Context, deviceID string) (int64, error) {
	query := `SELECT organisation_id FROM devices WHERE id = ?`
	args := []any{deviceID}
	if s.dialect == DialectPostgres || s.dialect == DialectPostgreSQL {
		query = `SELECT organisation_id FROM devices WHERE id = $1`
	}

	var organisationID int64
	err := s.readDB.QueryRowContext(ctx, query, args...).Scan(&organisationID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return organisationID, err
}

func (s *Store) DeviceExpectedProtocol(ctx context.Context, deviceID string, organisationID int64) (string, error) {
	query := `SELECT m.expected_protocol FROM devices d JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id WHERE d.id = ? AND d.organisation_id = ?`
	args := []any{deviceID, organisationID}
	if s.isPostgres() {
		query = `SELECT m.expected_protocol FROM devices d JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id WHERE d.id = $1 AND d.organisation_id = $2`
	}
	var protocol string
	err := s.readDB.QueryRowContext(ctx, query, args...).Scan(&protocol)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return protocol, err
}

// upsertDevice never moves a device between organisations: an ID owned by
// another organisation is left untouched and reported as ErrConflict.
func (s *Store) upsertDevice(ctx context.Context, tx txRunner, device domain.Device) error {
	return s.writeDevice(ctx, tx, device, `
		ON CONFLICT(id) DO UPDATE SET device_model_id = excluded.device_model_id, software_versions = excluded.software_versions, is_gateway = excluded.is_gateway, updated_at = CURRENT_TIMESTAMP
		WHERE devices.organisation_id = excluded.organisation_id`)
}

func (s *Store) insertDevice(ctx context.Context, tx txRunner, device domain.Device) error {
	return s.writeDevice(ctx, tx, device, ` ON CONFLICT(id) DO NOTHING`)
}

func (s *Store) writeDevice(ctx context.Context, tx txRunner, device domain.Device, onConflict string) error {
	query := `INSERT INTO devices (id, organisation_id, device_model_id, software_versions, is_gateway) VALUES (?, ?, ?, ?, ?)` + onConflict
	if s.isPostgres() {
		query = numberedPlaceholders(query)
	}
	result, err := tx.ExecContext(ctx, query,
		device.ID,
		device.OrganisationID,
		device.DeviceModelID,
		softwareVersionsValue(device.SoftwareVersions),
		device.IsGateway,
	)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrConflict
	}
	return nil
}

func (s *Store) upsertMQTTCredential(ctx context.Context, tx txRunner, credential domain.DeviceMQTTCredential) error {
	switch s.dialect {
	case DialectSQLite:
		_, err := tx.ExecContext(ctx,
			`INSERT INTO mqtt_credentials (device_id, username, password_hash, enabled) VALUES (?, ?, ?, ?)
			 ON CONFLICT(device_id) DO UPDATE SET username = excluded.username, password_hash = excluded.password_hash, enabled = excluded.enabled, updated_at = CURRENT_TIMESTAMP`,
			credential.DeviceID,
			credential.Username,
			credential.PasswordHash,
			credential.Enabled,
		)
		return err
	case DialectPostgres, DialectPostgreSQL:
		_, err := tx.ExecContext(ctx,
			`INSERT INTO mqtt_credentials (device_id, username, password_hash, enabled) VALUES ($1, $2, $3, $4)
			 ON CONFLICT(device_id) DO UPDATE SET username = excluded.username, password_hash = excluded.password_hash, enabled = excluded.enabled, updated_at = NOW()`,
			credential.DeviceID,
			credential.Username,
			credential.PasswordHash,
			credential.Enabled,
		)
		return err
	default:
		return fmt.Errorf("unsupported db dialect %q", s.dialect)
	}
}

func (s *Store) RefreshDeviceSearchText(ctx context.Context, organisationID int64, deviceID string) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := s.refreshDeviceSearchTextTx(ctx, tx, organisationID, deviceID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RefreshDeviceSearchTextForModel(ctx context.Context, organisationID int64, modelID int64) error {
	// Model names are currently immutable; call this from future model rename support.
	query := `
		UPDATE devices
		SET device_search_text = LOWER(TRIM(
			id || ' ' ||
			COALESCE((SELECT name FROM device_models WHERE organisation_id = devices.organisation_id AND id = devices.device_model_id), '') || ' ' ||
			COALESCE((SELECT username FROM mqtt_credentials WHERE device_id = devices.id), '') || ' ' ||
			support_note
		))
		WHERE organisation_id = ? AND device_model_id = ?
	`
	args := []any{organisationID, modelID}
	if s.isPostgres() {
		query = `
			UPDATE devices
			SET device_search_text = LOWER(TRIM(
				id || ' ' ||
				COALESCE((SELECT name FROM device_models WHERE organisation_id = devices.organisation_id AND id = devices.device_model_id), '') || ' ' ||
				COALESCE((SELECT username FROM mqtt_credentials WHERE device_id = devices.id), '') || ' ' ||
				support_note
			))
			WHERE organisation_id = $1 AND device_model_id = $2
		`
	}
	_, err := s.writeDB.ExecContext(ctx, query, args...)
	return err
}

func (s *Store) refreshDeviceSearchTextTx(ctx context.Context, tx txRunner, organisationID int64, deviceID string) error {
	query := `
		UPDATE devices
		SET device_search_text = LOWER(TRIM(
			id || ' ' ||
			COALESCE((SELECT name FROM device_models WHERE organisation_id = devices.organisation_id AND id = devices.device_model_id), '') || ' ' ||
			COALESCE((SELECT username FROM mqtt_credentials WHERE device_id = devices.id), '') || ' ' ||
			support_note
		))
		WHERE organisation_id = ? AND id = ?
	`
	args := []any{organisationID, deviceID}
	if s.isPostgres() {
		query = `
			UPDATE devices
			SET device_search_text = LOWER(TRIM(
				id || ' ' ||
				COALESCE((SELECT name FROM device_models WHERE organisation_id = devices.organisation_id AND id = devices.device_model_id), '') || ' ' ||
				COALESCE((SELECT username FROM mqtt_credentials WHERE device_id = devices.id), '') || ' ' ||
				support_note
			))
			WHERE organisation_id = $1 AND id = $2
		`
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
