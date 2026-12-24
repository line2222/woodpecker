package server

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Autumn-27/woodpecker/db"
	"github.com/Autumn-27/woodpecker/report"
)

// writeFindingsMarkdownZip writes one Markdown file per finding into a zip.
func writeFindingsMarkdownZip(out io.Writer, findings []*db.DBFinding, now time.Time) error {
	zw := zip.NewWriter(out)
	used := map[string]int{}
	for _, f := range findings {
		base := report.FindingFilename(f)
		name := base
		if n := used[base]; n > 0 {
			name = fmt.Sprintf("%s-%d.md", strings.TrimSuffix(base, ".md"), n+1)
		}
		used[base]++
		w, err := zw.Create(name)
		if err != nil {
			zw.Close()
			return err
		}
		if _, err = io.WriteString(w, report.SingleFindingMarkdown(f, now)); err != nil {
			zw.Close()
			return err
		}
	}
	return zw.Close()
}

// buildFindingsMarkdownZip writes the zip to a temp path, syncs it, and verifies
// every entry is readable before the caller starts the HTTP download response.
func buildFindingsMarkdownZip(path string, findings []*db.DBFinding, now time.Time) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := writeFindingsMarkdownZip(f, findings, now)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		for _, e := range []error{writeErr, syncErr, closeErr} {
			if e != nil {
				return e
			}
		}
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	for _, entry := range archive.File {
		r, err := entry.Open()
		if err != nil {
			return err
		}
		_, readErr := io.Copy(io.Discard, r)
		if err := readErr; err != nil {
			r.Close()
			return err
		}
		if err := r.Close(); err != nil {
			return err
		}
	}
	return nil
}
