package requests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"muncher/internal/domain"
	"muncher/internal/requests/fulfil"
)

// TargetInput is an admin's description of a target. Secret nil keeps the
// stored one; "" removes it.
type TargetInput struct {
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	BaseURL   string         `json:"baseUrl"`
	Secret    *string        `json:"apiKey"`
	Is4K      bool           `json:"is4k"`
	IsDefault bool           `json:"isDefault"`
	Enabled   *bool          `json:"enabled"`
	Options   fulfil.Options `json:"options"`
}

func (in *TargetInput) check() error {
	in.Name = strings.TrimSpace(in.Name)
	switch in.Kind {
	case domain.TargetRadarr, domain.TargetSonarr, domain.TargetWebhook:
	default:
		return fmt.Errorf("%w: kind must be radarr, sonarr or webhook", ErrBadInput)
	}
	if in.Name == "" || len(in.Name) > 100 {
		return fmt.Errorf("%w: give the target a name of up to 100 characters", ErrBadInput)
	}
	u, err := fulfil.CheckURL(in.BaseURL)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadInput, err)
	}
	in.BaseURL = u
	if in.Secret != nil {
		v := strings.TrimSpace(*in.Secret)
		in.Secret = &v
	}
	if in.Kind == domain.TargetWebhook && in.Is4K {
		return fmt.Errorf("%w: a webhook gets every request; 4K applies to Radarr and Sonarr", ErrBadInput)
	}
	switch in.Options.MinimumAvailability {
	case "", "announced", "inCinemas", "released":
	default:
		return fmt.Errorf("%w: minimum availability must be announced, inCinemas or released", ErrBadInput)
	}
	switch in.Options.SeriesType {
	case "", "standard", "daily", "anime":
	default:
		return fmt.Errorf("%w: series type must be standard, daily or anime", ErrBadInput)
	}
	return nil
}

// SaveTarget creates (id "") or updates a target.
func (s *Service) SaveTarget(ctx context.Context, id string, in TargetInput) (*domain.FulfilTarget, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	t := &domain.FulfilTarget{Kind: in.Kind, Enabled: true}
	oldURL := ""
	if id != "" {
		cur, err := s.Store.Requests().GetTarget(ctx, id)
		if err != nil {
			return nil, err
		}
		if cur.Kind != in.Kind {
			return nil, fmt.Errorf("%w: the kind of a target cannot change", ErrBadInput)
		}
		t, oldURL = cur, cur.BaseURL
	}
	t.Name, t.BaseURL, t.Is4K, t.IsDefault = in.Name, in.BaseURL, in.Is4K, in.IsDefault
	if in.Enabled != nil {
		t.Enabled = *in.Enabled
	}
	if in.Secret == nil && id != "" && in.BaseURL != oldURL && t.SecretEnc != "" && t.Kind != domain.TargetWebhook {
		// The stored key goes only to the address it was entered for.
		return nil, fmt.Errorf("%w: enter the API key again when changing the address", ErrBadInput)
	}
	if in.Secret != nil {
		enc := ""
		if *in.Secret != "" {
			var err error
			if enc, err = s.Box.Encrypt(*in.Secret); err != nil {
				return nil, err
			}
		}
		t.SecretEnc = enc
	}
	if t.Kind != domain.TargetWebhook && t.SecretEnc == "" {
		return nil, fmt.Errorf("%w: enter the API key (Settings, General in %s)", ErrBadInput, kindName(t.Kind))
	}
	b, _ := json.Marshal(in.Options)
	t.Options = string(b)
	var err error
	if id == "" {
		err = s.Store.Requests().InsertTarget(ctx, t)
	} else {
		err = s.Store.Requests().UpdateTarget(ctx, t)
	}
	if err != nil {
		return nil, err
	}
	return s.Store.Requests().GetTarget(ctx, t.ID)
}

func kindName(k string) string {
	switch k {
	case domain.TargetRadarr:
		return "Radarr"
	case domain.TargetSonarr:
		return "Sonarr"
	}
	return "the webhook"
}

// TestTarget connects to a target described by in (using the stored secret
// of target id when in has none) and lists what can be chosen on it.
func (s *Service) TestTarget(ctx context.Context, id string, in TargetInput) (*fulfil.Info, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	secret := ""
	switch {
	case in.Secret != nil:
		secret = *in.Secret
	case id != "":
		t, err := s.Store.Requests().GetTarget(ctx, id)
		if err != nil {
			return nil, err
		}
		// A stored secret is only ever sent to the address it was entered
		// for, so testing cannot hand it to another server.
		if t.BaseURL != in.BaseURL || t.Kind != in.Kind {
			return nil, fmt.Errorf("%w: enter the key again to test a different address", ErrBadInput)
		}
		cfg, _, err := s.TargetConfig(t)
		if err != nil {
			return nil, err
		}
		secret = cfg.Secret
	}
	tg, err := fulfil.New(fulfil.Config{Kind: in.Kind, BaseURL: in.BaseURL, Secret: secret})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadInput, err)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return tg.Info(cctx)
}

// TargetError reports whether err came from a target that could not be
// reached or refused us; its message is meant for the admin.
func TargetError(err error) bool {
	if errors.Is(err, fulfil.ErrAuth) || errors.Is(err, fulfil.ErrNotFound) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "could not reach") || strings.Contains(msg, "answered HTTP") ||
		strings.Contains(msg, "unexpected answer")
}
