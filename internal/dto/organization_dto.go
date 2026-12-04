package dto

type OrganizationResponse struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TableCount *int64 `json:"table_count,omitempty"`
}

type AssignTablesRequest struct {
	TableIDs []string `json:"table_ids" validate:"required,min=1,dive,required"`
}

type CreateOrganizationRequest struct {
	Name string `json:"name" validate:"required"`
}

type UpdateOrganizationRequest struct {
	Name *string `json:"name" validate:"required"`
}
