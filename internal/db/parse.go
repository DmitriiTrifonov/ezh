package db

import (
	"bytes"
	"encoding/csv"
	"io"
	"strings"
)

const (
	maxResultRows = 1000
	maxResultCols = 200
)

// parseCSV reads psql/sqlite3 CSV output. The null marker \N is mapped to a
// NULL cell; quoted empty strings stay empty non-NULL values.
func parseCSV(data []byte) (Result, error) {
	var res Result
	if len(bytes.TrimSpace(data)) == 0 {
		return res, nil
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header := true
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Result{}, err
		}
		if header {
			header = false
			if len(rec) > maxResultCols {
				rec = rec[:maxResultCols]
				res.Truncated = true
			}
			res.Columns = append(res.Columns, rec...)
			continue
		}
		if len(res.Rows) >= maxResultRows {
			res.Truncated = true
			break
		}
		if len(rec) > maxResultCols {
			rec = rec[:maxResultCols]
			res.Truncated = true
		}
		row := make([]Cell, len(res.Columns))
		for i := range row {
			if i >= len(rec) || rec[i] == `\N` {
				row[i] = Cell{Null: true}
				continue
			}
			row[i] = Cell{Text: rec[i]}
		}
		res.Rows = append(res.Rows, row)
	}
	return res, nil
}

// parseMySQL reads mysql --batch --column-names output (tab separated with
// backslash escapes). \N is SQL NULL.
func parseMySQL(data []byte) (Result, error) {
	var res Result
	if len(data) == 0 {
		return res, nil
	}
	lines := splitLines(data)
	header := true
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if header {
			header = false
			if len(fields) > maxResultCols {
				fields = fields[:maxResultCols]
				res.Truncated = true
			}
			for _, f := range fields {
				res.Columns = append(res.Columns, unescapeMySQL(f))
			}
			continue
		}
		if len(res.Rows) >= maxResultRows {
			res.Truncated = true
			break
		}
		if len(fields) > maxResultCols {
			fields = fields[:maxResultCols]
			res.Truncated = true
		}
		row := make([]Cell, len(res.Columns))
		for i := range row {
			if i >= len(fields) || fields[i] == `\N` {
				row[i] = Cell{Null: true}
				continue
			}
			row[i] = Cell{Text: unescapeMySQL(fields[i])}
		}
		res.Rows = append(res.Rows, row)
	}
	return res, nil
}

func splitLines(data []byte) []string {
	var out []string
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		var line []byte
		if i < 0 {
			line = data
			data = nil
		} else {
			line = data[:i]
			data = data[i+1:]
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		out = append(out, string(line))
	}
	return out
}

func unescapeMySQL(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case '0':
			b.WriteByte(0)
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
