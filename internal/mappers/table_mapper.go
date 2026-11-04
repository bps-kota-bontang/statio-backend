package mappers

import (
	"statio/internal/dto"
	"statio/internal/models"
	"statio/utils"
)

// ToTableResponse mengubah models.Table menjadi dto.TableResponse
func ToTableResponse(table *models.Table, year *int) *dto.TableResponse {
	resp := &dto.TableResponse{
		ID:                 table.ID,
		Name:               table.Name,
		Direction:          table.Direction,
		Description:        table.Description,
		Labels:             table.Labels,
		Notes:              table.Notes,
		IsLocked:           table.IsLocked,
		IsDeprecated:       table.IsDeprecated,
		Status:             table.Status,
		Aggregate:          table.Aggregate,
		HasParentDimension: false,
		Dimensions:         []dto.DimensionResponse{},
		Facts:              []dto.FactResponse{},
		IsShow:             table.IsShow,
		YearOffset:         table.YearOffset,
	}

	// Transform Dimensions
	dimensionNames := []string{}
	for _, td := range table.Dimensions {
		if td.Dimension == nil {
			continue
		}

		resp.Dimensions = append(resp.Dimensions, *ToDimensionResponse(td.Dimension, &td.Order))

		dimensionNames = append(dimensionNames, td.Dimension.Name)

		// Check if any dimension value has parent
		if !resp.HasParentDimension {
			for _, val := range td.Dimension.Values {
				if val.ParentID != nil {
					resp.HasParentDimension = true
					break
				}
			}
		}
	}

	// Transform Indicator (hanya 1 indikator)
	if table.Indicator != nil {
		resp.Indicator = ToIndicatorResponse(table.Indicator)
	}

	// Transform Organization (jika ada)
	if table.Organization != nil {
		resp.Organization = ToOrganizationResponse(table.Organization)
	}

	// Transform Facts untuk indikator ini dan tahun tertentu
	for _, f := range table.Facts {
		if year != nil {
			if f.Year != *year {
				continue
			}
		}
		fr := ToFactResponse(&f)

		// Pastikan semua dimension tercakup
		complete := true
		for _, dimName := range dimensionNames {
			found := false
			for _, v := range fr.Dimensions {
				if v.Name == dimName {
					found = true
					break
				}
			}
			if !found {
				complete = false
				break
			}
		}
		if !complete {
			continue
		}

		resp.Facts = append(resp.Facts, *fr)
	}

	if year != nil {
		resp.Facts = TransformFactsWithBlanks(table, *year)
	}

	return resp
}

func TransformFactsWithBlanks(table *models.Table, year int) []dto.FactResponse {
	// map existing facts berdasarkan key aman
	existingFacts := map[string]*models.Fact{}
	for i := range table.Facts {
		f := &table.Facts[i]
		if f.Year != year {
			continue
		}
		if len(f.FactDimensionValues) == 0 {
			continue
		}
		dimIDs := make([]string, len(f.FactDimensionValues))
		for j, fdv := range f.FactDimensionValues {
			dimIDs[j] = fdv.DimensionValueID
		}
		key := utils.DimensionValueKeyFromIDs(dimIDs)
		existingFacts[key] = f
	}

	// list semua nilai dari setiap dimensi
	dimValuesList := [][]models.DimensionValue{}
	for _, td := range table.Dimensions {
		dimValuesList = append(dimValuesList, td.Dimension.Values)
	}

	var facts []dto.FactResponse

	var generate func(idx int, current []dto.FactDimensionResponse)
	generate = func(idx int, current []dto.FactDimensionResponse) {
		if idx == len(dimValuesList) {

			dimIDs := make([]string, len(current))
			for i, d := range current {
				dimIDs[i] = d.Value.ID
			}
			key := utils.DimensionValueKeyFromIDs(dimIDs)

			if f, ok := existingFacts[key]; ok {
				// pakai fact yang sudah ada
				dims := make([]dto.FactDimensionResponse, len(current))
				copy(dims, current)
				facts = append(facts, dto.FactResponse{
					OldValue:   f.OldValue,
					Value:      f.Value,
					Year:       f.Year,
					IsOutlier:  f.IsOutlier,
					Dimensions: dims,
				})
			} else {
				// blank fact
				dims := make([]dto.FactDimensionResponse, len(current))
				copy(dims, current)
				facts = append(facts, dto.FactResponse{
					Value:      nil,
					Year:       year,
					Dimensions: dims,
				})
			}
			return
		}

		for _, v := range dimValuesList[idx] {
			dim := table.Dimensions[idx].Dimension
			next := append([]dto.FactDimensionResponse{}, current...)
			next = append(next, dto.FactDimensionResponse{
				ID:    dim.ID,
				Name:  dim.Name,
				Value: *ToDimensionValueResponse(&v),
			})
			generate(idx+1, next)
		}
	}

	generate(0, []dto.FactDimensionResponse{})
	return facts
}

