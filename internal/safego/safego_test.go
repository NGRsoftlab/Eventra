package safego

import (
	"errors"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"
)

func muteLog(t *testing.T) {
	t.Helper()
	previous := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(previous) })
}

func TestRunContainsPanic(t *testing.T) {
	muteLog(t)

	started := false
	Run("unit", func() {
		started = true
		panic("boom")
	})

	if !started {
		t.Fatal("Run did not call fn")
	}
}

func TestRunWithReportsPanicError(t *testing.T) {
	muteLog(t)

	var reported error
	RunWith("unit", func() { panic("boom") }, func(err error) { reported = err })

	if reported == nil {
		t.Fatal("onPanic was not called")
	}
	var panicErr *PanicError
	if !errors.As(reported, &panicErr) {
		t.Fatalf("reported error = %T, want *PanicError", reported)
	}
	if panicErr.Task != "unit" || panicErr.Value != "boom" {
		t.Fatalf("panic error = %+v, want task=unit value=boom", panicErr)
	}
	if !strings.Contains(string(panicErr.Stack), "TestRunWithReportsPanicError") {
		t.Fatal("panic error carries no stack of the panicking goroutine")
	}
}

func TestRunWithoutPanicSkipsHandler(t *testing.T) {
	muteLog(t)

	called := false
	RunWith("unit", func() {}, func(error) { called = true })

	if called {
		t.Fatal("onPanic was called without a panic")
	}
}

func TestDeferredRecoverCatchesPanic(t *testing.T) {
	muteLog(t)

	caught := func() (returned bool) {
		defer func() { returned = true }()
		defer Recover("unit")
		panic("boom")
	}()

	if !caught {
		t.Fatal("deferred Recover did not stop the panic")
	}
}

func TestFailingPanicHandlerIsContained(t *testing.T) {
	muteLog(t)

	RunWith("unit", func() { panic("boom") }, func(error) { panic("handler boom") })
}

func TestGoContainsPanic(t *testing.T) {
	muteLog(t)

	var wg sync.WaitGroup
	wg.Add(1)
	Go("unit", func() {
		defer wg.Done()
		panic("boom")
	})
	wg.Wait()
}

func TestGoWaitWithReportsPanicBeforeWaitReturns(t *testing.T) {
	muteLog(t)

	var (
		wg       sync.WaitGroup
		reported bool
	)
	GoWaitWith(&wg, "unit", func() { panic("boom") }, func(error) { reported = true })
	wg.Wait()

	if !reported {
		t.Fatal("Wait returned before the panic was reported")
	}
}

func TestGoWaitReleasesWaitAfterPanic(t *testing.T) {
	muteLog(t)

	var wg sync.WaitGroup
	GoWait(&wg, "unit", func() { panic("boom") })

	done := make(chan struct{})
	go func() {
		defer close(done)
		wg.Wait()
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("GoWait left the WaitGroup counter held after a panic")
	}
}
