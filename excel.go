package webapp

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"strconv"

	"github.com/dronm/ds/v4"
	"github.com/dronm/modelbind"
	"github.com/dronm/modelbind/types"
	"github.com/xuri/excelize/v2"
)

const ExcelContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

type ExcelColumn struct {
	Title  string
	Width  float64
	Format string
}

// ExcelSheet supplies rows in order. Values are literal cells, including strings beginning with '='.
type ExcelSheet struct {
	Name    string
	Columns []ExcelColumn
	Rows    func(appendRow func(...any) error) error
}

// StreamCollection reads one ordered query with the same scope as the grid.
// It ignores pagination and reads one extra row to detect Excel overflow.
func StreamCollection[T types.DBAggModel](ctx context.Context, db ds.Provider, newRow func() T, params modelbind.CollectionParamsWithWhere, visit func(T) error) error {
	params.From, params.Count = 0, excelize.TotalRows
	selectQuery, err := prepareCollectionModelSelectWithWhere(ctx, newRow(), params)
	if err != nil {
		return err
	}
	var args []any
	sql, err := selectQuery.BuildSQL(&args)
	if err != nil {
		return NormalizeAccessError(err)
	}
	conn, id, err := db.GetSecondary(ctx, "")
	if err != nil {
		return err
	}
	defer db.Release(conn, id)
	rows, err := conn.Conn().Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		row := newRow()
		fields, err := scanFieldDestinations(row)
		if err != nil {
			return err
		}
		if err := rows.Scan(fields...); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

func writeExcelSheet(ctx context.Context, book *excelize.File, sheet ExcelSheet, header int) error {
	stream, err := book.NewStreamWriter(sheet.Name)
	if err != nil {
		return err
	}
	if err := stream.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	head := make([]any, len(sheet.Columns))
	styles := make([]int, len(head))
	for i, c := range sheet.Columns {
		if err := stream.SetColWidth(i+1, i+1, c.Width); err != nil {
			return err
		}
		head[i] = excelize.Cell{StyleID: header, Value: c.Title}
		if c.Format != "" {
			styles[i], err = book.NewStyle(&excelize.Style{CustomNumFmt: &c.Format})
			if err != nil {
				return err
			}
		}
	}
	if err := stream.SetRow("A1", head); err != nil {
		return err
	}
	count := 1
	err = sheet.Rows(func(values ...any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(values) != len(head) {
			return fmt.Errorf("invalid column count on sheet %s", sheet.Name)
		}
		if count >= excelize.TotalRows {
			return fmt.Errorf("too many rows for Excel sheet %s", sheet.Name)
		}
		count++
		cells := make([]any, len(values))
		for i, v := range values {
			cells[i] = excelize.Cell{StyleID: styles[i], Value: v}
		}
		return stream.SetRow("A"+strconv.Itoa(count), cells)
	})
	if err != nil {
		return err
	}
	if count > 1 {
		last, err := excelize.CoordinatesToCellName(len(head), count)
		if err != nil {
			return err
		}
		if err := stream.AddTable(&excelize.Table{Range: "A1:" + last, StyleName: "TableStyleMedium2"}); err != nil {
			return err
		}
	}
	return stream.Flush()
}

// WriteExcelAttachment completes the workbook before committing HTTP headers.
// The caller may send a JSON error on failure before the download starts.
func WriteExcelAttachment(ctx context.Context, w http.ResponseWriter, filename string, sheets ...ExcelSheet) error {
	book := excelize.NewFile()
	defer book.Close()
	header, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"215D55"}}})
	if err != nil {
		return err
	}
	for i, s := range sheets {
		if i == 0 {
			err = book.SetSheetName("Sheet1", s.Name)
		} else {
			_, err = book.NewSheet(s.Name)
		}
		if err != nil {
			return err
		}
		if err := writeExcelSheet(ctx, book, s, header); err != nil {
			return err
		}
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.Header().Set("Content-Type", ExcelContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)
	// Never append a JSON error to a partially transferred workbook.
	_, _ = buf.WriteTo(w)
	return nil
}
