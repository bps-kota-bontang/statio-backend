package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"statio/internal/dto"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const dynamicCookieKey = "integration_dynamic_website_cookie"
const dynamicMaxFile = 32 << 20

var dynamicNumericID = regexp.MustCompile(`^[0-9]+$`)
var dynamicGroupedNumber = regexp.MustCompile(`^[+-]?[0-9]{1,3}(,[0-9]{3})+(\.[0-9]+)?$`)

type dynamicPage struct {
	years map[string]string
	cells [][]dynamicCell
	token string
	links []string
}

type dynamicCell struct {
	id    string
	value string
}

type dynamicRow struct {
	Row  int                          `json:"row"`
	Data map[string]map[string]string `json:"data"`
}

type dynamicClient struct {
	base *url.URL
	http *http.Client
}

func (s *IntegrationService) ImportDynamicIntegration(ctx context.Context, file *multipart.FileHeader) (*dto.DynamicIntegrationResponse, error) {
	if file == nil || file.Size > dynamicMaxFile {
		return nil, fmt.Errorf("ZIP file is required and must be at most 32 MiB")
	}
	input, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer input.Close()
	data, err := dynamicReadLimited(input, dynamicMaxFile)
	if err != nil {
		return nil, err
	}
	items, archive, err := readDynamicArchive(data)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("metadata contains no tables")
	}
	cookie, err := s.configSvc.GetConfigurationByKey(dynamicCookieKey)
	if err != nil {
		return nil, fmt.Errorf("read configuration %s: %w", dynamicCookieKey, err)
	}
	if cookie == nil || strings.TrimSpace(cookie.Value) == "" {
		return nil, fmt.Errorf("%s is not configured", dynamicCookieKey)
	}
	client, err := newDynamicClient(s.integrationConfig.DynamicWebsiteBaseURL, cookie.Value)
	if err != nil {
		return nil, err
	}
	result := &dto.DynamicIntegrationResponse{Total: len(items), Results: make([]dto.DynamicIntegrationResult, 0, len(items))}
	for _, item := range items {
		entry := dto.DynamicIntegrationResult{Item: item}
		if err := client.importItem(ctx, archive, item, &entry); err != nil {
			entry.Error = err.Error()
			result.Failed++
		} else {
			result.Success++
		}
		result.Results = append(result.Results, entry)
	}
	return result, nil
}

func readDynamicArchive(data []byte) ([]dto.ExportMetadata, *zip.Reader, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid ZIP: %w", err)
	}
	seen := map[string]bool{}
	var metadata []byte
	for _, file := range archive.File {
		if seen[file.Name] {
			return nil, nil, fmt.Errorf("duplicate ZIP entry: %s", file.Name)
		}
		seen[file.Name] = true
		if file.Name == "metadata.json" {
			r, err := file.Open()
			if err != nil {
				return nil, nil, err
			}
			metadata, err = dynamicReadLimited(r, 1<<20)
			r.Close()
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if metadata == nil {
		return nil, nil, fmt.Errorf("metadata.json not found")
	}
	var items []dto.ExportMetadata
	if err := json.Unmarshal(metadata, &items); err != nil {
		return nil, nil, fmt.Errorf("invalid metadata.json: %w", err)
	}
	keys := map[string]bool{}
	for _, item := range items {
		id := strings.Split(item.ID, "--")[0]
		key := id + "/" + strconv.Itoa(item.Year)
		if keys[key] {
			return nil, nil, fmt.Errorf("duplicate table/year in metadata: %s", key)
		}
		keys[key] = true
	}
	return items, archive, nil
}

func newDynamicClient(base, cookie string) (*dynamicClient, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return nil, fmt.Errorf("invalid dynamic website base URL")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	req := &http.Request{Header: http.Header{"Cookie": []string{cookie}}}
	cookies := req.Cookies()
	for _, c := range cookies {
		c.Path = "/"
	}
	jar.SetCookies(u, cookies)
	client := &http.Client{Jar: jar, Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Host != u.Host || req.URL.Scheme != u.Scheme {
				return fmt.Errorf("unexpected BPS redirect")
			}
			return nil
		},
	}
	return &dynamicClient{base: u, http: client}, nil
}

func dynamicReadLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("integration input exceeds size limit")
	}
	return data, nil
}

func readDynamicMatrix(ctx context.Context, file []byte) ([][]*string, error) {
	converter, err := findConverterScript()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bun", filepath.Join(filepath.Dir(converter), "xls-to-dynamic-json.js"))
	cmd.Stdin = bytes.NewReader(file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read XLS: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var matrix [][]*string
	if err := json.Unmarshal(output, &matrix); err != nil {
		return nil, fmt.Errorf("decode XLS matrix: %w", err)
	}
	return matrix, nil
}

func (c *dynamicClient) request(ctx context.Context, method, path, referer, token string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	target := c.base.ResolveReference(&url.URL{Path: path})
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("X-CSRF-Token", token)
		req.Header.Set("Referer", c.base.ResolveReference(&url.URL{Path: referer}).String())
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("BPS request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("BPS returned HTTP %d for %s", resp.StatusCode, path)
	}
	if !strings.HasPrefix(resp.Request.URL.Path, "/tabel-dinamis") {
		return nil, fmt.Errorf("BPS redirected away from dynamic tables; check login session")
	}
	return dynamicReadLimited(resp.Body, dynamicMaxFile)
}

func (c *dynamicClient) page(ctx context.Context, path string) (*dynamicPage, error) {
	data, err := c.request(ctx, http.MethodGet, path, "", "", nil)
	if err != nil {
		return nil, err
	}
	return parseDynamicPage(data)
}

func parseDynamicPage(data []byte) (*dynamicPage, error) {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	page := &dynamicPage{years: map[string]string{}}
	var parseErr error
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "a" {
				page.links = append(page.links, dynamicAttr(n, "href"))
			}
			if dynamicAttr(n, "id") == "app-config" {
				page.token = dynamicAttr(n, "data-csrf")
				if raw := dynamicAttr(n, "data-tahun-items"); raw != "" {
					var years []struct {
						ID   string `json:"id_tahun"`
						Name string `json:"nama_tahun"`
					}
					if err := json.Unmarshal([]byte(raw), &years); err != nil {
						parseErr = fmt.Errorf("invalid BPS year metadata: %w", err)
					}
					for _, year := range years {
						page.years[strings.TrimSpace(year.Name)] = year.ID
					}
				}
			}
			if n.Data == "select" && dynamicAttr(n, "id") == "selector_tahun_data" {
				for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
					if ch.Data == "option" && dynamicNumericID.MatchString(dynamicAttr(ch, "value")) && dynamicAttr(ch, "value") != "0" {
						page.years[strings.TrimSpace(dynamicText(ch))] = dynamicAttr(ch, "value")
					}
				}
			}
			if dynamicAttr(n, "id") == "editableTable" {
				var rows func(*html.Node)
				rows = func(parent *html.Node) {
					for row := parent.FirstChild; row != nil; row = row.NextSibling {
						if row.Data == "tr" {
							var cells []dynamicCell
							for cell := row.FirstChild; cell != nil; cell = cell.NextSibling {
								if cell.Data == "td" {
									// Data-cell spans would invalidate positional mapping.
									if span := dynamicAttr(cell, "colspan"); span != "" && span != "1" {
										parseErr = fmt.Errorf("unsupported BPS data colspan")
									}
									if span := dynamicAttr(cell, "rowspan"); span != "" && span != "1" {
										parseErr = fmt.Errorf("unsupported BPS data rowspan")
									}
									cells = append(cells, dynamicCell{id: dynamicAttr(cell, "id"), value: strings.TrimSpace(dynamicText(cell))})
								}
							}
							if len(cells) > 0 {
								page.cells = append(page.cells, cells)
							}
						} else {
							rows(row)
						}
					}
				}
				rows(n)
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			visit(ch)
		}
	}
	visit(doc)
	if parseErr != nil {
		return nil, parseErr
	}
	return page, nil
}

func dynamicAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func dynamicText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		b.WriteString(dynamicText(ch))
	}
	return b.String()
}

func (c *dynamicClient) updatePage(ctx context.Context, tableID, year string) (*dynamicPage, string, error) {
	index, err := c.page(ctx, "/tabel-dinamis")
	if err != nil {
		return nil, "", err
	}
	prefix := "/tabel-dinamis/update/" + tableID
	paths := make([]string, 0)
	seen := map[string]bool{}
	for _, link := range index.links {
		u, err := url.Parse(link)
		if err != nil || (u.Host != "" && u.Host != c.base.Host) {
			continue
		}
		if u.Path != prefix && !strings.HasPrefix(u.Path, prefix+"/") {
			continue
		}
		if !seen[u.Path] {
			paths = append(paths, u.Path)
			seen[u.Path] = true
		}
	}
	if !seen[prefix] {
		paths = append(paths, prefix)
	}

	var pageErr error
	pageRead := false
	for _, path := range paths {
		page, err := c.page(ctx, path)
		if err != nil {
			pageErr = err
			continue
		}
		pageRead = true
		if id := page.years[year]; dynamicNumericID.MatchString(id) {
			target, err := c.page(ctx, prefix+"/"+id)
			return target, id, err
		}
	}
	if !pageRead && pageErr != nil {
		return nil, "", fmt.Errorf("failed to inspect BPS update page for table %s: %w", tableID, pageErr)
	}
	return nil, "", fmt.Errorf("year %s not found in BPS update links/year metadata for table %s", year, tableID)
}

