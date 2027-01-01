package clients

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// RecipeClient calls recipe-service.
type RecipeClient struct{ service }

// NewRecipeClient builds a RecipeClient. baseURL includes the /api/v2 prefix.
func NewRecipeClient(baseURL string, doer HTTPDoer) *RecipeClient {
	return &RecipeClient{newService("recipe-service", baseURL, doer)}
}

// RecipeQuery selects one page of recipes.
type RecipeQuery struct {
	m.PaginationRequest
	Scope m.RecipeListScope
	Sort  string
	// Search matches part of the recipe name; empty matches everything.
	Search string
	// IDs restricts the result to these recipes; nil means no restriction.
	IDs []uuid.UUID
}

// Get fetches one recipe. A recipe the caller may not read is a 404.
func (c *RecipeClient) Get(ctx context.Context, id uuid.UUID) (m.RecipeDTO, error) {
	var recipe m.RecipeDTO
	err := c.call(ctx, http.MethodGet, "/recipe/"+id.String(), nil, nil, &recipe)
	return recipe, err
}

// List fetches one page of recipes visible to the caller.
func (c *RecipeClient) List(ctx context.Context, q RecipeQuery) (m.PaginatedResponse[m.RecipeDTO], error) {
	query := url.Values{
		"page":  {strconv.Itoa(q.Page)},
		"limit": {strconv.Itoa(q.Limit)},
	}
	if q.Scope != "" {
		query.Set("scope", string(q.Scope))
	}
	if q.Sort != "" {
		query.Set("sort", q.Sort)
	}
	if q.Search != "" {
		query.Set("q", q.Search)
	}
	if q.IDs != nil {
		query.Set("ids", joinIDs(q.IDs))
	}

	var page m.PaginatedResponse[m.RecipeDTO]
	err := c.call(ctx, http.MethodGet, "/recipe", query, nil, &page)
	return page, err
}

// Create stores a new recipe owned by the caller.
func (c *RecipeClient) Create(ctx context.Context, recipe m.RecipeDTO) (m.RecipeDTO, error) {
	var created m.RecipeDTO
	err := c.call(ctx, http.MethodPost, "/recipe", nil, recipe, &created)
	return created, err
}

// Update changes a recipe's own fields; blank fields keep their value.
func (c *RecipeClient) Update(ctx context.Context, id uuid.UUID, recipe m.RecipeDTO) error {
	return c.call(ctx, http.MethodPut, "/recipe/"+id.String(), nil, recipe, nil)
}

// Delete moves a recipe to the trash, which hides its parts in every service.
func (c *RecipeClient) Delete(ctx context.Context, id uuid.UUID) error {
	return c.call(ctx, http.MethodDelete, "/recipe/"+id.String(), nil, nil, nil)
}

// IngredientClient calls ingredient-service: recipe amounts plus the
// ingredient and unit catalogs.
type IngredientClient struct{ service }

// NewIngredientClient builds an IngredientClient.
func NewIngredientClient(baseURL string, doer HTTPDoer) *IngredientClient {
	return &IngredientClient{newService("ingredient-service", baseURL, doer)}
}

// Amounts fetches a recipe's amounts. A recipe without any yields none.
func (c *IngredientClient) Amounts(ctx context.Context, recipeID uuid.UUID) ([]m.AmountDTO, error) {
	var amounts []m.AmountDTO
	err := c.call(ctx, http.MethodGet, "/amount/"+recipeID.String(), nil, nil, &amounts)
	return amounts, ignoreNotFound(err)
}

// ReplaceAmounts makes amounts the recipe's complete set. Idempotent.
func (c *IngredientClient) ReplaceAmounts(ctx context.Context, recipeID uuid.UUID, amounts []m.AmountDTO) error {
	return c.call(ctx, http.MethodPut, "/amount/"+recipeID.String(), nil, amounts, nil)
}

// Ingredients looks up catalog ingredients by ID; unknown IDs are left out.
func (c *IngredientClient) Ingredients(ctx context.Context, ids []uuid.UUID) ([]m.IngredientDTO, error) {
	return batch[m.IngredientDTO](ctx, c.service, "/ingredient", "ids", ids, nil)
}

// Units looks up units by ID; unknown IDs are left out.
func (c *IngredientClient) Units(ctx context.Context, ids []uuid.UUID) ([]m.UnitDTO, error) {
	return batch[m.UnitDTO](ctx, c.service, "/unit", "ids", ids, nil)
}

