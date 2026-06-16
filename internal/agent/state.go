package agent

import (
	"encoding/json"
	"errors"
	"os"
	"syscall"
	"time"
)

// svcState is the agent's per-service runtime record, persisted to state.json.
type svcState struct {
	Pid       int    `json:"pid"`
	Status    string `json:"status"`
	HealthURL string `json:"health_url"`
}

// svcLock is a per-service mutual-exclusion token with a timed acquire,
// modelling the original asyncio.Lock (lock.locked() / acquire-with-timeout).
type svcLock struct{ ch chan struct{} }

func newSvcLock() *svcLock { return &svcLock{ch: make(chan struct{}, 1)} }

func (l *svcLock) locked() bool { return len(l.ch) == 1 }

func (l *svcLock) acquire() { l.ch <- struct{}{} }

// tryAcquire acquires the lock, giving up after d; reports success.
func (l *svcLock) tryAcquire(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case l.ch <- struct{}{}:
		return true
	case <-t.C:
		return false
	}
}

// release frees the lock if held (safe to call when not held).
func (l *svcLock) release() {
	select {
	case <-l.ch:
	default:
	}
}

// getLock returns (creating if needed) the lock for a service.
func (a *Agent) getLock(svc string) *svcLock {
	a.mu.Lock()
	defer a.mu.Unlock()
	l, ok := a.locks[svc]
	if !ok {
		l = newSvcLock()
		a.locks[svc] = l
	}
	return l
}

func (a *Agent) getPid(svc string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if st, ok := a.services[svc]; ok {
		return st.Pid
	}
	return 0
}

func (a *Agent) setState(svc string, st *svcState) {
	a.mu.Lock()
	a.services[svc] = st
	a.mu.Unlock()
}

// updateState mutates a service's state under lock via fn (a no-op if absent).
func (a *Agent) updateState(svc string, fn func(*svcState)) (changed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if st, ok := a.services[svc]; ok {
		fn(st)
		return true
	}
	return false
}

// snapshotServices returns a deep copy of the service state map.
func (a *Agent) snapshotServices() map[string]*svcState {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string]*svcState, len(a.services))
	for k, v := range a.services {
		cp := *v
		out[k] = &cp
	}
	return out
}

func (a *Agent) saveState() {
	snap := a.snapshotServices()
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		a.log.Error("save state: marshal", "err", err)
		return
	}
	if err := os.WriteFile(a.cfg.StateFile, b, 0o644); err != nil {
		a.log.Error("save state: write", "err", err)
	}
}

// loadState restores persisted services on startup: live pids become healthy
// (and their lock is held so a redeploy SIGTERMs them), dead pids become dead.
func (a *Agent) loadState() {
	b, err := os.ReadFile(a.cfg.StateFile)
	if err != nil {
		return
	}
	var state map[string]*svcState
	if err := json.Unmarshal(b, &state); err != nil {
		a.log.Error("load state: unmarshal", "err", err)
		return
	}
	for svc, st := range state {
		if st.Pid <= 0 {
			continue
		}
		if processAlive(st.Pid) {
			a.setState(svc, &svcState{Pid: st.Pid, Status: "healthy", HealthURL: st.HealthURL})
			a.getLock(svc).acquire()
		} else {
			a.setState(svc, &svcState{Pid: st.Pid, Status: "dead", HealthURL: st.HealthURL})
		}
	}
	a.saveState()
}

// processAlive reports whether pid refers to a live process (signal 0 probe).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM) // exists but not ours
}