func buildDynamicRows(matrix [][]*string, page *dynamicPage, tableID, yearID, operation string, result *dto.DynamicIntegrationResult) ([]dynamicRow, error) {
	var rows []dynamicRow
	ids := map[string]bool{}
	for r, source := range matrix {
		row := dynamicRow{Row: r + 2, Data: map[string]map[string]string{}}
		for col, value := range source {
			if r >= len(page.cells) || col >= len(page.cells[r]) {
				result.SkippedOutside++
				continue
			}
			if value == nil || strings.TrimSpace(*value) == "" {
				result.SkippedEmpty++
				continue
			}
			cell := page.cells[r][col]
			fields := map[string]string{"id_variabel": tableID, "data_content": strings.TrimSpace(*value)}
			if operation == "update" {
				if !dynamicNumericID.MatchString(cell.id) {
					return nil, fmt.Errorf("invalid BPS id_data at row %d column %d", r+1, col+1)
				}
				fields["status"], fields["id_data"] = "edit", cell.id
			} else {
				parts := strings.Split(cell.id, ",")
				if len(parts) != 4 || !dynamicNumericID.MatchString(parts[0]) || !dynamicNumericID.MatchString(parts[1]) || !dynamicNumericID.MatchString(parts[2]) {
					return nil, fmt.Errorf("invalid BPS create cell identity at row %d column %d", r+1, col+1)
				}
				fields["status"], fields["id_tahun"] = "new", yearID
				fields["id_wilayah"], fields["id_variabel_turunan"], fields["id_turunan_tahun"] = parts[0], parts[1], parts[2]
			}
			if ids[cell.id] {
				return nil, fmt.Errorf("duplicate BPS cell identity")
			}
			ids[cell.id] = true
			row.Data[fmt.Sprintf("col%d", col+1)] = fields
		}
		if len(row.Data) > 0 {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("no non-empty cells within BPS table bounds")
	}
	return rows, nil
}

func (c *dynamicClient) importItem(ctx context.Context, archive *zip.Reader, item dto.ExportMetadata, result *dto.DynamicIntegrationResult) error {
	tableID := strings.Split(item.ID, "--")[0]
	if !dynamicNumericID.MatchString(tableID) || item.Year <= 0 {
		return fmt.Errorf("invalid table ID or year")
	}
	var file *zip.File
	for _, entry := range archive.File {
		if entry.Name == "files/"+item.File {
			file = entry
			break
		}
	}
	if file == nil {
		return fmt.Errorf("XLS file not found in archive")
	}
	stream, err := file.Open()
	if err != nil {
		return err
	}
	data, err := dynamicReadLimited(stream, dynamicMaxFile)
	stream.Close()
	if err != nil {
		return err
	}
	matrix, err := readDynamicMatrix(ctx, data)
	if err != nil {
		return err
	}
	path := "/tabel-dinamis/create/" + tableID
	page, err := c.page(ctx, path)
	if err != nil {
		return err
	}
	if len(page.cells) == 0 {
		return fmt.Errorf("BPS create page has no data cells; check login session or page format")
	}
	year := strconv.Itoa(item.Year)
	yearID := page.years[year]
	operation := "create"
	if yearID == "" {
		operation = "update"
		page, yearID, err = c.updatePage(ctx, tableID, year)
		if err != nil {
			return err
		}
		path = "/tabel-dinamis/update/" + tableID + "/" + yearID
	}
	if !dynamicNumericID.MatchString(yearID) || len(page.cells) == 0 {
		return fmt.Errorf("BPS year or data cells missing")
	}
	result.Operation, result.YearID = operation, yearID
	rows, err := buildDynamicRows(matrix, page, tableID, yearID, operation, result)
	if err != nil {
		return err
	}
	token := page.token
	for _, cookie := range c.http.Jar.Cookies(c.base) {
		if cookie.Name == "csrf_cookie_name" {
			token = cookie.Value
		}
	}
	if token == "" {
		return fmt.Errorf("BPS CSRF token is missing")
	}
	var payload any = rows
	if operation == "create" {
		payload = []any{map[string]string{"id_variabel": tableID, "id_tahun": yearID}, rows}
	}
	// Once submitted, a transport error is ambiguous; never automatically retry.
	_, postErr := c.request(ctx, http.MethodPost, "/tabel-dinamis/"+operation, path, token, payload)
	for _, row := range rows {
		result.SentCells += len(row.Data)
	}
	if postErr != nil {
		return fmt.Errorf("submission not confirmed; inspect BPS before retrying: %w", postErr)
	}
	stored, err := c.page(ctx, "/tabel-dinamis/update/"+tableID+"/"+yearID)
	if err != nil {
		return fmt.Errorf("submitted but verification failed; inspect BPS before retrying: %w", err)
	}
	if err := verifyDynamicRows(rows, stored); err != nil {
		return err
	}
	result.Verified = true
	return nil
}

func verifyDynamicRows(rows []dynamicRow, stored *dynamicPage) error {
	for _, row := range rows {
		for key, cell := range row.Data {
			col, err := strconv.Atoi(strings.TrimPrefix(key, "col"))
			r := row.Row - 2
			if err != nil || r < 0 || r >= len(stored.cells) || col < 1 || col > len(stored.cells[r]) {
				return fmt.Errorf("submitted but verification cell missing; inspect BPS before retrying")
			}
			actual := stored.cells[r][col-1]
			if !dynamicNumericID.MatchString(actual.id) {
				return fmt.Errorf("invalid BPS cell identity during verification")
			}
			if id := cell["id_data"]; id != "" && actual.id != id {
				return fmt.Errorf("BPS cell identity changed during verification")
			}
			want := cell["data_content"]
			if actual.value != want {
				actualNumber := actual.value
				if dynamicGroupedNumber.MatchString(actualNumber) {
					actualNumber = strings.ReplaceAll(actualNumber, ",", "")
				}
				a, aok := new(big.Rat).SetString(actualNumber)
				b, bok := new(big.Rat).SetString(want)
				if !aok || !bok || a.Cmp(b) != 0 {
					return fmt.Errorf("submitted but value mismatch at data row %d column %d; inspect BPS before retrying", r+1, col)
				}
			}
		}
	}
	return nil
}
