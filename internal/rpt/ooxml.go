package rpt

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
)

// Workbook safety limits. The live workbooks have two sheets and about 20 ZIP entries.
const (
	maxZipEntries        = 512
	maxMetadataBytes     = 1 << 20  // workbook.xml and its relationships
	maxSharedStringBytes = 16 << 20 // decompressed sharedStrings.xml; the largest live one is 6.2 MB
	maxSharedStrings     = 1_000_000
	maxSheetColumns      = 256
	maxCellBytes         = 32 << 10  // Excel allows 32,767 characters
	maxTokenBytes        = 256 << 10 // one XML token: a full cell with every character escaped
	maxAttributes        = 64        // of one element; the live files have up to 10
	maxXMLDepth          = 32
)

// workbookLimits bounds the decompressed worksheets of one kind of workbook.
type workbookLimits struct {
	bytes int64 // all worksheets together, and each one
	rows  int
}

var (
	// The largest live ministry sheet has 77 MB and 38,000 rows.
	ministryLimits = workbookLimits{bytes: 192 << 20, rows: 200_000}
	// The live civil servant sheet has 306 MB and 217,544 rows. It is only ever streamed.
	nationalLimits = workbookLimits{bytes: 384 << 20, rows: 1_048_576}
)

const workbookPath = "xl/workbook.xml"

// workbook gives streaming access to the sheets of an XLSX file held in memory.
type workbook struct {
	parts   map[string]*zip.File
	sheets  map[string]string // folded sheet name to part name
	names   []string          // sheet names as published, in workbook order
	strings string            // part name of the shared strings, or ""
	limits  workbookLimits
}

