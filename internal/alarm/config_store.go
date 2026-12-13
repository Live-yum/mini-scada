package alarm

import "context"

// Definition uses the stored configuration, not transient condition state.
// Archived points remain discoverable so their earlier events can be audited.
type Definition struct {
	ID, PointID          string
	Config               Config
	PointArchived        bool
	Enabled              bool     `json:"-"`
	ConfigurationVersion int64    `json:"-"`
	Severity             Severity `json:",omitempty"`
}

func (s Store) ListDefinitions(ctx context.Context, after, pointID string, limit int) ([]Definition, error) {
	if (after != "" && !persistentID.MatchString(after)) || (pointID != "" && !persistentID.MatchString(pointID)) || limit < 1 || limit > 101 {
		return nil, ErrAlarmInput
	}
	query := `SELECT r.id,r.point_id,CASE WHEN r.endpoint_link<>'' THEN r.endpoint_link || '_link' WHEN r.signal='' THEN r.comparator ELSE r.signal END,r.threshold,r.deadband,r.target,r.duration_ns,r.max_gap_ns,p.archived,r.severity,r.enabled,r.configuration_version
		FROM alarm_rules r JOIN points p ON p.id=r.point_id WHERE r.id>?`
	args := []any{after}
	if pointID != "" {
		query += " AND r.point_id=?"
		args = append(args, pointID)
	}
	query += " ORDER BY r.id LIMIT ?"
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Definition{}
	for rows.Next() {
		var d Definition
		if err := rows.Scan(&d.ID, &d.PointID, &d.Config.Comparator, &d.Config.Threshold, &d.Config.Deadband, &d.Config.Target,
			&d.Config.Duration, &d.Config.MaxGap, &d.PointArchived, &d.Severity, &d.Enabled, &d.ConfigurationVersion); err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, rows.Err()
}

// Definition loads one immutable rule, including historical rules for archived points.
func (s Store) Definition(ctx context.Context, id string) (Definition, error) {
	if !persistentID.MatchString(id) {
		return Definition{}, ErrAlarmInput
	}
	var d Definition
	err := s.DB.QueryRowContext(ctx, `SELECT r.id,r.point_id,CASE WHEN r.endpoint_link<>'' THEN r.endpoint_link || '_link' WHEN r.signal='' THEN r.comparator ELSE r.signal END,r.threshold,r.deadband,r.target,r.duration_ns,r.max_gap_ns,p.archived,r.severity,r.enabled,r.configuration_version
		FROM alarm_rules r JOIN points p ON p.id=r.point_id WHERE r.id=?`, id).Scan(&d.ID, &d.PointID, &d.Config.Comparator,
		&d.Config.Threshold, &d.Config.Deadband, &d.Config.Target, &d.Config.Duration, &d.Config.MaxGap, &d.PointArchived, &d.Severity, &d.Enabled, &d.ConfigurationVersion)
	return d, err
}
