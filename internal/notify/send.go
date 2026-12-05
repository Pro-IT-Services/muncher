package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"muncher/internal/domain"
)

// Message is one thing to send. Email and Topic are the recipient's
// address on a personal channel.
type Message struct {
	Event string
	Title string
	Body  string
	Email string
	Topic string
}

// target is a channel ready to use: its settings and decrypted secret.
type target struct {
	ch     *domain.NotifyChannel
	cfg    Config
	secret string
}

// sendError says whether trying again can help.
type sendError struct {
	msg   string
	retry bool
}

func (e *sendError) Error() string { return e.msg }

func retryable(format string, a ...any) error {
	return &sendError{msg: fmt.Sprintf(format, a...), retry: true}
}

func final(format string, a ...any) error {
	return &sendError{msg: fmt.Sprintf(format, a...)}
}

// redact removes secrets from text that may be shown or logged. A secret
// that is a web address is hidden in pieces too (the token is in its path).
func redact(msg string, secrets ...string) string {
	for _, sec := range secrets {
		if len(sec) < 4 {
			continue
		}
		msg = strings.ReplaceAll(msg, sec, "[hidden]")
		if u, err := url.Parse(sec); err == nil && u.Path != "" {
			for _, part := range strings.Split(u.Path, "/") {
				if len(part) >= 8 {
					msg = strings.ReplaceAll(msg, part, "[hidden]")
				}
			}
		}
	}
	return msg
}

// target opens a channel's secret.
func (s *Service) target(c *domain.NotifyChannel) (*target, error) {
	cfg, err := parseConfig(c)
	if err != nil {
		return nil, final("the channel's settings are damaged; save it again")
	}
	t := &target{ch: c, cfg: cfg}
	if c.SecretEnc != "" {
		if s.Box == nil {
			return nil, final("the server cannot read stored secrets")
		}
		if t.secret, err = s.Box.Decrypt(c.SecretEnc); err != nil {
			return nil, final("the stored secret cannot be read; enter it again")
		}
	}
	return t, nil
}

// transmit sends one message over a channel. Errors are safe to show: they
// carry no secret and no address with a token in it.
func (s *Service) transmit(ctx context.Context, t *target, m Message) (err error) {
	defer func() {
		if err == nil {
			return
		}
		var se *sendError
		if errors.As(err, &se) {
			se.msg = redact(se.msg, t.secret)
		} else {
			err = &sendError{msg: redact(err.Error(), t.secret), retry: true}
		}
	}()
	switch t.ch.Kind {
	case domain.ChannelSMTP:
		return s.sendMail(ctx, t, m)
	case domain.ChannelNtfy:
		return s.sendNtfy(ctx, t, m)
	case domain.ChannelGotify:
		return s.sendGotify(ctx, t, m)
	case domain.ChannelDiscord:
		return s.sendDiscord(ctx, t, m)
	case domain.ChannelWebhook:
		return s.sendWebhook(ctx, t, m)
	}
	return final("unknown channel kind")
}

