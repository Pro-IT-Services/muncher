//go:build !windows

package service

import (
	"strings"
	"testing"
)

func TestSystemdUnit(t *testing.T) {
	o := Options{Exe: "/opt/my apps/muncher", DataDir: "/srv/muncher data", User: "media", Listen: ":9000"}
	unit := SystemdUnit(o.Exe, o.User, o.args())
	for _, want := range []string{
		`ExecStart="/opt/my apps/muncher" serve --data-dir "/srv/muncher data" --listen :9000`,
		"User=media\n",
		"Group=media\n",
		"Restart=on-failure\n",
		"WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
}

func TestQuoteArgs(t *testing.T) {
	got := quoteArgs([]string{"/bin/m", `a"b`, `c\d`, "plain"})
	if want := `/bin/m "a\"b" "c\\d" plain`; got != want {
		t.Errorf("quoteArgs = %s, want %s", got, want)
	}
}
