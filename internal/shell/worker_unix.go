//go:build !windows

package shell

import "sync"

// Where the system asks for no thread of a kind of its own, a worker is a
// plain goroutine.

// worker runs the functions queued for it in order, on one goroutine.
type worker struct {
	q *queue
}

type queue struct {
	mu     sync.Mutex
	wake   sync.Cond
	fns    []func()
	closed bool
}

func newWorker() worker {
	q := &queue{}
	q.wake.L = &q.mu
	go q.loop()
	return worker{q}
}

func (w worker) do(fn func()) {
	w.q.mu.Lock()
	defer w.q.mu.Unlock()
	if !w.q.closed {
		w.q.fns = append(w.q.fns, fn)
		w.q.wake.Signal()
	}
}

func (w worker) close() {
	w.q.mu.Lock()
	defer w.q.mu.Unlock()
	w.q.closed = true
	w.q.wake.Signal()
}

func (q *queue) loop() {
	for {
		q.mu.Lock()
		for len(q.fns) == 0 && !q.closed {
			q.wake.Wait()
		}
		fns := q.fns
		q.fns = nil
		q.mu.Unlock()
		if len(fns) == 0 {
			return
		}
		for _, fn := range fns {
			fn()
		}
	}
}
