package importer

import (
	"sort"

	"muncher/internal/domain"
)

// Report is what a run found and, after applying, what it wrote. It is kept
// with the run as JSON.
type Report struct {
	Source string `json:"source"`
	Label  string `json:"label"`
	// Types counts the titles the people's records name, per kind, and how
	// many of them were matched.
	Types map[string]*TypeCount `json:"types"`
	Users []*UserReport         `json:"users"`
	// Unmatched names titles that were not matched (at most 500), with why.
	Unmatched      []Unmatched `json:"unmatched"`
	UnmatchedTotal int         `json:"unmatchedTotal"`
	// Rules counts matched titles by the rule that matched them.
	Rules map[string]int `json:"rules"`
	// PlaylistsWithoutOwner counts source playlists left out because their
	// owner is not a known account.
	PlaylistsWithoutOwner int `json:"playlistsWithoutOwner,omitempty"`
}

// TypeCount is how many titles of a kind there were and were matched.
type TypeCount struct {
	Total   int `json:"total"`
	Matched int `json:"matched"`
}

// UserReport is one person on the source.
type UserReport struct {
	SourceID string `json:"sourceId"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled,omitempty"`
	// Suggested is the account with the same user name, if there is one.
	Suggested string `json:"suggestedUserId,omitempty"`
	// UserID is the account the person was imported into (after applying).
	UserID  string        `json:"userId,omitempty"`
	Found   Found         `json:"found"`
	Applied *AppliedCount `json:"applied,omitempty"`
}

// Found counts what a person has on the source.
type Found struct {
	Played     int `json:"played"`
	InProgress int `json:"inProgress"`
	Favorites  int `json:"favorites"`
	Ratings    int `json:"ratings"`
	Playlists  int `json:"playlists"`
	Entries    int `json:"playlistEntries"`
	Matched    int `json:"matched"`
	Unmatched  int `json:"unmatched"`
}

// AppliedCount counts what applying changed for a person.
type AppliedCount struct {
	Played           int `json:"played"`
	PlayCounts       int `json:"playCounts"`
	Positions        int `json:"positions"`
	Favorites        int `json:"favorites"`
	Ratings          int `json:"ratings"`
	Unchanged        int `json:"unchanged"`
	NotVisible       int `json:"notVisible"`
	PlaylistsCreated int `json:"playlistsCreated"`
	PlaylistsUpdated int `json:"playlistsUpdated"`
	EntriesAdded     int `json:"entriesAdded"`
	EntriesSkipped   int `json:"entriesSkipped"`
	PlaylistsSkipped int `json:"playlistsSkipped"`
}

// Unmatched is a title that was not matched.
type Unmatched struct {
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Show    string `json:"show,omitempty"`
	Year    int    `json:"year,omitempty"`
	Season  *int   `json:"season,omitempty"`
	Episode *int   `json:"episode,omitempty"`
	Reason  string `json:"reason"`
}

// account is what matching people needs of an account.
type account struct{ ID, Username string }

// preview matches everything a snapshot names and counts it.
func preview(kind string, snap *Snapshot, m *Matcher, accounts []account) *Report {
	r := &Report{Source: kind, Label: snap.Label, Types: map[string]*TypeCount{}, Rules: map[string]int{},
		Unmatched: []Unmatched{}, Users: []*UserReport{}}
	r.PlaylistsWithoutOwner = snap.Ownerless
	byName := map[string]string{}
	for _, a := range accounts {
		byName[domain.NormalizeUsername(a.Username)] = a.ID
	}
	seen := map[string]bool{}
	note := func(id string) Result {
		it := snap.Items[id]
		if it == nil {
			return Result{Reason: ReasonNoMatch}
		}
		res := m.Match(it, snap.Items)
		if seen[id] {
			return res
		}
		seen[id] = true
		k := string(it.Kind)
		if k == "" {
			k = "other"
		}
		tc := r.Types[k]
		if tc == nil {
			tc = &TypeCount{}
			r.Types[k] = tc
		}
		tc.Total++
		if res.ItemID != "" {
			tc.Matched++
			r.Rules[res.Rule]++
			return res
		}
		r.UnmatchedTotal++
		if len(r.Unmatched) < maxUnmatchedListed {
			u := Unmatched{Kind: k, Title: it.Title, Year: it.Year, Reason: res.Reason}
			if it.Kind == domain.ItemEpisode {
				u.Show = it.SeriesName
				if s := snap.Items[it.SeriesID]; s != nil && u.Show == "" {
					u.Show = s.Title
				}
				if it.HasNumbers {
					season, ep := it.Season, it.Episode
					u.Season, u.Episode = &season, &ep
				}
			}
			r.Unmatched = append(r.Unmatched, u)
		}
		return res
	}
	for _, u := range snap.Users {
		ur := &UserReport{SourceID: u.ID, Name: u.Name, Disabled: u.Disabled, Suggested: byName[domain.NormalizeUsername(u.Name)]}
		for _, st := range snap.States[u.ID] {
			if note(st.ItemID).ItemID != "" {
				ur.Found.Matched++
			} else {
				ur.Found.Unmatched++
			}
			if st.Played {
				ur.Found.Played++
			} else if st.PositionMs > 0 {
				ur.Found.InProgress++
			}
			if st.Favorite {
				ur.Found.Favorites++
			}
			if st.Rating != 0 {
				ur.Found.Ratings++
			}
		}
		for _, pl := range snap.Playlists[u.ID] {
			ur.Found.Playlists++
			ur.Found.Entries += len(pl.Items)
			for _, id := range pl.Items {
				note(id)
			}
		}
		r.Users = append(r.Users, ur)
	}
	sort.SliceStable(r.Unmatched, func(i, j int) bool {
		a, b := r.Unmatched[i], r.Unmatched[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Show != b.Show {
			return a.Show < b.Show
		}
		return a.Title < b.Title
	})
	return r
}
