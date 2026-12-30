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
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"gofaxserver/gofaxlib"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// tiffToPdf takes an input TIFF file path, converts it to a PDF using ImageMagick,
// and returns the new PDF file's path. The original TIFF file is left unchanged.
//
// The output path is DERIVED from the input, so concurrent conversions of the
// same TIFF collide on one output file — callers that may run in parallel must
// use tiffToPdfTo with a unique destination.
func tiffToPdf(inputTiff string) (pdfPath string, err error) {
	// Derive the output PDF file name by replacing the TIFF extension with .pdf.
	baseName := strings.TrimSuffix(inputTiff, filepath.Ext(inputTiff))
	return tiffToPdfTo(inputTiff, baseName+".pdf")
}

// tiffToPdfTo converts inputTiff to an explicit output path. Use this whenever
// more than one conversion of the same source may be in flight (parallel
// endpoint delivery), so each unit owns its own output file and can clean it up
// without deleting a sibling's.
func tiffToPdfTo(inputTiff, pdfPath string) (string, error) {
	cmd := exec.Command("magick", inputTiff, pdfPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to convert TIFF to PDF: %v, output: %s", err, string(output))
	}

	return pdfPath, nil
}

// countTiffPages returns the number of pages (images) in a TIFF file using
// ImageMagick's identify. Used at intake so outbound jobs carry their true
// total page count before SpanDSP reports Fax-Document-Total-Pages at hangup.
// (identify prints one line per image; the "%n" format is not used because it
// repeats the count once per image, e.g. "151515" for 15 pages.)
func countTiffPages(inputTiff string) (int, error) {
	cmd := exec.Command("magick", "identify", inputTiff)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("failed to identify TIFF page count: %v, output: %s", err, string(output))
	}
	pages := 0
	for _, line := range strings.Split(string(output), "\n") {
		if strings.TrimSpace(line) != "" {
			pages++
		}
	}
	if pages == 0 {
		return 0, fmt.Errorf("no images found in TIFF %s", inputTiff)
	}
	return pages, nil
}

// detectContentType is http.DetectContentType plus TIFF, which the standard
// library does not recognize (it reports application/octet-stream).
func detectContentType(data []byte) string {
	for _, sig := range []string{"II*\x00", "MM\x00*", "II+\x00", "MM\x00+"} { // classic, then BigTIFF
		if bytes.HasPrefix(data, []byte(sig)) {
			return "image/tiff"
		}
	}
	return http.DetectContentType(data)
}

// uploadedTiffTimeout caps ImageMagick on an uploaded TIFF.
const uploadedTiffTimeout = 90 * time.Second

// uploadedTiffToPdf converts an uploaded TIFF to PDF. The explicit format
// prefixes stop ImageMagick from choosing another decoder by content.
func uploadedTiffToPdf(tiffPath, pdfPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), uploadedTiffTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, "magick", "tiff:"+tiffPath, "pdf:"+pdfPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to read TIFF: %v, output: %s", err, truncateGSOutput(output))
	}
	return nil
}

// documentToTiff saves an uploaded PDF or TIFF and renders it to a fax-ready
// TIFF. Ghostscript can't read TIFF, so those are converted to PDF first and
// then share the same path, which also normalizes their size and resolution.
func documentToTiff(docID uuid.UUID, fileExtension, contentType string, file io.Reader) (fileName string, err error) {
	fileFormat := "temp_%s%s"

	// Save uploaded file to a temporary location.
	tempFile := filepath.Join(gofaxlib.Config.Faxing.TempDir, fmt.Sprintf(fileFormat, docID, fileExtension))
	tmpFile, err := os.Create(tempFile)
	if err != nil {
		return "", errors.New("failed to create temp file: " + err.Error())
	}
	defer func() {
		tmpFile.Close()
		// Optionally remove the temp file later.
	}()

	if _, err = io.Copy(tmpFile, file); err != nil {
		return "", errors.New("failed to save document: " + err.Error())
	}

	if contentType == "image/tiff" {
		pdfFile := tempFile + ".pdf"
		defer os.Remove(tempFile)
		defer os.Remove(pdfFile)
		if err := uploadedTiffToPdf(tempFile, pdfFile); err != nil {
			return "", err
		}
		tempFile = pdfFile
	}

	// Determine output path for TIFF.
	destFile := filepath.Join(gofaxlib.Config.Faxing.TempDir, fmt.Sprintf(tempFileFormat, docID))
	// Convert the file to TIFF using Ghostscript, invoked directly (no
	// shell). Combined output is captured for diagnostics: gs is known to
	// exit 0 while producing no output for some documents, so the exit code
	// alone is NOT trusted — the output file is verified afterwards.
	//cmdStr := fmt.Sprintf("magick %s -density 204x196 -resize '1728x2156!' -background white -alpha background -compress Group4 %s", tempFile, destFile)
	cmd := exec.Command("gs",
		"-q", "-r204x196", "-g1728x2156", "-dNOPAUSE", "-dBATCH", "-dSAFER",
		"-dPDFFitPage", "-sDEVICE=tiffg3", "-sOutputFile="+destFile, "--", tempFile,
	)
	gsOutput, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to convert document: %v, output: %s", err, truncateGSOutput(gsOutput))
	}
	if err := verifyTiffOutput(destFile, gsOutput); err != nil {
		return "", err
	}
	os.Remove(tempFile)

	return destFile, nil
}

// verifyTiffOutput guards against ghostscript exiting 0 without producing a
// usable TIFF (observed in production: the doomed job then failed at dial
// time with a cryptic "stat ...: no such file or directory"). A valid tiffg3
// conversion always writes a non-empty file, so a missing or zero-byte output
// means the document could not be rendered to fax format.
func verifyTiffOutput(destFile string, gsOutput []byte) error {
	info, err := os.Stat(destFile)
	if err != nil {
		return fmt.Errorf("conversion produced no output file: %v, gs output: %s", err, truncateGSOutput(gsOutput))
	}
	if info.Size() == 0 {
		return fmt.Errorf("conversion produced an empty output file, gs output: %s", truncateGSOutput(gsOutput))
	}
	return nil
}

// truncateGSOutput keeps error messages bounded while preserving the tail of
// ghostscript's output, where the relevant diagnostics usually are.
func truncateGSOutput(out []byte) string {
	const max = 500
	s := strings.TrimSpace(string(out))
	if len(s) > max {
		return "…" + s[len(s)-max:]
	}
	return s
}
