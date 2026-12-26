package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"vane/internal/applog"
	"vane/internal/config"
	"vane/internal/gui"
	"vane/internal/sysproxy"
	"vane/internal/tunnel"
	_ "vane/internal/tunnel/anyconnect"
	_ "vane/internal/tunnel/ikev2"
	"vane/internal/uninstall"
)

var version = "1.2.0"

func main() {
	args := os.Args[1:]
	sub := ""
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		sub = args[0]
		args = args[1:]
	}

	if sub == "version" {
		fmt.Printf("Vane %s\n", version)
		return
	}

	if sub == "uninstall" {
		ufs := flag.NewFlagSet("vane uninstall", flag.ExitOnError)
		var (
			keepData  bool
			dataAfter int
		)
		ufs.BoolVar(&keepData, "keep-data", false, "keep configuration, logs, and caches")
		ufs.IntVar(&dataAfter, "data-after", 0, "wait for PID to exit, then delete Vane data directories")
		_ = ufs.Parse(args)
		if dataAfter > 0 {
			rep := uninstall.AfterExit(dataAfter, 30*time.Second)
			if rep.Failed() {
				os.Exit(1)
			}
			return
		}
		// Best-effort restore of system proxy before removing data.
		_ = sysproxy.NewDefaultController(nil).Disable()
		rep := uninstall.Run(keepData)
		for _, line := range rep.Says() {
			fmt.Println(line)
		}
		if rep.Exe != "" {
			fmt.Printf("Executable left at: %s\n", rep.Exe)
		}
		if rep.Failed() {
			os.Exit(1)
		}
		return
	}

	fs := flag.NewFlagSet("vane", flag.ExitOnError)
	var (
		configPath  string
		webAddr     string
		startInTray bool
		autoConnect bool
	)
	fs.StringVar(&configPath, "config", "", "path to config.json")
	fs.StringVar(&webAddr, "addr", "127.0.0.1:10809", "listen address for `web` mode")
	fs.BoolVar(&startInTray, "tray", false, "start minimized to menu bar / system tray")
	fs.BoolVar(&autoConnect, "connect", false, "connect active IKEv2 profile on startup")
	_ = fs.Parse(args)

	var migratedFrom string
	if configPath == "" {
		p, err := config.DefaultConfigPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "default config path: %v\n", err)
			os.Exit(1)
		}
		configPath = p
		if from, migrated, merr := config.MigrateLegacyConfig(configPath); merr != nil {
			fmt.Fprintf(os.Stderr, "migrate legacy config: %v\n", merr)
		} else if migrated {
			migratedFrom = from
		}
	}

	mode := sub
	if mode == "" {
		mode = "desktop"
	}
	if _, err := applog.Start(version, mode); err != nil {
		fmt.Fprintf(os.Stderr, "start log file: %v\n", err)
	} else {
		defer applog.Stop()
	}
	if migratedFrom != "" {
		log.Printf("migrated config from %s to %s", migratedFrom, configPath)
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}

	mgr, err := tunnel.NewManager(configPath, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start manager: %v\n", err)
		os.Exit(1)
	}
	defer mgr.Shutdown()
	mgr.StartRuleSetAutoRefresh(6 * time.Hour)

	if autoConnect {
		if err := mgr.Connect(); err != nil {
			mgr.Logger().Warn("auto-connect failed", "err", err)
		}
	}

	switch sub {
	case "web":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			<-sigCh
			mgr.Shutdown()
			os.Exit(0)
		}()
		defer signal.Stop(sigCh)
		if err := gui.RunWeb(mgr, webAddr, version); err != nil {
			fmt.Fprintf(os.Stderr, "web UI exited: %v\n", err)
			os.Exit(1)
		}
	case "", "app", "gui", "tray":
		showMain := !startInTray && sub != "tray" && cfg.IsShowWindowOnStart()
		if err := gui.RunDesktop(mgr, version, showMain); err != nil {
			fmt.Fprintf(os.Stderr, "desktop app exited: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (supported: app, tray, web, version, uninstall)\n", sub)
		os.Exit(2)
	}
}
