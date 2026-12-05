package domain

import "time"

// Channel kinds.
const (
	ChannelSMTP    = "smtp"
	ChannelNtfy    = "ntfy"
	ChannelGotify  = "gotify"
	ChannelDiscord = "discord"
	ChannelWebhook = "webhook"
)

// NotifyChannel is a way out of the server for notifications, set up by an
// admin. Config holds the address and options as JSON; SecretEnc is the
// encrypted password, token, webhook address or signing key.
type NotifyChannel struct {
	ID         string
	Kind       string
	Name       string
	Enabled    bool
	Config     string
	SecretEnc  string
	AllowLocal bool
	Events     string // JSON array
	LastStatus string
	LastAt     *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// NotifyPrefs are one person's outgoing notification choices: where to
// reach them and which events go to which channels (Routes is JSON, event to
// channel ids).
type NotifyPrefs struct {
	UserID    string
	Email     string
	NtfyTopic string
	Routes    string
	UpdatedAt time.Time
	// EmailVerified: the address was confirmed with a code; until then no mail goes to it.
	EmailVerified  bool
	VerifyHash     string // SHA-256 of the code sent, never the code
	VerifyExpires  time.Time
	VerifyAttempts int
	VerifySent     string // JSON array of the times (ms) codes were sent
}
