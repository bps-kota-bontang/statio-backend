package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"statio/config"
	"statio/internal/dto"
	"statio/internal/models"

	"github.com/xuri/excelize/v2"
)

type dynamicTestConfigRepository struct{}

func (dynamicTestConfigRepository) FindByKey(key string) (*models.Configuration, error) {
	if key != dynamicCookieKey {
		return nil, fmt.Errorf("unexpected config key %s", key)
	}
	return &models.Configuration{Key: key, Value: "ci_session=test"}, nil
}

func (dynamicTestConfigRepository) Create(*models.Configuration) error {
	return fmt.Errorf("unexpected configuration write")
}
func (dynamicTestConfigRepository) Update(*models.Configuration) error {
	return fmt.Errorf("unexpected configuration write")
}

func str(value string) *string { return &value }

func TestDynamicRowsPreserveCoordinates(t *testing.T) {
	matrix := [][]*string{
		{str("0"), nil, str("12"), str("outside")},
		{nil, nil, nil},
		{str("5"), str("6"), str("7")},
		{str("outside")},
	}

	page := &dynamicPage{cells: [][]dynamicCell{
		{{id: "1"}, {id: "2"}, {id: "3"}},
		{{id: "4"}, {id: "5"}, {id: "6"}},
		{{id: "7"}, {id: "8"}, {id: "9"}},
	}}
	result := &dto.DynamicIntegrationResult{}
	rows, err := buildDynamicRows(matrix, page, "130", "126", "update", result)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Row != 2 || rows[1].Row != 4 {
		t.Fatalf("row positions shifted: %+v", rows)
	}
	if len(rows[0].Data) != 2 || rows[0].Data["col1"]["data_content"] != "0" ||
		rows[0].Data["col3"]["id_data"] != "3" {
		t.Fatalf("column positions or zero lost: %+v", rows[0])
	}
	if result.SkippedEmpty != 4 || result.SkippedOutside != 2 {
		t.Fatalf("wrong counts: %+v", result)
	}
}

func TestDynamicSizeIntersection(t *testing.T) {
	for _, tc := range []struct{ fileRows, fileCols, wantRows, wantCols int }{
		{4, 4, 4, 4}, {6, 4, 5, 4}, {6, 6, 5, 4}, {4, 3, 4, 3},
	} {
		t.Run(fmt.Sprintf("%dx%d", tc.fileRows, tc.fileCols), func(t *testing.T) {
			matrix := make([][]*string, tc.fileRows)
			for r := range matrix {
				matrix[r] = make([]*string, tc.fileCols)
				for col := range matrix[r] {
					matrix[r][col] = str("1")
				}
			}
			page := &dynamicPage{cells: make([][]dynamicCell, 5)}
			for r := range page.cells {
				for col := 0; col < 4; col++ {
					page.cells[r] = append(page.cells[r], dynamicCell{id: fmt.Sprint(r*4 + col + 1)})
				}
			}
			result := &dto.DynamicIntegrationResult{}
			rows, err := buildDynamicRows(matrix, page, "130", "126", "update", result)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != tc.wantRows {
				t.Fatalf("rows=%d want=%d", len(rows), tc.wantRows)
			}
			for _, row := range rows {
				if len(row.Data) != tc.wantCols {
					t.Fatalf("cols=%d want=%d", len(row.Data), tc.wantCols)
				}
			}
			if result.SkippedOutside != tc.fileRows*tc.fileCols-tc.wantRows*tc.wantCols {
				t.Fatalf("wrong outside count: %+v", result)
			}
		})
	}
}

