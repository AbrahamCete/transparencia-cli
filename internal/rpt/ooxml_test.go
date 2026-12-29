package rpt

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

func TestColumnIndex(t *testing.T) {
	for ref, want := range map[string]int{"A1": 0, "Z9": 25, "AA10": 26, "AB12": 27, "IV1": 255, "IW1": -1, "ZZZZZZZZZZZZZZ1": -1, "A": -1, "1": -1, "a1": -1, "A1B": -1, "": -1} {
		if got := columnIndex(ref); got != want {
			t.Errorf("%s = %d, want %d", ref, got, want)
		}
	}
}

func TestSheetsResolveByNameAndCellsAreSparse(t *testing.T) {
	body := rpttest.Workbook(
		rpttest.Sheet{Name: "Otra", Rows: [][]any{{"wrong"}}},
		rpttest.Sheet{Name: "PROYECTOS EN REVISIÓN ", Rows: [][]any{
			append(make([]any, 27), "AB1", rpttest.Inline("inline"), rpttest.RawCell{Type: "e", XML: "<v>#NUM!</v>"}, rpttest.RawCell{Type: "str", XML: "<f>A1</f><v>formula</v>"}, 5),
		}},
	)
	wb, err := openWorkbook(context.Background(), body, ministryLimits)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := wb.sharedStrings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = wb.rows(context.Background(), "Proyectos en revisión", shared, func(cells []cell) error {
		calls++
		want := []cell{{cellText, "AB1"}, {cellText, "inline"}, {cellOther, "#NUM!"}, {cellText, "formula"}, {cellNumber, "5"}}
		if len(cells) != 32 || fmt.Sprint(cells[27:]) != fmt.Sprint(want) || cells[0].kind != cellEmpty {
			t.Errorf("cells = %+v", cells)
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("rows = %d, %v", calls, err)
	}
}

func TestCellsWithoutReferencesFollowEachOther(t *testing.T) {
	wb, err := openWorkbook(context.Background(), rpttest.Workbook(rpttest.Sheet{Name: "S", Raw: `<x:worksheet xmlns:x="m"><x:sheetData><x:row><x:c><x:v>1</x:v></x:c><x:c r="C1"/><x:c><x:v>4</x:v></x:c></x:row><x:row/></x:sheetData></x:worksheet>`}), ministryLimits)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := wb.rows(context.Background(), "S", nil, func(cells []cell) error { got = append(got, fmt.Sprint(cells)); return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ";") != "[{2 1} {0 } {0 } {2 4}];[]" {
		t.Errorf("rows = %v", got)
	}
}

// replacePart changes the body of one ZIP entry.
func replacePart(parts []rpttest.Part, name string, change func(string) string) []rpttest.Part {
	out := append([]rpttest.Part(nil), parts...)
	for i := range out {
		if out[i].Name == name {
			out[i].Body = change(out[i].Body)
		}
	}
	return out
}

func smallSheet() []rpttest.Part {
	return rpttest.Parts(rpttest.Sheet{Name: "S", Rows: [][]any{{"a", "b"}, {1, 2}}})
}

// readAll does what a query does: open, verify, read the strings, and stream the sheet.
func readAll(body []byte, limits workbookLimits) error {
	ctx := context.Background()
	wb, err := openWorkbook(context.Background(), body, limits)
	if err != nil {
		return err
	}
	if err := wb.verify(ctx); err != nil {
		return err
	}
	shared, err := wb.sharedStrings(ctx)
	if err != nil {
		return err
	}
	return wb.rows(ctx, "S", shared, func([]cell) error { return nil })
}

func TestHostileWorkbooksAreRefused(t *testing.T) {
	const sheet = "xl/worksheets/sheet1.xml"
	parts := smallSheet()
	with := func(name string, change func(string) string) []byte {
		return rpttest.Zip(replacePart(parts, name, change))
	}
	set := func(body string) func(string) string { return func(string) string { return body } }
	good := rpttest.Zip(parts)
	flood := parts
	for i := range maxZipEntries {
		flood = append(flood[:len(flood):len(flood)], rpttest.Part{Name: fmt.Sprint("x", i)})
	}
	badCRC := bytes.Clone(good)
	central := bytes.Index(badCRC, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(badCRC[central+16:], 1)
	lyingSize := bytes.Clone(good)
	binary.LittleEndian.PutUint32(lyingSize[central+24:], 10)

	for name, body := range map[string][]byte{
		"empty":                 {},
		"html":                  []byte("<html>blocked</html>"),
		"truncated":             good[:len(good)/2],
		"bad checksum":          badCRC,
		"false size":            lyingSize,
		"too many entries":      rpttest.Zip(flood),
		"duplicate entries":     rpttest.Zip(append(parts[:len(parts):len(parts)], parts[0])),
		"no workbook":           rpttest.Zip(parts[:1]),
		"sheet bomb":            with(sheet, set(strings.Repeat(" ", 1<<20+1))),
		"string bomb":           with("xl/sharedStrings.xml", set(strings.Repeat(" ", maxSharedStringBytes+1))),
		"doctype":               with(sheet, func(s string) string { return `<!DOCTYPE a [<!ENTITY b "c">]>` + s }),
		"truncated XML":         with(sheet, func(s string) string { return s[:len(s)/2] }),
		"malformed XML":         with(sheet, set("<worksheet><a b></worksheet>")),
		"deep XML":              with(sheet, set(strings.Repeat("<a>", maxXMLDepth+1))),
		"bad string index":      with(sheet, set(`<worksheet><sheetData><row><c t="s"><v>99999</v></c></row></sheetData></worksheet>`)),
		"bad reference":         with(sheet, set(`<worksheet><sheetData><row><c r="ZZZ1"><v>1</v></c></row></sheetData></worksheet>`)),
		"long cell":             with(sheet, set(`<worksheet><sheetData><row><c t="str"><v>`+strings.Repeat("a", maxCellBytes+1)+`</v></c></row></sheetData></worksheet>`)),
		"too many rows":         with(sheet, set(`<worksheet><sheetData>`+strings.Repeat("<row/>", 101)+`</sheetData></worksheet>`)),
		"1904 dates":            with("xl/workbook.xml", func(s string) string { return strings.Replace(s, "<workbookPr ", `<workbookPr date1904="1" `, 1) }),
		"two sheets over limit": rpttest.Workbook(rpttest.Sheet{Name: "S", Raw: "<a>" + strings.Repeat(" ", 600<<10) + "</a>"}, rpttest.Sheet{Name: "T", Raw: "<a>" + strings.Repeat(" ", 600<<10) + "</a>"}),
		"external target":       with("xl/_rels/workbook.xml.rels", func(s string) string { return strings.ReplaceAll(s, " Target=", ` TargetMode="External" Target=`) }),
		"target outside of zip": with("xl/_rels/workbook.xml.rels", func(s string) string { return strings.ReplaceAll(s, "worksheets/", "../../etc/") }),
		"missing sheet":         rpttest.Workbook(rpttest.Sheet{Name: "OTHER"}),
	} {
		t.Run(name, func(t *testing.T) {
			if err := readAll(body, workbookLimits{bytes: 1 << 20, rows: 100}); err == nil {
				t.Error("accepted")
			}
		})
	}
	if err := readAll(good, workbookLimits{bytes: 1 << 20, rows: 100}); err != nil {
		t.Errorf("the unchanged workbook fails: %v", err)
	}
}

func TestTooManySharedStrings(t *testing.T) {
	body := rpttest.Zip(replacePart(smallSheet(), "xl/sharedStrings.xml", func(string) string {
		return "<sst>" + strings.Repeat("<si/>", maxSharedStrings+1) + "</sst>"
	}))
	if err := readAll(body, ministryLimits); err == nil || !strings.Contains(err.Error(), "too many shared strings") {
		t.Errorf("err = %v", err)
	}
}

func TestCorruptWorkbookIsNotCached(t *testing.T) {
	c, srv := newTestClient(t)
	good := rpttest.National(rpttest.HeaderPF, rpttest.KeysPF(), rpttest.NationalRowsPF()...)
	srv.SetBody(rpttest.NationalPF, []byte("<html>blocked</html>"))
	q := PostQuery{Code: "5448674", Kind: KindPF}
	var up *UpstreamError
	if _, err := c.Post(ctx, q); !errors.As(err, &up) {
		t.Fatalf("err = %v", err)
	}
	srv.SetBody(rpttest.NationalPF, good)
	if _, err := c.Post(ctx, q); err != nil {
		t.Fatal(err)
	}
}

// longSheet is the XML of a PF data sheet with n equal posts and then one more post.
func longSheet(n int) string {
	var b strings.Builder
	line := func(cells []any) {
		b.WriteString("<row>")
		for _, c := range cells {
			fmt.Fprintf(&b, `<c t="str"><v>%v</v></c>`, c)
		}
		b.WriteString("</row>")
	}
	b.WriteString("<worksheet><sheetData>")
	line(rpttest.HeaderPF)
	head := b.Len()
	line(rpttest.PF("50244", "28", "1", "ASESOR", "30", "1.5", "A1", "NV"))
	row := b.String()[head:]
	b.Grow(len(row) * n)
	for range n - 1 {
		b.WriteString(row)
	}
	line(rpttest.PF("50244", "28", "2", "ASESOR", "30", "1.5", "A1", "V"))
	b.WriteString("</sheetData></worksheet>")
	return b.String()
}

// TestLongSheetIsStreamed reads a long sheet from a small file and checks that only the
// wanted rows stay in memory.
func TestLongSheetIsStreamed(t *testing.T) {
	c, srv := newTestClient(t)
	srv.SetBody(rpttest.NationalPF, rpttest.Workbook(rpttest.Sheet{Name: "Relación de puestos", Raw: longSheet(30_000)}))
	res, err := c.Search(ctx, SearchQuery{Kind: KindPF, Status: StatusVacant, Limit: 5})
	if err != nil || len(res.Posts) != 1 || res.Matched.Posts != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	if m.HeapAlloc > 20<<20 {
		t.Errorf("heap after the query = %d MB", m.HeapAlloc>>20)
	}
	runtime.KeepAlive(res)
}

func TestTooManyAttributes(t *testing.T) {
	var b strings.Builder
	for i := range maxAttributes + 1 {
		fmt.Fprintf(&b, ` a%d=""`, i)
	}
	body := rpttest.Workbook(rpttest.Sheet{Name: "S", Raw: "<worksheet" + b.String() + "/>"})
	if err := readAll(body, ministryLimits); err == nil || !strings.Contains(err.Error(), "attributes") {
		t.Errorf("err = %v", err)
	}
}

// A sheet can expand to hundreds of MiB without a second row, so the deadline must hold
// between rows, inside one row, and while the file is verified.
func TestScansStopAtTheDeadline(t *testing.T) {
	const size = 16 << 20
	flood := func(head, unit, tail string) string { return head + strings.Repeat(unit, size/len(unit)) + tail }
	for name, sheet := range map[string]string{
		"elements outside rows": flood("<worksheet>", "<x/>", "</worksheet>"),
		"cells of one row":      flood("<worksheet><sheetData><row>", `<c r="A1"/>`, "</row></sheetData></worksheet>"),
	} {
		t.Run(name, func(t *testing.T) {
			wb, err := openWorkbook(ctx, rpttest.Workbook(rpttest.Sheet{Name: "S", Raw: sheet}), nationalLimits)
			if err != nil {
				t.Fatal(err)
			}
			short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			start := time.Now()
			err = wb.rows(short, "S", nil, func([]cell) error { return nil })
			if d := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || d > 2*time.Second {
				t.Errorf("err = %v after %s", err, d)
			}
		})
	}
}

func TestEveryScanHonoursCancellation(t *testing.T) {
	wb, err := openWorkbook(ctx, rpttest.Zip(smallSheet()), ministryLimits)
	if err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if err := wb.rows(ended, "S", nil, func([]cell) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("rows: %v", err)
	}
	if _, err := wb.sharedStrings(ended); !errors.Is(err, context.Canceled) {
		t.Errorf("shared strings: %v", err)
	}
	if err := wb.verify(ended); !errors.Is(err, context.Canceled) {
		t.Errorf("verify: %v", err)
	}
}
