package db

import (
	"context"
	"math"
	"sort"
	"strings"

	"anchor/internal/domain"
)

const (
	DefaultDevicePageSize = 50
)

var allowedDevicePageSizes = map[int]struct{}{
	25:  {},
	50:  {},
	100: {},
}

type DeviceListQuery struct {
	OrganisationID int64
	Query          string
	Tags           []string
	DeviceModelID  int64
	Page           int
	PageSize       int
}

type DeviceListPage struct {
	Rows          []domain.DeviceListRow
	FilteredCount int
	Pagination    Pagination
}

type DeviceFleetMetrics struct {
	TotalDevices     int
	OnlineDevices    int
	DeviceModelCount int
	UpdatesAvailable int
}

type Pagination struct {
	Page       int
	PageSize   int
	TotalRows  int
	TotalPages int
	Offset     int
}

func NormalizeDeviceListPagination(page int, pageSize int, totalRows int) Pagination {
	if page < 1 {
		page = 1
	}
	if _, ok := allowedDevicePageSizes[pageSize]; !ok {
		pageSize = DefaultDevicePageSize
	}
	totalPages := 1
	if totalRows > 0 {
		totalPages = int(math.Ceil(float64(totalRows) / float64(pageSize)))
	}
	if page > totalPages {
		page = totalPages
	}
	return Pagination{
		Page:       page,
		PageSize:   pageSize,
		TotalRows:  totalRows,
		TotalPages: totalPages,
		Offset:     (page - 1) * pageSize,
	}
}

func (s *Store) ListDevicePage(ctx context.Context, query DeviceListQuery) (DeviceListPage, error) {
	query.Query = strings.TrimSpace(query.Query)
	normalizedTags := make([]string, 0, len(query.Tags))
	seenTags := make(map[string]struct{}, len(query.Tags))
	for _, rawTag := range query.Tags {
		tag, err := NormalizeTag(rawTag)
		if err != nil {
			return DeviceListPage{}, err
		}
		if _, exists := seenTags[tag]; exists {
			continue
		}
		seenTags[tag] = struct{}{}
		normalizedTags = append(normalizedTags, tag)
	}
	sort.Strings(normalizedTags)
	query.Tags = normalizedTags
	filteredCount, err := s.countDevicePageRows(ctx, query)
	if err != nil {
		return DeviceListPage{}, err
	}
	pagination := NormalizeDeviceListPagination(query.Page, query.PageSize, filteredCount)

	rows, err := s.listDevicePageRows(ctx, query, pagination)
	if err != nil {
		return DeviceListPage{}, err
	}
	return DeviceListPage{
		Rows:          rows,
		FilteredCount: filteredCount,
		Pagination:    pagination,
	}, nil
}

// DeviceFleetMetrics summarises the devices of an organisation. A device has an
// update available when it reports another firmware version than the expected
// release of its model. A device that has not reported a version is not counted.
func (s *Store) DeviceFleetMetrics(ctx context.Context, organisationID int64, nowMS int64) (DeviceFleetMetrics, error) {
	firmware := `json_extract(d.software_versions, '$.firmware')`
	if s.isPostgres() {
		firmware = `d.software_versions ->> 'firmware'`
	}
	query := `
		SELECT
			COUNT(d.id),
			COALESCE(SUM(CASE
				WHEN d.last_seen_ms > 0
					AND ? - d.last_seen_ms <= m.expected_heartbeat_seconds * 1000
				THEN 1 ELSE 0
			END), 0),
			(SELECT COUNT(*) FROM device_models WHERE organisation_id = ?),
			COALESCE(SUM(CASE
				WHEN r.version <> NULLIF(` + firmware + `, '')
				THEN 1 ELSE 0
			END), 0)
		FROM devices d
		JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
		LEFT JOIN software_releases r ON r.id = m.expected_release_id
			AND r.organisation_id = m.organisation_id
			AND r.device_model_id = m.id
		WHERE d.organisation_id = ?
	`
	if s.isPostgres() {
		query = numberedPlaceholders(query)
	}

	var metrics DeviceFleetMetrics
	if err := s.readDB.QueryRowContext(ctx, query, nowMS, organisationID, organisationID).Scan(
		&metrics.TotalDevices,
		&metrics.OnlineDevices,
		&metrics.DeviceModelCount,
		&metrics.UpdatesAvailable,
	); err != nil {
		return DeviceFleetMetrics{}, err
	}
	return metrics, nil
}

