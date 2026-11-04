package mappers

import (
	"encoding/json"
	"statio/internal/dto"
	"statio/internal/models"
	"testing"

	"github.com/go-playground/validator/v10"
)

func TestApplyTableUpdateYearOffset(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"omitted preserves existing", `{}`, -2},
		{"null preserves existing", `{"year_offset":null}`, -2},
		{"previous year", `{"year_offset":-1}`, -1},
		{"current year", `{"year_offset":0}`, 0},
		{"next year", `{"year_offset":1}`, 1},
		{"minimum", `{"year_offset":-32768}`, -32768},
		{"maximum", `{"year_offset":32767}`, 32767},
	}
	validate := validator.New()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := &models.Table{Name: "Existing table", YearOffset: -2}
			var request dto.UpdateTableRequest
			if err := json.Unmarshal([]byte(tt.body), &request); err != nil {
				t.Fatal(err)
			}
			if err := validate.Struct(&request); err != nil {
				t.Fatal(err)
			}
			ApplyTableUpdateFromRequest(table, &request)
			if table.YearOffset != tt.want {
				t.Fatalf("YearOffset = %d, want %d", table.YearOffset, tt.want)
			}
			if table.Name != "Existing table" {
				t.Fatalf("unrelated field changed: Name = %q", table.Name)
			}
			response := ToTableResponse(table, nil)
			if response.YearOffset != tt.want {
				t.Fatalf("response YearOffset = %d, want %d", response.YearOffset, tt.want)
			}
		})
	}
}

func TestUpdateTableYearOffsetRejectsInvalidInput(t *testing.T) {
	validate := validator.New()
	for _, body := range []string{
		`{"year_offset":-32769}`,
		`{"year_offset":32768}`,
		`{"year_offset":1.5}`,
		`{"year_offset":"0"}`,
		`{"year_offset":""}`,
	} {
		t.Run(body, func(t *testing.T) {
			var request dto.UpdateTableRequest
			if err := json.Unmarshal([]byte(body), &request); err != nil {
				return
			}

			if err := validate.Struct(&request); err == nil {
				t.Fatal("expected invalid year_offset to be rejected")
			}
		})
	}
}

func TestApplyTableUpdateDeprecated(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		existing bool
		want     bool
	}{
		{"omitted preserves active", `{}`, false, false},
		{"omitted preserves deprecated", `{}`, true, true},
		{"null preserves deprecated", `{"is_deprecated":null}`, true, true},
		{"deprecate", `{"is_deprecated":true}`, false, true},
		{"reactivate", `{"is_deprecated":false}`, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := &models.Table{IsDeprecated: tt.existing, YearOffset: -1}
			var request dto.UpdateTableRequest
			if err := json.Unmarshal([]byte(tt.body), &request); err != nil {
				t.Fatal(err)
			}
			ApplyTableUpdateFromRequest(table, &request)
			if table.IsDeprecated != tt.want {
				t.Fatalf("IsDeprecated = %t, want %t", table.IsDeprecated, tt.want)
			}
			if table.YearOffset != -1 {
				t.Fatalf("unrelated field changed: YearOffset = %d", table.YearOffset)
			}
			if response := ToTableResponse(table, nil); response.IsDeprecated != tt.want {
				t.Fatalf("response IsDeprecated = %t, want %t", response.IsDeprecated, tt.want)
			}
			if response := ToTableListResponse(table); response.IsDeprecated != tt.want {
				t.Fatalf("list response IsDeprecated = %t, want %t", response.IsDeprecated, tt.want)
			}
		})
	}
}
