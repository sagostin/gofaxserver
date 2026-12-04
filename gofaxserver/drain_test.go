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
	"testing"
	"time"
)

func TestDrainAdmitsWhenNotDraining(t *testing.T) {
	d := NewDrainState()
	if !d.Admit() {
		t.Fatal("Admit must succeed while not draining")
	}
	if got := d.InFlight(); got != 1 {
		t.Errorf("InFlight = %d, want 1", got)
	}
	d.End()
	if got := d.InFlight(); got != 0 {
		t.Errorf("InFlight = %d, want 0 after End", got)
	}
}

func TestDrainRefusesNewCallsButKeepsInFlight(t *testing.T) {
	d := NewDrainState()
	if !d.Admit() {
		t.Fatal("first call must be admitted")
	}

	d.Start()

	if d.Admit() {
		t.Error("Admit must refuse while draining")
	}
	if got := d.InFlight(); got != 1 {
		t.Errorf("InFlight = %d, want 1 (the pre-drain call must survive)", got)
	}

	// The already-admitted call still completes and unblocks the drain.
	d.End()
	if !d.WaitDrained(0) {
		t.Error("WaitDrained must report drained once in-flight reaches zero")
	}
}

func TestDrainTrackNeverRefuses(t *testing.T) {
	d := NewDrainState()
	d.Start()

	// Track is for jobs admitted BEFORE the drain: their retries must still
	// run, so it must not be gated by the drain flag.
	d.Track()
	if got := d.InFlight(); got != 1 {
		t.Errorf("InFlight = %d, want 1 — Track must register even while draining", got)
	}
	d.End()
	if !d.WaitDrained(0) {
		t.Error("must report drained after the tracked call ends")
	}
}

func TestDrainEndNeverGoesNegative(t *testing.T) {
	d := NewDrainState()
	d.End()
	d.End()
	if got := d.InFlight(); got != 0 {
		t.Errorf("InFlight = %d, want 0 (unbalanced End must not underflow)", got)
	}
	// A subsequent Admit must still work.
	if !d.Admit() {
		t.Error("Admit must succeed after unbalanced End calls")
	}
}

func TestDrainStartIsIdempotentAndReleaseResets(t *testing.T) {
	d := NewDrainState()
	d.Start()
	first := d.Since()
	if first.IsZero() {
		t.Fatal("Since must be set while draining")
	}

	time.Sleep(5 * time.Millisecond)
	d.Start()
	if !d.Since().Equal(first) {
		t.Error("a second Start must preserve the original drain timestamp")
	}

	d.Release()
	if d.Draining() {
		t.Error("must not be draining after Release")
	}
	if !d.Since().IsZero() {
		t.Error("Since must be zero after Release")
	}
	if !d.Admit() {
		t.Error("Admit must succeed after Release")
	}
}

func TestDrainWaitDrainedTimesOut(t *testing.T) {
	d := NewDrainState()
	d.Admit() // never ended

	start := time.Now()
	if d.WaitDrained(50 * time.Millisecond) {
		t.Error("WaitDrained must report false when a call never ends")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("WaitDrained blocked for %v; expected to honour the timeout", elapsed)
	}
}

func TestDrainWaitDrainedZeroTimeoutDoesNotBlock(t *testing.T) {
	d := NewDrainState()
	d.Admit()

	start := time.Now()
	if d.WaitDrained(0) {
		t.Error("WaitDrained(0) must report false while a call is in flight")
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Errorf("WaitDrained(0) blocked for %v; must return immediately", elapsed)
	}
}

// TestDrainAdmitIsAtomicWithStart is the race the design exists to close: a
// drain must never observe "zero in flight" while a call that passed the gate
// is still registering. Admit and Start are mutually exclusive under d.mu, so
// exactly one of these outcomes holds per iteration.
func TestDrainAdmitIsAtomicWithStart(t *testing.T) {
	const iterations = 500
	leaked := 0

	for i := 0; i < iterations; i++ {
		d := NewDrainState()

		var wg sync.WaitGroup
		wg.Add(2)

		var admitted bool
		go func() {
			defer wg.Done()
			admitted = d.Admit()
		}()
		go func() {
			defer wg.Done()
			d.Start()
		}()
		wg.Wait()

		// If the drain started first, Admit refused and nothing is in flight.
		// If Admit won, the drain must see it.
		if admitted && d.InFlight() == 0 {
			leaked++
		}
		if !admitted && d.InFlight() != 0 {
			t.Fatal("refused Admit must not increment the counter")
		}
		if admitted {
			d.End()
		}
	}

	if leaked != 0 {
		t.Errorf("%d/%d iterations admitted a call that the drain then failed to see", leaked, iterations)
	}
}

// TestDrainConcurrentBalance checks the counter stays consistent under
// concurrent admit/end churn with a drain in the middle.
func TestDrainConcurrentBalance(t *testing.T) {
	d := NewDrainState()

	var wg sync.WaitGroup
	const workers = 50

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if d.Admit() {
					d.End()
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 50; j++ {
			d.Start()
			d.Release()
		}
	}()

	wg.Wait()

	if got := d.InFlight(); got != 0 {
		t.Errorf("InFlight = %d after all workers finished, want 0", got)
	}
}

func TestDrainStatusShape(t *testing.T) {
	d := NewDrainState()
	d.Admit()

	st := d.Status(7, 0)
	if st.Draining {
		t.Error("must not report draining")
	}
	if st.InFlight != 1 {
		t.Errorf("InFlight = %d, want 1", st.InFlight)
	}
	if st.ActiveJobs != 7 {
		t.Errorf("ActiveJobs = %d, want 7 (passed through, not derived)", st.ActiveJobs)
	}
	if st.Drained != nil {
		t.Error("Drained must be omitted when no wait was requested")
	}
	if st.Since != nil {
		t.Error("Since must be nil when not draining")
	}

	d.Start()
	st = d.Status(0, 20*time.Millisecond)
	if !st.Draining || st.Since == nil {
		t.Error("must report draining with a timestamp")
	}
	if st.Drained == nil {
		t.Fatal("Drained must be populated when a wait was requested")
	}
	if *st.Drained {
		t.Error("Drained must be false while a call is still in flight")
	}
}
