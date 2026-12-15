package services

import (
	"context"
	"fmt"

	"github.com/ifauze/visiobin/internal/models"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DashboardService struct {
	pool *pgxpool.Pool
}

func NewDashboardService(pool *pgxpool.Pool) *DashboardService {
	return &DashboardService{pool: pool}
}

func (s *DashboardService) GetSummary(ctx context.Context) (*models.DashboardSummary, error) {
	summary := &models.DashboardSummary{
		RecentAlerts:      []models.Alert{},
		BinStatuses:       []models.BinStatusSummary{},
		VolumeHistory:     []models.VolumeHistoryPoint{},
		DailyStats:        []models.DailyStatPoint{},
		Distribution:      []models.ClassificationDist{},
		ProcessingHistory: []models.ProcessingHistoryPoint{},
	}

	// Every query error is fatal to the summary: returning a half-zero
	// dashboard with 200 makes outages look like an empty system.
	scan := func(query string, dest ...any) error {
		return s.pool.QueryRow(ctx, query).Scan(dest...)
	}
	if err := scan("SELECT COUNT(*) FROM bins", &summary.TotalBins); err != nil {
		return nil, fmt.Errorf("count bins: %w", err)
	}
	if err := scan("SELECT COUNT(*) FROM bins WHERE status = 'active'", &summary.ActiveBins); err != nil {
		return nil, fmt.Errorf("count active bins: %w", err)
	}
	if err := scan("SELECT COUNT(*) FROM alerts WHERE is_read = FALSE", &summary.UnreadAlerts); err != nil {
		return nil, fmt.Errorf("count unread alerts: %w", err)
	}

	// Bins near full (threshold > 80%)
	const nearFullQuery = `
		SELECT COUNT(DISTINCT sr.bin_id)
		FROM sensor_readings sr
		INNER JOIN (
			SELECT bin_id, MAX(recorded_at) as max_time
			FROM sensor_readings GROUP BY bin_id
		) latest ON sr.bin_id = latest.bin_id AND sr.recorded_at = latest.max_time
		WHERE sr.volume_organic_pct > 80 OR sr.volume_inorganic_pct > 80
	`
	if err := scan(nearFullQuery, &summary.BinsNearFull); err != nil {
		return nil, fmt.Errorf("count bins near full: %w", err)
	}

	// Today's classification stats. "Today" is the operations day in
	// Asia/Jakarta, matching the frontend daily grouping.
	const statsQuery = `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE predicted_class = 'organic'),
			COUNT(*) FILTER (WHERE predicted_class = 'inorganic')
		FROM classification_logs
		WHERE (classified_at AT TIME ZONE 'Asia/Jakarta')::date = (NOW() AT TIME ZONE 'Asia/Jakarta')::date
	`
	if err := scan(statsQuery,
		&summary.TotalClassToday,
		&summary.OrganicCountToday,
		&summary.InorganicCountToday,
	); err != nil {
		return nil, fmt.Errorf("today classification stats: %w", err)
	}

	// Environmental Impact estimates based on CURRENT bin weights: only the
	// latest reading per bin counts. Summing every reading would count the
	// same physical waste once per telemetry report.
	const impactQuery = `
		SELECT
			COALESCE(SUM(latest.weight_organic_kg), 0) * 0.8 as compost,
			COALESCE(SUM(latest.weight_inorganic_kg), 0) * 0.5 as co2
		FROM (
			SELECT DISTINCT ON (bin_id) bin_id, weight_organic_kg, weight_inorganic_kg
			FROM sensor_readings
			ORDER BY bin_id, recorded_at DESC
		) latest
	`
	if err := scan(impactQuery, &summary.TotalCompost, &summary.TotalCO2); err != nil {
		return nil, fmt.Errorf("environmental impact: %w", err)
	}

	// Volume History (Last 24 Hours)
	const volHistQuery = `
		SELECT 
			TO_CHAR(date_trunc('hour', recorded_at), 'HH24:00') as hour,
			AVG((volume_organic_pct + volume_inorganic_pct) / 2) as avg_vol
		FROM sensor_readings
		WHERE recorded_at > NOW() - INTERVAL '24 hours'
		GROUP BY 1, date_trunc('hour', recorded_at)
		ORDER BY date_trunc('hour', recorded_at)
	`
	volRows, err := s.pool.Query(ctx, volHistQuery)
	if err != nil {
		return nil, fmt.Errorf("volume history: %w", err)
	}
	defer volRows.Close()
	for volRows.Next() {
		var p models.VolumeHistoryPoint
		if err := volRows.Scan(&p.Hour, &p.Volume); err != nil {
			return nil, fmt.Errorf("scan volume history: %w", err)
		}
		summary.VolumeHistory = append(summary.VolumeHistory, p)
	}
	if err := volRows.Err(); err != nil {
		return nil, fmt.Errorf("volume history rows: %w", err)
	}

	// Daily Classification Stats (Last 7 Days, Asia/Jakarta day boundaries)
	const dailyStatsQuery = `
		SELECT
			TO_CHAR(classified_at AT TIME ZONE 'Asia/Jakarta', 'DD/MM') as day,
			COUNT(*) FILTER (WHERE predicted_class = 'organic') as org,
			COUNT(*) FILTER (WHERE predicted_class = 'inorganic') as inorg
		FROM classification_logs
		WHERE classified_at > NOW() - INTERVAL '7 days'
		GROUP BY 1, date_trunc('day', classified_at AT TIME ZONE 'Asia/Jakarta')
		ORDER BY date_trunc('day', classified_at AT TIME ZONE 'Asia/Jakarta')
	`
	dailyRows, err := s.pool.Query(ctx, dailyStatsQuery)
	if err != nil {
		return nil, fmt.Errorf("daily stats: %w", err)
	}
	defer dailyRows.Close()
	for dailyRows.Next() {
		var p models.DailyStatPoint
		if err := dailyRows.Scan(&p.Day, &p.Organic, &p.Inorganic); err != nil {
			return nil, fmt.Errorf("scan daily stats: %w", err)
		}
		summary.DailyStats = append(summary.DailyStats, p)
	}
	if err := dailyRows.Err(); err != nil {
		return nil, fmt.Errorf("daily stats rows: %w", err)
	}

	// Overall Distribution: all-time counts. Using today's counts here
	// mislabels a today-only snapshot as the overall distribution.
	var totalOrganicAllTime, totalInorganicAllTime int
	if err := scan(`
		SELECT
			COUNT(*) FILTER (WHERE predicted_class = 'organic'),
			COUNT(*) FILTER (WHERE predicted_class = 'inorganic')
		FROM classification_logs
	`, &totalOrganicAllTime, &totalInorganicAllTime); err != nil {
		return nil, fmt.Errorf("all-time distribution: %w", err)
	}

	summary.Distribution = []models.ClassificationDist{
		{Name: "Organik", Value: totalOrganicAllTime, Color: "var(--brand-organic)"},
		{Name: "Anorganik", Value: totalInorganicAllTime, Color: "var(--brand-inorganic)"},
	}

	// Processing History (Last 24 Hours)
	const procHistQuery = `
		SELECT 
			TO_CHAR(date_trunc('hour', classified_at), 'HH24:00') as hour,
			COUNT(*) as items
		FROM classification_logs
		WHERE classified_at > NOW() - INTERVAL '24 hours'
		GROUP BY 1, date_trunc('hour', classified_at)
		ORDER BY date_trunc('hour', classified_at)
	`
	procRows, err := s.pool.Query(ctx, procHistQuery)
	if err != nil {
		return nil, fmt.Errorf("processing history: %w", err)
	}
	defer procRows.Close()
	for procRows.Next() {
		var p models.ProcessingHistoryPoint
		if err := procRows.Scan(&p.Hour, &p.Items); err != nil {
			return nil, fmt.Errorf("scan processing history: %w", err)
		}
		summary.ProcessingHistory = append(summary.ProcessingHistory, p)
	}
	if err := procRows.Err(); err != nil {
		return nil, fmt.Errorf("processing history rows: %w", err)
	}

	// Recent alerts
	const alertQuery = `
		SELECT a.id, a.bin_id, a.alert_type, a.message, a.severity, a.is_read, a.created_at, b.name
		FROM alerts a 
		JOIN bins b ON a.bin_id = b.id
		ORDER BY a.created_at DESC LIMIT 5
	`
	alertRows, err := s.pool.Query(ctx, alertQuery)
	if err != nil {
		return nil, fmt.Errorf("recent alerts: %w", err)
	}
	defer alertRows.Close()
	for alertRows.Next() {
		var a models.Alert
		if err := alertRows.Scan(&a.ID, &a.BinID, &a.AlertType, &a.Message, &a.Severity, &a.IsRead, &a.CreatedAt, &a.BinName); err != nil {
			return nil, fmt.Errorf("scan recent alert: %w", err)
		}
		summary.RecentAlerts = append(summary.RecentAlerts, a)
	}
	if err := alertRows.Err(); err != nil {
		return nil, fmt.Errorf("recent alert rows: %w", err)
	}

	// Bin statuses with latest readings
	const statusQuery = `
		SELECT b.id, b.name, b.status, b.location, b.latitude, b.longitude, sr.volume_organic_pct, sr.volume_inorganic_pct, sr.gas_amonia_ppm, sr.battery_pct, sr.wifi_rssi_dbm
		FROM bins b
		LEFT JOIN LATERAL (
			SELECT volume_organic_pct, volume_inorganic_pct, gas_amonia_ppm, battery_pct, wifi_rssi_dbm
			FROM sensor_readings WHERE bin_id = b.id
			ORDER BY recorded_at DESC LIMIT 1
		) sr ON TRUE
		ORDER BY b.name
	`
	binRows, err := s.pool.Query(ctx, statusQuery)
	if err != nil {
		return nil, fmt.Errorf("bin statuses: %w", err)
	}
	defer binRows.Close()
	for binRows.Next() {
		var bs models.BinStatusSummary
		if err := binRows.Scan(&bs.BinID, &bs.BinName, &bs.Status,
			&bs.Location, &bs.Latitude, &bs.Longitude,
			&bs.VolumeOrganicPct, &bs.VolumeInorganicPct, &bs.GasAmoniaPpm,
			&bs.BatteryPct, &bs.WifiRssiDbm); err != nil {
			return nil, fmt.Errorf("scan bin status: %w", err)
		}
		summary.BinStatuses = append(summary.BinStatuses, bs)
	}
	if err := binRows.Err(); err != nil {
		return nil, fmt.Errorf("bin status rows: %w", err)
	}

	return summary, nil
}
