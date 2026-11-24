package output

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/jedib0t/go-pretty/v6/table"
)

// Cursor represents cursor-based pagination info.
type Cursor struct {
	Next    string `json:"next"`
	HasMore bool   `json:"has_more"`
}

// --- JSON Formatter ---

// JSONFormatter writes JSON output with the ostra envelope.
type JSONFormatter struct {
	w     io.Writer
	quiet bool
}

// NewJSONFormatter creates a JSON formatter.
func NewJSONFormatter(w io.Writer, quiet bool) *JSONFormatter {
	return &JSONFormatter{w: w, quiet: quiet}
}

// WriteObject writes a single object with {"data": ...} envelope.
func (f *JSONFormatter) WriteObject(data interface{}) error {
	var out interface{}
	if f.quiet {
		out = data
	} else {
		out = map[string]interface{}{"data": data}
	}
	return f.encode(out)
}

// WriteList writes a list with optional cursor pagination.
func (f *JSONFormatter) WriteList(data interface{}, cursor *Cursor) error {
	if f.quiet {
		return f.encode(data)
	}
	out := map[string]interface{}{"data": data}
	if cursor != nil {
		out["cursor"] = cursor
	}
	return f.encode(out)
}

// WriteError writes an error response.
func (f *JSONFormatter) WriteError(code, message string) error {
	out := map[string]interface{}{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	}
	return f.encode(out)
}

// WriteRaw writes a raw string (for --quiet create/register).
func (f *JSONFormatter) WriteRaw(s string) error {
	_, err := fmt.Fprintln(f.w, s)
	return err
}

func (f *JSONFormatter) encode(v interface{}) error {
	enc := json.NewEncoder(f.w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// --- Table Formatter ---

// TableFormatter writes aligned table output.
type TableFormatter struct {
	w io.Writer
}

// NewTableFormatter creates a table formatter.
func NewTableFormatter(w io.Writer) *TableFormatter {
	return &TableFormatter{w: w}
}

// WriteTable writes a table with headers and rows.
func (f *TableFormatter) WriteTable(headers []string, rows [][]string) error {
	t := table.NewWriter()
	t.SetOutputMirror(f.w)
	t.SetStyle(table.StyleLight)

	headerRow := make(table.Row, len(headers))
	for i, h := range headers {
		headerRow[i] = h
	}
	t.AppendHeader(headerRow)

	for _, row := range rows {
		tableRow := make(table.Row, len(row))
		for i, cell := range row {
			tableRow[i] = cell
		}
		t.AppendRow(tableRow)
	}

	t.Render()
	return nil
}

// --- CSV Formatter ---

// CSVFormatter writes CSV output.
type CSVFormatter struct {
	w io.Writer
}

// NewCSVFormatter creates a CSV formatter.
func NewCSVFormatter(w io.Writer) *CSVFormatter {
	return &CSVFormatter{w: w}
}

// WriteTable writes CSV with headers and rows.
func (f *CSVFormatter) WriteTable(headers []string, rows [][]string) error {
	writer := csv.NewWriter(f.w)
	if err := writer.Write(headers); err != nil {
		return err
	}
	for _, row := range rows {
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// PrintError prints an error to stderr in the appropriate format.
func PrintError(format string, code int, errCode, message string) {
	if format == "json" || !IsTTY() {
		f := NewJSONFormatter(os.Stderr, false)
		f.WriteError(errCode, message)
	} else {
		fmt.Fprintf(os.Stderr, "Error: %s\n", message)
	}
}