// RecipeAllergens returns the allergens of recipes, leaving out those that the
// caller may not read.
func (c *IngredientClient) RecipeAllergens(ctx context.Context, recipeIDs []uuid.UUID) ([]m.RecipeAllergensDTO, error) {
	return batch[m.RecipeAllergensDTO](ctx, c.service, "/amount/allergens", "ids", recipeIDs, nil)
}

// SearchWithoutAllergens returns the readable recipes that filter keeps, newest
// first.
func (c *IngredientClient) SearchWithoutAllergens(ctx context.Context, filter hh.AllergenFilter) ([]uuid.UUID, error) {
	without := make([]string, len(filter.Without))
	for i, allergen := range filter.Without {
		without[i] = string(allergen)
	}
	query := url.Values{"without": {strings.Join(without, ",")}, "include_unknown": {strconv.FormatBool(filter.IncludeUnknown)}}

	var found m.AllergenSearchResultDTO
	err := c.call(ctx, http.MethodGet, "/amount/allergens/search", query, nil, &found)
	return found.RecipeIDs, err
}

// CountGaps returns how many ingredients have no density or weight while recipes
// need it. Admins only.
func (c *IngredientClient) CountGaps(ctx context.Context) (int64, error) {
	return c.countMissing(ctx, "true")
}

// CountUnknownAllergens returns how many ingredients have an unknown allergen.
// Admins only.
func (c *IngredientClient) CountUnknownAllergens(ctx context.Context) (int64, error) {
	return c.countMissing(ctx, "allergens")
}

func (c *IngredientClient) countMissing(ctx context.Context, missing string) (int64, error) {
	var page m.PaginatedResponse[m.IngredientDTO]
	err := c.call(ctx, http.MethodGet, "/ingredient", url.Values{"missing": {missing}, "limit": {"1"}}, nil, &page)
	return page.Pagination.Total, err
}

// Changes reads the change log of ingredients and units. Admins only.
func (c *IngredientClient) Changes(ctx context.Context, filter changelog.Filter) ([]changelog.Entry, error) {
	return c.changes(ctx, "/ingredient/changes", filter)
}

// ChangeUsers returns who changed ingredients and units. Admins only.
func (c *IngredientClient) ChangeUsers(ctx context.Context) ([]uuid.UUID, error) {
	return c.changeUsers(ctx, "/ingredient/changes/users")
}

// InstructionClient calls instruction-service.
type InstructionClient struct{ service }

// NewInstructionClient builds an InstructionClient.
func NewInstructionClient(baseURL string, doer HTTPDoer) *InstructionClient {
	return &InstructionClient{newService("instruction-service", baseURL, doer)}
}

// Instructions fetches a recipe's steps in order. A recipe without any yields
// none.
func (c *InstructionClient) Instructions(ctx context.Context, recipeID uuid.UUID) ([]m.InstructionDTO, error) {
	var instructions []m.InstructionDTO
	err := c.call(ctx, http.MethodGet, "/instruction/"+recipeID.String(), nil, nil, &instructions)
	return instructions, ignoreNotFound(err)
}

// ReplaceInstructions makes instructions the recipe's complete set.
// Idempotent, except that the steps get new IDs.
func (c *InstructionClient) ReplaceInstructions(ctx context.Context, recipeID uuid.UUID, instructions []m.InstructionDTO) error {
	return c.call(ctx, http.MethodPut, "/instruction/"+recipeID.String(), nil, instructions, nil)
}

// MetadataClient calls metadata-service.
type MetadataClient struct{ service }

// NewMetadataClient builds a MetadataClient.
func NewMetadataClient(baseURL string, doer HTTPDoer) *MetadataClient {
	return &MetadataClient{newService("metadata-service", baseURL, doer)}
}

// Metadata fetches the metadata of the given recipes, leaving out recipes
// that have none or that the caller may not read.
func (c *MetadataClient) Metadata(ctx context.Context, recipeIDs []uuid.UUID) ([]m.RecipeMetadataDTO, error) {
	return batch[m.RecipeMetadataDTO](ctx, c.service, "/metadata/recipe", "ids", recipeIDs, nil)
}

// SearchRecipeIDs returns the readable recipes that carry both category and
// tag; uuid.Nil means any.
func (c *MetadataClient) SearchRecipeIDs(ctx context.Context, category, tag uuid.UUID) ([]uuid.UUID, error) {
	var results []m.MetadataSearchResultDTO
	request := m.MetadataSearchRequestDTO{CategoryID: category, TagID: tag}
	if err := c.call(ctx, http.MethodPost, "/metadata/search", nil, request, &results); err != nil {
		return nil, err
	}

	ids := make([]uuid.UUID, len(results))
	for i, result := range results {
		ids[i] = result.RecipeID
	}
	return ids, nil
}

