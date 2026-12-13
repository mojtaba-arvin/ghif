package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInvalidKPIQuery   = errors.New("invalid telemetry KPI query")
	ErrTooManyKPIResults = errors.New("telemetry KPI result limit exceeded")
)

const (
	kpiResultLimit = 2000
	kpiWindowLimit = 400 * 24 * time.Hour
)

type KPIResult struct {
	Metric      string            `json:"metric"`
	Source      string            `json:"source"`
	Unit        string            `json:"unit"`
	Value       float64           `json:"value"`
	Numerator   *int64            `json:"numerator,omitempty"`
	Denominator *int64            `json:"denominator,omitempty"`
	WindowStart time.Time         `json:"window_start"`
	WindowEnd   time.Time         `json:"window_end"`
	AsOf        time.Time         `json:"as_of"`
	Dimensions  map[string]string `json:"dimensions"`
}

type KPIReport struct {
	From        time.Time   `json:"from"`
	To          time.Time   `json:"to"`
	GeneratedAt time.Time   `json:"generated_at"`
	Results     []KPIResult `json:"results"`
}

func ValidateKPIQuery(from, to, asOf time.Time, groupBy []string) error {
	if from.IsZero() || to.IsZero() || asOf.IsZero() || !to.After(from) || to.After(asOf) || to.Sub(from) > kpiWindowLimit {
		return ErrInvalidKPIQuery
	}
	if len(groupBy) > 3 {
		return ErrInvalidKPIQuery
	}
	seen := make(map[string]bool, len(groupBy))
	for _, dimension := range groupBy {
		if dimension != "date" && dimension != "platform" && dimension != "app_version" {
			return ErrInvalidKPIQuery
		}
		if seen[dimension] {
			return ErrInvalidKPIQuery
		}
		seen[dimension] = true
	}
	return nil
}

