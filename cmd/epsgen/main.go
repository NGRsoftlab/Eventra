package main

import (
	"context"
	"log"
	"net/http"
	"os/signal"
	"runtime"
	"syscall"

	_ "epsgen/docs"

	"epsgen/internal/app"
	"epsgen/internal/safego"
)

// @title Epsgen Framework API
// @version 1.0.0
// @description Epsgen API for managing load jobs and templates.
// @BasePath /
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Access token from the profile page as "Bearer eps_...". Accepted by the MCP endpoint only.
func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.LUTC)

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	log.Printf("epsgen: booting go=%s cpus=%d", runtime.Version(), runtime.NumCPU())
	instance, err := app.New(rootCtx)
	if err != nil {
		log.Fatalf("%v", err)
	}
	defer instance.Close()

	instance.Restore(rootCtx)
	instance.StartBackgroundTasks(rootCtx)

	server := &http.Server{
		Addr:    instance.ListenAddr(),
		Handler: instance.Handler(),
	}

	shutdownDone := make(chan struct{})
	safego.Go("shutdown", func() {
		defer close(shutdownDone)
		<-rootCtx.Done()
		instance.Shutdown(server)
	})

	serveErr := instance.Serve(server)
	if serveErr != nil {
		log.Printf("epsgen: http server failed: %v", serveErr)
	}
	stop()
	<-shutdownDone
	if serveErr != nil {
		log.Fatalf("epsgen failed: %v", serveErr)
	}
	log.Printf("epsgen: stopped")
}
