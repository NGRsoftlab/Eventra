package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"epsgen/internal/hostupdate"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.LUTC)
	daemonMode := flag.Bool("daemon", false, "run the privileged host updater")
	clientMode := flag.Bool("client", false, "send a command to the host updater")
	socket := flag.String("socket", envOr("EPSGEN_UPDATER_SOCKET", hostupdate.DefaultSocket), "updater Unix socket")
	flag.Parse()
	args := flag.Args()

	if *daemonMode {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		daemon, err := hostupdate.NewDaemon(hostupdate.DaemonOptions{
			SocketPath:  *socket,
			StateDir:    envOr("EPSGEN_UPDATER_STATE_DIR", hostupdate.DefaultStateDir),
			CacheDir:    os.Getenv("EPSGEN_UPDATE_CACHE_DIR"),
			CLIPath:     envOr("EPSGEN_CLI_PATH", "/usr/local/bin/epsgen"),
			SnapshotDir: envOr("EPSGEN_SNAPSHOT_DIR", hostupdate.DefaultBackupDir),
			FeedURL:     envOr("EPSGEN_UPDATE_FEED_URL", hostupdate.DefaultFeedURL),
			PublicKey:   strings.TrimSpace(os.Getenv("EPSGEN_RELEASE_PUBLIC_KEY")),
		})
		if err != nil {
			log.Fatal(err)
		}
		if err := daemon.Serve(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
	if !*clientMode {
		flag.Usage()
		os.Exit(2)
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "client command is required: status, check, apply, restore")
		os.Exit(2)
	}
	client := hostupdate.NewClient(*socket)
	ctx := context.Background()
	var result any
	var err error
	switch args[0] {
	case "status":
		result, err = client.Status(ctx)
	case "check":
		version := ""
		if len(args) > 1 {
			version = args[1]
		}
		result, err = client.Check(ctx, os.Getenv("EPSGEN_UPDATE_FEED_URL"), version)
	case "apply":
		version := ""
		if len(args) > 1 {
			version = args[1]
		}
		var release hostupdate.Release
		release, err = client.Check(ctx, os.Getenv("EPSGEN_UPDATE_FEED_URL"), version)
		if err == nil {
			result, err = client.Apply(ctx, release)
		}
	case "restore":
		if len(args) != 2 {
			err = fmt.Errorf("snapshot id is required")
		} else {
			result, err = client.Restore(ctx, args[1])
		}
	default:
		err = fmt.Errorf("unknown client command %q", args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	encoded, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(encoded))
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