// ReplaceMetadata makes metadata the recipe's complete metadata. Idempotent.
func (c *MetadataClient) ReplaceMetadata(ctx context.Context, recipeID uuid.UUID, metadata m.RecipeMetadataDTO) error {
	return c.call(ctx, http.MethodPut, "/metadata/recipe/"+recipeID.String(), nil, metadata, nil)
}

// Changes reads the change log of tags, categories and cuisines. Admins only.
func (c *MetadataClient) Changes(ctx context.Context, filter changelog.Filter) ([]changelog.Entry, error) {
	return c.changes(ctx, "/metadata/changes", filter)
}

// ChangeUsers returns who changed tags, categories and cuisines. Admins only.
func (c *MetadataClient) ChangeUsers(ctx context.Context) ([]uuid.UUID, error) {
	return c.changeUsers(ctx, "/metadata/changes/users")
}

func (s service) changes(ctx context.Context, path string, filter changelog.Filter) ([]changelog.Entry, error) {
	var entries []changelog.Entry
	err := s.call(ctx, http.MethodGet, path, filter.Query(), nil, &entries)
	return entries, err
}

func (s service) changeUsers(ctx context.Context, path string) ([]uuid.UUID, error) {
	var users []uuid.UUID
	err := s.call(ctx, http.MethodGet, path, nil, nil, &users)
	return users, err
}

// ImageClient calls image-service.
type ImageClient struct{ service }

// NewImageClient builds an ImageClient.
func NewImageClient(baseURL string, doer HTTPDoer) *ImageClient {
	return &ImageClient{newService("image-service", baseURL, doer)}
}

// RecipeImages fetches the images of the given recipes with signed URLs,
// oldest first, leaving out recipes the caller may not read.
func (c *ImageClient) RecipeImages(ctx context.Context, recipeIDs []uuid.UUID) ([]m.ImageDataDTO, error) {
	return batch[m.ImageDataDTO](ctx, c.service, "/images", "entityIDs", recipeIDs, url.Values{"entityType": {"recipe"}})
}

// UserClient calls user-service.
type UserClient struct{ service }

// NewUserClient builds a UserClient.
func NewUserClient(baseURL string, doer HTTPDoer) *UserClient {
	return &UserClient{newService("user-service", baseURL, doer)}
}

// DisplayName resolves a user's display name.
func (c *UserClient) DisplayName(ctx context.Context, id uuid.UUID) (string, error) {
	var user struct {
		DisplayName string `json:"display_name"`
	}
	err := c.call(ctx, http.MethodGet, "/user/users/"+id.String(), nil, nil, &user)
	return user.DisplayName, err
}

// Notification is one of the caller's notifications.
type Notification struct {
	ID   uuid.UUID `json:"id"`
	Type string    `json:"type"`
	// Data holds the IDs of what it is about; which ones depends on Type.
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
	ReadAt    *time.Time      `json:"read_at"`
}

// NotificationPage is one page of the caller's notifications, newest first.
type NotificationPage struct {
	m.PaginatedResponse[Notification]
	UnreadCount int64 `json:"unread_count"`
}

// NotificationClient calls notification-service.
type NotificationClient struct{ service }

// NewNotificationClient builds a NotificationClient.
func NewNotificationClient(baseURL string, doer HTTPDoer) *NotificationClient {
	return &NotificationClient{newService("notification-service", baseURL, doer)}
}

// Notifications fetches one page of the caller's notifications.
func (c *NotificationClient) Notifications(ctx context.Context, pagination m.PaginationRequest) (NotificationPage, error) {
	query := url.Values{"page": {strconv.Itoa(pagination.Page)}, "limit": {strconv.Itoa(pagination.Limit)}}

	var page NotificationPage
	err := c.call(ctx, http.MethodGet, "/notification", query, nil, &page)
	return page, err
}

// ignoreNotFound turns a 404 into success, for services that answer 404 when
// a recipe simply has no rows. A 404 about the recipe itself stays an error:
// a service can hear of a restored recipe a moment late, and showing it as
// empty until then would invite the user to save it that way.
func ignoreNotFound(err error) error {
	var e *Error
	if errors.As(err, &e) && e.StatusCode == http.StatusNotFound && e.Message != hh.RecipeNotFoundMessage {
		return nil
	}
	return err
}
