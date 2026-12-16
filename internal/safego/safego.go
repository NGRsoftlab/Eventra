package safego

import (
	"fmt"
	"log"
	"runtime/debug"
	"sync"
)

type PanicError struct {
	Task  string
	Value any
	Stack []byte
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("panic in %s: %v", e.Task, e.Value)
}

func Go(task string, fn func()) {
	GoWith(task, fn, nil)
}

func GoWith(task string, fn func(), onPanic func(err error)) {
	go RunWith(task, fn, onPanic)
}

func GoWait(wg *sync.WaitGroup, task string, fn func()) {
	GoWaitWith(wg, task, fn, nil)
}

func GoWaitWith(wg *sync.WaitGroup, task string, fn func(), onPanic func(err error)) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		RunWith(task, fn, onPanic)
	}()
}

func Run(task string, fn func()) {
	RunWith(task, fn, nil)
}

func RunWith(task string, fn func(), onPanic func(err error)) {
	defer RecoverWith(task, onPanic)
	fn()
}

func Recover(task string) {
	if recovered := recover(); recovered != nil {
		handle(task, recovered, nil)
	}
}

func RecoverWith(task string, onPanic func(err error)) {
	if recovered := recover(); recovered != nil {
		handle(task, recovered, onPanic)
	}
}

func handle(task string, recovered any, onPanic func(err error)) {
	err := &PanicError{Task: task, Value: recovered, Stack: debug.Stack()}
	log.Printf("safego: recovered panic task=%q panic=%v\n%s", task, recovered, err.Stack)
	if onPanic == nil {
		return
	}
	defer Recover(task + " panic handler")
	onPanic(err)
}
