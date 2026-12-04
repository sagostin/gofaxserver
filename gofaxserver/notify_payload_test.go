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
	"testing"
	"time"

	"gofaxserver/gofaxlib"

	"github.com/google/uuid"
)

// Regression coverage for the "0 pages / FAILED (unknown error)" notify bug.
//
// An outbound portal submission whose gateway attempts never connected produced
// an email reporting zero pages and no reason, even though the document's page
// count was known at intake and recorded on the job's submission leg.

func legJob(kind string, success bool, transferred, total uint, resultText, hangupCause, status string, start, end time.Time) *FaxJob {
	return &FaxJob{
		CallUUID: uuid.New(),
		Status:   status,
		Endpoints: []*Endpoint{
			{EndpointType: kind},
		},
		Result: &gofaxlib.FaxResult{
			Success:          success,
			TransferredPages: transferred,
			TotalPages:       total,
			ResultText:       resultText,
			HangupCause:      hangupCause,
			StartTs:          start,
			EndTs:            end,
		},
	}
}

// TestPayloadFallsBackToIntakePageCount reproduces the reported failure: three
// gateway attempts that never connected (zero pages, no result text, no hangup
// cause) must still report the document total recorded at intake, and a real
// reason rather than nothing.
func TestPayloadFallsBackToIntakePageCount(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)

	nfr := NotifyFaxResults{
		// The job's own result is the intake placeholder and carries the
		// document's page count (see handleDocumentUpload).
		FaxJob: &FaxJob{
			UUID: uuid.New(),
			Result: &gofaxlib.FaxResult{
				HangupCause: placeholderHangupCause,
				ResultText:  "queued",
				Success:     false,
				TotalPages:  4,
			},
		},
		Results: map[string]*FaxJob{
			"a": legJob("gateway", false, 0, 0, "", "", "send error", t0, t0.Add(100*time.Millisecond)),
			"b": legJob("gateway", false, 0, 0, "", "", "send error", t0.Add(time.Minute), t0.Add(time.Minute+2*time.Second)),
			"c": legJob("gateway", false, 0, 0, "", "", "send error", t0.Add(2*time.Minute), t0.Add(2*time.Minute+3*time.Second)),
		},
	}

	p := nfr.buildPortalStatusPayload()

	if p.Success {
		t.Error("job must report failure")
	}
	if p.TotalPages != 4 {
		t.Errorf("TotalPages = %d, want 4 (intake document count)", p.TotalPages)
	}
	if p.TransferredPages != 0 {
		t.Errorf("TransferredPages = %d, want 0 (nothing ever connected)", p.TransferredPages)
	}
	// The email's cause chain is HangupCause -> ResultText -> "unknown error".
	// A per-attempt Status must be surfaced before falling through to unknown.
	if p.ResultText == "" && p.HangupCause == "" {
		t.Error("payload must carry a reason so the email does not say 'unknown error'")
	}
	if p.ResultText != "send error" {
		t.Errorf("ResultText = %q, want %q from the attempt status", p.ResultText, "send error")
	}
	if p.Attempts != 3 {
		t.Errorf("Attempts = %d, want 3", p.Attempts)
	}
}

// TestPayloadSpansAllAttempts: on a retried job the email's Started/Completed
// must cover the whole job, not only the chosen (last) attempt's window.
func TestPayloadSpansAllAttempts(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)
	last := t0.Add(2*time.Minute + 3*time.Second)

	nfr := NotifyFaxResults{
		FaxJob: &FaxJob{UUID: uuid.New()},
		Results: map[string]*FaxJob{
			"a": legJob("gateway", false, 0, 0, "", "", "send error", t0, t0.Add(100*time.Millisecond)),
			"b": legJob("gateway", false, 0, 0, "", "", "send error", t0.Add(time.Minute), t0.Add(time.Minute+2*time.Second)),
			"c": legJob("gateway", false, 0, 0, "", "", "send error", t0.Add(2*time.Minute), last),
		},
	}

	p := nfr.buildPortalStatusPayload()

	if !p.StartTs.Equal(t0) {
		t.Errorf("StartTs = %v, want the first attempt's start %v", p.StartTs, t0)
	}
	if !p.EndTs.Equal(last) {
		t.Errorf("EndTs = %v, want the last attempt's end %v", p.EndTs, last)
	}
}

// TestPayloadTransmissionOutranksDelivery: a fax that never went out must not
// read as succeeded merely because a copy reached a delivery endpoint.
func TestPayloadTransmissionOutranksDelivery(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)

	nfr := NotifyFaxResults{
		FaxJob: &FaxJob{UUID: uuid.New()},
		Results: map[string]*FaxJob{
			"tx":       legJob("gateway", false, 0, 0, "NO ANSWER", "NO_ANSWER", "send error", t0, t0.Add(time.Second)),
			"delivery": legJob("portal", true, 4, 4, "status 200", "", "status 200", t0.Add(2*time.Second), t0.Add(3*time.Second)),
		},
	}

	p := nfr.buildPortalStatusPayload()

	if p.Success {
		t.Error("a failed transmission must not be overridden by a successful delivery leg")
	}
	if p.ResultText != "NO ANSWER" {
		t.Errorf("ResultText = %q, want the transmission leg's %q", p.ResultText, "NO ANSWER")
	}
	if p.HangupCause != "NO_ANSWER" {
		t.Errorf("HangupCause = %q, want NO_ANSWER from the transmission leg", p.HangupCause)
	}
	// Pages are still the max across legs: the delivery leg transported the
	// whole document.
	if p.TotalPages != 4 {
		t.Errorf("TotalPages = %d, want 4", p.TotalPages)
	}
}

