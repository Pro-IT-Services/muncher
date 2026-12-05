package sso

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"muncher/internal/domain"
)

// Mapping turns the groups a provider says someone is in into the role and
// libraries of the account made for them at their first sign-in. It applies
// only then: later changes at the provider do not change the account.
type Mapping struct {
	// Claim is the ID token claim that lists the groups ("groups").
	Claim string `json:"claim"`
	// RequireGroup: only people in one of the rules' groups get an account.
	RequireGroup bool   `json:"requireGroup"`
	Rules        []Rule `json:"rules"`
	// What people in none of the groups get.
	DefaultRole         domain.Role `json:"defaultRole"`
	DefaultAllLibraries bool        `json:"defaultAllLibraries"`
	DefaultLibraries    []string    `json:"defaultLibraries"`
}

// Rule gives the members of a group a role and libraries.
type Rule struct {
	Group        string      `json:"group"`
	Role         domain.Role `json:"role"`
	AllLibraries bool        `json:"allLibraries"`
	Libraries    []string    `json:"libraries"`
}

// Grant is what a new account gets.
type Grant struct {
	Role         domain.Role
	AllLibraries bool
	Libraries    []string
}

const (
	maxRules     = 100
	maxGroups    = 500 // groups read from a token; more are ignored
	maxGroupName = 256
)

// ErrNotInGroup: the provider allows new accounts only for some groups, and
// this person is in none of them.
var ErrNotInGroup = errors.New("not in a group that may sign in here")

// DefaultMapping is what a new provider starts with: everyone is a user who
// sees every library.
func DefaultMapping() Mapping {
	return Mapping{Claim: "groups", DefaultRole: domain.RoleUser, DefaultAllLibraries: true, Rules: []Rule{}, DefaultLibraries: []string{}}
}

// ParseMapping reads a stored mapping; anything unreadable is the default.
func ParseMapping(raw string) Mapping {
	m := DefaultMapping()
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &m)
	}
	if m.Claim == "" {
		m.Claim = "groups"
	}
	if m.Rules == nil {
		m.Rules = []Rule{}
	}
	if m.DefaultLibraries == nil {
		m.DefaultLibraries = []string{}
	}
	return m
}

// Validate checks a mapping an admin entered. Roles are admin, user or
// child: no claim can make an owner, and admin only when allowAdmin is set.
// knownLibrary reports whether a library id exists.
func (m *Mapping) Validate(allowAdmin bool, knownLibrary func(string) bool) error {
	m.Claim = strings.TrimSpace(m.Claim)
	if m.Claim == "" {
		m.Claim = "groups"
	}
	if len(m.Claim) > 100 {
		return errors.New("the group claim's name is too long")
	}
	if len(m.Rules) > maxRules {
		return fmt.Errorf("at most %d group rules", maxRules)
	}
	check := func(role domain.Role, what string) error {
		switch role {
		case domain.RoleUser, domain.RoleChild:
			return nil
		case domain.RoleAdmin:
			if !allowAdmin {
				return fmt.Errorf("%s: groups may give the admin role only when that is allowed for the provider", what)
			}
			return nil
		case domain.RoleOwner:
			return fmt.Errorf("%s: there is only one owner; no group can make one", what)
		}
		return fmt.Errorf("%s: the role must be admin, user or child", what)
	}
	libs := func(ids []string, what string) ([]string, error) {
		out := []string{}
		for _, id := range ids {
			if !knownLibrary(id) {
				return nil, fmt.Errorf("%s: unknown library %s", what, id)
			}
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		return out, nil
	}
	if m.DefaultRole == "" {
		m.DefaultRole = domain.RoleUser
	}
	if m.DefaultRole == domain.RoleAdmin {
		return errors.New("people in no group cannot be made admins")
	}
	if err := check(m.DefaultRole, "default"); err != nil {
		return err
	}
	var err error
	if m.DefaultLibraries, err = libs(m.DefaultLibraries, "default"); err != nil {
		return err
	}
	if m.Rules == nil {
		m.Rules = []Rule{}
	}
	for i := range m.Rules {
		r := &m.Rules[i]
		r.Group = strings.TrimSpace(r.Group)
		if r.Group == "" || utf8.RuneCountInString(r.Group) > maxGroupName {
			return fmt.Errorf("rule %d: the group's name must be 1 to %d characters", i+1, maxGroupName)
		}
		if err := check(r.Role, "group "+r.Group); err != nil {
			return err
		}
		if r.Libraries, err = libs(r.Libraries, "group "+r.Group); err != nil {
			return err
		}
	}
	return nil
}

// GivesAdmin reports whether any rule makes admins.
func (m Mapping) GivesAdmin() bool {
	return slices.ContainsFunc(m.Rules, func(r Rule) bool { return r.Role == domain.RoleAdmin })
}

var rank = map[domain.Role]int{domain.RoleChild: 1, domain.RoleUser: 2, domain.RoleAdmin: 3}

// Resolve works out what a new account gets from the groups the provider
// named. The role is the strongest any matching rule gives, the libraries
// all those the matching rules give. A role that is not allowed (owner
// always, admin without allowAdmin) is never given, whatever is stored.
func (m Mapping) Resolve(groups []string, allowAdmin bool) (Grant, error) {
	g := Grant{}
	matched := false
	for _, r := range m.Rules {
		if !slices.Contains(groups, r.Group) {
			continue
		}
		if r.Role == domain.RoleOwner || (r.Role == domain.RoleAdmin && !allowAdmin) || rank[r.Role] == 0 {
			continue
		}
		matched = true
		if rank[r.Role] > rank[g.Role] {
			g.Role = r.Role
		}
		if r.AllLibraries {
			g.AllLibraries = true
		}
		for _, id := range r.Libraries {
			if !slices.Contains(g.Libraries, id) {
				g.Libraries = append(g.Libraries, id)
			}
		}
	}
	if !matched {
		if m.RequireGroup {
			return Grant{}, ErrNotInGroup
		}
		g.Role = m.DefaultRole
		if g.Role != domain.RoleChild {
			g.Role = domain.RoleUser // never admin or owner by default
		}
		g.AllLibraries = m.DefaultAllLibraries
		g.Libraries = slices.Clone(m.DefaultLibraries)
	}
	if g.Role.IsAdmin() || g.AllLibraries {
		g.AllLibraries, g.Libraries = true, nil
	}
	if g.Libraries == nil && !g.AllLibraries {
		g.Libraries = []string{}
	}
	return g, nil
}

// Groups reads a group claim: a list of strings, or one string. Other
// values (numbers, objects) are ignored, as are overlong names; at most
// maxGroups are kept.
func Groups(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		if one == "" || len(one) > maxGroupName {
			return nil
		}
		return []string{one}
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []string
	for _, item := range list {
		var s string
		if json.Unmarshal(item, &s) != nil || s == "" || len(s) > maxGroupName {
			continue
		}
		out = append(out, s)
		if len(out) == maxGroups {
			break
		}
	}
	return out
}
