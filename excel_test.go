package webapp

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestExcelAttachment(t *testing.T) {
	w := httptest.NewRecorder()
	sheet := ExcelSheet{Name: "Позиции", Columns: []ExcelColumn{
		{Title: "Текст", Width: 28}, {Title: "Дата", Width: 14, Format: "dd.mm.yyyy"}, {Title: "Количество", Width: 16, Format: "0.0000"},
	}, Rows: func(add func(...any) error) error {
		return add("=1+2", time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), 0.125)
	}}
	if err := WriteExcelAttachment(context.Background(), w, "test.xlsx", sheet); err != nil {
		t.Fatal(err)
	}
	if w.Header().Get("Content-Type") != ExcelContentType || w.Header().Get("Content-Disposition") != "attachment; filename=test.xlsx" {
		t.Fatal(w.Header())
	}
	book, err := excelize.OpenReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	panes, err := book.GetPanes(sheet.Name)
	if err != nil || !panes.Freeze || panes.YSplit != 1 {
		t.Fatalf("panes: %v %v", panes, err)
	}
	if f, err := book.GetCellFormula(sheet.Name, "A2"); err != nil || f != "" {
		t.Fatalf("formula: %s %v", f, err)
	}
	for coord, want := range map[string]string{"A2": "=1+2", "B2": "21.12.2026", "C2": "0.1250"} {
		if got, err := book.GetCellValue(sheet.Name, coord); err != nil || got != want {
			t.Errorf("%s: %s %v", coord, got, err)
		}
	}
}
