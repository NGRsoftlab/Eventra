package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"epsgen/internal/config"
	"epsgen/internal/node"
	"epsgen/internal/node/scriptrun"
	"epsgen/internal/safego"
	"epsgen/internal/scriptrunner"
	"epsgen/internal/serviceprobe"
	"epsgen/internal/servicetls"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.LUTC)
	configPath := flag.String("config", "", "path to the script runner config file")
	flag.Parse()
	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	cfg := config.Default()
	if path := strings.TrimSpace(*configPath); path != "" {
		if err := config.ApplyScriptRunnerFile(cfg, path); err != nil {
			log.Fatalf("epsgen-script-runner: %v", err)
		}
	}
	config.ApplyEnv(cfg)
	consoleURL := strings.TrimSpace(cfg.ScriptRunner.ConsoleURL)
	if err := config.ValidateConsoleURL(consoleURL); err != nil {
		log.Fatalf("epsgen-script-runner: set console_url in -config or EPSGEN_SCRIPT_RUNNER_CONSOLE_URL: %v", err)
	}
	if !cfg.ScriptRunner.TLS.Enabled() {
		log.Fatal("epsgen-script-runner: mTLS is required")
	}
	uplinkTLS, err := servicetls.ClientConfig(cfg.ScriptRunner.TLS)
	if err != nil {
		log.Fatalf("epsgen-script-runner: configure mTLS: %v", err)
	}
	runner := scriptrunner.NewRunner()
	if !runner.Enabled() {
		log.Fatal("epsgen-script-runner: docker is not available")
	}
	log.Printf("epsgen-script-runner: booting go=%s cpus=%d", runtime.Version(), runtime.NumCPU())

	var diagnosticsServer *http.Server
	var diagnosticsListener net.Listener
	if diagnosticsAddr := strings.TrimSpace(os.Getenv("EPSGEN_DIAGNOSTICS_BIND")); diagnosticsAddr != "" {
		diagnosticsListener, err = serviceprobe.Listen(diagnosticsAddr)
		if err != nil {
			log.Fatalf("epsgen-script-runner: listen for diagnostics: %v", err)
		}
		diagnosticsServer = &http.Server{Addr: diagnosticsAddr, Handler: serviceprobe.Handler(false)}
		safego.Go("script runner diagnostics", func() {
			log.Printf("epsgen-script-runner: diagnostics listening on %s", diagnosticsAddr)
			if serveErr := diagnosticsServer.Serve(diagnosticsListener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				log.Printf("epsgen-script-runner: diagnostics server failed: %v", serveErr)
				stop()
			}
		})
	}

	uplinkCtx, stopUplink := context.WithCancel(context.Background())
	uplinkDone := make(chan struct{})
	safego.Go("script runner node", func() {
		defer close(uplinkDone)
		node.Run(uplinkCtx, node.Options{ConsoleURL: consoleURL, TLS: uplinkTLS, Label: "epsgen-script-runner"},
			scriptrun.NewRole(runner))
	})
	log.Printf("epsgen-script-runner: connecting to the console at %s", consoleURL)

	<-rootCtx.Done()
	runner.StopAll()
	stopUplink()
	<-uplinkDone
	if diagnosticsServer != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), config.DefaultShutdownTimeout)
		if err := diagnosticsServer.Shutdown(shutdownCtx); err != nil {
			_ = diagnosticsServer.Close()
		}
		cancel()
	}
	log.Printf("epsgen-script-runner: stopped")
}
