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
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gofaxserver/gofaxlib"
)

// fakeFS records every api command and answers from a per-command script.
// Replies listed for a command are consumed in order; the last one repeats.
type fakeFS struct {
	cmds    []string
	replies map[string][]string
	sleeps  []time.Duration
}

func (f *fakeFS) send(cmd string) (string, error) {
	f.cmds = append(f.cmds, cmd)
	r, ok := f.replies[cmd]
	if !ok || len(r) == 0 {
		return "+OK", nil
	}
	out := r[0]
	if len(r) > 1 {
		f.replies[cmd] = r[1:]
	}
	return out, nil
}

func withFakeFS(t *testing.T, replies map[string][]string) *fakeFS {
	t.Helper()
	f := &fakeFS{replies: replies}
	oldSend, oldSleep, oldProfile := fsAPISend, fsSleep, gofaxlib.Config.FreeSwitch.GatewayProfile
	oldTimeout := fsGatewayGoneTimeout
	fsAPISend = f.send
	fsSleep = func(d time.Duration) { f.sleeps = append(f.sleeps, d) }
	gofaxlib.Config.FreeSwitch.GatewayProfile = "fax"
	t.Cleanup(func() {
		fsAPISend, fsSleep = oldSend, oldSleep
		gofaxlib.Config.FreeSwitch.GatewayProfile = oldProfile
		fsGatewayGoneTimeout = oldTimeout
	})
	return f
}

func assertCmds(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("command sequence:\n got %q\nwant %q", got, want)
	}
}

const invalidGW = "Invalid Gateway!"

func TestFsAPITreatsErrorRepliesAsErrors(t *testing.T) {
	withFakeFS(t, map[string][]string{
		"a": {"-ERR something broke"},
		"b": {"Unknown Command [killgw]"},
		"c": {"Invalid Profile [nope]"},
		"d": {"+OK done"},
	})
	for _, cmd := range []string{"a", "b", "c"} {
		if _, err := fsAPI(cmd); err == nil {
			t.Errorf("fsAPI(%q) returned nil error", cmd)
		}
	}
	if out, err := fsAPI("d"); err != nil || out != "+OK done" {
		t.Errorf("fsAPI(d) = %q, %v", out, err)
	}
}

func TestFsAPIPropagatesTransportError(t *testing.T) {
	withFakeFS(t, nil)
	fsAPISend = func(string) (string, error) { return "", errors.New("dial refused") }
	if _, err := fsAPI("reloadxml"); err == nil {
		t.Fatal("expected transport error")
	}
}

// Create: new gateways only need reloadxml + rescan.
func TestFsCreateSequence(t *testing.T) {
	f := withFakeFS(t, nil)
	if err := fsReloadGateways(); err != nil {
		t.Fatal(err)
	}
	assertCmds(t, f.cmds, []string{"reloadxml", "sofia profile fax rescan"})
}

func TestFsReloadStopsOnError(t *testing.T) {
	f := withFakeFS(t, map[string][]string{"reloadxml": {"-ERR [Missing <configuration> tag]"}})
	if err := fsReloadGateways(); err == nil {
		t.Fatal("expected error")
	}
	assertCmds(t, f.cmds, []string{"reloadxml"})
}

// Delete: valid killgw syntax, then reload.
func TestFsDeleteSequence(t *testing.T) {
	f := withFakeFS(t, map[string][]string{
		"sofia profile fax killgw gw1": {"+OK gateway marked for deletion."},
	})
	if err := fsKillGateway("gw1"); err != nil {
		t.Fatal(err)
	}
	assertCmds(t, f.cmds, []string{
		"sofia profile fax killgw gw1",
		"reloadxml",
		"sofia profile fax rescan",
	})
}

func TestFsDeleteToleratesNeverLoadedGateway(t *testing.T) {
	f := withFakeFS(t, map[string][]string{
		"sofia profile fax killgw gw1": {"-ERR no such gateway."},
	})
	if err := fsKillGateway("gw1"); err != nil {
		t.Fatalf("no such gateway should be tolerated: %v", err)
	}
	assertCmds(t, f.cmds, []string{"sofia profile fax killgw gw1", "reloadxml", "sofia profile fax rescan"})
}

func TestFsDeleteFailsOnUnknownCommand(t *testing.T) {
	f := withFakeFS(t, map[string][]string{
		"sofia profile fax killgw gw1": {"Unknown Command [killgw]"},
	})
	if err := fsKillGateway("gw1"); err == nil {
		t.Fatal("expected error")
	}
	assertCmds(t, f.cmds, []string{"sofia profile fax killgw gw1"})
}

