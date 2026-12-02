package requests

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Settings keys.
const (
	keySettings  = "requests.settings"
	keyHookToken = "requests.hook_token" // encrypted
)

// Settings are the server-wide request rules. Admins and the owner can
// always request, in 4K too, and their requests are approved at once.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Quotas for users: requests (movies) or seasons (shows) per number of
	// days. A quota of 0 is unlimited.
	MovieQuota int `json:"movieQuota"`
	MovieDays  int `json:"movieDays"`
	ShowQuota  int `json:"showQuota"`
	ShowDays   int `json:"showDays"`
	// AutoApproveUsers approves users' requests without an admin.
	AutoApproveUsers bool `json:"autoApproveUsers"`
	// ChildrenCanRequest lets child accounts request (TMDb lists are not
	// filtered by age, so this is off by default).
	ChildrenCanRequest bool `json:"childrenCanRequest"`
	UsersCan4K         bool `json:"usersCan4k"`
}

// DefaultSettings are used until an admin changes them.
func DefaultSettings() Settings {
	return Settings{Enabled: true, MovieDays: 7, ShowDays: 7}
}

// Validate checks the numbers.
func (s Settings) Validate() error {
	for _, n := range []int{s.MovieQuota, s.ShowQuota} {
		if n < 0 || n > 1000 {
			return errors.New("quotas must be 0 (unlimited) to 1000")
		}
	}
	for _, n := range []int{s.MovieDays, s.ShowDays} {
		if n < 1 || n > 365 {
			return errors.New("quota periods must be 1 to 365 days")
		}
	}
	return nil
}

// LoadSettings reads the request settings.
func (s *Service) LoadSettings(ctx context.Context) (Settings, error) {
	st := DefaultSettings()
	raw, err := s.Store.Settings().Get(ctx, keySettings)
	if errors.Is(err, db.ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return DefaultSettings(), nil
	}
	return st, nil
}

// SaveSettings stores the request settings.
func (s *Service) SaveSettings(ctx context.Context, st Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(st)
	return s.Store.Settings().Set(ctx, keySettings, string(b))
}

// HookToken returns the password Radarr and Sonarr use to tell Muncher about
// imports, creating it the first time.
func (s *Service) HookToken(ctx context.Context, rotate bool) (string, error) {
	if !rotate {
		raw, err := s.Store.Settings().Get(ctx, keyHookToken)
		if err == nil {
			var enc string
			if json.Unmarshal([]byte(raw), &enc) == nil {
				if tok, err := s.Box.Decrypt(enc); err == nil && tok != "" {
					return tok, nil
				}
			}
		} else if !errors.Is(err, db.ErrNotFound) {
			return "", err
		}
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(b)
	enc, err := s.Box.Encrypt(tok)
	if err != nil {
		return "", err
	}
	j, _ := json.Marshal(enc)
	return tok, s.Store.Settings().Set(ctx, keyHookToken, string(j))
}

// Limits are what one user may request right now.
type Limits struct {
	Enabled     bool `json:"enabled"`
	CanRequest  bool `json:"canRequest"`
	AutoApprove bool `json:"autoApprove"`
	Can4K       bool `json:"can4k"`
	MovieQuota  int  `json:"movieQuota"` // 0: unlimited
	MovieDays   int  `json:"movieDays"`
	MoviesUsed  int  `json:"moviesUsed"`
	ShowQuota   int  `json:"showQuota"`
	ShowDays    int  `json:"showDays"`
	SeasonsUsed int  `json:"seasonsUsed"`
	Movie4K     bool `json:"movie4k"` // a 4K target exists for movies
	Show4K      bool `json:"show4k"`
	Overrides   bool `json:"overrides"` // the user has their own rules
}

// Limits works out a user's rules: the defaults, their role and their own
// exceptions, with how much of each quota they have used.
func (s *Service) Limits(ctx context.Context, u *domain.User) (*Limits, error) {
	st, err := s.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	l := &Limits{Enabled: st.Enabled, CanRequest: u.Role != domain.RoleChild || st.ChildrenCanRequest,
		AutoApprove: st.AutoApproveUsers, Can4K: st.UsersCan4K,
		MovieQuota: st.MovieQuota, MovieDays: st.MovieDays, ShowQuota: st.ShowQuota, ShowDays: st.ShowDays}
	rules, err := s.Store.Requests().Rules(ctx, u.ID)
	switch {
	case err == nil:
		l.Overrides = true
		if rules.CanRequest != nil {
			l.CanRequest = *rules.CanRequest
		}
		if rules.AutoApprove != nil {
			l.AutoApprove = *rules.AutoApprove
		}
		if rules.Can4K != nil {
			l.Can4K = *rules.Can4K
		}
		if rules.MovieQuota != nil {
			l.MovieQuota = *rules.MovieQuota
		}
		if rules.MovieDays != nil {
			l.MovieDays = *rules.MovieDays
		}
		if rules.ShowQuota != nil {
			l.ShowQuota = *rules.ShowQuota
		}
		if rules.ShowDays != nil {
			l.ShowDays = *rules.ShowDays
		}
	case !errors.Is(err, db.ErrNotFound):
		return nil, err
	}
	if u.Role.IsAdmin() {
		l.CanRequest, l.AutoApprove, l.Can4K, l.MovieQuota, l.ShowQuota = true, true, true, 0, 0
	}
	if u.Disabled {
		l.CanRequest = false
	}
	now := db.Now()
	n, err := s.Store.Requests().CountMoviesSince(ctx, u.ID, now.AddDate(0, 0, -l.MovieDays))
	if err != nil {
		return nil, err
	}
	l.MoviesUsed = int(n)
	n, err = s.Store.Requests().CountSeasonsSince(ctx, u.ID, now.AddDate(0, 0, -l.ShowDays))
	if err != nil {
		return nil, err
	}
	l.SeasonsUsed = int(n)
	targets, err := s.Store.Requests().Targets(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if t.Enabled && t.Is4K {
			switch t.Kind {
			case domain.TargetRadarr:
				l.Movie4K = true
			case domain.TargetSonarr:
				l.Show4K = true
			}
		}
	}
	return l, nil
}