// openWorkbook checks the ZIP directory and resolves sheet names through workbook.xml
// and its relationships. It reads no sheet.
func openWorkbook(ctx context.Context, body []byte, limits workbookLimits) (*workbook, error) {
	// zip.NewReader allocates every directory entry, so refuse a flood before that.
	if bytes.Count(body, []byte("PK\x01\x02")) > 2*maxZipEntries {
		return nil, formatErrorf("the workbook has too many ZIP entries")
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, formatErrorf("the file is not a valid XLSX workbook")
	}
	if len(zr.File) > maxZipEntries {
		return nil, formatErrorf("the workbook has too many ZIP entries")
	}
	wb := &workbook{parts: make(map[string]*zip.File, len(zr.File)), sheets: map[string]string{}, limits: limits}
	for _, f := range zr.File {
		if _, dup := wb.parts[f.Name]; dup {
			return nil, formatErrorf("the workbook has duplicate ZIP entries")
		}
		wb.parts[f.Name] = f
	}
	targets, err := wb.relationships(ctx)
	if err != nil {
		return nil, err
	}
	err = wb.scan(ctx, workbookPath, maxMetadataBytes, func(d *partDecoder, start xml.StartElement) error {
		switch start.Name.Local {
		case "workbookPr":
			if v := attr(start, "date1904"); v == "1" || v == "true" {
				return formatErrorf("the workbook uses the 1904 date system")
			}
		case "sheet":
			name := foldText(attr(start, "name"))
			target, ok := targets[attr(start, "id")]
			if name == "" || !ok {
				return nil // chart sheets and broken entries are simply not available
			}
			if _, dup := wb.sheets[name]; dup {
				return formatErrorf("the workbook has duplicate sheet names")
			}
			wb.sheets[name] = target
			wb.names = append(wb.names, attr(start, "name"))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return wb, nil
}

// relationships maps relationship IDs to part names and finds the shared strings.
func (wb *workbook) relationships(ctx context.Context) (map[string]string, error) {
	targets := map[string]string{}
	err := wb.scan(ctx, "xl/_rels/workbook.xml.rels", maxMetadataBytes, func(_ *partDecoder, start xml.StartElement) error {
		if start.Name.Local != "Relationship" || strings.EqualFold(attr(start, "TargetMode"), "External") {
			return nil
		}
		target := attr(start, "Target")
		if strings.HasPrefix(target, "/") {
			target = strings.TrimPrefix(path.Clean(target), "/")
		} else {
			target = path.Join("xl", target)
		}
		if _, exists := wb.parts[target]; !exists {
			return nil
		}
		kind := attr(start, "Type")
		switch kind[strings.LastIndexByte(kind, '/')+1:] {
		case "worksheet":
			targets[attr(start, "Id")] = target
		case "sharedStrings":
			wb.strings = target
		}
		return nil
	})
	return targets, err
}

func attr(start xml.StartElement, local string) string {
	for _, a := range start.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// openPart opens a ZIP entry with a limit on both its declared and its real size.
func (wb *workbook) openPart(name string, limit int64) (io.ReadCloser, error) {
	f, ok := wb.parts[name]
	if !ok {
		return nil, formatErrorf("the workbook has no part %s", path.Base(name))
	}
	if f.UncompressedSize64 > uint64(limit) {
		return nil, errBodyTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return nil, formatErrorf("the workbook part %s cannot be opened", path.Base(name))
	}
	return struct {
		io.Reader
		io.Closer
	}{newCappedReader(rc, limit), rc}, nil
}

// verify reads every worksheet and the shared strings to the end, which checks their
// CRC-32 and size limits before a body is cached.
func (wb *workbook) verify(ctx context.Context) error {
	budget := wb.limits.bytes
	check := func(name string, limit int64) (int64, error) {
		rc, err := wb.openPart(name, limit)
		if err != nil {
			return 0, err
		}
		defer rc.Close()
		n, err := io.Copy(io.Discard, contextReader{ctx, rc})
		return n, err
	}
	for _, name := range wb.names {
		n, err := check(wb.sheets[foldText(name)], budget)
		if err != nil {
			return err
		}
		budget -= n
	}
	if wb.strings == "" {
		return nil
	}
	_, err := check(wb.strings, maxSharedStringBytes)
	return err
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

// contextError prefers the reason why a context ended to the error that it caused.
func contextError(ctx context.Context, err error) error {
	if ended := ctx.Err(); ended != nil {
		return ended
	}
	return err
}

func (wb *workbook) sheetPart(sheet string) (string, error) {
	part, ok := wb.sheets[foldText(sheet)]
	if !ok {
		return "", formatErrorf("sheet %q is missing", sheet)
	}
	return part, nil
}

// errStop ends a scan early without an error.
var errStop = errors.New("stop")

// scan calls onStart for each start element of a part. Raw tokens are enough because
// only local names matter, and they are much faster on large sheets. The context is checked
// at each read of the part, so no sheet content can outlast a deadline.
func (wb *workbook) scan(ctx context.Context, part string, limit int64, onStart func(*partDecoder, xml.StartElement) error) error {
	rc, err := wb.openPart(part, limit)
	if err != nil {
		return err
	}
	defer rc.Close()
	d := newPartDecoder(contextReader{ctx, rc})
	depth, sawRoot := 0, false
	for {
		tok, err := rawToken(d)
		if err == io.EOF {
			if depth != 0 || !sawRoot {
				return formatErrorf("part %s is truncated", path.Base(part))
			}
			return nil
		}
		if err != nil {
			return contextError(ctx, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			sawRoot = true
			if depth++; depth > maxXMLDepth {
				return formatErrorf("part %s is nested too deeply", path.Base(part))
			}
			switch err := onStart(d, t); {
			case err == errStop:
				return nil
			case err == errConsumed:
				depth--
			case err != nil:
				return contextError(ctx, err)
			}
		case xml.EndElement:
			if depth--; depth < 0 {
				return formatErrorf("part %s is not well formed", path.Base(part))
			}
		}
	}
}

// partDecoder is an XML decoder that limits the size of each token. The decoder keeps a
// whole token in memory, so one huge attribute or text would otherwise cost as much as the
// limit of the part, several times over.
type partDecoder struct {
	*xml.Decoder
	in *tokenReader
}

func newPartDecoder(r io.Reader) *partDecoder {
	in := &tokenReader{r: bufio.NewReader(r)}
	return &partDecoder{xml.NewDecoder(in), in}
}

// tokenReader counts the bytes read since the last token. The decoder uses ReadByte only,
// because it wraps readers that lack it in a buffer.
type tokenReader struct {
	r *bufio.Reader
	n int
}

func (t *tokenReader) ReadByte() (byte, error) {
	if t.n++; t.n > maxTokenBytes {
		return 0, formatErrorf("the workbook contains an oversized XML token")
	}
	return t.r.ReadByte()
}

func (t *tokenReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b, err := t.ReadByte()
	if err != nil {
		return 0, err
	}
	p[0] = b
	return 1, nil
}

// rawToken returns the next token and maps syntax errors to format errors. Document type
// declarations are refused: OOXML never has them.
func rawToken(d *partDecoder) (xml.Token, error) {
	d.in.n = 0
	tok, err := d.RawToken()
	if err != nil {
		var syntax *xml.SyntaxError
		if errors.As(err, &syntax) {
			return nil, formatErrorf("the workbook contains malformed XML")
		}
		return nil, err
	}
	switch t := tok.(type) {
	case xml.Directive:
		return nil, formatErrorf("the workbook contains a document type declaration")
	case xml.StartElement:
		if len(t.Attr) > maxAttributes {
			return nil, formatErrorf("the workbook contains an element with too many attributes")
		}
	}
	return tok, nil
}

// errConsumed is returned by a visitor that read the element it was given, up to its end
// tag.
var errConsumed = errors.New("consumed")

// element streams the inside of the element that was just opened, up to its end tag.
func element(d *partDecoder, visit func(tok xml.Token, depth int) error) error {
	for depth := 1; ; {
		tok, err := rawToken(d)
		if err == io.EOF {
			return formatErrorf("the workbook contains truncated XML")
		}
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			if depth++; depth > maxXMLDepth {
				return formatErrorf("the workbook contains deeply nested XML")
			}
		case xml.EndElement:
			if depth--; depth == 0 {
				return nil
			}
		}
		switch err := visit(tok, depth); {
		case err == errConsumed:
			depth--
		case err != nil:
			return err
		}
	}
}

// richText collects the text runs of an <si> or <is> element without phonetic hints.
func richText(d *partDecoder, buf *bytes.Buffer) error {
	inText, phonetic := false, 0
	return element(d, func(tok xml.Token, depth int) error {
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "rPh" && phonetic == 0 {
				phonetic = depth
			}
			inText = t.Name.Local == "t" && phonetic == 0
		case xml.EndElement:
			inText = false
			if phonetic > depth {
				phonetic = 0
			}
		case xml.CharData:
			if inText {
				if buf.Len()+len(t) > maxCellBytes {
					return formatErrorf("a cell is too long")
				}
				buf.Write(t)
			}
		}
		return nil
	})
}

// stringTable holds the shared strings in one block of text. The national workbook has one
// string for each post code, and separate allocations would take several times more memory.
type stringTable struct {
	text string
	ends []uint32
}

func (t *stringTable) len() int {
	if t == nil {
		return 0
	}
	return len(t.ends)
}

func (t *stringTable) at(i int) string {
	start := uint32(0)
	if i > 0 {
		start = t.ends[i-1]
	}
	return t.text[start:t.ends[i]]
}

func (wb *workbook) sharedStrings(ctx context.Context) (*stringTable, error) {
	table := &stringTable{}
	if wb.strings == "" {
		return table, nil
	}
	var all strings.Builder
	var buf bytes.Buffer
	err := wb.scan(ctx, wb.strings, maxSharedStringBytes, func(d *partDecoder, start xml.StartElement) error {
		if start.Name.Local != "si" {
			return nil
		}
		if len(table.ends) >= maxSharedStrings {
			return formatErrorf("the workbook has too many shared strings")
		}
		buf.Reset()
		if err := richText(d, &buf); err != nil {
			return err
		}
		all.Write(buf.Bytes())
		table.ends = append(table.ends, uint32(all.Len()))
		return errConsumed
	})
	table.text = all.String()
	return table, err
}

type cellKind uint8

const (
	cellEmpty cellKind = iota
	cellText
	cellNumber
	cellOther // booleans and formula errors such as #NUM!
)

type cell struct {
	kind cellKind
	text string
}

// columnIndex converts the letters of a cell reference such as "AB12" to a zero-based
// column, or returns -1.
func columnIndex(ref string) int {
	n, i := 0, 0
	for ; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		if n = n*26 + int(ref[i]-'A') + 1; n > maxSheetColumns {
			return -1
		}
	}
	if i == 0 || !isAllASCIIDigits(ref[i:]) {
		return -1
	}
	return n - 1
}

// rows streams the rows of one sheet. cells is indexed by column, has empty cells where
// the file omits them, and is reused between calls. visit may return errStop.
func (wb *workbook) rows(ctx context.Context, sheet string, shared *stringTable, visit func(cells []cell) error) error {
	part, err := wb.sheetPart(sheet)
	if err != nil {
		return err
	}
	var (
		cells []cell
		buf   bytes.Buffer
		count int
	)
	return wb.scan(ctx, part, wb.limits.bytes, func(d *partDecoder, start xml.StartElement) error {
		if start.Name.Local != "row" {
			return nil
		}
		if count++; count > wb.limits.rows {
			return formatErrorf("sheet %q has too many rows", sheet)
		}
		// One read of the file can hold many rows that are slow to process.
		if err := ctx.Err(); err != nil {
			return err
		}
		cells = cells[:0]
		if err := readRow(d, shared, &buf, &cells); err != nil {
			return err
		}
		if err := visit(cells); err != nil {
			return err
		}
		return errConsumed
	})
}

func readRow(d *partDecoder, shared *stringTable, buf *bytes.Buffer, cells *[]cell) error {
	next := 0
	return element(d, func(tok xml.Token, _ int) error {
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "c" {
			return nil
		}
		col := next
		if ref := attr(start, "r"); ref != "" {
			col = columnIndex(ref)
		}
		if col < 0 || col >= maxSheetColumns {
			return formatErrorf("a cell reference is not valid")
		}
		next = col + 1
		for len(*cells) <= col {
			*cells = append(*cells, cell{})
		}
		value, err := readCell(d, attr(start, "t"), shared, buf)
		if err != nil {
			return err
		}
		(*cells)[col] = value
		return errConsumed
	})
}

func readCell(d *partDecoder, kind string, shared *stringTable, buf *bytes.Buffer) (cell, error) {
	buf.Reset()
	inValue := false
	err := element(d, func(tok xml.Token, _ int) error {
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "is" && kind == "inlineStr" {
				if err := richText(d, buf); err != nil {
					return err
				}
				return errConsumed
			}
			inValue = t.Name.Local == "v"
		case xml.EndElement:
			inValue = false
		case xml.CharData:
			if inValue {
				if buf.Len()+len(t) > maxCellBytes {
					return formatErrorf("a cell is too long")
				}
				buf.Write(t)
			}
		}
		return nil
	})
	if err != nil || buf.Len() == 0 {
		return cell{}, err
	}
	switch kind {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(buf.String()))
		if err != nil || i < 0 || i >= shared.len() {
			return cell{}, formatErrorf("a shared string reference is not valid")
		}
		return cell{cellText, shared.at(i)}, nil
	case "inlineStr", "str", "d":
		return cell{cellText, buf.String()}, nil
	case "", "n":
		return cell{cellNumber, strings.TrimSpace(buf.String())}, nil
	}
	return cell{cellOther, buf.String()}, nil
}
