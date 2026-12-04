// This file is part of gofaxserver - https://github.com/sagostin/gofaxserver
// Copyright (C) 2025-2026 Shaun Agostinho
//
// This program is free software; you can redistribute it and/or
// modify it under the terms of the GNU General Public License
// as published by the Free Software Foundation; version 2
// of the License.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program; if not, write to the Free Software
// Foundation, Inc., 51 Franklin Street, Fifth Floor, Boston, MA  02110-1301, USA.

package gofaxserver

import (
	"sync"
	"time"
)

// DrainState implements a maintenance "drain": while draining, no NEW call is
// admitted, but every call already in flight runs to completion.
//
// Scope (deliberate):
//   - New inbound INVITEs are rejected with SIP 503.
//   - New outbound submissions (POST /fax/send) are rejected with HTTP 503.
//   - Calls already in flight complete normally. SendFax is uninterruptible
//     (no context, no cancel channel), so drain waits rather than kills.
//   - Jobs already admitted keep their retries and backoff — they were
//     accepted before the drain, so they are "current", not "new".
//
// Draining is therefore safe for maintenance windows: nothing is dropped, and
// POST /admin/freeswitch/profile/restart remains the only call-destroying op.
//
// Why a dedicated counter instead of FaxTracker.ActiveCount():
//   - FaxTracker.Begin runs AFTER the blocking answer/rxfax/bridge sequence in
//     freeswitch_inbound.go, so an entire inbound reception is invisible to it.
//   - router.go drops unroutable jobs with a plain return and never calls
//     Complete, so its running counter leaks upward permanently.
//   - Complete deletes the entry, so there is no terminal record to wait on.
//
// The counter here is strictly defer-balanced around each call, so it cannot
// leak, and Admit is atomic with respect to Start — a drain can never observe
// "zero in flight" while a call that passed the gate has yet to register.
type DrainState struct {
	mu       sync.Mutex
	cond     *sync.Cond
	draining bool
	since    time.Time
	inFlight int64
}

// NewDrainState returns a drain state that is not draining.
func NewDrainState() *DrainState {
	d := &DrainState{}
	d.cond = sync.NewCond(&d.mu)
	return d
}

// Admit registers one in-flight call and reports whether it may proceed.
// Callers MUST pair a true result with a deferred End().
//
// Admit and Start are mutually exclusive under d.mu, which closes the race
// where a drain begins between a caller's "is draining?" check and its
// registration — without that, WaitDrained could report drained while a call
// that had already passed the gate was still setting up.
func (d *DrainState) Admit() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.draining {
		return false
	}
	d.inFlight++
	return true
}

// Track registers an in-flight call for a job that was ALREADY admitted before
// the drain began. Unlike Admit it never refuses: retries and backoff of an
// accepted job must still run to completion, so a drain waits for them rather
// than blocking them.
//
// Callers MUST pair it with a deferred End().
func (d *DrainState) Track() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.inFlight++
}

// End releases one in-flight call registered by Admit or Track. Safe to call
// when the counter is already zero (it will not go negative).
func (d *DrainState) End() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inFlight > 0 {
		d.inFlight--
	}
	if d.inFlight == 0 {
		d.cond.Broadcast()
	}
}

// Start begins draining. Idempotent: a second Start keeps the original
// timestamp so the status endpoint reports when the drain actually began.
func (d *DrainState) Start() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.draining {
		d.draining = true
		d.since = time.Now()
	}
}

// Release stops draining and re-admits calls. Idempotent.
func (d *DrainState) Release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.draining = false
	d.since = time.Time{}
	d.cond.Broadcast()
}

// Draining reports whether new calls are currently being refused.
func (d *DrainState) Draining() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.draining
}

// InFlight returns the number of calls currently admitted and not yet ended.
func (d *DrainState) InFlight() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inFlight
}

// Since returns when the current drain began, or the zero time when not
// draining.
func (d *DrainState) Since() time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.since
}

// WaitDrained blocks until no call is in flight, or until timeout elapses.
// It reports whether the drain completed (true) or timed out (false).
//
// A timeout <= 0 returns immediately with the current state rather than
// blocking forever, so an unauthenticated or careless caller cannot wedge a
// request handler.
func (d *DrainState) WaitDrained(timeout time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.inFlight == 0 {
		return true
	}
	if timeout <= 0 {
		return false
	}

	timedOut := false
	done := make(chan struct{})
	defer close(done)

	go func() {
		t := time.NewTimer(timeout)
		defer t.Stop()
		select {
		case <-t.C:
			d.mu.Lock()
			timedOut = true
			d.cond.Broadcast()
			d.mu.Unlock()
		case <-done:
		}
	}()

	for d.inFlight > 0 && !timedOut {
		d.cond.Wait()
	}
	return d.inFlight == 0
}

// DrainStatus is the JSON shape returned by GET /admin/drain.
type DrainStatus struct {
	Draining bool       `json:"draining"`
	Since    *time.Time `json:"since,omitempty"`
	InFlight int64      `json:"in_flight"`
	// ActiveJobs is FaxTracker's view of queued/in-flight jobs. It is reported
	// for visibility only: it is NOT what WaitDrained waits on (see the type
	// doc for why FaxTracker cannot be trusted as a drain gate). A job that is
	// queued but has not dialed yet is not counted in InFlight, and may still
	// place a call after Drained reports true.
	ActiveJobs int `json:"active_jobs"`
	// Drained reports whether in_flight reached zero within the requested
	// wait window. Omitted when no wait was requested.
	Drained *bool `json:"drained,omitempty"`
}

// Status snapshots the drain state. waitSeconds > 0 blocks until drained or
// the timeout, and reports the outcome in Drained.
func (d *DrainState) Status(activeJobs int, wait time.Duration) DrainStatus {
	st := DrainStatus{
		Draining:   d.Draining(),
		InFlight:   d.InFlight(),
		ActiveJobs: activeJobs,
	}
	if since := d.Since(); !since.IsZero() {
		s := since
		st.Since = &s
	}
	if wait > 0 {
		drained := d.WaitDrained(wait)
		st.Drained = &drained
		st.InFlight = d.InFlight()
	}
	return st
}
