package fulfil

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Webhook posts approved requests as JSON to any URL. With a secret, the
// body is signed: X-Muncher-Signature is "sha256=" and the hex HMAC-SHA256
// of the body under the secret, so the receiver can check it came from us.
type Webhook struct {
	URL    string
	Secret string
	http   *http.Client
}

// WebhookBody is what a webhook receives.
type WebhookBody struct {
	Event   string    `json:"event"` // request.approved, or test
	SentAt  time.Time `json:"sentAt"`
	Request *Request  `json:"request,omitempty"`
}

func (w *Webhook) post(ctx context.Context, body WebhookBody) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Muncher media server")
	if w.Secret != "" {
		req.Header.Set("X-Muncher-Signature", Sign(w.Secret, b))
	}
	resp, err := w.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("could not reach the webhook: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the webhook answered HTTP %d", resp.StatusCode)
	}
	return nil
}

// Sign returns the X-Muncher-Signature value for body.
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func (w *Webhook) Info(ctx context.Context) (*Info, error) {
	if err := w.post(ctx, WebhookBody{Event: "test", SentAt: time.Now().UTC()}); err != nil {
		return nil, err
	}
	return &Info{Version: "Webhook", QualityProfiles: []Choice{}, RootFolders: []Choice{}, Tags: []Choice{}}, nil
}

func (w *Webhook) Send(ctx context.Context, r Request, _ Options) (string, string, error) {
	if err := w.post(ctx, WebhookBody{Event: "request.approved", SentAt: time.Now().UTC(), Request: &r}); err != nil {
		return "", "", err
	}
	return "", "Sent to the webhook", nil
}

// Status: a webhook tells us nothing afterwards; the library scan closes the loop.
func (w *Webhook) Status(context.Context, string, Request) (Status, error) {
	return Status{State: "sent", Detail: "Sent to the webhook"}, nil
}
