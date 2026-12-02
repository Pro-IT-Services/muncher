package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/api"
	"muncher/internal/db"
)

const keyJellyfin = "jellyfin.settings"

// jellyfin runs the Jellyfin-compatible API on its own port, and answers
// Jellyfin apps that look for servers on the local network.
type jellyfin struct {
	store    db.Store
	log      *slog.Logger
	handler  http.Handler
	serverID string

	mu      sync.Mutex
	srv     *http.Server
	udp     net.PacketConn
	running string // address, when listening
	lastErr string
}

type jellyfinStored struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
}

// envAddress is MUNCHER_JELLYFIN_LISTEN: set, it turns the API on at that
// address whatever the settings say.
func (j *jellyfin) envAddress() string { return os.Getenv("MUNCHER_JELLYFIN_LISTEN") }

func (j *jellyfin) load(ctx context.Context) jellyfinStored {
	st := jellyfinStored{Port: 8096}
	if raw, err := j.store.Settings().Get(ctx, keyJellyfin); err == nil {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	if st.Port <= 0 || st.Port > 65535 {
		st.Port = 8096
	}
	return st
}

// Settings reports the stored choice and whether it is running.
func (j *jellyfin) Settings(ctx context.Context) (api.JellyfinSettings, error) {
	st := j.load(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	return api.JellyfinSettings{Enabled: st.Enabled || j.envAddress() != "", Port: st.Port, Address: j.running,
		Running: j.running != "", Error: j.lastErr, FromEnv: j.envAddress() != "", Version: api.JellyfinVersion}, nil
}

// Apply stores new settings and starts or stops the listener.
func (j *jellyfin) Apply(ctx context.Context, in api.JellyfinSettings) (api.JellyfinSettings, error) {
	if in.Port < 1 || in.Port > 65535 {
		return api.JellyfinSettings{}, errors.New("the port must be 1 to 65535")
	}
	b, _ := json.Marshal(jellyfinStored{Enabled: in.Enabled, Port: in.Port})
	if err := j.store.Settings().Set(ctx, keyJellyfin, string(b)); err != nil {
		return api.JellyfinSettings{}, err
	}
	j.start(ctx)
	return j.Settings(ctx)
}

// start (re)starts the listener from the settings.
func (j *jellyfin) start(ctx context.Context) {
	j.stop()
	addr := j.envAddress()
	if addr == "" {
		st := j.load(ctx)
		if !st.Enabled {
			return
		}
		addr = ":" + strconv.Itoa(st.Port)
	}
	ln, err := net.Listen("tcp", addr)
	j.mu.Lock()
	defer j.mu.Unlock()
	if err != nil {
		j.lastErr = "cannot listen on " + addr + ": " + err.Error()
		j.log.Warn("Jellyfin-compatible API not started", "addr", addr, "err", err)
		return
	}
	j.lastErr = ""
	j.running = ln.Addr().String()
	j.srv = &http.Server{Handler: j.handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second,
		MaxHeaderBytes: 64 << 10, ErrorLog: slog.NewLogLogger(j.log.Handler(), slog.LevelWarn)}
	go func(srv *http.Server) {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			j.log.Warn("Jellyfin-compatible API stopped", "err", err)
		}
	}(j.srv)
	j.log.Info("Jellyfin-compatible API listening", "addr", j.running)
	j.startDiscovery(ln.Addr().(*net.TCPAddr).Port)
}

func (j *jellyfin) stop() {
	j.mu.Lock()
	srv, udp := j.srv, j.udp
	j.srv, j.udp, j.running = nil, nil, ""
	j.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if udp != nil {
		_ = udp.Close()
	}
}

// startDiscovery answers "who is JellyfinServer?" on UDP port 7359, which
// apps send to find servers on the network. Called with j.mu held.
func (j *jellyfin) startDiscovery(port int) {
	pc, err := net.ListenPacket("udp", ":7359")
	if err != nil {
		j.log.Info("Jellyfin server discovery unavailable", "err", err)
		return
	}
	j.udp = pc
	go func() {
		buf := make([]byte, 512)
		last := map[string]time.Time{}
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if !strings.Contains(strings.ToLower(string(buf[:n])), "who is jellyfinserver") || !localSender(from) {
				continue
			}
			// At most one answer a second per sender, so the port cannot be
			// used to bounce traffic at someone.
			key := from.(*net.UDPAddr).IP.String()
			if t, ok := last[key]; ok && time.Since(t) < time.Second {
				continue
			}
			if len(last) > 1000 {
				clear(last)
			}
			last[key] = time.Now()
			host := localAddressFor(from)
			if host == "" {
				continue
			}
			reply, _ := json.Marshal(map[string]any{"Address": "http://" + net.JoinHostPort(host, strconv.Itoa(port)),
				"Id": j.serverID, "Name": "Muncher", "EndpointAddress": nil})
			_, _ = pc.WriteTo(reply, from)
		}
	}()
}

// localSender reports whether a discovery question came from the local
// network (private, link-local or loopback addresses): servers are only
// found that way, and answering anyone else invites abuse.
func localSender(a net.Addr) bool {
	ua, ok := a.(*net.UDPAddr)
	if !ok {
		return false
	}
	ip := ua.IP
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

// localAddressFor is this machine's address on the route to a client.
func localAddressFor(to net.Addr) string {
	ua, ok := to.(*net.UDPAddr)
	if !ok {
		return ""
	}
	c, err := net.DialUDP("udp", nil, ua)
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}