func (s *Store) countDevicePageRows(ctx context.Context, query DeviceListQuery) (int, error) {
	sqlQuery := `
		SELECT COUNT(*)
		FROM devices d
		WHERE d.organisation_id = ?
			AND (? = '' OR LOWER(d.device_search_text) LIKE '%' || LOWER(?) || '%')
	`
	args := []any{query.OrganisationID, query.Query, query.Query}
	for _, tag := range query.Tags {
		sqlQuery += ` AND EXISTS (SELECT 1 FROM device_tags dt WHERE dt.device_id = d.id AND dt.organisation_id = d.organisation_id AND dt.tag = ?)`
		args = append(args, tag)
	}
	if query.DeviceModelID > 0 {
		sqlQuery += ` AND d.device_model_id = ?`
		args = append(args, query.DeviceModelID)
	}
	if s.isPostgres() {
		sqlQuery = `
			SELECT COUNT(*)
			FROM devices d
			WHERE d.organisation_id = ?
				AND (? = '' OR d.device_search_text ILIKE '%' || ? || '%')
		`
		for range query.Tags {
			sqlQuery += ` AND EXISTS (SELECT 1 FROM device_tags dt WHERE dt.device_id = d.id AND dt.organisation_id = d.organisation_id AND dt.tag = ?)`
		}
		if query.DeviceModelID > 0 {
			sqlQuery += ` AND d.device_model_id = ?`
		}
		sqlQuery = numberedPlaceholders(sqlQuery)
	}
	var count int
	if err := s.readDB.QueryRowContext(ctx, sqlQuery, args...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func (s *Store) listDevicePageRows(ctx context.Context, query DeviceListQuery, pagination Pagination) ([]domain.DeviceListRow, error) {
	sqlQuery := `
		SELECT d.id, d.organisation_id, d.device_model_id, m.name, m.expected_heartbeat_seconds,
			m.expected_protocol,
			d.last_seen_ms,
			d.software_versions,
			d.is_gateway,
			CASE WHEN mc.device_id IS NULL THEN 0 ELSE 1 END,
			CASE WHEN cc.device_id IS NULL THEN 0 ELSE 1 END,
			r.id,
			r.cve_status,
			r.active_cve_count,
			r.highest_active_severity,
			r.latest_attempted_scan_id,
			r.latest_successful_scan_id,
			r.latest_scan_warning
		FROM devices d
		JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
		LEFT JOIN mqtt_credentials mc ON mc.device_id = d.id
		LEFT JOIN coap_credentials cc ON cc.device_id = d.id
		LEFT JOIN software_releases r ON r.organisation_id = d.organisation_id
			AND r.device_model_id = d.device_model_id
			AND r.version = json_extract(d.software_versions, '$.firmware')
		WHERE d.organisation_id = ?
			AND (? = '' OR LOWER(d.device_search_text) LIKE '%' || LOWER(?) || '%')
	`
	args := []any{query.OrganisationID, query.Query, query.Query}
	for _, tag := range query.Tags {
		sqlQuery += ` AND EXISTS (SELECT 1 FROM device_tags dt WHERE dt.device_id = d.id AND dt.organisation_id = d.organisation_id AND dt.tag = ?)`
		args = append(args, tag)
	}
	if query.DeviceModelID > 0 {
		sqlQuery += ` AND d.device_model_id = ?`
		args = append(args, query.DeviceModelID)
	}
	sqlQuery += ` ORDER BY m.name ASC, d.id ASC LIMIT ? OFFSET ?`
	args = append(args, pagination.PageSize, pagination.Offset)
	if s.isPostgres() {
		sqlQuery = `
			SELECT d.id, d.organisation_id, d.device_model_id, m.name, m.expected_heartbeat_seconds,
				m.expected_protocol,
				d.last_seen_ms,
				d.software_versions,
				d.is_gateway,
				CASE WHEN mc.device_id IS NULL THEN FALSE ELSE TRUE END,
				CASE WHEN cc.device_id IS NULL THEN FALSE ELSE TRUE END,
				r.id,
				r.cve_status,
				r.active_cve_count,
				r.highest_active_severity,
				r.latest_attempted_scan_id,
				r.latest_successful_scan_id,
				r.latest_scan_warning
			FROM devices d
			JOIN device_models m ON m.id = d.device_model_id AND m.organisation_id = d.organisation_id
			LEFT JOIN mqtt_credentials mc ON mc.device_id = d.id
			LEFT JOIN coap_credentials cc ON cc.device_id = d.id
			LEFT JOIN software_releases r ON r.organisation_id = d.organisation_id
				AND r.device_model_id = d.device_model_id
				AND r.version = d.software_versions ->> 'firmware'
			WHERE d.organisation_id = ?
				AND (? = '' OR d.device_search_text ILIKE '%' || ? || '%')
		`
		for range query.Tags {
			sqlQuery += ` AND EXISTS (SELECT 1 FROM device_tags dt WHERE dt.device_id = d.id AND dt.organisation_id = d.organisation_id AND dt.tag = ?)`
		}
		if query.DeviceModelID > 0 {
			sqlQuery += ` AND d.device_model_id = ?`
		}
		sqlQuery += ` ORDER BY m.name ASC, d.id ASC LIMIT ? OFFSET ?`
		sqlQuery = numberedPlaceholders(sqlQuery)
	}

	rows, err := s.readDB.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	deviceRows := make([]domain.DeviceListRow, 0, pagination.PageSize)
	for rows.Next() {
		var (
			device             domain.Device
			versions           softwareVersionsValue
			hasMQTTCredential  bool
			hasCoAPCredential  bool
			releaseID          nullableInt64
			statusValue        nullableString
			activeCount        nullableInt64
			highestSeverity    nullableString
			latestAttemptedID  nullableInt64
			latestSuccessfulID nullableInt64
			latestScanWarning  nullableString
		)
		if err := rows.Scan(
			&device.ID,
			&device.OrganisationID,
			&device.DeviceModelID,
			&device.ModelName,
			&device.ExpectedHeartbeatSeconds,
			&device.ExpectedProtocol,
			&device.LastSeenMS,
			&versions,
			&device.IsGateway,
			&hasMQTTCredential,
			&hasCoAPCredential,
			&releaseID,
			&statusValue,
			&activeCount,
			&highestSeverity,
			&latestAttemptedID,
			&latestSuccessfulID,
			&latestScanWarning,
		); err != nil {
			return nil, err
		}
		device.SoftwareVersions = domain.SoftwareVersions(versions)
		device.LastEventReceivedMS = device.LastSeenMS
		status := domain.CalculateDeviceCVEStatus(false, domain.CVEImpactStatus{})
		if releaseID.Valid {
			status = domain.CalculateDeviceCVEStatus(true, scanCVEImpactStatusFields(
				statusValue,
				activeCount,
				highestSeverity,
				latestAttemptedID,
				latestSuccessfulID,
				latestScanWarning,
			))
			status.MatchedReleaseID = releaseID.Int64
		}
		deviceRows = append(deviceRows, domain.DeviceListRow{
			Device:            device,
			HasMQTTCredential: hasMQTTCredential,
			HasCoAPCredential: hasCoAPCredential,
			CVEStatus:         status,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Give the connection back before the next query. Holding it while waiting
	// for a second one deadlocks the read pool under concurrent requests.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.loadDevicePageTags(ctx, query.OrganisationID, deviceRows); err != nil {
		return nil, err
	}
	return deviceRows, nil
}

// loadDevicePageTags fills the tags of a whole page with one query.
func (s *Store) loadDevicePageTags(ctx context.Context, organisationID int64, deviceRows []domain.DeviceListRow) error {
	if len(deviceRows) == 0 {
		return nil
	}
	args := make([]any, 0, len(deviceRows)+1)
	args = append(args, organisationID)
	positions := make(map[string]int, len(deviceRows))
	for i := range deviceRows {
		deviceRows[i].Device.Tags = []string{}
		positions[deviceRows[i].Device.ID] = i
		args = append(args, deviceRows[i].Device.ID)
	}
	query := `SELECT device_id, tag FROM device_tags WHERE organisation_id = ? AND device_id IN (?` + strings.Repeat(", ?", len(deviceRows)-1) + `) ORDER BY device_id, tag`
	if s.isPostgres() {
		query = numberedPlaceholders(query)
	}
	rows, err := s.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var deviceID, tag string
		if err := rows.Scan(&deviceID, &tag); err != nil {
			return err
		}
		if i, ok := positions[deviceID]; ok {
			deviceRows[i].Device.Tags = append(deviceRows[i].Device.Tags, tag)
		}
	}
	return rows.Err()
}

func scanCVEImpactStatusFields(statusValue nullableString, activeCount nullableInt64, highestSeverity nullableString, latestAttemptedID nullableInt64, latestSuccessfulID nullableInt64, latestScanWarning nullableString) domain.CVEImpactStatus {
	status := domain.CVEImpactStatus{
		Status: domain.CVEStatusNoSBOM,
	}
	if statusValue.Valid && strings.TrimSpace(statusValue.String) != "" {
		status.Status = domain.CVEImpactStatusValue(statusValue.String)
	}
	if activeCount.Valid {
		status.ActiveCVECount = int(activeCount.Int64)
	}
	if highestSeverity.Valid {
		status.HighestActiveSeverity = highestSeverity.String
	}
	if latestAttemptedID.Valid {
		status.LatestAttemptedScanID = latestAttemptedID.Int64
	}
	if latestSuccessfulID.Valid {
		status.LatestSuccessfulScanID = latestSuccessfulID.Int64
	}
	if latestScanWarning.Valid {
		status.LatestScanWarning = latestScanWarning.String
		status.HasLatestScanWarning = strings.TrimSpace(latestScanWarning.String) != ""
	}
	return status
}

func nullableCVEStatus(status domain.CVEImpactStatus) (string, int, string, int64, int64, string) {
	return string(status.Status),
		status.ActiveCVECount,
		status.HighestActiveSeverity,
		status.LatestAttemptedScanID,
		status.LatestSuccessfulScanID,
		status.LatestScanWarning
}