// ToTableListResponse mengubah models.Table menjadi dto.TableListResponse
func ToTableListResponse(table *models.Table) *dto.TableListResponse {
	resp := &dto.TableListResponse{
		ID:                 table.ID,
		Name:               table.Name,
		Direction:          table.Direction,
		Labels:             table.Labels,
		Notes:              table.Notes,
		IsLocked:           table.IsLocked,
		IsAggregated:       table.IsAggregated,
		IsDeprecated:       table.IsDeprecated,
		Status:             table.Status,
		WebsiteTableID:     table.WebsiteTableID,
		WebsiteSubjectID:   table.WebsiteSubjectID,
		WebsiteLink:        table.WebsiteLink,
		HasParentDimension: hasParentDimension(table.Dimensions),
		Dimensions:         extractDimension(table.Dimensions),
		IsShow:             table.IsShow,
		IsIntegrated:       table.IsIntegrated,
	}

	if table.WebsiteTableID != nil && table.WebsiteSubjectID != nil && table.WebsiteLink != nil {
		resp.CanIntegrate = true
	} else {
		resp.CanIntegrate = false
	}

	if table.Indicator != nil {
		resp.Indicator = ToIndicatorListResponse(table.Indicator)
	}

	if table.Organization != nil {
		resp.Organization = ToOrganizationResponse(table.Organization)
	}

	return resp
}

func extractDimension(dims []models.TableDimension) []dto.DimensionListResponse {
	names := make([]dto.DimensionListResponse, 0, len(dims))
	for _, td := range dims {
		if td.Dimension != nil {
			names = append(names, dto.DimensionListResponse{
				ID:                 td.Dimension.ID,
				Name:               td.Dimension.Name,
				Order:              td.Order,
				HasParentDimension: hasParentDimension([]models.TableDimension{td}),
			})
		}
	}
	return names
}

// hasParentDimension checks if any dimension value has a parent
func hasParentDimension(dims []models.TableDimension) bool {
	for _, td := range dims {
		if td.Dimension == nil {
			continue
		}
		for _, val := range td.Dimension.Values {
			if val.ParentID != nil {
				return true
			}
		}
	}
	return false
}

func ToTableModel(input *dto.CreateTableRequest) *models.Table {
	// Pre-allocate dimensions slice, bisa kosong
	dimensions := make([]models.TableDimension, len(input.DimensionIDs))
	for i, dimID := range input.DimensionIDs {
		dimensions[i] = models.TableDimension{
			DimensionID: dimID,
			Order:       i,
		}
	}

	table := &models.Table{
		Name:           input.Name,
		Direction:      len(input.DimensionIDs),
		IndicatorID:    input.IndicatorID,
		OrganizationID: input.OrganizationID,
		Dimensions:     dimensions,
	}

	return table
}

func ApplyTableUpdateFromRequest(table *models.Table, input *dto.UpdateTableRequest) {
	if input.Name != nil {
		table.Name = *input.Name
	}
	if input.IndicatorID != nil {
		table.IndicatorID = *input.IndicatorID
	}

	if input.OrganizationID != nil {
		table.OrganizationID = input.OrganizationID
	}
	if input.YearOffset != nil {
		table.YearOffset = *input.YearOffset
	}
	if input.IsDeprecated != nil {
		table.IsDeprecated = *input.IsDeprecated
	}
}

// ToTableLabelResponse mengubah models.Table menjadi dto.TableLabelResponse
func ToTableLabelResponse(label string) *dto.TableLabelResponse {
	return &dto.TableLabelResponse{
		Name: label,
	}
}
