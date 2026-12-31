package store

import (
	"crypto/rand"
	"errors"
	"fmt"
)

// Sentinel errors returned by the store. Callers compare with errors.Is.
var (
	ErrNotFound = errors.New("store: not found")
	ErrConflict = errors.New("store: conflict")
	ErrInvalid  = errors.New("store: invalid argument")
)

// Event types mirror Umami's EVENT_TYPE constants. Only page views, custom
// events and performance events are produced by the collector today; the
// other values are reserved so the schema stays compatible if we add link and
// pixel tracking later.
const (
	EventTypePageView    = 1
	EventTypeCustom      = 2
	EventTypeLink        = 3
	EventTypePixel       = 4
	EventTypePerformance = 5
)

// Website is a tracked property. The ID doubles as the tracker's
// data-website-id attribute; Domain is the fallback identifier when the
// snippet omits that attribute.
type Website struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Domain    string `json:"domain"`
	Timezone  string `json:"timezone"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	DeletedAt *int64 `json:"deletedAt,omitempty"`
}

// WebsiteUpdate carries optional fields for a partial update.
type WebsiteUpdate struct {
	Name     *string
	Domain   *string
	Timezone *string
}

// User is a dashboard account. Trickle ships with a single admin by default,
// but the role column leaves room for more.
type User struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	PasswordHash       string `json:"-"`
	Role               string `json:"role"`
	MustChangePassword bool   `json:"mustChangePassword"`
	CreatedAt          int64  `json:"createdAt"`
	UpdatedAt          int64  `json:"updatedAt"`
}

// AuthSession is a server-side dashboard login session. The signed cookie
// carries its ID; a request is authenticated only while the row exists, is
// unrevoked and has not expired. Persisting it in SQLite makes logout and
// sign-out-everywhere survive restarts.
type AuthSession struct {
	ID        string
	UserID    string
	CreatedAt int64
	ExpiresAt int64
	RevokedAt *int64
}

// Session identifies a unique visitor. It is inserted once and never updated
// on the hot path; visitor counts are COUNT(DISTINCT session_id) over events.
type Session struct {
	ID         string `json:"id"`
	WebsiteID  string `json:"websiteId"`
	Browser    string `json:"browser"`
	OS         string `json:"os"`
	Device     string `json:"device"`
	Screen     string `json:"screen"`
	Language   string `json:"language"`
	Country    string `json:"country"`
	Region     string `json:"region"`
	City       string `json:"city"`
	DistinctID string `json:"distinctId"`
	Props      string `json:"props"`
	CreatedAt  int64  `json:"createdAt"`
}

// Event is a single page view, custom event or performance sample.
type Event struct {
	ID             int64  `json:"id"`
	WebsiteID      string `json:"websiteId"`
	SessionID      string `json:"sessionId"`
	VisitID        string `json:"visitId"`
	CreatedAt      int64  `json:"createdAt"`
	EventType      int    `json:"eventType"`
	URLPath        string `json:"urlPath"`
	URLQuery       string `json:"urlQuery"`
	PageTitle      string `json:"pageTitle"`
	Hostname       string `json:"hostname"`
	ReferrerPath   string `json:"referrerPath"`
	ReferrerDomain string `json:"referrerDomain"`
	UTMSource      string `json:"utmSource"`
	UTMMedium      string `json:"utmMedium"`
	UTMCampaign    string `json:"utmCampaign"`
	UTMContent     string `json:"utmContent"`
	UTMTerm        string `json:"utmTerm"`
	// Ad click identifiers are derived from the original page URL and stored
	// for that event only. Entry attribution lives in the entry_* columns and
	// is not exposed; the JSON keys keep the canonical parameter names.
	Gclid     string   `json:"gclid"`
	Fbclid    string   `json:"fbclid"`
	Msclkid   string   `json:"msclkid"`
	Ttclid    string   `json:"ttclid"`
	LiFatID   string   `json:"li_fat_id"`
	Twclid    string   `json:"twclid"`
	EventName string   `json:"eventName"`
	Tag       string   `json:"tag"`
	Props     string   `json:"props"`
	LCP       *float64 `json:"lcp"`
	INP       *float64 `json:"inp"`
	CLS       *float64 `json:"cls"`
	FCP       *float64 `json:"fcp"`
	TTFB      *float64 `json:"ttfb"`
	// SourceKey is non-empty only for events created by an external import; it
	// makes repeated imports idempotent and is never exposed by the API.
	SourceKey string `json:"-"`
	// GoogSrc and OppRef are transient collection inputs used to derive AI
	// attribution. They are never stored as raw query values themselves.
	GoogSrc string `json:"-"`
	OppRef  string `json:"-"`
}

// NewID returns a random RFC 4122 version 4 UUID. Website IDs are exposed in
// tracking snippets, so they must be unguessable and stable.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing means the platform is broken; there is no
		// meaningful recovery for a server that needs to mint IDs.
		panic(fmt.Sprintf("store: crypto/rand: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
