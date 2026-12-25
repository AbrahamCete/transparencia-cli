package portal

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

// Workbook safety limits. An export of 2,000 rows, the largest that the portal allows, has 9
// ZIP entries, 0.5 MB of shared strings, and a sheet of 0.4 MB.
const (
	maxZipEntries        = 64
	maxMetadataBytes     = 1 << 20  // workbook.xml and its relationships
	maxSharedStringBytes = 8 << 20  // decompressed sharedStrings.xml
	maxSheetBytes        = 16 << 20 // decompressed target sheet
	maxSharedStrings     = 100_000
	maxSheetRows         = 10_000
	maxSheetColumns      = 64
	maxCellBytes         = 8 << 10
	maxTokenBytes        = 64 << 10 // one XML token: a full cell with every character escaped
	maxXMLAttributes     = 128      // of one element
	maxXMLDepth          = 32

	// maxMaterializedBytes limits the text of all cells of one sheet scan. Cells refer to
	// shared strings, so a workbook of a few kilobytes could otherwise expand to gigabytes.
	// The largest live export needs less than 1 MiB.
	maxMaterializedBytes = 8 << 20
)

// textBudget counts the cell text of one sheet scan. Its zero value is an unused budget.
type textBudget struct{ used int }

func (b *textBudget) spend(bytes int) error {
	if b.used += bytes; b.used > maxMaterializedBytes {
		return formatErrorf("a sheet expands to more than %d MiB of text", maxMaterializedBytes>>20)
	}
	return nil
}

const workbookPath = "xl/workbook.xml"

// workbook gives streaming access to the sheets of an XLSX file held in memory.
type workbook struct {
	parts   map[string]*zip.File
	sheets  map[string]string // folded sheet name to part name
	strings string            // part name of the shared strings, or ""
}

// openWorkbook checks the ZIP directory and resolves sheet names through workbook.xml
// and its relationships. It reads no sheet.
func openWorkbook(ctx context.Context, body []byte) (*workbook, error) {
	zr, err := openZip(body, maxZipEntries, "XLSX workbook")
	if err != nil {
		return nil, err
	}
	wb := &workbook{parts: make(map[string]*zip.File, len(zr.File)), sheets: map[string]string{}}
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
		if start.Name.Local != "sheet" {
			return nil
		}
		name := foldText(attr(start, "name"))
		target, ok := targets[attr(start, "id")]
		if name == "" || !ok {
			return nil // chart sheets and broken entries are simply not available
		}
		if _, dup := wb.sheets[name]; dup {
			return formatErrorf("the workbook has duplicate sheet names")
		}
		wb.sheets[name] = target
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

// openPart opens a workbook part with a limit on both its declared and its real size.
func (wb *workbook) openPart(ctx context.Context, name string, limit int64) (io.ReadCloser, error) {
	f, ok := wb.parts[name]
	if !ok {
		return nil, formatErrorf("the workbook has no part %s", path.Base(name))
	}
	return openEntry(ctx, f, limit)
}

// verify reads one sheet and the shared strings to the end, which checks their CRC-32 and
// size limits before a workbook is cached.
func (wb *workbook) verify(ctx context.Context, sheet string) error {
	part, err := wb.sheetPart(sheet)
	if err != nil {
		return err
	}
	limits := map[string]int64{part: maxSheetBytes}
	if wb.strings != "" {
		limits[wb.strings] = maxSharedStringBytes
	}
	for name, limit := range limits {
		rc, err := wb.openPart(ctx, name, limit)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, rc)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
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
// only local names matter, and they are much faster on large sheets.
func (wb *workbook) scan(ctx context.Context, part string, limit int64, onStart func(*partDecoder, xml.StartElement) error) error {
	rc, err := wb.openPart(ctx, part, limit)
	if err != nil {
		return err
	}
	defer rc.Close()
	d := newPartDecoder(rc)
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
			return err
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
				return err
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
		if len(t.Attr) > maxXMLAttributes {
			return nil, formatErrorf("the workbook contains an XML element with too many attributes")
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

func (wb *workbook) sharedStrings(ctx context.Context) ([]string, error) {
	if wb.strings == "" {
		return nil, nil
	}
	var out []string
	var buf bytes.Buffer
	err := wb.scan(ctx, wb.strings, maxSharedStringBytes, func(d *partDecoder, start xml.StartElement) error {
		if start.Name.Local != "si" {
			return nil
		}
		if len(out) >= maxSharedStrings {
			return formatErrorf("the workbook has too many shared strings")
		}
		if len(out)%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		buf.Reset()
		if err := richText(d, &buf); err != nil {
			return err
		}
		out = append(out, buf.String())
		return errConsumed
	})
	return out, err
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
func (wb *workbook) rows(ctx context.Context, sheet string, shared []string, visit func(cells []cell) error) error {
	part, err := wb.sheetPart(sheet)
	if err != nil {
		return err
	}
	var (
		cells  []cell
		buf    bytes.Buffer
		budget textBudget
		count  int
	)
	return wb.scan(ctx, part, maxSheetBytes, func(d *partDecoder, start xml.StartElement) error {
		if start.Name.Local != "row" {
			return nil
		}
		if count++; count > maxSheetRows {
			return formatErrorf("sheet %q has too many rows", sheet)
		}
		if count%256 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		cells = cells[:0]
		if err := readRow(d, shared, &buf, &budget, &cells); err != nil {
			return err
		}
		if err := visit(cells); err != nil {
			return err
		}
		return errConsumed
	})
}

func readRow(d *partDecoder, shared []string, buf *bytes.Buffer, budget *textBudget, cells *[]cell) error {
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
		if err := budget.spend(len(value.text)); err != nil {
			return err
		}
		(*cells)[col] = value
		return errConsumed
	})
}

func readCell(d *partDecoder, kind string, shared []string, buf *bytes.Buffer) (cell, error) {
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
		if err != nil || i < 0 || i >= len(shared) {
			return cell{}, formatErrorf("a shared string reference is not valid")
		}
		return cell{cellText, shared[i]}, nil
	case "inlineStr", "str", "d":
		return cell{cellText, buf.String()}, nil
	case "", "n":
		return cell{cellNumber, strings.TrimSpace(buf.String())}, nil
	}
	return cell{cellOther, buf.String()}, nil
}