// TestPayloadSuccessfulTransmissionStillWins guards the precedence change: a
// successful transmission must keep deciding the outcome.
func TestPayloadSuccessfulTransmissionStillWins(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)

	nfr := NotifyFaxResults{
		FaxJob: &FaxJob{UUID: uuid.New()},
		Results: map[string]*FaxJob{
			"fail": legJob("gateway", false, 0, 0, "BUSY", "USER_BUSY", "send error", t0, t0.Add(time.Second)),
			"ok":   legJob("gateway", true, 4, 4, "OK", "NORMAL_CLEARING", "", t0.Add(time.Minute), t0.Add(time.Minute+time.Second)),
		},
	}

	p := nfr.buildPortalStatusPayload()
	if !p.Success {
		t.Error("a successful transmission must decide the outcome")
	}
	if p.ResultText != "OK" {
		t.Errorf("ResultText = %q, want OK", p.ResultText)
	}
}

// TestPayloadDeliveryOnlyUnchanged: with no transmission leg, a successful
// delivery still decides the outcome (existing behaviour preserved).
func TestPayloadDeliveryOnlyUnchanged(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)

	nfr := NotifyFaxResults{
		FaxJob: &FaxJob{UUID: uuid.New()},
		Results: map[string]*FaxJob{
			"d": legJob("webhook", true, 3, 3, "status 201", "", "status 201", t0, t0.Add(time.Second)),
		},
	}

	p := nfr.buildPortalStatusPayload()
	if !p.Success {
		t.Error("a successful delivery-only job must report success")
	}
	if p.TransferredPages != 3 || p.TotalPages != 3 {
		t.Errorf("pages = %d/%d, want 3/3", p.TransferredPages, p.TotalPages)
	}
}

// TestPayloadCallLegStillAuthoritative: inbound receptions must keep winning
// over later delivery legs.
func TestPayloadCallLegStillAuthoritative(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)

	nfr := NotifyFaxResults{
		FaxJob: &FaxJob{UUID: uuid.New()},
		Results: map[string]*FaxJob{
			"rx": legJob("reception", false, 2, 10, "", "NORMAL_CLEARING", "", t0, t0.Add(time.Second)),
			"d":  legJob("portal", true, 2, 10, "status 200", "", "status 200", t0.Add(2*time.Second), t0.Add(3*time.Second)),
		},
	}

	p := nfr.buildPortalStatusPayload()
	if p.Success {
		t.Error("a failed reception must not be flipped to success by a delivery leg")
	}
	if p.HangupCause != "NORMAL_CLEARING" {
		t.Errorf("HangupCause = %q, want the reception leg's", p.HangupCause)
	}
}

// TestDeriveGroupPagesMaxAcrossLegs: the All Jobs group must report the
// document total recorded on the submission leg when no attempt transferred
// anything — matching the portal poller.
func TestDeriveGroupPagesMaxAcrossLegs(t *testing.T) {
	base := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)
	legs := []FaxJobResult{
		leg("submission", 0, true, base),
		leg("transmission", 1, false, base.Add(time.Second)),
		leg("transmission", 2, false, base.Add(time.Minute)),
	}
	legs[0].TotalPages = 4 // intake document count on the submission leg

	g := deriveGroup(uuid.New(), legs)

	if g.TotalPages != 4 {
		t.Errorf("TotalPages = %d, want 4 from the submission leg", g.TotalPages)
	}
	if g.TransferredPages != 0 {
		t.Errorf("TransferredPages = %d, want 0", g.TransferredPages)
	}
	if g.Success {
		t.Error("group must report failure (transmission attempts failed)")
	}
}

// TestDeriveGroupPagesStillPreferHigherAttempt guards the max-across-legs
// change against regressions when an attempt did transfer pages.
func TestDeriveGroupPagesStillPreferHigherAttempt(t *testing.T) {
	base := time.Date(2026, 12, 4, 21, 19, 34, 0, time.UTC)
	legs := []FaxJobResult{
		leg("submission", 0, true, base),
		leg("transmission", 1, true, base.Add(time.Second)),
	}
	legs[0].TotalPages = 4
	legs[1].TransferredPages, legs[1].TotalPages = 4, 4

	g := deriveGroup(uuid.New(), legs)
	if g.TransferredPages != 4 || g.TotalPages != 4 {
		t.Errorf("pages = %d/%d, want 4/4", g.TransferredPages, g.TotalPages)
	}
}
