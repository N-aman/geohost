package analytics

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"geohost/internal/db"
)

type EventInput struct {
	ProjectID      int64
	IP             string
	Path           string
	Referrer       string
	Country        string
	UserAgent      string
	AcceptLanguage string
}

type Collector struct {
	database  *db.DB
	events    chan db.PageviewEvent
	secretKey []byte
	wg        sync.WaitGroup
	quit      chan struct{}
}

func NewCollector(database *db.DB, bufferSize int, secret string) *Collector {
	if bufferSize <= 0 {
		bufferSize = 1000
	}
	key := []byte(secret)
	if len(key) == 0 {
		key = []byte("geohost-default-analytics-salt-2026")
	}

	c := &Collector{
		database:  database,
		events:    make(chan db.PageviewEvent, bufferSize),
		secretKey: key,
		quit:      make(chan struct{}),
	}
	c.wg.Add(1)
	go c.worker()
	return c
}

// Track classifies incoming traffic (real humans vs AI training bots vs AI search
// vs search engines vs social previews vs scrapers), extracts UTM/channel/locale,
// and buffers it asynchronously without blocking requests.
func (c *Collector) Track(in EventInput) {
	if in.ProjectID <= 0 {
		return
	}
	// Only count real page navigations; skip /api/* polling, /_next/* bundles, and static assets.
	if !IsTrackablePageviewPath(in.Path) {
		return
	}

	now := time.Now().UTC()
	visitorHash := c.hashVisitor(in.IP, in.UserAgent, in.ProjectID, now)
	cls := ClassifyTraffic(in.UserAgent, in.AcceptLanguage)
	utm := ExtractUTM(in.Path)
	device := classifyDevice(in.UserAgent)
	browser := classifyBrowser(in.UserAgent)
	osName := classifyOS(in.UserAgent)
	cleanedPath := cleanPath(in.Path)
	cleanRef := cleanReferrer(in.Referrer)
	channel := ClassifyChannel(cleanRef, utm.Medium)
	locale := ExtractPrimaryLocale(in.AcceptLanguage)
	country := in.Country
	if country == "" {
		country = "XX"
	}

	evt := db.PageviewEvent{
		ProjectID:    in.ProjectID,
		VisitorHash:  visitorHash,
		Path:         cleanedPath,
		Referrer:     cleanRef,
		Channel:      channel,
		UTMSource:    utm.Source,
		UTMMedium:    utm.Medium,
		UTMCampaign:  utm.Campaign,
		Country:      country,
		Locale:       locale,
		Device:       device,
		Browser:      browser,
		OS:           osName,
		TrafficClass: cls.TrafficClass,
		BotName:      cls.BotName,
		BotScore:     cls.BotScore,
		CreatedAt:    now,
	}

	select {
	case c.events <- evt:
	default:
		log.Println("analytics: buffer full under high load, dropping event")
	}
}

func (c *Collector) worker() {
	defer c.wg.Done()
	batch := make([]db.PageviewEvent, 0, 100)
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case evt := <-c.events:
			batch = append(batch, evt)
			if len(batch) >= 100 {
				c.flush(batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			if len(batch) > 0 {
				c.flush(batch)
				batch = batch[:0]
			}
		case <-c.quit:
			// Drain remaining events
			for {
				select {
				case evt := <-c.events:
					batch = append(batch, evt)
				default:
					if len(batch) > 0 {
						c.flush(batch)
					}
					return
				}
			}
		}
	}
}

func (c *Collector) flush(batch []db.PageviewEvent) {
	if len(batch) == 0 {
		return
	}
	if err := c.database.BatchRecordPageviews(batch); err != nil {
		log.Printf("analytics: error flushing batch of %d events: %v", len(batch), err)
	}
}

func (c *Collector) Close() {
	close(c.quit)
	c.wg.Wait()
}

// hashVisitor calculates a 16-character daily rotating HMAC-SHA256 hash.
func (c *Collector) hashVisitor(ip, ua string, projectID int64, t time.Time) string {
	dateStr := t.Format("2006-01-02")
	mac := hmac.New(sha256.New, c.secretKey)
	mac.Write([]byte(fmt.Sprintf("%s:%s:%s:%d", ip, ua, dateStr, projectID)))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum)[:16]
}

func classifyDevice(ua string) string {
	low := strings.ToLower(ua)
	if strings.Contains(low, "ipad") || strings.Contains(low, "tablet") {
		return "tablet"
	}
	if strings.Contains(low, "mobile") || strings.Contains(low, "android") || strings.Contains(low, "iphone") {
		return "mobile"
	}
	return "desktop"
}

func classifyBrowser(ua string) string {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "edg/") || strings.Contains(low, "edge/"):
		return "Edge"
	case strings.Contains(low, "opr/") || strings.Contains(low, "opera"):
		return "Opera"
	case strings.Contains(low, "firefox/") || strings.Contains(low, "fxios"):
		return "Firefox"
	case strings.Contains(low, "chrome/") || strings.Contains(low, "crios"):
		return "Chrome"
	case strings.Contains(low, "safari/") && !strings.Contains(low, "chrome"):
		return "Safari"
	case strings.Contains(low, "curl/") || strings.Contains(low, "wget/") || strings.Contains(low, "python"):
		return "CLI / API"
	default:
		return "Other"
	}
}

func classifyOS(ua string) string {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "iphone") || strings.Contains(low, "ipad") || strings.Contains(low, "ipod"):
		return "iOS"
	case strings.Contains(low, "android"):
		return "Android"
	case strings.Contains(low, "windows"):
		return "Windows"
	case strings.Contains(low, "mac os x") || strings.Contains(low, "macintosh"):
		return "macOS"
	case strings.Contains(low, "cros"):
		return "ChromeOS"
	case strings.Contains(low, "linux"):
		return "Linux"
	default:
		return "Other"
	}
}

func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	// Strip query parameters from path
	if idx := strings.Index(p, "?"); idx != -1 {
		p = p[:idx]
	}
	if len(p) > 100 {
		p = p[:100]
	}
	return p
}

func cleanReferrer(ref string) string {
	if ref == "" {
		return "Direct"
	}
	// Keep hostname only
	ref = strings.TrimPrefix(ref, "https://")
	ref = strings.TrimPrefix(ref, "http://")
	if idx := strings.Index(ref, "/"); idx != -1 {
		ref = ref[:idx]
	}
	if len(ref) > 60 {
		ref = ref[:60]
	}
	return ref
}

