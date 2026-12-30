package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"rekku/internal/api"
	"rekku/internal/chasm"
	"rekku/internal/control"
	"rekku/internal/pair"
	"rekku/internal/power"
	"rekku/internal/protocol"
	"rekku/internal/push"
)

func serve(args []string) (err error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	verbose := fs.Bool("v", false, "show the tsnet logs")
	debug := fs.Bool("debug", false, "show debug logs")
	bridge := fs.String("chasm-bridge", "", "the `path` of the chasm binary with the bridge")
	channel := fs.String("chasm-channel", "stable", "the Chasm channel `name`")
	logFile := fs.String("log-file", "", "the `path` of the log file")
	if err := parseFlags(fs, args, 0, 0); err != nil {
		return err
	}
	if *logFile != "" {
		// A server without a log is better than no server.
		if err := logToFile(*logFile); err != nil {
			slog.Error("cannot use the log file", "err", err)
		}
		defer func() {
			if err != nil {
				slog.Error("the server stopped", "err", err)
			}
		}()
	}
	if *debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}
	started := time.Now()

	dir, err := stateDir()
	if err != nil {
		return err
	}
	if *bridge == "" {
		// scripts/chasm-bridge installs it there.
		*bridge = filepath.Join(dir, "bin", "chasm")
	}
	tsnetDir := filepath.Join(dir, "tsnet")
	if err := os.MkdirAll(tsnetDir, 0o700); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Claim the socket first, so that a second server stops before it
	// touches the tsnet state.
	ln, err := control.Listen(socketPath(dir))
	if err != nil {
		return err
	}
	defer ln.Close()

	// The monotonic clock stops while the Mac sleeps, but a pairing code must
	// expire in real time.
	wallClock := func() time.Time { return time.Now().Round(0) }
	store, err := pair.Open(filepath.Join(dir, "devices.json"), wallClock)
	if err != nil {
		return err
	}
	powerMgr := power.New(filepath.Join(dir, "awake.json"))
	defer powerMgr.Close()
	hub := api.NewHub(powerMgr)
	client := chasm.New(chasm.Config{
		Bridge:        *bridge,
		Channel:       *channel,
		OnState:       hub.SetChasm,
		OnAgents:      hub.SetAgents,
		OnProjects:    hub.SetProjects,
		OnSetups:      hub.SetSetups,
		OnAutomations: hub.SetAutomations,
		OnUsage:       hub.SetUsage,
	})
	hub.SetClient(client)
	powerMgr.OnChange(hub.SetAwake)
	var panel *push.PanelScheduler
	pushClient, apnsErr := push.LoadFromKeychain(ctx)
	if apnsErr != nil {
		if errors.Is(apnsErr, push.ErrNotConfigured) {
			slog.Info("APNs not configured in Keychain; push notifications disabled")
		} else {
			slog.Warn("APNs configuration failed; push notifications disabled", "err", apnsErr)
		}
	} else {
		panel = push.NewPanelScheduler(pushClient, store, dir)
		defer panel.Close()
		hub.SetPanel(panel)
		notifier := push.NewNotifier(pushClient, store, panel.ShowsOn, func(ctx context.Context, a protocol.Agent) push.Detail {
			d := client.PushDetail(ctx, a)
			return push.Detail{
				RequestDetail: d.RequestDetail,
				ErrorMessage:  d.ErrorMessage,
				ReplyPreview:  d.ReplyPreview,
			}
		})
		defer notifier.Close()
		hub.SetNotifier(notifier)
		slog.Info("APNs push notifications enabled")
	}
	// The control server calls DeviceRemoved only after SetRunning, so srv is
	// set by then.
	var srv *api.Server
	toControlAwake := func(st power.State) control.AwakeStatus {
		return control.AwakeStatus{
			Active:       st.Active,
			ActiveAgents: st.ActiveAgents,
			ManualUntil:  st.ManualUntil,
		}
	}
	ctl := &control.Server{
		Store:   store,
		Version: api.Version,
		Started: started,
		DeviceRemoved: func(id string) {
			srv.CloseDevice(id)
			panel.DeviceRemoved(id)
		},
		AwakeStatus: func() control.AwakeStatus {
			return toControlAwake(powerMgr.State())
		},
		SetAwake: func(d time.Duration) control.AwakeStatus {
			return toControlAwake(powerMgr.SetManual(d))
		},
		AwakeOff: func() control.AwakeStatus {
			return toControlAwake(powerMgr.SetManual(0))
		},
		ChasmStatus: func() (state, message string) {
			st := client.State()
			return string(st.State), st.Message
		},
	}
	errc := make(chan error, 2)
	// Before the server joins the tailnet, so that the menu-bar app can show
	// the sign-in link.
	go func() { errc <- ctl.Serve(ln) }()

	srv, err = api.Start(ctx, tsnetDir, store, hub, ctl.SetSignInURL, *verbose)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	ctl.SetRunning(srv.Host(), srv.Owner())
	slog.Info("serving", "url", "https://"+srv.Host(), "owner", srv.Owner(), "devices", len(store.Devices()))

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		client.Run(ctx)
	}()
	go func() { errc <- srv.Serve() }()

	select {
	case <-ctx.Done():
	case err = <-errc:
		if err == nil {
			err = errors.New("a listener stopped")
		}
	}
	// A second signal now stops the process at once. This also ends ctx, and
	// with it the bridge.
	stop()
	slog.Info("stopping")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = errors.Join(err, srv.Shutdown(shutdownCtx))
	<-clientDone
	return err
}
