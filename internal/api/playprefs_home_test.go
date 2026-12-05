package api

import (
	"net/http/httptest"
	"testing"

	"muncher/internal/domain"
)

// In a container, Docker can hand visitors from anywhere to Muncher from the
// bridge's private address. The quality ceiling must then treat them as away,
// as the e-book apps do, unless they connect over loopback.
func TestQualityCeilingInContainer(t *testing.T) {
	saved := inContainer
	t.Cleanup(func() { inContainer = saved })
	u := &domain.User{Role: domain.RoleUser, MaxQualityHome: "1080p", MaxQualityAway: "480p"}
	s := &server{}
	for _, c := range []struct {
		name      string
		container bool
		peer      string
		want      string
	}{
		{"bridge address outside a container is home", false, "172.17.0.1:5000", "1080p"},
		{"bridge address in a container is away", true, "172.17.0.1:5000", "480p"},
		{"loopback in a container is home", true, "127.0.0.1:5000", "1080p"},
		{"public address is away", false, "203.0.113.9:5000", "480p"},
	} {
		t.Run(c.name, func(t *testing.T) {
			inContainer = func() bool { return c.container }
			r := httptest.NewRequest("GET", "/api/v1/items/x/play", nil)
			r.RemoteAddr = c.peer
			_, _, _, ceiling, err := s.qualityFor(r, u, "", 0, 0)
			if err != nil || ceiling != c.want {
				t.Fatalf("ceiling = %q, %v; want %q", ceiling, err, c.want)
			}
			if got := ceilingFor(u, homeNetwork(r, inContainer())); got != c.want {
				t.Fatalf("ceilingFor = %q; want %q", got, c.want)
			}
		})
	}
}
