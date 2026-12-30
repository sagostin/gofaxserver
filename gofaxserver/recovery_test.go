package gofaxserver

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFaxFileJobID(t *testing.T) {
	id := uuid.New()
	if got, ok := faxFileJobID("fax_" + id.String() + ".tiff"); !ok || got != id {
		t.Errorf("got %v, %v", got, ok)
	}
	for _, name := range []string{
		"fax_" + id.String() + ".pdf", "fax_" + id.String() + ".tiff.recovery",
		"first_" + id.String() + ".tiff", "fax_nope.tiff", "fax_.tiff", "",
	} {
		if _, ok := faxFileJobID(name); ok {
			t.Errorf("%q accepted", name)
		}
	}
}

func TestJobFromLegs(t *testing.T) {
	ts := time.Date(2026, 12, 30, 17, 49, 27, 0, time.UTC)
	rec := FaxJobResult{
		JobUUID: uuid.New(), CallUUID: uuid.New(), ResultType: "reception",
		CallerIdNumber: "5550001111", CalleeNumber: "5550002222", DstTenantID: 4,
		SourceInfo: `{"source_type":"gateway","source":"carrier"}`,
		Success:    true, TransferredPages: 8, HangupCause: "NORMAL_CLEARING", Ts: &ts,
	}
	partial, empty, badSource := rec, rec, rec
	partial.Success = false
	empty.Success, empty.TransferredPages = false, 0
	badSource.SourceInfo = ""
	leg := func(kind string, ok bool) FaxJobResult {
		return FaxJobResult{ResultType: kind, Success: ok, TransferredPages: 8}
	}

	for _, tc := range []struct {
		name    string
		legs    []FaxJobResult
		recover bool
		wantErr bool
	}{
		{"reception only", []FaxJobResult{rec}, true, false},
		{"partial reception", []FaxJobResult{partial}, true, false},
		{"stopped between retries", []FaxJobResult{rec, leg("transmission", false), leg("delivery", false)}, true, false},
		{"already sent to a PBX", []FaxJobResult{rec, leg("transmission", false), leg("transmission", true)}, false, false},
		{"already delivered", []FaxJobResult{rec, leg("delivery", true)}, false, false},
		{"no pages", []FaxJobResult{empty}, false, false},
		{"outbound submission", []FaxJobResult{leg("submission", true)}, false, false},
		{"bridged call", []FaxJobResult{leg("bridge", true)}, false, false},
		{"unknown file", nil, false, false},
		{"unknown source", []FaxJobResult{badSource}, false, true},
	} {
		job, err := jobFromLegs(tc.legs, "/tmp/f.tiff")
		if (job != nil) != tc.recover || (err != nil) != tc.wantErr {
			t.Errorf("%s: job = %v, err = %v", tc.name, job, err)
		}
	}

	job, _ := jobFromLegs([]FaxJobResult{rec}, "/tmp/f.tiff")
	if job.UUID != rec.JobUUID || job.CalleeNumber != "5550002222" || job.CallerIdNumber != "5550001111" ||
		job.DstTenantID != 4 || job.FileName != "/tmp/f.tiff" || !job.Recovered || !job.Ts.Equal(ts) ||
		job.SourceInfo.Source != "carrier" || job.SourceInfo.SourceType != "gateway" ||
		!job.Result.Success || job.Result.TransferredPages != 8 {
		t.Errorf("job not restored: %+v, result %+v", job, job.Result)
	}
	// The stored reception must still classify as one, not as an attempt.
	if kind, _, _, _, gw := classifyFaxResult(job); kind != "reception" || gw != "carrier" {
		t.Errorf("classified as %s via %s", kind, gw)
	}
}

func TestClaimRecovery(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fax_x.tiff")
	for i := 1; i <= maxRecoveryAttempts+2; i++ {
		ok, err := claimRecovery(file)
		if err != nil || ok != (i <= maxRecoveryAttempts) {
			t.Errorf("attempt %d: %v, %v", i, ok, err)
		}
	}
	if _, err := os.Stat(recoveryMarker(file)); err != nil {
		t.Error(err)
	}
	if ok, err := claimRecovery(filepath.Join(t.TempDir(), "missing", "fax_x.tiff")); ok || err == nil {
		t.Error("claimed without being able to record it")
	}
}

func TestLookupSent(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		out  string
		err  error
		gw   string
		sent bool
	}{
		{"sent:pbx", nil, "pbx", true},
		{"sent:", nil, "", true},
		{"", nil, "", false},
		{"-ERR no reply", nil, "", false},
		{"sent:pbx", errors.New("refused"), "", false},
	} {
		gw, sent := lookupSent(id, func(cmd string) (string, error) {
			if cmd != "db select/gofax_sent/"+id.String() {
				t.Errorf("unexpected command %q", cmd)
			}
			return tc.out, tc.err
		})
		if sent != tc.sent || (sent && gw != tc.gw) {
			t.Errorf("%q: got %q, %v", tc.out, gw, sent)
		}
	}
	if got, want := recordSentHook(id, []string{"pbx"}), "db insert/gofax_sent/"+id.String()+"/sent:pbx"; got != want {
		t.Errorf("hook = %q, want %q", got, want)
	}
	if got, want := recordSentHook(id, []string{"a", "b"}), "db insert/gofax_sent/"+id.String()+"/sent:"; got != want {
		t.Errorf("hook = %q, want %q", got, want)
	}
}

func TestSentLeg(t *testing.T) {
	job, err := jobFromLegs([]FaxJobResult{{
		JobUUID: uuid.New(), ResultType: "reception", Success: true, TransferredPages: 3,
		SourceInfo: `{"source_type":"gateway","source":"carrier"}`,
	}}, "/tmp/f.tiff")
	if err != nil || !isReceivedFax(job) {
		t.Fatalf("job = %+v, err = %v", job, err)
	}
	leg := sentLeg(job, "pbx")
	kind, _, _, attempt, gw := classifyFaxResult(leg)
	if kind != "transmission" || attempt != 1 || gw != "pbx" || !leg.Result.Success || leg.Result.TransferredPages != 3 {
		t.Errorf("leg stored as %s attempt %d via %s: %+v", kind, attempt, gw, leg.Result)
	}
	if len(job.Endpoints) != 0 || job.Result.ResultText != "" {
		t.Error("sentLeg changed the job")
	}
}

func TestWaitForCall(t *testing.T) {
	old := recoveryPoll
	recoveryPoll = time.Millisecond
	defer func() { recoveryPoll = old }()

	id := uuid.New()
	replies := []string{"", "", "true", "true", "false"}
	calls, reasons := 0, 0
	waitForCall(id, func(cmd string) (string, error) {
		if cmd != "uuid_exists "+id.String() {
			t.Errorf("unexpected command %q", cmd)
		}
		calls++
		if out := replies[calls-1]; out != "" {
			return out, nil
		}
		return "", errors.New("refused")
	}, func(string) { reasons++ })
	if calls != 5 || reasons != 2 {
		t.Errorf("calls = %d, reasons = %d; want 5, 2", calls, reasons)
	}
}
