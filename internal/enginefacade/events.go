package enginefacade

import (
	"encoding/json"
	"sort"
	"time"
)

// Retention / queue limits.  Declared as vars so tests can shrink the window
// without generating 1000 events.
var (
	retentionEvents = 1000
	retentionAge    = 5 * time.Minute
	eventQueueSoft  = 256
	eventQueueHard  = 4096
)

// emitLocked assigns the next session seq and enqueues an event.  The caller
// MUST hold e.mu.  droppable events are the 1Hz progress/stats class; state
// class events are appended even when the soft queue limit is reached.  A
// dropped event does not consume a seq number, so delivered seq stays +1.
func (e *Engine) emitLocked(evType string, data any, droppable bool) {
	if e.destroyed {
		return
	}
	e.evMu.Lock()
	if len(e.pending) >= eventQueueSoft {
		if droppable || len(e.pending) >= eventQueueHard {
			e.evDropped++
			e.evMu.Unlock()
			return
		}
	}
	now := e.now().Unix()
	e.seq++
	evV := 1
	if e.v2Mode.Load() {
		evV = 2
	}
	ev := Event{V: evV, Seq: e.seq, Ts: now, Type: evType, Data: data}
	e.eventLog = append(e.eventLog, ev)
	// Keep the most recent retentionEvents AND at most retentionAge; whichever
	// bound is reached first trims the front.
	minSeq := int64(e.seq) - int64(retentionEvents) + 1
	cut := 0
	for cut < len(e.eventLog) {
		ev2 := e.eventLog[cut]
		if int64(ev2.Seq) < minSeq || now-ev2.Ts > int64(retentionAge/time.Second) {
			cut++
			continue
		}
		break
	}
	if cut > 0 {
		e.eventLog = append([]Event(nil), e.eventLog[cut:]...)
	}
	e.pending = append(e.pending, ev)
	e.evMu.Unlock()
	select {
	case e.evWake <- struct{}{}:
	default:
	}
}

// dispatchLoop is the single event thread: events are marshaled and delivered
// to every subscriber serially, in seq order.
func (e *Engine) dispatchLoop() {
	defer close(e.dispDone)
	for {
		select {
		case <-e.evWake:
			e.drainEvents()
		case <-e.dispStop:
			e.drainEvents()
			return
		}
	}
}

func (e *Engine) drainEvents() {
	for {
		e.evMu.Lock()
		if len(e.pending) == 0 {
			e.pending = nil
			e.evMu.Unlock()
			return
		}
		ev := e.pending[0]
		e.pending = e.pending[1:]
		e.evMu.Unlock()

		b, err := json.Marshal(ev)
		if err != nil {
			// Keep seq contiguous even if a payload somehow fails to marshal.
			fallbackV := ev.V
			if fallbackV == 0 {
				fallbackV = 1
			}
			fallback := Event{
				V: fallbackV, Seq: ev.Seq, Ts: ev.Ts, Type: "engine.warning",
				Data: map[string]string{"code": "W_EVENT_MARSHAL", "detail": err.Error()},
			}
			b, _ = json.Marshal(fallback)
		}

		e.subMu.Lock()
		subs := make([]subscriber, 0, len(e.subs))
		for _, s := range e.subs {
			subs = append(subs, s)
		}
		e.subMu.Unlock()
		payload := string(b)
		for _, s := range subs {
			safeInvoke(s.cb, payload)
		}
	}
}

func safeInvoke(cb func(string), payload string) {
	defer func() { _ = recover() }()
	cb(payload)
}

// Subscribe registers an event callback.  Callbacks run on the single event
// thread; callers must not block inside them.
func (e *Engine) Subscribe(cb func(eventJSON string)) (uint64, *Error) {
	if cb == nil {
		return 0, errInvalid("nil callback")
	}
	e.subMu.Lock()
	defer e.subMu.Unlock()
	if e.subsClosed {
		return 0, errState("engine handle closed")
	}
	e.nextTicket++
	ticket := e.nextTicket
	e.subs[ticket] = subscriber{ticket: ticket, cb: cb}
	return ticket, nil
}

// Unsubscribe removes a callback (idempotent for unknown tickets).
func (e *Engine) Unsubscribe(ticket uint64) *Error {
	e.subMu.Lock()
	defer e.subMu.Unlock()
	if e.subsClosed {
		return errState("engine handle closed")
	}
	delete(e.subs, ticket)
	return nil
}

// EventsResyncParams / events.resync handler.
type eventsResyncParams struct {
	SinceSeq *int64  `json:"sinceSeq"`
	Cursor   *string `json:"cursor"`
}

func (e *Engine) handleEventsResync(raw json.RawMessage) (any, *Error) {
	var p eventsResyncParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if p.SinceSeq != nil && *p.SinceSeq < 0 {
		return nil, errInvalid("sinceSeq must be >= 0")
	}
	if p.Cursor != nil && *p.Cursor != "" {
		return nil, errUnsupported("resync cursor pagination not wired in increment 1")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.sched != nil && e.state == StateRunning {
		e.observeLocked(true, true)
	}
	reset := true
	if p.SinceSeq != nil {
		since := *p.SinceSeq
		switch {
		case since > int64(e.seq):
			reset = true
		case since == int64(e.seq):
			reset = false
		default:
			// We need every event with seq > since still retained.
			e.evMu.Lock()
			var oldestSeq uint64
			haveLog := len(e.eventLog) > 0
			if haveLog {
				oldestSeq = e.eventLog[0].Seq
			}
			e.evMu.Unlock()
			if !haveLog || int64(oldestSeq) > since+1 {
				reset = true
			} else {
				reset = false
			}
		}
	}

	tasks := e.sortedSnapshotsLocked()
	if tasks == nil {
		tasks = []TaskSummary{}
	}
	stats := e.statsLocked()
	return EventsResyncResult{
		SessionSeq:  e.sessionSeq,
		Seq:         e.seq,
		Tasks:       tasks,
		Stats:       stats,
		SettingsRev: e.settingsRev,
		Reset:       reset,
	}, nil
}

// sortedSnapshotsLocked returns the current snapshots in scheduler order.
func (e *Engine) sortedSnapshotsLocked() []TaskSummary {
	out := make([]TaskSummary, 0, len(e.lastSnap))
	seen := make(map[string]bool, len(e.lastSnap))
	for _, id := range e.lastOrder {
		if s, ok := e.lastSnap[id]; ok {
			out = append(out, s)
			seen[id] = true
		}
	}
	if len(seen) != len(e.lastSnap) {
		rest := make([]string, 0)
		for id := range e.lastSnap {
			if !seen[id] {
				rest = append(rest, id)
			}
		}
		sort.Strings(rest)
		for _, id := range rest {
			out = append(out, e.lastSnap[id])
		}
	}
	return out
}

// statsLocked derives QueueStats from the latest task snapshots.
func (e *Engine) statsLocked() QueueStats {
	st := QueueStats{}
	for _, s := range e.lastSnap {
		switch s.State {
		case TaskConnecting, TaskDownloading, TaskVerifying:
			st.Active++
			st.SpeedBps += s.SpeedBps
		case TaskWaiting:
			st.Waiting++
		case TaskPaused:
			st.Paused++
		}
	}
	st.SessionDown = e.sessionDown
	st.SessionUp = 0
	return st
}
