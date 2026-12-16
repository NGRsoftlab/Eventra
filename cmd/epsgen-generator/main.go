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
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"

	"epsgen/internal/config"
	"epsgen/internal/executor"
	"epsgen/internal/node"
	nodegeneration "epsgen/internal/node/generation"
	"epsgen/internal/safego"
	"epsgen/internal/serviceprobe"
	"epsgen/internal/servicetls"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.LUTC)

	configPath := flag.String("config", "", "path to the generator config file")
	flag.Parse()

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	cfg := config.Default()
	if path := strings.TrimSpace(*configPath); path != "" {
		if err := config.ApplyGeneratorFile(cfg, path); err != nil {
			log.Fatalf("epsgen-generator: %v", err)
		}
		log.Printf("epsgen-generator: configuration loaded from %s", path)
	}
	config.ApplyEnv(cfg)
	consoleURL := strings.TrimSpace(cfg.Generator.ConsoleURL)
	if err := config.ValidateConsoleURL(consoleURL); err != nil {
		log.Fatalf("epsgen-generator: set console_url in -config or EPSGEN_GENERATOR_CONSOLE_URL: %v", err)
	}
	if !cfg.Generator.TLS.Enabled() {
		log.Fatal("epsgen-generator: mTLS is required")
	}
	uplinkTLS, err := servicetls.ClientConfig(cfg.Generator.TLS)
	if err != nil {
		log.Fatalf("epsgen-generator: configure mTLS: %v", err)
	}

	capabilities := executor.DefaultCapabilities()
	capabilities.WireInterfaces = cfg.Generator.WireInterfaces
	service := executor.NewWithCapabilities("epsgen-generator", capabilities)
	if len(capabilities.WireInterfaces) > 0 {
		log.Printf("epsgen-generator: wire sessions allowed on %s", strings.Join(capabilities.WireInterfaces, ", "))
	}
	service.WatchLease(rootCtx)
	memory := config.PlanGeneratorMemory(
		cfg.Generator.GOGC,
		strings.TrimSpace(os.Getenv("EPSGEN_GENERATOR_GOGC")) != "",
		os.Getenv("GOMEMLIMIT"),
		config.ContainerMemoryLimit(),
	)
	if memory.MemoryLimit > 0 {
		debug.SetMemoryLimit(memory.MemoryLimit)
	}
	if memory.GCPercent > 0 {
		debug.SetGCPercent(memory.GCPercent)
	}
	log.Printf("epsgen-generator: memory plan container_limit=%d soft_limit=%d gogc=%d (%s)",
		memory.ContainerLimit, memory.MemoryLimit, memory.GCPercent, memory.Reason)
	log.Printf("epsgen-generator: booting go=%s cpus=%d instance=%s", runtime.Version(), runtime.NumCPU(), service.InstanceID())

	var diagnosticsServer *http.Server
	var diagnosticsListener net.Listener
	diagnosticsAddr := strings.TrimSpace(os.Getenv("EPSGEN_DIAGNOSTICS_BIND"))
	debugEnabled := false
	if value := strings.TrimSpace(os.Getenv("EPSGEN_GENERATOR_DEBUG")); value != "" {
		debugEnabled, err = strconv.ParseBool(value)
		if err != nil {
			log.Fatalf("epsgen-generator: parse EPSGEN_GENERATOR_DEBUG: %v", err)
		}
	}
	if debugEnabled && diagnosticsAddr == "" {
		log.Fatal("epsgen-generator: EPSGEN_DIAGNOSTICS_BIND is required when EPSGEN_GENERATOR_DEBUG is enabled")
	}
	if diagnosticsAddr != "" {
		diagnosticsListener, err = serviceprobe.Listen(diagnosticsAddr)
		if err != nil {
			log.Fatalf("epsgen-generator: listen for diagnostics: %v", err)
		}
		diagnosticsServer = &http.Server{Addr: diagnosticsAddr, Handler: serviceprobe.Handler(debugEnabled)}
		safego.Go("generator diagnostics", func() {
			log.Printf("epsgen-generator: diagnostics listening on %s debug=%t", diagnosticsAddr, debugEnabled)
			if serveErr := diagnosticsServer.Serve(diagnosticsListener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				log.Printf("epsgen-generator: diagnostics server failed: %v", serveErr)
				stop()
			}
		})
	}

	uplinkCtx, stopUplink := context.WithCancel(context.Background())
	uplinkDone := make(chan struct{})
	safego.Go("generator uplink", func() {
		defer close(uplinkDone)
		node.Run(uplinkCtx, node.Options{ConsoleURL: consoleURL, TLS: uplinkTLS, Label: "epsgen-generator"},
			nodegeneration.NewRole(service))
	})
	log.Printf("epsgen-generator: connecting to the console at %s", consoleURL)

	<-rootCtx.Done()
	log.Printf("epsgen-generator: shutdown signal received, stopping assignments")
	service.StopAll()
	stopUplink()
	<-uplinkDone
	if diagnosticsServer != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), config.DefaultShutdownTimeout)
		if err := diagnosticsServer.Shutdown(shutdownCtx); err != nil {
			_ = diagnosticsServer.Close()
		}
		cancel()
	}
	log.Printf("epsgen-generator: stopped")
}
