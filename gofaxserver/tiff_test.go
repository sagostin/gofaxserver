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
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gofaxserver/gofaxlib"

	"github.com/google/uuid"
)

// verifyTiffOutput is the guard against ghostscript exiting 0 without
// producing a usable TIFF (the production failure that queued doomed jobs
// which later died at dial time with "stat ...: no such file or directory").
func TestVerifyTiffOutput(t *testing.T) {
	dir := t.TempDir()

	missing := filepath.Join(dir, "missing.tiff")
	err := verifyTiffOutput(missing, []byte("gs said something"))
	if err == nil || !strings.Contains(err.Error(), "no output file") {
		t.Errorf("missing file: expected 'no output file' error, got %v", err)
	}
	// The gs diagnostics must ride along — they are the only clue for why
	// a document failed to render.
	if err != nil && !strings.Contains(err.Error(), "gs said something") {
		t.Errorf("error should carry the gs output tail, got %q", err.Error())
	}

	empty := filepath.Join(dir, "empty.tiff")
	if werr := os.WriteFile(empty, nil, 0644); werr != nil {
		t.Fatal(werr)
	}
	if err := verifyTiffOutput(empty, nil); err == nil || !strings.Contains(err.Error(), "empty output file") {
		t.Errorf("zero-byte file: expected 'empty output file' error, got %v", err)
	}

	valid := filepath.Join(dir, "valid.tiff")
	if werr := os.WriteFile(valid, []byte("II*\x00not-a-real-tiff-but-nonempty"), 0644); werr != nil {
		t.Fatal(werr)
	}
	if err := verifyTiffOutput(valid, nil); err != nil {
		t.Errorf("non-empty file: unexpected error %v", err)
	}
}

func TestTruncateGSOutput(t *testing.T) {
	if got := truncateGSOutput([]byte("  short output  \n")); got != "short output" {
		t.Errorf("short output should pass through trimmed, got %q", got)
	}
	long := strings.Repeat("x", 1000)
	got := truncateGSOutput([]byte(long))
	if !strings.HasPrefix(got, "…") {
		t.Errorf("long output should be prefixed with an ellipsis")
	}
	if len(got) > 510 {
		t.Errorf("long output should be truncated to ~500 chars, got %d bytes", len(got))
	}
	if got := truncateGSOutput(nil); got != "" {
		t.Errorf("nil output should render empty, got %q", got)
	}
}

func TestDetectContentType(t *testing.T) {
	for in, want := range map[string]string{
		"II*\x00rest":  "image/tiff",
		"MM\x00*rest":  "image/tiff",
		"II+\x00rest":  "image/tiff",
		"MM\x00+rest":  "image/tiff",
		"%PDF-1.4":     "application/pdf",
		"II":           "text/plain; charset=utf-8",
		"\x00\x01\x02": "application/octet-stream",
	} {
		if got := detectContentType([]byte(in)); got != want {
			t.Errorf("detectContentType(%q) = %q, want %q", in, got, want)
		}
	}
}

// testTIFF builds an uncompressed 1-bit TIFF at standard fax resolution
// (204x98 dpi, 1728x1078 = one Letter page) with one black band per page.
func testTIFF(pages int) []byte {
	const w, h = 1728, 1078
	le := binary.LittleEndian
	buf := []byte("II*\x00\x00\x00\x00\x00")
	link := 4 // offset of the pointer to the next directory
	for p := 0; p < pages; p++ {
		pix := len(buf)
		buf = append(buf, make([]byte, w/8*h)...)
		for i := pix + w/8*100; i < pix+w/8*200; i++ {
			buf[i] = 0xff
		}
		res := len(buf)
		for _, v := range []uint32{204, 1, 98, 1} {
			buf = le.AppendUint32(buf, v)
		}
		le.PutUint32(buf[link:], uint32(len(buf)))
		tags := [][3]uint32{ // tag, type (3 short, 4 long, 5 rational), value
			{256, 4, w}, {257, 4, h}, {258, 3, 1}, {259, 3, 1}, {262, 3, 0},
			{273, 4, uint32(pix)}, {277, 3, 1}, {278, 4, h}, {279, 4, w / 8 * h},
			{282, 5, uint32(res)}, {283, 5, uint32(res + 8)}, {296, 3, 2},
		}
		buf = le.AppendUint16(buf, uint16(len(tags)))
		for _, t := range tags {
			buf = le.AppendUint16(buf, uint16(t[0]))
			buf = le.AppendUint16(buf, uint16(t[1]))
			buf = le.AppendUint32(buf, 1)
			buf = le.AppendUint32(buf, t[2])
		}
		link = len(buf)
		buf = le.AppendUint32(buf, 0)
	}
	return buf
}

// TestDocumentToTiffFromTIFF runs the real tools when they are installed.
func TestDocumentToTiffFromTIFF(t *testing.T) {
	for _, bin := range []string{"magick", "gs"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not installed")
		}
	}
	old := gofaxlib.Config.Faxing.TempDir
	defer func() { gofaxlib.Config.Faxing.TempDir = old }()
	gofaxlib.Config.Faxing.TempDir = t.TempDir()

	out, err := documentToTiff(uuid.New(), ".tif", "image/tiff", bytes.NewReader(testTIFF(2)))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := countTiffPages(out); err != nil || n != 2 {
		t.Errorf("pages = %d, %v; want 2", n, err)
	}
	size, err := exec.Command("magick", "identify", "-format", "%wx%h", out+"[0]").Output()
	if err != nil || string(size) != "1728x2156" {
		t.Errorf("size = %s, %v; want 1728x2156", size, err)
	}

	// Damaged input must fail, and nothing but the good output may remain.
	if _, err := documentToTiff(uuid.New(), ".tif", "image/tiff", bytes.NewReader(testTIFF(1)[:3000])); err == nil {
		t.Error("damaged TIFF was accepted")
	}
	left, _ := os.ReadDir(gofaxlib.Config.Faxing.TempDir)
	if len(left) != 1 {
		t.Errorf("temp dir holds %d files, want only the output: %v", len(left), left)
	}
}
