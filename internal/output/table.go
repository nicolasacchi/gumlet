package output

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jedib0t/go-pretty/v6/table"
	"golang.org/x/term"
)

type FormatFunc func(any) string

type ColumnDef struct {
	Header string
	Key    string
	Format FormatFunc
}

var commandColumns = map[string][]ColumnDef{
	"source.list": {
		{Header: "ID", Key: "id"},
		{Header: "NAMESPACE", Key: "namespace"},
		{Header: "TYPE", Key: "type"},
		{Header: "SUBDOMAIN", Key: "subdomain"},
		{Header: "ACTIVE", Key: "is_active"},
	},
	"analytics.bandwidth": {
		{Header: "DATE", Key: "date"},
		{Header: "BANDWIDTH", Key: "bandwidth_consumption"},
	},
	"analytics.requests": {
		{Header: "DATE", Key: "date"},
		{Header: "REQUESTS", Key: "requests_count"},
	},
	"analytics.summary": {
		{Header: "DATE", Key: "date"},
		{Header: "BANDWIDTH", Key: "bandwidth_consumption"},
		{Header: "REQUESTS", Key: "requests_count"},
		{Header: "AVG RESPONSE", Key: "avg_response_time"},
		{Header: "TRANSFORMS", Key: "transformations_count"},
	},
	"cache.purge": {
		{Header: "URL", Key: "url"},
		{Header: "PATH", Key: "path"},
		{Header: "STATUS", Key: "status"},
	},
	"config.list": {
		{Header: "NAME", Key: "name"},
		{Header: "API KEY", Key: "api_key"},
		{Header: "SUBDOMAIN", Key: "subdomain"},
		{Header: "DEFAULT", Key: "default"},
	},
	"transform.inspect": {
		{Header: "HEADER", Key: "header"},
		{Header: "VALUE", Key: "value"},
	},
}

func printTable(command string, data json.RawMessage) error {
	columns, ok := commandColumns[command]
	if !ok {
		return fmt.Errorf("no table definition for %s", command)
	}

	var rows []map[string]any
	if err := json.Unmarshal(data, &rows); err != nil {
		var single map[string]any
		if err2 := json.Unmarshal(data, &single); err2 != nil {
			return fmt.Errorf("cannot render as table")
		}
		rows = []map[string]any{single}
	}

	t := table.NewWriter()
	t.SetOutputMirror(os.Stdout)

	if term.IsTerminal(int(os.Stdout.Fd())) {
		t.SetStyle(table.StyleLight)
	} else {
		t.SetStyle(table.StyleDefault)
	}

	header := make(table.Row, len(columns))
	for i, col := range columns {
		header[i] = col.Header
	}
	t.AppendHeader(header)

	for _, row := range rows {
		r := make(table.Row, len(columns))
		for i, col := range columns {
			if col.Format != nil {
				r[i] = col.Format(row[col.Key])
			} else {
				r[i] = formatValue(row[col.Key])
			}
		}
		t.AppendRow(r)
	}

	t.Render()
	return nil
}

func formatValue(v any) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return val
	case float64:
		if val == float64(int64(val)) {
			return fmt.Sprintf("%d", int64(val))
		}
		return fmt.Sprintf("%.2f", val)
	case bool:
		if val {
			return "true"
		}
		return "false"
	case []any:
		parts := make([]string, len(val))
		for i, item := range val {
			parts[i] = fmt.Sprintf("%v", item)
		}
		return strings.Join(parts, ", ")
	default:
		b, _ := json.Marshal(val)
		return string(b)
	}
}
