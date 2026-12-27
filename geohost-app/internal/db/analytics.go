package db

import (
	"database/sql"
	"fmt"
	"math"
	"time"
)

type PageviewEvent struct {
	ProjectID   int64     `json:"project_id"`
	VisitorHash string    `json:"visitor_hash"`
	Path        string    `json:"path"`
	Referrer    string    `json:"referrer"`
	Country     string    `json:"country"`
	Device      string    `json:"device"`
	Browser     string    `json:"browser"`
	OS          string    `json:"os"`
	CreatedAt   time.Time `json:"created_at"`
}

type DailyMetric struct {
	Date           string `json:"date"`
	Pageviews      int64  `json:"pageviews"`
	UniqueVisitors int64  `json:"unique_visitors"`
}

type HourlyMetric struct {
	Hour      int   `json:"hour"`
	Pageviews int64 `json:"pageviews"`
}

type DailyDeployMetric struct {
	Date      string `json:"date"`
	Succeeded int64  `json:"succeeded"`
	Failed    int64  `json:"failed"`
}

type StatItem struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type ProjectTrafficRow struct {
	ProjectID      int64  `json:"project_id"`
	Subdomain      string `json:"subdomain"`
	ProjectType    string `json:"project_type"`
	Status         string `json:"status"`
	ScanScore      int    `json:"scan_score"`
	Pageviews      int64  `json:"pageviews"`
	UniqueVisitors int64  `json:"unique_visitors"`
}

type AnalyticsSummary struct {
	ProjectID         int64          `json:"project_id"`
	Subdomain         string         `json:"subdomain"`
	ProjectType       string         `json:"project_type"`
	Status            string         `json:"status"`
	TotalPageviews    int64          `json:"total_pageviews"`
	PrevPageviews     int64          `json:"prev_pageviews"`
	ViewsGrowthPct    float64        `json:"views_growth_pct"`
	UniqueVisitors    int64          `json:"unique_visitors"`
	PrevVisitors      int64          `json:"prev_visitors"`
	VisitorsGrowthPct float64        `json:"visitors_growth_pct"`
	PagesPerVisitor   float64        `json:"pages_per_visitor"`
	AvgDailyViews     float64        `json:"avg_daily_views"`
	PeakDay           string         `json:"peak_day,omitempty"`
	PeakDayViews      int64          `json:"peak_day_views"`
	PeakHour          int            `json:"peak_hour"`
	Days              int            `json:"days"`
	ByDay             []DailyMetric  `json:"by_day"`
	ByHour            []HourlyMetric `json:"by_hour"`
	ByCountry         []StatItem     `json:"by_country"`
	ByDevice          []StatItem     `json:"by_device"`
	ByBrowser         []StatItem     `json:"by_browser"`
	ByOS              []StatItem     `json:"by_os"`
	ByReferrer        []StatItem     `json:"by_referrer"`
	ByPath            []StatItem     `json:"by_path"`
}

type PlatformAnalytics struct {
	Days              int                 `json:"days"`
	TotalPageviews    int64               `json:"total_pageviews"`
	PrevPageviews     int64               `json:"prev_pageviews"`
	ViewsGrowthPct    float64             `json:"views_growth_pct"`
	UniqueVisitors    int64               `json:"unique_visitors"`
	PrevVisitors      int64               `json:"prev_visitors"`
	VisitorsGrowthPct float64             `json:"visitors_growth_pct"`
	PagesPerVisitor   float64             `json:"pages_per_visitor"`
	AvgDailyViews     float64             `json:"avg_daily_views"`
	PeakDay           string              `json:"peak_day,omitempty"`
	PeakDayViews      int64               `json:"peak_day_views"`
	PeakHour          int                 `json:"peak_hour"`
	TotalUsers        int64               `json:"total_users"`
	NewUsersPeriod    int64               `json:"new_users_period"`
	TotalProjects     int64               `json:"total_projects"`
	ProjectsByStatus  []StatItem          `json:"projects_by_status"`
	ProjectsByType    []StatItem          `json:"projects_by_type"`
	AvgScanScore      float64             `json:"avg_scan_score"`
	TotalDeployments  int64               `json:"total_deployments"`
	SucceededDeploys  int64               `json:"succeeded_deploys"`
	FailedDeploys     int64               `json:"failed_deploys"`
	SuccessRatePct    float64             `json:"success_rate_pct"`
	AvgBuildMS        int64               `json:"avg_build_ms"`
	ByDay             []DailyMetric       `json:"by_day"`
	ByHour            []HourlyMetric      `json:"by_hour"`
	DeploysByDay      []DailyDeployMetric `json:"deploys_by_day"`
	TopProjects       []ProjectTrafficRow `json:"top_projects"`
	ByCountry         []StatItem          `json:"by_country"`
	ByDevice          []StatItem          `json:"by_device"`
	ByBrowser         []StatItem          `json:"by_browser"`
	ByOS              []StatItem          `json:"by_os"`
	ByReferrer        []StatItem          `json:"by_referrer"`
	TopAuditActions   []StatItem          `json:"top_audit_actions"`
}

