package portal

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"path"
	"strings"
)

// Limits of the outer ZIP file. A live export has one entry, an XLSX file of 131 KB at most.
const (
	maxOuterEntries  = 8
	maxWorkbookBytes = 8 << 20 // decompressed XLSX file, which is a ZIP file itself
)

// openZip reads a ZIP directory with a limit on its entries.
func openZip(body []byte, maxEntries int, what string) (*zip.Reader, error) {
	// zip.NewReader allocates every directory entry, so refuse a flood before that. The outer
	// file can contain the signatures of the inner one, hence the common limit.
	if bytes.Count(body, []byte("PK\x01\x02")) > 4*maxZipEntries {
		return nil, formatErrorf("the %s has too many ZIP entries", what)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, formatErrorf("the file is not a valid %s", what)
	}
	if len(zr.File) > maxEntries {
		return nil, formatErrorf("the %s has too many ZIP entries", what)
	}
	return zr, nil
}

// contextReader stops a long read when its context ends.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// openEntry opens a ZIP entry with a limit on both its declared and its real size.
func openEntry(ctx context.Context, f *zip.File, limit int64) (io.ReadCloser, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, errBodyTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return nil, formatErrorf("the ZIP entry %s cannot be opened", path.Base(f.Name))
	}
	return struct {
		io.Reader
		io.Closer
	}{newCappedReader(contextReader{ctx, rc}, limit), rc}, nil
}

// unwrapExport returns the XLSX file inside of the ZIP file that the portal sends. More than
// one file could mean that the portal splits exports, and reading only one would lose rows.
func unwrapExport(ctx context.Context, body []byte) ([]byte, error) {
	zr, err := openZip(body, maxOuterEntries, "ZIP export")
	if err != nil {
		return nil, err
	}
	if len(zr.File) != 1 || !strings.EqualFold(path.Ext(zr.File[0].Name), ".xlsx") {
		return nil, formatErrorf("the ZIP export does not contain exactly one XLSX file")
	}
	rc, err := openEntry(ctx, zr.File[0], maxWorkbookBytes)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}