func TestDynamicMiddleBlankDoesNotShift(t *testing.T) {
	matrix := [][]*string{{str("1"), str("2"), str("3")}, {str("4"), nil, str("6")}, {str("7"), str("8"), str("9")}}
	page := &dynamicPage{cells: [][]dynamicCell{
		{{id: "1"}, {id: "2"}, {id: "3"}}, {{id: "4"}, {id: "5"}, {id: "6"}}, {{id: "7"}, {id: "8"}, {id: "9"}},
	}}
	rows, err := buildDynamicRows(matrix, page, "130", "126", "update", &dto.DynamicIntegrationResult{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rows[1].Data["col2"]; ok {
		t.Fatal("blank cell was included")
	}
	if rows[1].Data["col1"]["id_data"] != "4" || rows[1].Data["col3"]["id_data"] != "6" {
		t.Fatalf("middle row shifted: %+v", rows[1])
	}
}

func TestDynamicRowsSmallerSourceAndCreateShape(t *testing.T) {
	page := &dynamicPage{cells: [][]dynamicCell{
		{{id: "1,0,0,"}, {id: "2,0,0,"}},
		{{id: "3,0,0,"}, {id: "4,0,0,"}},
	}}
	rows, err := buildDynamicRows([][]*string{{str("6")}}, page, "130", "126", "create", &dto.DynamicIntegrationResult{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || len(rows[0].Data) != 1 {
		t.Fatalf("unexpected padding: %+v", rows)
	}
	cell := rows[0].Data["col1"]
	if cell["id_wilayah"] != "1" || cell["id_tahun"] != "126" || cell["status"] != "new" {
		t.Fatalf("wrong create identity: %+v", cell)
	}
	if _, err := buildDynamicRows([][]*string{{nil}}, page, "130", "126", "create", &dto.DynamicIntegrationResult{}); err == nil {
		t.Fatal("empty payload accepted")
	}
	page.cells[0][0].id = "invalid"
	if _, err := buildDynamicRows([][]*string{{str("1")}}, page, "130", "126", "create", &dto.DynamicIntegrationResult{}); err == nil {
		t.Fatal("invalid identity accepted")
	}
}

func TestParseDynamicHTML(t *testing.T) {
	page, err := parseDynamicPage([]byte(`<div id="app-config" data-csrf="token" data-tahun-items='[{"id_tahun":"126","nama_tahun":"2026"}]'></div>
	<table><tbody id="editableTable"><tr><th>Label</th><td id="53952">6</td><td id="53953"></td></tr></tbody></table>`))
	if err != nil {
		t.Fatal(err)
	}
	if page.years["2026"] != "126" || page.token != "token" {
		t.Fatalf("metadata not parsed: %+v", page)
	}
	if len(page.cells) != 1 || len(page.cells[0]) != 2 || page.cells[0][0].value != "6" {
		t.Fatalf("cells not parsed: %+v", page.cells)
	}
}

func TestUpdatePageFallsBackToDirectTableURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tabel-dinamis":
			io.WriteString(w, `<html><body>No table links</body></html>`)
		case "/tabel-dinamis/update/704":
			io.WriteString(w, `<select id="selector_tahun_data"><option value="126">2026</option></select>`)
		case "/tabel-dinamis/update/704/126":
			io.WriteString(w, `<div id="app-config" data-csrf="token"></div><table><tbody id="editableTable"><tr><td id="53952">1</td></tr></tbody></table>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := newDynamicClient(server.URL, "ci_session=test")
	if err != nil {
		t.Fatal(err)
	}
	page, yearID, err := client.updatePage(context.Background(), "704", "2026")
	if err != nil {
		t.Fatal(err)
	}
	if yearID != "126" || len(page.cells) != 1 || page.cells[0][0].id != "53952" {
		t.Fatalf("unexpected update page: yearID=%s page=%+v", yearID, page)
	}
}

func TestDynamicVerification(t *testing.T) {
	rows := []dynamicRow{{Row: 2, Data: map[string]map[string]string{
		"col1": {"id_data": "1", "data_content": "0"},
		"col3": {"id_data": "3", "data_content": "6"},
	}}}
	page := &dynamicPage{cells: [][]dynamicCell{{{id: "1", value: "0.0"}, {id: "2", value: "untouched"}, {id: "3", value: "6"}}}}
	if err := verifyDynamicRows(rows, page); err != nil {
		t.Fatal(err)
	}
	page.cells[0][2].value = "7"
	if err := verifyDynamicRows(rows, page); err == nil {
		t.Fatal("mismatch accepted")
	}
}

func TestDynamicVerificationNumberFormatting(t *testing.T) {
	for _, tc := range []struct {
		name, source, stored string
		match                bool
	}{
		{"reported BPS value", "3799480", "3,799,480", true},
		{"grouped decimal", "3799480.25", "3,799,480.250", true},
		{"negative", "-3799480", "-3,799,480", true},
		{"positive sign", "3799480", "+3,799,480", true},
		{"zero", "0", "0.00", true},
		{"exact large integer", "9007199254740993", "9,007,199,254,740,993", true},
		{"different large integer", "9007199254740992", "9,007,199,254,740,993", false},
		{"different value", "3799481", "3,799,480", false},
		{"different decimal", "3799480.25", "3,799,480.26", false},
		{"decimal comma is not grouping", "125", "12,5", false},
		{"malformed grouping", "3799480", "37,99,480", false},
		{"trailing comma", "3799480", "3,799,480,", false},
		{"blank is not zero", "0", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []dynamicRow{{Row: 2, Data: map[string]map[string]string{
				"col1": {"id_data": "53984", "data_content": tc.source},
			}}}
			page := &dynamicPage{cells: [][]dynamicCell{{{id: "53984", value: tc.stored}}}}
			err := verifyDynamicRows(rows, page)
			if (err == nil) != tc.match {
				t.Fatalf("source=%q stored=%q match=%t error=%v", tc.source, tc.stored, tc.match, err)
			}
		})
	}
}

func dynamicWorkbook(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	f.MergeCell("Sheet1", "A1", "A2")
	for cell, value := range map[string]any{"A1": "Kecamatan", "B1": "Tahun", "B2": 2026, "A3": "South", "B3": 6, "A4": "North", "A5": "West", "B5": 0} {
		if err := f.SetCellValue("Sheet1", cell, value); err != nil {
			t.Fatal(err)
		}
	}
	data, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the real BIFF8 XLS parser, not only XLSX.
	converter, err := NewXLSXConverterService()
	if err != nil {
		t.Fatal(err)
	}
	xls, err := converter.ConvertXLSXToXLS(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return xls
}

func TestDynamicXLSAndHTTPWorkflow(t *testing.T) {
	xls := dynamicWorkbook(t)
	matrix, err := readDynamicMatrix(context.Background(), xls)
	if err != nil {
		t.Fatal(err)
	}
	if len(matrix) != 3 || matrix[1][0] != nil || *matrix[2][0] != "0" {
		t.Fatalf("XLS positions lost: %+v", matrix)
	}
	for _, operation := range []string{"create", "update"} {
		t.Run(operation, func(t *testing.T) {
			submitted := false
			posted := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := r.Cookie("ci_session"); err != nil {
					t.Error("session missing")
				}
				if r.Method == http.MethodPost {
					posted++
					if r.URL.Path != "/tabel-dinamis/"+operation {
						t.Errorf("wrong endpoint: %s", r.URL.Path)
					}
					if r.Header.Get("X-CSRF-Token") != "fresh" {
						t.Error("fresh CSRF token missing")
					}
					var raw json.RawMessage
					if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
						t.Fatal(err)
					}
					var rows []dynamicRow
					if operation == "create" {
						var envelope []json.RawMessage
						if err := json.Unmarshal(raw, &envelope); err != nil || len(envelope) != 2 {
							t.Fatalf("invalid create envelope: %s", raw)
						}
						var meta map[string]string
						json.Unmarshal(envelope[0], &meta)
						if meta["id_variabel"] != "130" || meta["id_tahun"] != "126" {
							t.Errorf("incorrect metadata: %+v", meta)
						}
						if err := json.Unmarshal(envelope[1], &rows); err != nil {
							t.Fatal(err)
						}
					} else if err := json.Unmarshal(raw, &rows); err != nil {
						t.Fatal(err)
					}
					if len(rows) != 2 || rows[1].Row != 4 || rows[1].Data["col1"]["data_content"] != "0" {
						t.Errorf("bad sparse payload: %+v", rows)
					}
					submitted = true
					return // BPS may return an empty response.
				}
				http.SetCookie(w, &http.Cookie{Name: "csrf_cookie_name", Value: "fresh", Path: "/"})
				if r.URL.Path == "/tabel-dinamis" {
					fmt.Fprint(w, `<a href="/tabel-dinamis/update/130/125">Update</a>`)
					return
				}
				year := "2026"
				if operation == "update" && strings.Contains(r.URL.Path, "/create/") {
					year = "2027"
				}
				fmt.Fprintf(w, `<div id="app-config" data-csrf="fresh" data-tahun-items='[{"id_tahun":"126","nama_tahun":"%s"}]'></div>`, year)
				if strings.Contains(r.URL.Path, "/create/") {
					fmt.Fprint(w, `<table><tbody id="editableTable"><tr><th>A</th><td id="1,0,0,"></td></tr><tr><th>B</th><td id="188,0,0,"></td></tr><tr><th>C</th><td id="189,0,0,"></td></tr></tbody></table>`)
				} else {
					value := "old"
					if submitted {
						value = "6"
					}
					fmt.Fprintf(w, `<table><tbody id="editableTable"><tr><th>A</th><td id="1">%s</td></tr><tr><th>B</th><td id="2">untouched</td></tr><tr><th>C</th><td id="3">0</td></tr></tbody></table>`, value)
				}
			}))
			defer server.Close()
			var buffer bytes.Buffer
			zw := zip.NewWriter(&buffer)
			entry, _ := zw.Create("files/test.xls")
			entry.Write(xls)
			meta, _ := zw.Create("metadata.json")
			io.WriteString(meta, `[{"id":"130--1","year":2026,"file":"test.xls"},{"id":"131--1","year":2026,"file":"missing.xls"}]`)
			zw.Close()
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			file, err := writer.CreateFormFile("file", "export.zip")
			if err != nil {
				t.Fatal(err)
			}
			file.Write(buffer.Bytes())
			writer.Close()
			form, err := multipart.NewReader(&body, writer.Boundary()).ReadForm(1 << 20)
			if err != nil {
				t.Fatal(err)
			}
			defer form.RemoveAll()
			service := NewIntegrationService(nil, NewConfigurationService(dynamicTestConfigRepository{}),
				&config.IntegrationConfig{DynamicWebsiteBaseURL: server.URL})
			response, err := service.ImportDynamicIntegration(context.Background(), form.File["file"][0])
			if err != nil {
				t.Fatal(err)
			}
			if response.Total != 2 || response.Success != 1 || response.Failed != 1 || response.Results[1].Error == "" {
				t.Fatalf("incorrect batch outcome: %+v", response)
			}
			result := response.Results[0]
			if !result.Verified || result.Operation != operation || result.SentCells != 2 || posted != 1 {
				t.Fatalf("unexpected outcome: %+v posted=%d", result, posted)
			}
		})
	}
}

func TestDynamicRejectsLoginAndUnknownYear(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			t.Fatal("must not submit")
		}
		if r.URL.Path == "/login" {
			io.WriteString(w, "Login")
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer server.Close()
	client, _ := newDynamicClient(server.URL, "ci_session=test")
	if _, err := client.page(context.Background(), "/tabel-dinamis/create/130"); err == nil {
		t.Fatal("login redirect accepted")
	}
	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<a href="/tabel-dinamis/update/130/125">Update</a><div id="app-config" data-tahun-items='[]'></div>`)
	}))
	defer server2.Close()
	client, _ = newDynamicClient(server2.URL, "ci_session=test")
	if _, _, err := client.updatePage(context.Background(), "130", "2026"); err == nil {
		t.Fatal("unknown year accepted")
	}
}
