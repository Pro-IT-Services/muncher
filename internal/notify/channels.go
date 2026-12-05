package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// ErrBadInput is a channel or choice the admin or person must correct; the
// message says how.
var ErrBadInput = errors.New("invalid input")

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadInput, fmt.Sprintf(format, a...))
}

// KindAnnouncement is an admin's message to people. The events people and
// admins can choose are the notification kinds, so whatever is stored for
// someone in the app can also be sent to them.
const KindAnnouncement = "announcement"

// PersonalEvents reach one person, by e-mail or ntfy (the two channels that
// have an address for each person). A person chooses which they want.
var PersonalEvents = []string{
	KindNewTitles, KindWatchlist, "request.approved", "request.declined", "request.available",
	"issue.comment", "issue.resolved", KindAnnouncement,
}

// AdminEvents are for admins only: server problems, new requests, reported
// issues and duplicates. They reach an admin's own e-mail or ntfy.
var AdminEvents = []string{KindProblem, KindAdminRequest, KindAdminIssue, KindAdminLibrary}

// SharedEvents are what a shared channel (Gotify, Discord, webhook) may
// carry. Everyone behind it hears the same thing, so it carries only faults
// of the server and announcements an admin wrote: never news about titles,
// requests or issues, which hold what people wrote.
var SharedEvents = []string{KindProblem, KindAnnouncement}

// Shared reports whether a channel kind has one destination for everyone.
func Shared(kind string) bool {
	switch kind {
	case domain.ChannelGotify, domain.ChannelDiscord, domain.ChannelWebhook:
		return true
	}
	return false
}

func knownKind(kind string) bool {
	switch kind {
	case domain.ChannelSMTP, domain.ChannelNtfy, domain.ChannelGotify, domain.ChannelDiscord, domain.ChannelWebhook:
		return true
	}
	return false
}

// Config is what a channel needs besides its secret.
type Config struct {
	URL      string `json:"url,omitempty"`      // ntfy, Gotify, webhook
	Host     string `json:"host,omitempty"`     // SMTP
	Port     int    `json:"port,omitempty"`     // SMTP
	Security string `json:"security,omitempty"` // SMTP: starttls, tls or none
	User     string `json:"user,omitempty"`     // SMTP
	From     string `json:"from,omitempty"`     // SMTP: the sender's address
	FromName string `json:"fromName,omitempty"` // SMTP: the sender's name
}

// ChannelInput is an admin's description of a channel. Secret nil keeps the
// stored one; "" removes it. The secret is the SMTP password, the ntfy or
// Gotify token, the Discord webhook address or the webhook's signing key.
type ChannelInput struct {
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	Config     Config   `json:"config"`
	Secret     *string  `json:"secret"`
	AllowLocal bool     `json:"allowLocal"`
	Enabled    *bool    `json:"enabled"`
	Events     []string `json:"events"`
}

// ChannelView is a channel as the API shows it: never the secret.
type ChannelView struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled"`
	Shared     bool       `json:"shared"`
	Config     Config     `json:"config"`
	HasSecret  bool       `json:"hasSecret"`
	AllowLocal bool       `json:"allowLocal"`
	Events     []string   `json:"events"`
	LastStatus string     `json:"lastStatus,omitempty"`
	LastAt     *time.Time `json:"lastAt,omitempty"`
}

// ViewOf converts a stored channel.
func ViewOf(c *domain.NotifyChannel) ChannelView {
	cfg, _ := parseConfig(c)
	return ChannelView{ID: c.ID, Kind: c.Kind, Name: c.Name, Enabled: c.Enabled, Shared: Shared(c.Kind), Config: cfg,
		HasSecret: c.SecretEnc != "", AllowLocal: c.AllowLocal, Events: channelEvents(c), LastStatus: c.LastStatus,
		LastAt: c.LastAt}
}