// Update: kill, poll until sofia has destroyed it, then reloadxml + rescan.
func TestFsUpdateSequence(t *testing.T) {
	f := withFakeFS(t, map[string][]string{
		"sofia profile fax killgw gw1": {"+OK gateway marked for deletion."},
		"sofia status gateway gw1":     {"Name gw1\nState REGED", "Name gw1\nState UNREGISTER", invalidGW},
	})
	if err := fsApplyGatewayUpdate("gw1", "gw1"); err != nil {
		t.Fatal(err)
	}
	assertCmds(t, f.cmds, []string{
		"sofia profile fax killgw gw1",
		"sofia status gateway gw1",
		"sofia status gateway gw1",
		"sofia status gateway gw1",
		"reloadxml",
		"sofia profile fax rescan",
	})
	if len(f.sleeps) != 2 || f.sleeps[0] != fsGatewayGonePoll {
		t.Errorf("sleeps = %v, want 2 x %v", f.sleeps, fsGatewayGonePoll)
	}
}

// Update with a rename: the old name is killed and awaited, a stale gateway
// under the new name is cleared too, then reload.
func TestFsUpdateRenameSequence(t *testing.T) {
	f := withFakeFS(t, map[string][]string{
		"sofia profile fax killgw old": {"+OK gateway marked for deletion."},
		"sofia profile fax killgw new": {"-ERR no such gateway."},
		"sofia status gateway old":     {invalidGW},
		"sofia status gateway new":     {invalidGW},
	})
	if err := fsApplyGatewayUpdate("old", "new"); err != nil {
		t.Fatal(err)
	}
	assertCmds(t, f.cmds, []string{
		"sofia profile fax killgw old",
		"sofia status gateway old",
		"sofia profile fax killgw new",
		"sofia status gateway new",
		"reloadxml",
		"sofia profile fax rescan",
	})
}

func TestFsUpdateTimesOutWithoutRescan(t *testing.T) {
	f := withFakeFS(t, map[string][]string{
		"sofia status gateway gw1": {"Name gw1\nState REGED"},
	})
	fsGatewayGoneTimeout = 0
	if err := fsApplyGatewayUpdate("gw1", "gw1"); err == nil || !strings.Contains(err.Error(), "still loaded") {
		t.Fatalf("err = %v, want still-loaded timeout", err)
	}
	for _, c := range f.cmds {
		if c == "sofia profile fax rescan" {
			t.Fatal("rescan must not run while the old gateway is still loaded")
		}
	}
}

func TestFsRestartRetriesOnMinUptime(t *testing.T) {
	const cmd = "sofia profile fax restart"
	f := withFakeFS(t, map[string][]string{
		cmd: {
			"Profile fax must be up for at least 10 seconds to stop/restart.\nPlease wait 7 seconds",
			"Profile fax must be up for at least 10 seconds to stop/restart.\nPlease wait 1 second",
			"Reload XML [Success]\nrestarting: fax",
		},
	})
	if err := fsRestartProfile(); err != nil {
		t.Fatal(err)
	}
	assertCmds(t, f.cmds, []string{cmd, cmd, cmd})
	if want := []time.Duration{8 * time.Second, 2 * time.Second}; !slices.Equal(f.sleeps, want) {
		t.Errorf("sleeps = %v, want %v", f.sleeps, want)
	}
}

func TestFsRestartGivesUpAfterMaxRetries(t *testing.T) {
	const cmd = "sofia profile fax restart"
	f := withFakeFS(t, map[string][]string{
		cmd: {"Profile fax must be up for at least 10 seconds to stop/restart.\nPlease wait 3 seconds"},
	})
	err := fsRestartProfile()
	if err == nil || !strings.Contains(err.Error(), "refused restart") {
		t.Fatalf("err = %v, want refused-restart error", err)
	}
	if len(f.cmds) != fsRestartMaxRetries+1 {
		t.Errorf("sent %d restarts, want %d", len(f.cmds), fsRestartMaxRetries+1)
	}
}

func TestFsRestartErrorReply(t *testing.T) {
	withFakeFS(t, map[string][]string{"sofia profile fax restart": {"Invalid Profile [fax]"}})
	if err := fsRestartProfile(); err == nil {
		t.Fatal("expected error")
	}
}

func TestFsGatewayStateNotLoaded(t *testing.T) {
	withFakeFS(t, map[string][]string{"sofia status gateway gw1": {invalidGW}})
	if got := fsGatewayState("gw1"); got != "not-loaded" {
		t.Errorf("state = %q, want not-loaded", got)
	}
}