// ── HTTP channels ────────────────────────────────────────────────────────

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func (s *Service) post(ctx context.Context, t *target, rawURL string, header map[string]string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return final("the address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Muncher media server")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := HTTPClient(t.ch.AllowLocal, s.TLS).Do(req)
	if err != nil {
		err = plainError(err)
		if refused(err) {
			return final("%v", err)
		}
		return retryable("could not reach the server: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxReply))
	switch {
	case resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return retryable("the server answered HTTP %d", resp.StatusCode)
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return final("the server refused the token or key (HTTP %d)", resp.StatusCode)
	}
	return final("the server answered HTTP %d", resp.StatusCode)
}

func (s *Service) sendNtfy(ctx context.Context, t *target, m Message) error {
	if m.Topic == "" {
		return final("no ntfy topic")
	}
	b, _ := json.Marshal(map[string]any{"topic": m.Topic, "title": clip(m.Title, 250), "message": clip(orDash(m.Body), 4000)})
	h := map[string]string{}
	if t.secret != "" {
		h["Authorization"] = "Bearer " + t.secret
	}
	return s.post(ctx, t, t.cfg.URL, h, b)
}

func (s *Service) sendGotify(ctx context.Context, t *target, m Message) error {
	b, _ := json.Marshal(map[string]any{"title": clip(m.Title, 250), "message": clip(orDash(m.Body), 4000), "priority": 5})
	return s.post(ctx, t, t.cfg.URL+"/message", map[string]string{"X-Gotify-Key": t.secret}, b)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (s *Service) sendDiscord(ctx context.Context, t *target, m Message) error {
	text := "**" + escapeDiscord(clip(m.Title, 250)) + "**"
	if m.Body != "" {
		text += "\n" + escapeDiscord(clip(m.Body, 1500))
	}
	// parse: [] keeps @everyone and @here in a title from pinging anyone.
	b, _ := json.Marshal(map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}})
	return s.post(ctx, t, t.secret, nil, b)
}

// escapeDiscord takes the meaning out of Markdown that makes links, masked
// links, headings and lists, and out of mentions (a zero-width space after @).
func escapeDiscord(s string) string {
	r := strings.NewReplacer("@", "@\u200b", "\\", `\\`, "*", `\*`, "_", `\_`, "`", "'", "~", `\~`, "|", `\|`,
		">", `\>`, "<", `\<`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "#", `\#`, "-", `\-`, "://", ":\u200b//")
	return r.Replace(s)
}

// WebhookBody is what a webhook channel receives.
type WebhookBody struct {
	Event  string    `json:"event"`
	SentAt time.Time `json:"sentAt"`
	Title  string    `json:"title"`
	Body   string    `json:"body,omitempty"`
}

// Sign returns the X-Muncher-Signature value for body: "sha256=" and the
// hex HMAC-SHA256 under the secret, as for the request webhook.
func Sign(secret string, body []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(body)
	return "sha256=" + hex.EncodeToString(h.Sum(nil))
}

func (s *Service) sendWebhook(ctx context.Context, t *target, m Message) error {
	b, _ := json.Marshal(WebhookBody{Event: m.Event, SentAt: time.Now().UTC(), Title: m.Title, Body: m.Body})
	h := map[string]string{}
	if t.secret != "" {
		h["X-Muncher-Signature"] = Sign(t.secret, b)
	}
	return s.post(ctx, t, t.cfg.URL, h, b)
}

// ── e-mail ───────────────────────────────────────────────────────────────

// headerText makes a value safe for a mail header: no line breaks or other
// control characters, so a title cannot add headers.
func headerText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s))
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// buildMail makes the message: plain text and an HTML version in which
// everything from titles and bodies is escaped.
func buildMail(from mail.Address, to string, m Message, now time.Time) ([]byte, error) {
	rcpt, err := mail.ParseAddress(to)
	if err != nil || rcpt.Name != "" || strings.ContainsAny(to, "\r\n") {
		return nil, final("the recipient's e-mail address is not valid")
	}
	from.Name = headerText(from.Name)
	domainPart := from.Address[strings.LastIndex(from.Address, "@")+1:]
	subject := clip(headerText(m.Title), 200)
	if subject == "" {
		subject = "Muncher"
	}
	var buf bytes.Buffer
	hdr := func(k, v string) { buf.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from.String())
	hdr("To", (&mail.Address{Address: rcpt.Address}).String())
	hdr("Subject", mime.QEncoding.Encode("utf-8", subject))
	hdr("Date", now.UTC().Format(time.RFC1123Z))
	hdr("Message-ID", "<"+randomHex(12)+"@"+domainPart+">")
	hdr("MIME-Version", "1.0")
	hdr("Auto-Submitted", "auto-generated")
	mw := multipart.NewWriter(&buf)
	hdr("Content-Type", `multipart/alternative; boundary="`+mw.Boundary()+`"`)
	buf.WriteString("\r\n")
	body := clip(m.Body, 4000)
	text := m.Title
	if body != "" {
		text += "\n\n" + body
	}
	text += "\n\n-- \nSent by Muncher. Change what you get under Account, Notifications.\n"
	htmlBody := "<!doctype html><html><body><h2>" + html.EscapeString(m.Title) + "</h2>"
	if body != "" {
		htmlBody += "<p>" + strings.ReplaceAll(html.EscapeString(body), "\n", "<br>") + "</p>"
	}
	htmlBody += `<hr><p style="color:#666;font-size:12px">Sent by Muncher. Change what you get under Account, Notifications.</p></body></html>`
	for _, part := range []struct{ typ, body string }{{"text/plain", text}, {"text/html", htmlBody}} {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", part.typ+"; charset=utf-8")
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err := mw.CreatePart(h)
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		_, _ = qp.Write([]byte(crlf(part.body)))
		_ = qp.Close()
	}
	_ = mw.Close()
	return buf.Bytes(), nil
}

