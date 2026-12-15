package engine

import (
	"runtime"
	"sync"
)

// nativeThread serializes Cgo recognizer calls onto a single OS-pinned thread
// so ONNX Runtime / ArmKleidiAI thread-local scratch buffers are allocated once
// instead of multiplying across Go scheduler OS threads.
type nativeThread struct {
	mu    sync.Mutex
	tasks chan func()
	wg    sync.WaitGroup
}

func newNativeThread() *nativeThread {
	tasks := make(chan func())
	n := &nativeThread{
		tasks: tasks,
	}
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		// Stay locked until the channel closes and intentionally omit
		// UnlockOSThread so Go terminates the native-tainted OS thread on exit.
		runtime.LockOSThread()
		for fn := range tasks {
			fn()
		}
	}()
	return n
}

func (n *nativeThread) do(fn func()) {
	if n == nil {
		fn()
		return
	}
	done := make(chan struct{})
	n.mu.Lock()
	tasks := n.tasks
	if tasks == nil {
		n.mu.Unlock()
		fn()
		return
	}
	tasks <- func() {
		defer close(done)
		fn()
	}
	n.mu.Unlock()
	<-done
}

func (n *nativeThread) close() {
	if n == nil {
		return
	}
	n.mu.Lock()
	tasks := n.tasks
	n.tasks = nil
	n.mu.Unlock()
	if tasks != nil {
		close(tasks)
	}
	n.wg.Wait()
}
