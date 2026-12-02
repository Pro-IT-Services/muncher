package domain

import "time"

// Request media types, statuses and fulfilment states.
const (
	MediaMovie = "movie"
	MediaShow  = "show"

	RequestPending    = "pending"
	RequestApproved   = "approved"
	RequestDeclined   = "declined"
	RequestProcessing = "processing"
	RequestPartial    = "partial"
	RequestAvailable  = "available"
	RequestFailed     = "failed"

	TargetRadarr  = "radarr"
	TargetSonarr  = "sonarr"
	TargetWebhook = "webhook"

	FulfilSent        = "sent"
	FulfilFailed      = "failed"
	FulfilDownloading = "downloading"
	FulfilDownloaded  = "downloaded"
	FulfilMissing     = "missing"
)

// RequestOpen reports whether a request still waits for something to happen
// (it is neither finished nor turned down).
func RequestOpen(status string) bool {
	switch status {
	case RequestPending, RequestApproved, RequestProcessing, RequestPartial, RequestFailed:
		return true
	}
	return false
}

// Request is a user's request for a movie or for seasons of a show.
type Request struct {
	ID            string
	RequestedBy   string
	MediaType     string
	TmdbID        int
	TvdbID        *int
	ImdbID        string
	Title         string
	Year          *int
	PosterPath    string
	Is4K          bool
	Status        string
	Note          string
	DecidedBy     string
	DecidedAt     *time.Time
	DeclineReason string
	TargetID      string
	TargetOptions string // JSON object
	ItemID        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	AvailableAt   *time.Time

	Seasons []RequestSeason // shows
	// Filled by list queries.
	RequesterName string
}

// RequestSeason is one requested season of a show.
type RequestSeason struct {
	Number int
	Status string
}

// RequestFilter narrows a request list.
type RequestFilter struct {
	UserID    string // only this user's requests
	Status    string // one status, "open" for every unfinished one, "" for all
	MediaType string
	TmdbID    int
	Limit     int
	Offset    int
}

// IssueFilter narrows an issue list.
type IssueFilter struct {
	Status string // "" for all
	UserID string // reported by
	ItemID string // the item, or a show and its episodes
	Limit  int
	Offset int
}

// Fulfilment records one hand-over of a request to a target.
type Fulfilment struct {
	ID            string
	RequestID     string
	TargetID      string
	TargetName    string
	ExternalRef   string
	State         string
	Detail        string
	LastError     string
	CreatedAt     time.Time
	LastCheckedAt *time.Time
}

// FulfilTarget is a Radarr or Sonarr server, or a webhook, that receives
// approved requests.
type FulfilTarget struct {
	ID        string
	Kind      string
	Name      string
	BaseURL   string
	SecretEnc string
	Is4K      bool
	IsDefault bool
	Enabled   bool
	Options   string // JSON object
	CreatedAt time.Time
	UpdatedAt time.Time
}

// RequestRules are one user's exceptions to the default request rules. A
// nil field means "use the default".
type RequestRules struct {
	UserID      string
	CanRequest  *bool
	AutoApprove *bool
	Can4K       *bool
	MovieQuota  *int
	MovieDays   *int
	ShowQuota   *int
	ShowDays    *int
	UpdatedAt   time.Time
}

// Issue kinds and statuses.
const (
	IssueOpen     = "open"
	IssueResolved = "resolved"
)

// IssueKinds are the kinds of problem a user can report.
var IssueKinds = []string{"video", "audio", "subtitle", "metadata", "other"}

// Issue is a problem a user reported with a title.
type Issue struct {
	ID         string
	ItemID     string
	ReportedBy string
	Kind       string
	Body       string
	Status     string
	ResolvedBy string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	ResolvedAt *time.Time

	// Filled by list queries.
	ReporterName string
	ItemTitle    string
	ItemKind     ItemKind
	ShowTitle    string // episodes and seasons
	Comments     int
}

// IssueComment is one reply in an issue's conversation.
type IssueComment struct {
	ID        string
	IssueID   string
	UserID    string
	UserName  string
	Body      string
	CreatedAt time.Time
}

// Rating sources.
const (
	RatingIMDb           = "imdb"
	RatingRottenTomatoes = "rotten_tomatoes"
	RatingMetacritic     = "metacritic"
)

// Rating is a score from another site.
type Rating struct {
	Source string
	Value  float64 // imdb 0-10, the others 0-100
	Votes  *int
}

// LibraryMatch is a catalogue item found by provider id, for requests.
type LibraryMatch struct {
	ItemID    string
	LibraryID string
	Available bool
	MaxHeight int // tallest version, to tell 4K copies apart
}