func parseConfig(c *domain.NotifyChannel) (Config, error) {
	var cfg Config
	err := json.Unmarshal([]byte(c.Config), &cfg)
	return cfg, err
}

func channelEvents(c *domain.NotifyChannel) []string {
	var ev []string
	if json.Unmarshal([]byte(c.Events), &ev) != nil {
		ev = nil
	}
	if len(ev) == 0 {
		return defaultEvents(c.Kind)
	}
	return ev
}

func defaultEvents(kind string) []string {
	return allowedEvents(kind)
}

func allowedEvents(kind string) []string {
	if Shared(kind) {
		return slices.Clone(SharedEvents)
	}
	return append(slices.Clone(PersonalEvents), AdminEvents...)
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// addressOf is what a stored secret is bound to: it goes to this address
// and nowhere else. The Discord webhook address is the secret itself.
func addressOf(kind string, cfg Config) string {
	switch kind {
	case domain.ChannelSMTP:
		return strings.ToLower(fmt.Sprintf("%s:%d/%s", cfg.Host, cfg.Port, cfg.Security))
	case domain.ChannelDiscord:
		return ""
	}
	return cfg.URL
}

func cleanLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// check validates and tidies an input (without secrets).
func (in *ChannelInput) check() error {
	in.Name = strings.TrimSpace(in.Name)
	if !knownKind(in.Kind) {
		return bad("kind must be smtp, ntfy, gotify, discord or webhook")
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 100 || cleanLine(in.Name, 100) != in.Name {
		return bad("give the channel a name of up to 100 characters")
	}
	cfg := in.Config
	switch in.Kind {
	case domain.ChannelSMTP:
		cfg.URL = ""
		cfg.Host = strings.TrimSpace(cfg.Host)
		if !hostRe.MatchString(cfg.Host) {
			return bad("enter the mail server's host name, without http:// or a port")
		}
		switch cfg.Security {
		case "starttls", "tls", "none":
		default:
			return bad("security must be starttls, tls or none")
		}
		if cfg.Port == 0 {
			cfg.Port = map[string]int{"starttls": 587, "tls": 465, "none": 25}[cfg.Security]
		}
		if cfg.Port < 1 || cfg.Port > 65535 {
			return bad("the port must be 1 to 65535")
		}
		cfg.User = cleanLine(cfg.User, 255)
		if cfg.Security == "none" && cfg.User != "" {
			return bad("a password is not sent over a connection without encryption: use starttls or tls")
		}
		a, err := mail.ParseAddress(strings.TrimSpace(cfg.From))
		if err != nil || a.Name != "" || strings.ContainsAny(cfg.From, "\r\n") {
			return bad("enter the sender's address as name@example.com")
		}
		cfg.From = a.Address
		cfg.FromName = cleanLine(cfg.FromName, 100)
		if ip, err := netip.ParseAddr(cfg.Host); err == nil {
			if err := CheckIP(ip, in.AllowLocal); err != nil {
				return bad("%v", err)
			}
		}
	case domain.ChannelDiscord:
		cfg = Config{}
	default: // ntfy, gotify, webhook
		u, err := CheckURL(cfg.URL, in.AllowLocal)
		if err != nil {
			return bad("%v", err)
		}
		cfg = Config{URL: u}
		if pu, err := url.Parse(u); err == nil {
			if ip, err := netip.ParseAddr(pu.Hostname()); err == nil {
				if err := CheckIP(ip, in.AllowLocal); err != nil {
					return bad("%v", err)
				}
			}
		}
	}
	in.Config = cfg
	allowed := allowedEvents(in.Kind)
	for _, e := range in.Events {
		if !slices.Contains(allowed, e) {
			return bad("%q cannot be sent over a %s channel", e, in.Kind)
		}
	}
	return nil
}

// CheckDiscordURL accepts only a Discord webhook address.
func CheckDiscordURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("paste the webhook address from Discord (https://discord.com/api/webhooks/...)")
	}
	h := strings.ToLower(u.Hostname())
	if h != "discord.com" && h != "discordapp.com" && !strings.HasSuffix(h, ".discord.com") && !strings.HasSuffix(h, ".discordapp.com") {
		return "", errors.New("the address must be on discord.com")
	}
	if u.Port() != "" || !strings.HasPrefix(u.Path, "/api/webhooks/") {
		return "", errors.New("paste the webhook address from Discord (https://discord.com/api/webhooks/...)")
	}
	return u.String(), nil
}

