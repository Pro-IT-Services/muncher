package api

import (
	"errors"
	"net/http"
	"strings"

	"muncher/internal/db"
	"muncher/internal/notify"
)

// Outgoing notification channels are set up by admins; each person chooses
// what reaches them. Secrets are never part of an answer.

func (s *server) notifyError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such channel")
	case errors.Is(err, notify.ErrBadInput):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		s.internalError(w, what, err)
	}
}

func (s *server) listChannels(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Channels().List(r.Context())
	if err != nil {
		s.internalError(w, "list channels", err)
		return
	}
	out := make([]notify.ChannelView, len(list))
	for i, c := range list {
		out[i] = notify.ViewOf(c)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) saveChannel(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in notify.ChannelInput
		if !decodeJSON(w, r, &in) {
			return
		}
		id := ""
		if !create {
			id = r.PathValue("id")
		}
		c, err := s.Notify.SaveChannel(r.Context(), id, in)
		if err != nil {
			s.notifyError(w, "save channel", err)
			return
		}
		p := principal(r)
		s.Activity.Add(r.Context(), p.User.ID, "info", "settings.notify", "Notification channel "+c.Name+" saved by "+p.User.Username, nil)
		code := http.StatusOK
		if create {
			code = http.StatusCreated
		}
		writeJSON(w, code, notify.ViewOf(c))
	}
}

func (s *server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Channels().Delete(r.Context(), r.PathValue("id")); err != nil {
		s.notifyError(w, "delete channel", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.notify", "Notification channel removed by "+p.User.Username, nil)
	w.WriteHeader(http.StatusNoContent)
}

// testChannel sends a test message now and reports the answer. The error
// text is the redacted one from the sender: no secret, no address with a token.
func (s *server) testChannel(w http.ResponseWriter, r *http.Request) {
	err := s.Notify.TestChannel(r.Context(), r.PathValue("id"), principal(r).User)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case errors.Is(err, db.ErrNotFound), errors.Is(err, notify.ErrBadInput):
		s.notifyError(w, "test channel", err)
	default:
		writeError(w, http.StatusBadGateway, "send_failed", err.Error())
	}
}

func (s *server) announce(w http.ResponseWriter, r *http.Request) {
	var in notify.AnnounceInput
	if !decodeJSON(w, r, &in) {
		return
	}
	res, err := s.Notify.Announce(r.Context(), in)
	if err != nil {
		s.notifyError(w, "announce", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "notify.announcement", "Announcement sent by "+p.User.Username+": "+in.Title, nil)
	writeJSON(w, http.StatusAccepted, res)
}

func (s *server) getNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	v, err := s.Notify.LoadPrefs(r.Context(), principal(r).User)
	if err != nil {
		s.internalError(w, "notify prefs", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) putNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	var in notify.Prefs
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.Notify.SavePrefs(r.Context(), principal(r).User, in)
	if err != nil {
		s.notifyError(w, "save notify prefs", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// sendNotifyCode mails a verification code to the person's saved address.
func (s *server) sendNotifyCode(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	if err := s.Notify.SendVerification(r.Context(), u); err != nil {
		s.notifyError(w, "send e-mail code", err)
		return
	}
	s.notifyPrefsReply(w, r)
}

// confirmNotifyCode checks the code the person typed.
func (s *server) confirmNotifyCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.Notify.ConfirmVerification(r.Context(), principal(r).User, strings.TrimSpace(in.Code)); err != nil {
		s.notifyError(w, "check e-mail code", err)
		return
	}
	s.notifyPrefsReply(w, r)
}

func (s *server) notifyPrefsReply(w http.ResponseWriter, r *http.Request) {
	v, err := s.Notify.LoadPrefs(r.Context(), principal(r).User)
	if err != nil {
		s.internalError(w, "notify prefs", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