func growthPct(curr, prev int64) float64 {
	if prev <= 0 {
		if curr > 0 {
			return 100.0
		}
		return 0.0
	}
	v := float64(curr-prev) * 100.0 / float64(prev)
	return math.Round(v*10) / 10
}

func fillDailySeries(raw map[string]DailyMetric, days int) ([]DailyMetric, string, int64) {
	if days < 1 {
		days = 1
	}
	today := time.Now().UTC()
	out := make([]DailyMetric, 0, days)
	peakDay := ""
	var peakVal int64
	for i := days - 1; i >= 0; i-- {
		key := today.AddDate(0, 0, -i).Format("2006-01-02")
		m, ok := raw[key]
		if !ok {
			m = DailyMetric{Date: key}
		}
		if m.Pageviews > peakVal {
			peakVal = m.Pageviews
			peakDay = key
		}
		out = append(out, m)
	}
	return out, peakDay, peakVal
}

func fillHourlySeries(raw map[int]int64) ([]HourlyMetric, int) {
	out := make([]HourlyMetric, 24)
	peakHour := 0
	var peakVal int64
	for h := 0; h < 24; h++ {
		c := raw[h]
		out[h] = HourlyMetric{Hour: h, Pageviews: c}
		if c > peakVal {
			peakVal = c
			peakHour = h
		}
	}
	return out, peakHour
}