func (r *Repository) BuildKPIReport(ctx context.Context, from, to time.Time, groupBy []string, asOf time.Time) (KPIReport, error) {
	from = from.UTC()
	to = to.UTC()
	asOf = asOf.UTC()
	if err := ValidateKPIQuery(from, to, asOf, groupBy); err != nil {
		return KPIReport{}, err
	}
	report := KPIReport{From: from, To: to, GeneratedAt: asOf, Results: make([]KPIResult, 0)}
	dateWindowStart := to.Add(-30 * 24 * time.Hour)

	activationDims, activationGroup := kpiDimensions(groupBy, "a.activated_at AT TIME ZONE 'UTC'", "a.platform", "a.app_version")
	activationSQL := fmt.Sprintf(`SELECT %s, COUNT(*)::double precision, NULL::bigint, NULL::bigint
		FROM mobile_telemetry_account_activations a
		WHERE a.activated_at >= $1::timestamptz AND a.activated_at < $2::timestamptz
		%s HAVING COUNT(*) > 0`, activationDims, groupClause(activationGroup))
	if err := r.appendKPIQuery(ctx, &report, "telemetry_observed_activation", "client_reported", "count", from, to, asOf, activationSQL, from, to); err != nil {
		return KPIReport{}, err
	}

	activeDims, activeGroup := kpiDimensions(groupBy, "l.last_active_at AT TIME ZONE 'UTC'", "l.platform", "l.app_version")
	activeSQL := fmt.Sprintf(`WITH active_device_activity AS (
			SELECT d.user_id,d.device_id,d.platform,d.app_version,MAX(activity.active_at) AS last_active_at
			FROM mobile_telemetry_daily_contributions d
			CROSS JOIN LATERAL unnest(d.app_opened_at) AS activity(active_at)
			JOIN devices device ON device.id=d.device_id AND device.user_id=d.user_id AND device.revoked_at IS NULL
			WHERE d.activity_date >= (($1::timestamptz AT TIME ZONE 'UTC')::date - 31)
			AND d.activity_date <= (($1::timestamptz AT TIME ZONE 'UTC')::date + 7)
			AND activity.active_at >= $1::timestamptz - interval '30 days' AND activity.active_at < $1::timestamptz
			GROUP BY d.user_id,d.device_id,d.platform,d.app_version
		), latest_active AS (
			SELECT DISTINCT ON (user_id,device_id) user_id,device_id,platform,app_version,last_active_at
			FROM active_device_activity ORDER BY user_id,device_id,last_active_at DESC
		)
		SELECT %s,COUNT(*)::double precision,NULL::bigint,NULL::bigint
		FROM latest_active l %s HAVING COUNT(*) > 0`, activeDims, groupClause(activeGroup))
	if err := r.appendKPIQuery(ctx, &report, "active_devices_30d", "client_reported", "count", dateWindowStart, to, asOf, activeSQL, to); err != nil {
		return KPIReport{}, err
	}

	pushDims, pushGroup := kpiDimensions(groupBy, "p.push_permission_occurred_at AT TIME ZONE 'UTC'", "p.platform", "p.app_version")
	pushSQL := fmt.Sprintf(`WITH active_device_activity AS (
			SELECT d.user_id,d.device_id,MAX(activity.active_at) AS last_active_at
			FROM mobile_telemetry_daily_contributions d
			CROSS JOIN LATERAL unnest(d.app_opened_at) AS activity(active_at)
			JOIN devices device ON device.id=d.device_id AND device.user_id=d.user_id AND device.revoked_at IS NULL
			WHERE d.activity_date >= (($1::timestamptz AT TIME ZONE 'UTC')::date - 31)
			AND d.activity_date <= (($1::timestamptz AT TIME ZONE 'UTC')::date + 7)
			AND activity.active_at >= $1::timestamptz - interval '30 days' AND activity.active_at < $1::timestamptz
			GROUP BY d.user_id,d.device_id
		), latest_permission AS (
			SELECT DISTINCT ON (user_id,device_id) user_id,device_id,platform,app_version,push_permission_state,push_permission_occurred_at,push_permission_received_at
			FROM mobile_telemetry_daily_contributions
			WHERE push_permission_state IS NOT NULL AND push_permission_occurred_at <= $1::timestamptz
			AND activity_date >= (($1::timestamptz AT TIME ZONE 'UTC')::date - 400) AND activity_date <= (($1::timestamptz AT TIME ZONE 'UTC')::date + 7)
			ORDER BY user_id,device_id,push_permission_occurred_at DESC,push_permission_received_at DESC
		)
		SELECT %s,COUNT(*)::double precision,NULL::bigint,NULL::bigint
		FROM active_device_activity a JOIN latest_permission p USING(user_id,device_id)
		WHERE p.push_permission_state='granted' %s HAVING COUNT(*) > 0`, pushDims, groupClause(pushGroup))
	if err := r.appendKPIQuery(ctx, &report, "push_permission_granted_devices", "client_reported", "count", dateWindowStart, to, asOf, pushSQL, to); err != nil {
		return KPIReport{}, err
	}

	startDims, startGroup := kpiDimensions(groupBy, "activity.started_at AT TIME ZONE 'UTC'", "d.platform", "d.app_version")
	for _, metric := range []struct{ name, column string }{
		{name: "recording_attempts", column: "recording_attempt_started_at"},
		{name: "local_recordings_saved", column: "recording_saved_started_at"},
	} {
		query := fmt.Sprintf(`SELECT %s,COUNT(*)::double precision,NULL::bigint,NULL::bigint
			FROM mobile_telemetry_daily_contributions d
			CROSS JOIN LATERAL unnest(d.%s) AS activity(started_at)
			WHERE d.activity_date >= (($1::timestamptz AT TIME ZONE 'UTC')::date - 1) AND d.activity_date <= (($2::timestamptz AT TIME ZONE 'UTC')::date + 7)
			AND activity.started_at >= $1::timestamptz AND activity.started_at < $2::timestamptz
			%s HAVING COUNT(*) > 0`, startDims, metric.column, groupClause(startGroup))
		if err := r.appendKPIQuery(ctx, &report, metric.name, "client_reported", "count", from, to, asOf, query, from, to); err != nil {
			return KPIReport{}, err
		}
	}

	serverDims, serverGroup := kpiDimensions(groupBy, "us.created_at AT TIME ZONE 'UTC'", "CASE WHEN device.platform IN ('android','ios') THEN device.platform ELSE NULL::text END", "NULL::text")
	serverSQL := fmt.Sprintf(`SELECT %s,
			(COUNT(*) FILTER (WHERE us.status='completed'))::double precision / NULLIF(COUNT(*),0)::double precision,
			COUNT(*) FILTER (WHERE us.status='completed')::bigint,COUNT(*)::bigint
		FROM upload_sessions us
		JOIN users u ON u.id=us.user_id AND u.deletion_state='active'
		JOIN devices device ON device.id=us.device_id AND device.user_id=us.user_id
		WHERE us.created_at >= $1 AND us.created_at < $2
		%s HAVING COUNT(*) > 0`, serverDims, groupClause(serverGroup))
	if err := r.appendKPIQuery(ctx, &report, "server_upload_success_rate", "ghif_server_observed", "ratio", from, to, asOf, serverSQL, from, to); err != nil {
		return KPIReport{}, err
	}

	failureDims, failureGroup := kpiDimensions(groupBy, "terminal.started_at AT TIME ZONE 'UTC'", "terminal.platform", "terminal.app_version")
	failureSQL := fmt.Sprintf(`WITH terminal AS (
			SELECT d.platform,d.app_version,activity.started_at,false AS failed
			FROM mobile_telemetry_daily_contributions d
			CROSS JOIN LATERAL unnest(d.recording_saved_started_at) AS activity(started_at)
			WHERE d.activity_date >= (($1::timestamptz AT TIME ZONE 'UTC')::date - 1) AND d.activity_date <= (($2::timestamptz AT TIME ZONE 'UTC')::date + 7)
			UNION ALL
			SELECT d.platform,d.app_version,activity.started_at,true AS failed
			FROM mobile_telemetry_daily_contributions d
			CROSS JOIN LATERAL unnest(d.recording_failed_started_at) AS activity(started_at)
			WHERE d.activity_date >= (($1::timestamptz AT TIME ZONE 'UTC')::date - 1) AND d.activity_date <= (($2::timestamptz AT TIME ZONE 'UTC')::date + 7)
		)
		SELECT %s,
			(COUNT(*) FILTER (WHERE terminal.failed))::double precision / NULLIF(COUNT(*),0)::double precision,
			COUNT(*) FILTER (WHERE terminal.failed)::bigint,COUNT(*)::bigint
		FROM terminal
		WHERE terminal.started_at >= $1::timestamptz AND terminal.started_at < $2::timestamptz AND terminal.started_at <= $3::timestamptz - interval '7 days'
		%s HAVING COUNT(*) > 0`, failureDims, groupClause(failureGroup))
	if err := r.appendKPIQuery(ctx, &report, "recording_failure_rate", "client_reported", "ratio", from, to, asOf, failureSQL, from, to, asOf); err != nil {
		return KPIReport{}, err
	}

	for _, retention := range []struct {
		name, lower, upper string
	}{
		{name: "retention_d1", lower: "24 hours", upper: "48 hours"},
		{name: "retention_d7", lower: "168 hours", upper: "192 hours"},
		{name: "retention_d30", lower: "720 hours", upper: "744 hours"},
	} {
		retentionDims, retentionGroup := kpiDimensions(groupBy, "cohort.activated_at AT TIME ZONE 'UTC'", "cohort.platform", "cohort.app_version")
		query := fmt.Sprintf(`WITH cohort AS (
				SELECT a.user_id,a.activated_at,a.platform,a.app_version,
					EXISTS (
						SELECT 1 FROM mobile_telemetry_daily_contributions d
						CROSS JOIN LATERAL unnest(d.app_opened_at) AS activity(active_at)
						WHERE d.user_id=a.user_id
						AND d.activity_date >= ((a.activated_at + interval '%s') AT TIME ZONE 'UTC')::date - 1
						AND d.activity_date <= ((a.activated_at + interval '%s') AT TIME ZONE 'UTC')::date + 7
						AND activity.active_at >= a.activated_at + interval '%s'
						AND activity.active_at < a.activated_at + interval '%s'
					) AS retained
				FROM mobile_telemetry_account_activations a
				WHERE a.activated_at >= $1::timestamptz AND a.activated_at < $2::timestamptz
				AND a.activated_at + interval '%s' <= $3::timestamptz
			)
			SELECT %s,
				(COUNT(*) FILTER (WHERE cohort.retained))::double precision / NULLIF(COUNT(*),0)::double precision,
				COUNT(*) FILTER (WHERE cohort.retained)::bigint,COUNT(*)::bigint
			FROM cohort %s HAVING COUNT(*) > 0`, retention.lower, retention.upper, retention.lower, retention.upper, retention.upper, retentionDims, groupClause(retentionGroup))
		if err := r.appendKPIQuery(ctx, &report, retention.name, "client_reported", "ratio", from, to, asOf, query, from, to, asOf); err != nil {
			return KPIReport{}, err
		}
	}

	if len(report.Results) > kpiResultLimit {
		return KPIReport{}, ErrTooManyKPIResults
	}
	return report, nil
}