func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

func (s *Service) tlsConfig(host string) *tls.Config {
	c := &tls.Config{MinVersion: tls.VersionTLS12}
	if s.TLS != nil {
		c = s.TLS.Clone()
	}
	c.ServerName = host
	return c
}

const mailTimeout = 30 * time.Second

func (s *Service) sendMail(ctx context.Context, t *target, m Message) error {
	from := mail.Address{Name: t.cfg.FromName, Address: t.cfg.From}
	msg, err := buildMail(from, m.Email, m, time.Now())
	if err != nil {
		return err
	}
	rcpt, _ := mail.ParseAddress(m.Email)
	addr := net.JoinHostPort(t.cfg.Host, strconv.Itoa(t.cfg.Port))
	conn, err := Dialer(t.ch.AllowLocal).DialContext(ctx, "tcp", addr)
	if err != nil {
		err = plainError(err)
		if refused(err) {
			return final("%v", err)
		}
		return retryable("could not reach the mail server: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(mailTimeout))
	if t.cfg.Security == "tls" {
		tc := tls.Client(conn, s.tlsConfig(t.cfg.Host))
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return retryable("secure connection to the mail server failed: %v", err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, t.cfg.Host)
	if err != nil {
		conn.Close()
		return retryable("the mail server did not greet us: %v", smtpText(err))
	}
	defer c.Close()
	if t.cfg.Security == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return final("the mail server does not offer STARTTLS; choose another security setting")
		}
		if err := c.StartTLS(s.tlsConfig(t.cfg.Host)); err != nil {
			return retryable("secure connection to the mail server failed: %v", err)
		}
	}
	if t.cfg.User != "" {
		if err := c.Auth(smtp.PlainAuth("", t.cfg.User, t.secret, t.cfg.Host)); err != nil {
			return smtpFail("the mail server refused the sign-in", err)
		}
	}
	if err := c.Mail(t.cfg.From); err != nil {
		return smtpFail("the mail server refused the sender", err)
	}
	if err := c.Rcpt(rcpt.Address); err != nil {
		return smtpFail("the mail server refused the recipient", err)
	}
	w, err := c.Data()
	if err != nil {
		return smtpFail("the mail server refused the message", err)
	}
	if _, err := w.Write(msg); err != nil {
		return retryable("sending failed: %v", smtpText(err))
	}
	if err := w.Close(); err != nil {
		return smtpFail("the mail server did not accept the message", err)
	}
	_ = c.Quit()
	return nil
}

func smtpText(err error) string {
	var te *textproto.Error
	if errors.As(err, &te) {
		return fmt.Sprintf("%d %s", te.Code, headerText(clip(te.Msg, 120)))
	}
	return headerText(clip(err.Error(), 160))
}

// smtpFail: 4xx answers are temporary, 5xx are not.
func smtpFail(what string, err error) error {
	var te *textproto.Error
	if errors.As(err, &te) && te.Code >= 500 {
		return final("%s (%s)", what, smtpText(err))
	}
	return retryable("%s (%s)", what, smtpText(err))
}
