package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/backup"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/config"
	"github.com/lanceofwhichwedream/harbour-callbackimmich/internal/ctl"
)

var Version = "1.0.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	switch sub {
	case "daemon":
		runDaemon(args)
	case "ctl":
		runCtl(args)
	case "sync-once":
		runSyncOnce(args)
	case "version", "-v", "--version":
		fmt.Printf("callback-immich %s\n", Version)
	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: callback-immich <daemon|ctl|sync-once|version> [flags]\n")
}

func runDaemon(args []string) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	cfgPath := fs.String("config", config.ConfigPath(), "config file path")
	stateDir := fs.String("state-dir", config.StateDir(), "state directory")
	sockPath := fs.String("socket", config.DaemonSocketPath(), "daemon unix socket path")
	_ = fs.Parse(args)

	eng, err := backup.NewEngine(*cfgPath, *stateDir, *sockPath)
	if err != nil {
		log.Fatalf("init daemon: %v", err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	log.Printf("callback-immich daemon %s starting", Version)
	if err := eng.Run(ctx); err != nil {
		log.Fatalf("daemon error: %v", err)
	}
}

func runCtl(args []string) {
	fs := flag.NewFlagSet("ctl", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:18084", "listen address (ignored if systemd socket-activated)")
	cfgPath := fs.String("config", config.ConfigPath(), "config file path")
	stateDir := fs.String("state-dir", config.StateDir(), "state directory")
	sockPath := fs.String("socket", config.DaemonSocketPath(), "daemon unix socket path")
	idle := fs.Duration("idle", 90*time.Second, "idle auto-exit duration (0 disables)")
	_ = fs.Parse(args)

	srv := ctl.NewServer(*cfgPath, *stateDir, *sockPath, *idle)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := srv.Serve(ctx, *addr); err != nil {
		log.Fatalf("ctl error: %v", err)
	}
}

func runSyncOnce(args []string) {
	fs := flag.NewFlagSet("sync-once", flag.ExitOnError)
	cfgPath := fs.String("config", config.ConfigPath(), "config file path")
	stateDir := fs.String("state-dir", config.StateDir(), "state directory")
	sockPath := fs.String("socket", config.DaemonSocketPath(), "daemon unix socket path")
	force := fs.Bool("force", false, "ignore Wi-Fi/battery gates")
	_ = fs.Parse(args)

	eng, err := backup.NewEngine(*cfgPath, *stateDir, *sockPath)
	if err != nil {
		log.Fatalf("init: %v", err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	eng.RunOnce(ctx, *force)
	st := eng.Snapshot()
	fmt.Printf("state=%s backed_up=%d failed=%d uploaded_this_run=%d err=%q\n",
		st.State, st.BackedUp, st.Failed, st.UploadedThis, st.LastError)
	if ctx.Err() != nil {
		fmt.Fprintf(os.Stderr, "sync interrupted: %v\n", ctx.Err())
		os.Exit(1)
	}
}