func (r *Repository) appendKPIQuery(ctx context.Context, report *KPIReport, metric, source, unit string, windowStart, windowEnd, asOf time.Time, query string, args ...any) error {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query telemetry KPI %s: %w", metric, err)
	}
	defer rows.Close()
	for rows.Next() {
		var date, platform, appVersion sql.NullString
		var value float64
		var numerator, denominator sql.NullInt64
		if err = rows.Scan(&date, &platform, &appVersion, &value, &numerator, &denominator); err != nil {
			return fmt.Errorf("scan telemetry KPI %s: %w", metric, err)
		}
		result := KPIResult{
			Metric: metric, Source: source, Unit: unit, Value: value,
			WindowStart: windowStart, WindowEnd: windowEnd, AsOf: asOf, Dimensions: make(map[string]string),
		}
		if date.Valid {
			result.Dimensions["date"] = date.String
		}
		if platform.Valid {
			result.Dimensions["platform"] = platform.String
		}
		if appVersion.Valid {
			result.Dimensions["app_version"] = appVersion.String
		}
		if unit == "ratio" {
			if !numerator.Valid || !denominator.Valid || denominator.Int64 <= 0 || numerator.Int64 < 0 || numerator.Int64 > denominator.Int64 {
				return fmt.Errorf("invalid numerator/denominator for telemetry KPI %s", metric)
			}
			expected := float64(numerator.Int64) / float64(denominator.Int64)
			if value < 0 || value > 1 || absFloat(value-expected) > 1e-6 {
				return fmt.Errorf("invalid ratio value for telemetry KPI %s", metric)
			}
			num, den := numerator.Int64, denominator.Int64
			result.Numerator, result.Denominator = &num, &den
		} else if value < 0 || value != float64(int64(value)) {
			return fmt.Errorf("invalid count value for telemetry KPI %s", metric)
		}
		report.Results = append(report.Results, result)
		if len(report.Results) > kpiResultLimit {
			return ErrTooManyKPIResults
		}
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterate telemetry KPI %s: %w", metric, err)
	}
	return nil
}

func kpiDimensions(groupBy []string, dateExpr, platformExpr, versionExpr string) (string, string) {
	date, platform, version := "NULL::text", "NULL::text", "NULL::text"
	groups := make([]string, 0, len(groupBy))
	for _, dimension := range groupBy {
		switch dimension {
		case "date":
			date = fmt.Sprintf("to_char((%s)::date,'YYYY-MM-DD')", dateExpr)
			groups = append(groups, date)
		case "platform":
			platform = platformExpr
			groups = append(groups, platformExpr)
		case "app_version":
			version = versionExpr
			groups = append(groups, versionExpr)
		}
	}
	return strings.Join([]string{date, platform, version}, ","), strings.Join(groups, ",")
}

func groupClause(groupBy string) string {
	if groupBy == "" {
		return ""
	}
	return "GROUP BY " + groupBy
}

func absFloat(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}