// SaveChannel creates (id "") or updates a channel.
func (s *Service) SaveChannel(ctx context.Context, id string, in ChannelInput) (*domain.NotifyChannel, error) {
	if s.Box == nil {
		return nil, errors.New("notifications cannot store secrets on this server")
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	c := &domain.NotifyChannel{Kind: in.Kind, Enabled: true}
	oldAddr := ""
	if id != "" {
		cur, err := s.Store.Channels().Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if cur.Kind != in.Kind {
			return nil, bad("the kind of a channel cannot change")
		}
		oldCfg, _ := parseConfig(cur)
		c, oldAddr = cur, addressOf(cur.Kind, oldCfg)
	}
	c.Name, c.AllowLocal = in.Name, in.AllowLocal
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.Secret == nil && id != "" && c.SecretEnc != "" && addressOf(in.Kind, in.Config) != oldAddr {
		// The stored secret goes only to the address it was entered for.
		return nil, bad("enter the password, token or key again when changing the address")
	}
	if in.Secret != nil {
		v := strings.TrimSpace(*in.Secret)
		if in.Kind == domain.ChannelDiscord && v != "" {
			var err error
			if v, err = CheckDiscordURL(v); err != nil {
				return nil, bad("%v", err)
			}
		}
		enc := ""
		if v != "" {
			var err error
			if enc, err = s.Box.Encrypt(v); err != nil {
				return nil, err
			}
		}
		c.SecretEnc = enc
	}
	switch in.Kind {
	case domain.ChannelGotify:
		if c.SecretEnc == "" {
			return nil, bad("enter the application token (in Gotify: Apps, then the token of the app)")
		}
	case domain.ChannelDiscord:
		if c.SecretEnc == "" {
			return nil, bad("paste the webhook address from Discord")
		}
	case domain.ChannelSMTP:
		if in.Config.User != "" && c.SecretEnc == "" {
			return nil, bad("enter the password for the mail account")
		}
	}
	cfg, _ := json.Marshal(in.Config)
	c.Config = string(cfg)
	ev := in.Events
	if len(ev) == 0 {
		ev = defaultEvents(in.Kind)
	}
	evJSON, _ := json.Marshal(ev)
	c.Events = string(evJSON)
	var err error
	if id == "" {
		err = s.Store.Channels().Insert(ctx, c)
	} else {
		err = s.Store.Channels().Update(ctx, c)
	}
	if err != nil {
		return nil, err
	}
	return s.Store.Channels().Get(ctx, c.ID)
}

// ── what each person chose ───────────────────────────────────────────────

// Prefs are one person's choices as the API shows them.
type Prefs struct {
	Email     string              `json:"email"`
	NtfyTopic string              `json:"ntfyTopic"`
	Routes    map[string][]string `json:"routes"` // event -> channel ids
}

// PersonChannel is a channel a person may route events to.
type PersonChannel struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	Events []string `json:"events"` // what the admin lets it carry
}

// PrefsView is Prefs with what can be chosen.
type PrefsView struct {
	Prefs
	Channels []PersonChannel `json:"channels"`
	Events   []string        `json:"events"` // events this person may choose
	// EmailVerified: the address has been confirmed with a code. Until then
	// nothing but the code itself is mailed to it.
	EmailVerified       bool `json:"emailVerified"`
	VerificationPending bool `json:"verificationPending"` // a code was sent and can still be used
}

var topicRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func eventsFor(u *domain.User) []string {
	ev := slices.Clone(PersonalEvents)
	if u.Role.IsAdmin() {
		ev = append(ev, AdminEvents...)
	}
	return ev
}

// LoadPrefs returns a person's choices and what they can choose from.
func (s *Service) LoadPrefs(ctx context.Context, u *domain.User) (*PrefsView, error) {
	v := &PrefsView{Prefs: Prefs{Routes: map[string][]string{}}, Channels: []PersonChannel{}, Events: eventsFor(u)}
	p, err := s.Store.Channels().Prefs(ctx, u.ID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return nil, err
	}
	if err == nil {
		v.Email, v.NtfyTopic = p.Email, p.NtfyTopic
		v.EmailVerified = p.EmailVerified && p.Email != ""
		v.VerificationPending = !p.EmailVerified && p.VerifyHash != "" && s.clock().Before(p.VerifyExpires)
		_ = json.Unmarshal([]byte(p.Routes), &v.Routes)
		if v.Routes == nil {
			v.Routes = map[string][]string{}
		}
	}
	list, err := s.Store.Channels().List(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.Enabled && !Shared(c.Kind) {
			v.Channels = append(v.Channels, PersonChannel{c.ID, c.Kind, c.Name, channelEvents(c)})
		}
	}
	return v, nil
}

// SavePrefs stores a person's choices after checking them.
func (s *Service) SavePrefs(ctx context.Context, u *domain.User, in Prefs) (*PrefsView, error) {
	in.Email = strings.TrimSpace(in.Email)
	if in.Email != "" {
		a, err := mail.ParseAddress(in.Email)
		if err != nil || a.Name != "" || a.Address != in.Email || len(in.Email) > 254 || strings.ContainsAny(in.Email, "\r\n") {
			return nil, bad("enter your e-mail address as name@example.com")
		}
	}
	in.NtfyTopic = strings.TrimSpace(in.NtfyTopic)
	if in.NtfyTopic != "" && !topicRe.MatchString(in.NtfyTopic) {
		return nil, bad("a topic is 1 to 64 letters, digits, - or _")
	}
	chans, err := s.Store.Channels().List(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, c := range chans {
		if !Shared(c.Kind) {
			known[c.ID] = true
		}
	}
	allowed := eventsFor(u)
	routes := map[string][]string{}
	for ev, ids := range in.Routes {
		if !slices.Contains(allowed, ev) {
			return nil, bad("%q is not an event you can receive", ev)
		}
		for _, id := range ids {
			if !known[id] {
				return nil, bad("unknown channel")
			}
			if !slices.Contains(routes[ev], id) {
				routes[ev] = append(routes[ev], id)
			}
		}
	}
	rj, _ := json.Marshal(routes)
	if err := s.savePrefs(ctx, &domain.NotifyPrefs{UserID: u.ID, Email: in.Email, NtfyTopic: in.NtfyTopic, Routes: string(rj)}); err != nil {
		return nil, err
	}
	return s.LoadPrefs(ctx, u)
}

// savePrefs keeps what the person cannot change by saving: whether the
// address is verified (only while it stays the same), the code in flight and
// the list of codes sent. A changed address is a new address: verification
// starts over, but changing it does not buy more codes.
func (s *Service) savePrefs(ctx context.Context, np *domain.NotifyPrefs) error {
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()
	old, err := s.Store.Channels().Prefs(ctx, np.UserID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return err
	}
	if err == nil {
		np.VerifySent = old.VerifySent
		if np.Email != "" && np.Email == old.Email {
			np.EmailVerified, np.VerifyHash, np.VerifyExpires, np.VerifyAttempts = old.EmailVerified, old.VerifyHash, old.VerifyExpires, old.VerifyAttempts
		}
	}
	return s.Store.Channels().SavePrefs(ctx, np)
}
