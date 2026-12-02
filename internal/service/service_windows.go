//go:build windows

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// SystemDataDir is where the service keeps its data: C:\ProgramData\Muncher.
func SystemDataDir() string {
	if d := os.Getenv("ProgramData"); d != "" {
		return filepath.Join(d, "Muncher")
	}
	return `C:\ProgramData\Muncher`
}

// IsService reports whether Windows started this process as a service.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// Run runs serve as the Windows service: Windows' stop and shutdown requests
// cancel its context. It returns serve's exit code.
func Run(serve func(ctx context.Context) int) int {
	h := &handler{serve: serve}
	if err := svc.Run(Name, h); err != nil {
		return 1
	}
	return h.code
}

type handler struct {
	serve func(ctx context.Context) int
	code  int
}

func (h *handler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- h.serve(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: accepts}
	for {
		select {
		case h.code = <-done:
			status <- svc.Status{State: svc.StopPending}
			// A non-zero exit tells Windows the service failed, so its
			// recovery actions restart it.
			return false, uint32(h.code)
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: 30000}
				cancel()
				select {
				case h.code = <-done:
				case <-time.After(30 * time.Second):
				}
				return false, 0
			}
		}
	}
}

func connect() (*mgr.Mgr, error) {
	m, err := mgr.Connect()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, ErrNotAdmin
	}
	return m, err
}

// Install registers Muncher as an automatic Windows service running as
// LocalSystem, restarted if it stops unexpectedly, and starts it.
func Install(o Options) error {
	if err := o.defaults(); err != nil {
		return err
	}
	if err := os.MkdirAll(o.DataDir, 0o755); err != nil {
		return err
	}
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s, err := m.OpenService(Name); err == nil {
		s.Close()
		return fmt.Errorf("the %s service is already installed (muncher service uninstall removes it)", Name)
	}
	s, err := m.CreateService(Name, o.Exe, mgr.Config{
		DisplayName:      DisplayName,
		Description:      Description,
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true,
	}, o.args()...)
	if err != nil {
		return err
	}
	defer s.Close()
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 2 * time.Minute},
	}, 24*60*60)
	return s.Start()
}

// Uninstall stops and removes the service. The data directory is kept.
func Uninstall() error {
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(Name)
	if err != nil {
		return fmt.Errorf("the %s service is not installed", Name)
	}
	defer s.Close()
	_ = stop(s)
	return s.Delete()
}

// Start starts the installed service.
func Start() error {
	return withService(func(s *mgr.Service) error { return s.Start() })
}

// Stop stops the installed service and waits for it.
func Stop() error {
	return withService(stop)
}

// Status describes the service's state.
func Status() (string, error) {
	var out string
	err := withService(func(s *mgr.Service) error {
		st, err := s.Query()
		if err != nil {
			return err
		}
		out = map[svc.State]string{
			svc.Stopped: "stopped", svc.StartPending: "starting", svc.StopPending: "stopping",
			svc.Running: "running", svc.Paused: "paused",
		}[st.State]
		return nil
	})
	return out, err
}

func withService(f func(*mgr.Service) error) error {
	m, err := connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(Name)
	if err != nil {
		return fmt.Errorf("the %s service is not installed", Name)
	}
	defer s.Close()
	return f(s)
}

func stop(s *mgr.Service) error {
	st, err := s.Control(svc.Stop)
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(40 * time.Second); st.State != svc.Stopped && time.Now().Before(deadline); {
		time.Sleep(300 * time.Millisecond)
		if st, err = s.Query(); err != nil {
			return err
		}
	}
	return nil
}