// BatchRecordPageviews writes multiple pageview events in a single transaction.
func (d *DB) BatchRecordPageviews(events []PageviewEvent) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := d.conn.Begin()
	if err != nil {
		return fmt.Errorf("starting analytics transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(
		`INSERT INTO pageviews (project_id, visitor_hash, path, referrer, country, device, browser, os, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
	)
	if err != nil {
		return fmt.Errorf("preparing pageview insert: %w", err)
	}
	defer stmt.Close()

	for _, e := range events {
		if e.Path == "" {
			e.Path = "/"
		}
		if e.Country == "" {
			e.Country = "XX"
		}
		if e.Device == "" {
			e.Device = "desktop"
		}
		if e.Browser == "" {
			e.Browser = "Other"
		}
		if e.OS == "" {
			e.OS = "Other"
		}
		t := e.CreatedAt
		if t.IsZero() {
			t = time.Now().UTC()
		}
		if _, err := stmt.Exec(e.ProjectID, e.VisitorHash, e.Path, e.Referrer, e.Country, e.Device, e.Browser, e.OS, t); err != nil {
			return fmt.Errorf("executing pageview insert: %w", err)
		}
	}
	return tx.Commit()
}

func (d *DB) queryStatItems(query string, args ...any) []StatItem {
	rows, err := d.conn.Query(query, args...)
	if err != nil {
		return []StatItem{}
	}
	defer rows.Close()
	out := make([]StatItem, 0)
	for rows.Next() {
		var item StatItem
		if rows.Scan(&item.Name, &item.Count) == nil {
			if item.Name == "" {
				item.Name = "Unknown"
			}
			out = append(out, item)
		}
	}
	return out
}

// GetAnalyticsSummary returns detailed aggregated statistics for a single project.
func (d *DB) GetAnalyticsSummary(projectID int64, days int) (*AnalyticsSummary, error) {
	if days <= 0 {
		days = 30
	}
	now := time.Now().UTC()
	since := now.AddDate(0, 0, -days)
	prevSince := since.AddDate(0, 0, -days)

	summary := &AnalyticsSummary{
		ProjectID:  projectID,
		Days:       days,
		ByDay:      []DailyMetric{},
		ByHour:     []HourlyMetric{},
		ByCountry:  []StatItem{},
		ByDevice:   []StatItem{},
		ByBrowser:  []StatItem{},
		ByOS:       []StatItem{},
		ByReferrer: []StatItem{},
		ByPath:     []StatItem{},
	}

	_ = d.conn.QueryRow(
		`SELECT subdomain, COALESCE(project_type, 'static'), status FROM projects WHERE id = ?`, projectID,
	).Scan(&summary.Subdomain, &summary.ProjectType, &summary.Status)

	err := d.conn.QueryRow(
		`SELECT COUNT(*), COUNT(DISTINCT visitor_hash) FROM pageviews WHERE project_id = ? AND created_at >= ?`,
		projectID, since,
	).Scan(&summary.TotalPageviews, &summary.UniqueVisitors)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("querying total pageviews: %w", err)
	}

	_ = d.conn.QueryRow(
		`SELECT COUNT(*), COUNT(DISTINCT visitor_hash) FROM pageviews WHERE project_id = ? AND created_at >= ? AND created_at < ?`,
		projectID, prevSince, since,
	).Scan(&summary.PrevPageviews, &summary.PrevVisitors)

	summary.ViewsGrowthPct = growthPct(summary.TotalPageviews, summary.PrevPageviews)
	summary.VisitorsGrowthPct = growthPct(summary.UniqueVisitors, summary.PrevVisitors)
	if summary.UniqueVisitors > 0 {
		summary.PagesPerVisitor = math.Round((float64(summary.TotalPageviews)/float64(summary.UniqueVisitors))*100) / 100
	}
	summary.AvgDailyViews = math.Round((float64(summary.TotalPageviews)/float64(days))*10) / 10

	dayMap := make(map[string]DailyMetric)
	if dayRows, err := d.conn.Query(
		`SELECT strftime('%Y-%m-%d', created_at), COUNT(*), COUNT(DISTINCT visitor_hash)
		 FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1 ORDER BY 1 ASC`,
		projectID, since,
	); err == nil {
		defer dayRows.Close()
		for dayRows.Next() {
			var m DailyMetric
			if dayRows.Scan(&m.Date, &m.Pageviews, &m.UniqueVisitors) == nil {
				dayMap[m.Date] = m
			}
		}
	}
	summary.ByDay, summary.PeakDay, summary.PeakDayViews = fillDailySeries(dayMap, days)

	hourMap := make(map[int]int64)
	if hrRows, err := d.conn.Query(
		`SELECT CAST(strftime('%H', created_at) AS INTEGER), COUNT(*)
		 FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1`,
		projectID, since,
	); err == nil {
		defer hrRows.Close()
		for hrRows.Next() {
			var h int
			var c int64
			if hrRows.Scan(&h, &c) == nil {
				hourMap[h] = c
			}
		}
	}
	summary.ByHour, summary.PeakHour = fillHourlySeries(hourMap)

	summary.ByCountry = d.queryStatItems(`SELECT COALESCE(NULLIF(country,''),'XX'), COUNT(*) FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 10`, projectID, since)
	summary.ByDevice = d.queryStatItems(`SELECT COALESCE(NULLIF(device,''),'desktop'), COUNT(*) FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1 ORDER BY 2 DESC`, projectID, since)
	summary.ByBrowser = d.queryStatItems(`SELECT COALESCE(NULLIF(browser,''),'Unknown'), COUNT(*) FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 8`, projectID, since)
	summary.ByOS = d.queryStatItems(`SELECT COALESCE(NULLIF(os,''),'Unknown'), COUNT(*) FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 8`, projectID, since)
	summary.ByReferrer = d.queryStatItems(`SELECT COALESCE(NULLIF(referrer,''),'Direct'), COUNT(*) FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 10`, projectID, since)
	summary.ByPath = d.queryStatItems(`SELECT COALESCE(NULLIF(path,''),'/'), COUNT(*) FROM pageviews WHERE project_id = ? AND created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 12`, projectID, since)

	return summary, nil
}

// GetPlatformAnalytics computes comprehensive platform-wide GeoHost analytics for Admins.
func (d *DB) GetPlatformAnalytics(days int) (*PlatformAnalytics, error) {
	if days <= 0 {
		days = 30
	}
	now := time.Now().UTC()
	since := now.AddDate(0, 0, -days)
	prevSince := since.AddDate(0, 0, -days)

	out := &PlatformAnalytics{
		Days:             days,
		ProjectsByStatus: []StatItem{},
		ProjectsByType:   []StatItem{},
		ByDay:            []DailyMetric{},
		ByHour:           []HourlyMetric{},
		DeploysByDay:     []DailyDeployMetric{},
		TopProjects:      []ProjectTrafficRow{},
		ByCountry:        []StatItem{},
		ByDevice:         []StatItem{},
		ByBrowser:        []StatItem{},
		ByOS:             []StatItem{},
		ByReferrer:       []StatItem{},
		TopAuditActions:  []StatItem{},
	}

	_ = d.conn.QueryRow(`SELECT COUNT(*), COUNT(DISTINCT visitor_hash) FROM pageviews WHERE created_at >= ?`, since).
		Scan(&out.TotalPageviews, &out.UniqueVisitors)
	_ = d.conn.QueryRow(`SELECT COUNT(*), COUNT(DISTINCT visitor_hash) FROM pageviews WHERE created_at >= ? AND created_at < ?`, prevSince, since).
		Scan(&out.PrevPageviews, &out.PrevVisitors)

	out.ViewsGrowthPct = growthPct(out.TotalPageviews, out.PrevPageviews)
	out.VisitorsGrowthPct = growthPct(out.UniqueVisitors, out.PrevVisitors)
	if out.UniqueVisitors > 0 {
		out.PagesPerVisitor = math.Round((float64(out.TotalPageviews)/float64(out.UniqueVisitors))*100) / 100
	}
	out.AvgDailyViews = math.Round((float64(out.TotalPageviews)/float64(days))*10) / 10

	_ = d.conn.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&out.TotalUsers)
	_ = d.conn.QueryRow(`SELECT COUNT(*) FROM users WHERE created_at >= ?`, since).Scan(&out.NewUsersPeriod)
	_ = d.conn.QueryRow(`SELECT COUNT(*), COALESCE(AVG(scan_score), 0) FROM projects`).Scan(&out.TotalProjects, &out.AvgScanScore)
	out.AvgScanScore = math.Round(out.AvgScanScore*10) / 10

	out.ProjectsByStatus = d.queryStatItems(`SELECT status, COUNT(*) FROM projects GROUP BY status ORDER BY 2 DESC`)
	out.ProjectsByType = d.queryStatItems(`SELECT COALESCE(NULLIF(project_type,''),'static'), COUNT(*) FROM projects GROUP BY 1 ORDER BY 2 DESC`)

	var avgBuildFloat float64
	_ = d.conn.QueryRow(
		`SELECT COUNT(*),
		        SUM(CASE WHEN status IN ('approved','live','success') THEN 1 ELSE 0 END),
		        SUM(CASE WHEN status IN ('failed','rejected') THEN 1 ELSE 0 END),
		        COALESCE(AVG(CASE WHEN finished_at IS NOT NULL THEN (julianday(finished_at) - julianday(created_at)) * 86400000.0 END), 0)
		 FROM deployments WHERE created_at >= ?`,
		since,
	).Scan(&out.TotalDeployments, &out.SucceededDeploys, &out.FailedDeploys, &avgBuildFloat)
	out.AvgBuildMS = int64(avgBuildFloat)
	if out.TotalDeployments > 0 {
		out.SuccessRatePct = math.Round((float64(out.SucceededDeploys)*100.0/float64(out.TotalDeployments))*10) / 10
	}

	dayMap := make(map[string]DailyMetric)
	if rows, err := d.conn.Query(
		`SELECT strftime('%Y-%m-%d', created_at), COUNT(*), COUNT(DISTINCT visitor_hash)
		 FROM pageviews WHERE created_at >= ? GROUP BY 1 ORDER BY 1 ASC`, since,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var m DailyMetric
			if rows.Scan(&m.Date, &m.Pageviews, &m.UniqueVisitors) == nil {
				dayMap[m.Date] = m
			}
		}
	}
	out.ByDay, out.PeakDay, out.PeakDayViews = fillDailySeries(dayMap, days)

	hourMap := make(map[int]int64)
	if rows, err := d.conn.Query(
		`SELECT CAST(strftime('%H', created_at) AS INTEGER), COUNT(*)
		 FROM pageviews WHERE created_at >= ? GROUP BY 1`, since,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var h int
			var c int64
			if rows.Scan(&h, &c) == nil {
				hourMap[h] = c
			}
		}
	}
	out.ByHour, out.PeakHour = fillHourlySeries(hourMap)

	depDayMap := make(map[string]DailyDeployMetric)
	if rows, err := d.conn.Query(
		`SELECT strftime('%Y-%m-%d', created_at),
		        SUM(CASE WHEN status IN ('approved','live','success') THEN 1 ELSE 0 END),
		        SUM(CASE WHEN status IN ('failed','rejected') THEN 1 ELSE 0 END)
		 FROM deployments WHERE created_at >= ? GROUP BY 1 ORDER BY 1 ASC`, since,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var dm DailyDeployMetric
			if rows.Scan(&dm.Date, &dm.Succeeded, &dm.Failed) == nil {
				depDayMap[dm.Date] = dm
			}
		}
	}
	for i := days - 1; i >= 0; i-- {
		key := now.AddDate(0, 0, -i).Format("2006-01-02")
		dm, ok := depDayMap[key]
		if !ok {
			dm = DailyDeployMetric{Date: key}
		}
		out.DeploysByDay = append(out.DeploysByDay, dm)
	}

	if rows, err := d.conn.Query(
		`SELECT p.id, p.subdomain, COALESCE(p.project_type,'static'), p.status, p.scan_score,
		        COUNT(pv.id) AS pvs, COUNT(DISTINCT pv.visitor_hash) AS uvs
		 FROM projects p
		 LEFT JOIN pageviews pv ON pv.project_id = p.id AND pv.created_at >= ?
		 GROUP BY p.id
		 ORDER BY pvs DESC, p.id ASC
		 LIMIT 10`, since,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var r ProjectTrafficRow
			if rows.Scan(&r.ProjectID, &r.Subdomain, &r.ProjectType, &r.Status, &r.ScanScore, &r.Pageviews, &r.UniqueVisitors) == nil {
				out.TopProjects = append(out.TopProjects, r)
			}
		}
	}

	out.ByCountry = d.queryStatItems(`SELECT COALESCE(NULLIF(country,''),'XX'), COUNT(*) FROM pageviews WHERE created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 10`, since)
	out.ByDevice = d.queryStatItems(`SELECT COALESCE(NULLIF(device,''),'desktop'), COUNT(*) FROM pageviews WHERE created_at >= ? GROUP BY 1 ORDER BY 2 DESC`, since)
	out.ByBrowser = d.queryStatItems(`SELECT COALESCE(NULLIF(browser,''),'Unknown'), COUNT(*) FROM pageviews WHERE created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 8`, since)
	out.ByOS = d.queryStatItems(`SELECT COALESCE(NULLIF(os,''),'Unknown'), COUNT(*) FROM pageviews WHERE created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 8`, since)
	out.ByReferrer = d.queryStatItems(`SELECT COALESCE(NULLIF(referrer,''),'Direct'), COUNT(*) FROM pageviews WHERE created_at >= ? GROUP BY 1 ORDER BY 2 DESC LIMIT 10`, since)
	out.TopAuditActions = d.queryStatItems(`SELECT action, COUNT(*) FROM audit_log WHERE created_at >= ? GROUP BY action ORDER BY 2 DESC LIMIT 10`, since)

	return out, nil
}
