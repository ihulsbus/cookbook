package services

import (
	"cmp"
	"context"
	"slices"

	"bff-service/internal/clients"

	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"golang.org/x/sync/errgroup"
)

const (
	// maxNameLookups bounds the parallel user-service calls of one page.
	maxNameLookups = 8

	// browseSort keeps paging stable: recipe-service leaves the order
	// undefined without a sort.
	browseSort = "created_at:desc"
)

// RecipeReader reads recipes from recipe-service.
type RecipeReader interface {
	Get(ctx context.Context, id uuid.UUID) (m.RecipeDTO, error)
	List(ctx context.Context, query clients.RecipeQuery) (m.PaginatedResponse[m.RecipeDTO], error)
}

// IngredientReader reads amounts, the names they refer to and the allergens that
// follow from them.
type IngredientReader interface {
	Amounts(ctx context.Context, recipeID uuid.UUID) ([]m.AmountDTO, error)
	Ingredients(ctx context.Context, ids []uuid.UUID) ([]m.IngredientDTO, error)
	Units(ctx context.Context, ids []uuid.UUID) ([]m.UnitDTO, error)
	RecipeAllergens(ctx context.Context, recipeIDs []uuid.UUID) ([]m.RecipeAllergensDTO, error)
	SearchWithoutAllergens(ctx context.Context, filter hh.AllergenFilter) ([]uuid.UUID, error)
}

// InstructionReader reads the steps of a recipe.
type InstructionReader interface {
	Instructions(ctx context.Context, recipeID uuid.UUID) ([]m.InstructionDTO, error)
}

// MetadataReader reads and searches recipe metadata.
type MetadataReader interface {
	Metadata(ctx context.Context, recipeIDs []uuid.UUID) ([]m.RecipeMetadataDTO, error)
	SearchRecipeIDs(ctx context.Context, category, tag uuid.UUID) ([]uuid.UUID, error)
}

// ImageReader reads recipe images.
type ImageReader interface {
	RecipeImages(ctx context.Context, recipeIDs []uuid.UUID) ([]m.ImageDataDTO, error)
}

// UserReader resolves user names.
type UserReader interface {
	DisplayName(ctx context.Context, id uuid.UUID) (string, error)
}

// ReadService builds the aggregated read models.
type ReadService struct {
	Recipes      RecipeReader
	Ingredients  IngredientReader
	Instructions InstructionReader
	Metadata     MetadataReader
	Images       ImageReader
	Users        UserReader
	Logger       m.LoggerInterface
}

// Recipe returns one recipe with everything attached to it.
//
// recipe-service goes first and decides access: its refusal is returned as
// is, and nothing else is asked. Ingredients and instructions are the recipe,
// so failing to load them fails the request with ErrUpstream. Names, metadata,
// images and allergens only add a warning.
func (s *ReadService) Recipe(ctx context.Context, id uuid.UUID) (FullRecipe, error) {
	recipe, err := s.Recipes.Get(ctx, id)
	if err != nil {
		return FullRecipe{}, err
	}

	var (
		lines     []IngredientLine
		steps     []InstructionStep
		metadata  []m.RecipeMetadataDTO
		images    []m.ImageDataDTO
		allergens map[uuid.UUID]m.RecipeAllergensDTO

		namesErr, metadataErr, imagesErr, allergensErr error
	)

	// Optional parts record their error instead of returning it, so that
	// they do not cancel the rest.
	group, gctx := errgroup.WithContext(ctx)
	group.Go(func() error {
		amounts, err := s.Ingredients.Amounts(gctx, id)
		if err != nil {
			return upstream(PartIngredients, err)
		}
		lines, namesErr = s.ingredientLines(gctx, amounts)
		return nil
	})
	group.Go(func() error {
		instructions, err := s.Instructions.Instructions(gctx, id)
		if err != nil {
			return upstream(PartInstructions, err)
		}
		steps = instructionSteps(instructions)
		return nil
	})
	group.Go(func() error {
		metadata, metadataErr = s.Metadata.Metadata(gctx, []uuid.UUID{id})
		return nil
	})
	group.Go(func() error {
		images, imagesErr = s.Images.RecipeImages(gctx, []uuid.UUID{id})
		return nil
	})
	group.Go(func() error {
		allergens, allergensErr = s.recipeAllergens(gctx, []uuid.UUID{id})
		return nil
	})
	if err := group.Wait(); err != nil {
		return FullRecipe{}, err
	}

	full := FullRecipe{
		ID:           recipe.ID,
		Name:         recipe.Name,
		Description:  recipe.Description,
		ServingCount: recipe.ServingCount,
		OwnerID:      recipe.OwnerID,
		Visibility:   recipe.Visibility,
		CreatedAt:    recipe.CreatedAt,
		UpdatedAt:    recipe.UpdatedAt,
		Source:       recipe.Source,
		Ingredients:  lines,
		Instructions: steps,
		Images:       append([]m.ImageDataDTO{}, images...),
		Allergens:    allergens[id],
		Warnings:     []Warning{},
	}
	if recipe.Permissions != nil {
		full.Permissions = *recipe.Permissions
	}
	if len(metadata) > 0 {
		full.Metadata = &metadata[0]
	}
	full.Warnings = s.warn(ctx, full.Warnings, PartNames, "some ingredient or unit names could not be loaded", namesErr)
	full.Warnings = s.warn(ctx, full.Warnings, PartMetadata, "metadata could not be loaded", metadataErr)
	full.Warnings = s.warn(ctx, full.Warnings, PartImages, "images could not be loaded", imagesErr)
	full.Warnings = s.warn(ctx, full.Warnings, PartAllergens, "allergens could not be loaded", allergensErr)

	return full, nil
}

// ingredientLines joins amounts with their ingredient and unit names, one
// batch call per catalog. The lines are complete apart from the names when it
// returns an error.
func (s *ReadService) ingredientLines(ctx context.Context, amounts []m.AmountDTO) ([]IngredientLine, error) {
	ingredientIDs := unique(amounts, func(a m.AmountDTO) uuid.UUID { return a.IngredientID })
	unitIDs := unique(amounts, func(a m.AmountDTO) uuid.UUID { return a.UnitID.UUID })

	names := make(map[uuid.UUID]string, len(ingredientIDs))
	units := make(map[uuid.UUID]m.UnitDTO, len(unitIDs))

	var group errgroup.Group // no shared context: one catalog failing must not cost the other
	group.Go(func() error {
		found, err := s.Ingredients.Ingredients(ctx, ingredientIDs)
		for _, ingredient := range found {
			names[ingredient.ID] = ingredient.Name
		}
		return err
	})
	group.Go(func() error {
		found, err := s.Ingredients.Units(ctx, unitIDs)
		for _, unit := range found {
			units[unit.ID] = unit
		}
		return err
	})
	err := group.Wait()

	lines := make([]IngredientLine, len(amounts))
	for i, amount := range amounts {
		unit := units[amount.UnitID.UUID]
		lines[i] = IngredientLine{
			IngredientID:  amount.IngredientID,
			Name:          names[amount.IngredientID],
			Section:       amount.Section,
			Quantity:      amount.Quantity,
			UnitID:        amount.UnitID,
			UnitName:      unit.FullName,
			UnitShortName: unit.ShortName,
			Note:          amount.Note,
			Position:      amount.Position,
			Optional:      amount.Optional,
		}
	}
	slices.SortStableFunc(lines, func(a, b IngredientLine) int { return cmp.Compare(a.Position, b.Position) })

	return lines, err
}

func instructionSteps(instructions []m.InstructionDTO) []InstructionStep {
	steps := make([]InstructionStep, len(instructions))
	for i, instruction := range instructions {
		steps[i] = InstructionStep{
			ID:          instruction.ID,
			Sequence:    instruction.Sequence,
			Description: instruction.Description,
			MediaID:     instruction.MediaID,
		}
	}
	slices.SortStableFunc(steps, func(a, b InstructionStep) int { return cmp.Compare(a.Sequence, b.Sequence) })
	return steps
}

// Browse returns one page of recipe cards, newest first. callerID decides
// which cards count as shared. The recipe list, and the filters if used, must
// succeed; tags, covers, allergens and owner names only add a warning.
func (s *ReadService) Browse(ctx context.Context, callerID uuid.UUID, q BrowseQuery) (CardPage, error) {
	warnings := []Warning{}

	query := clients.RecipeQuery{
		PaginationRequest: q.Pagination,
		Scope:             q.Scope,
		Sort:              browseSort,
		Search:            q.Search,
	}
	ids, filtered, err := s.filterIDs(ctx, q)
	if err != nil {
		return CardPage{}, err
	}
	if filtered && len(ids) == 0 {
		return CardPage{
			PaginatedResponse: m.PaginatedResponse[RecipeCard]{
				Data:       []RecipeCard{},
				Pagination: m.NewPaginationMetadata(q.Pagination.Page, q.Pagination.Limit, 0),
			},
			HiddenUnknown: s.countHiddenUnknown(ctx, q),
			Warnings:      warnings,
		}, nil
	}
	if len(ids) > hh.MaxFilterIDs {
		// IDs come newest first, so the oldest matches drop out.
		ids = ids[:hh.MaxFilterIDs]
		warnings = append(warnings, Warning{PartFilter, "too many recipes match the filters; only the newest are included"})
	}
	query.IDs = ids

	page, err := s.Recipes.List(ctx, query)
	if err != nil {
		return CardPage{}, err
	}
	var hiddenUnknown int64
	if page.Pagination.Total == 0 {
		hiddenUnknown = s.countHiddenUnknown(ctx, q)
	}

	recipeIDs := unique(page.Data, func(r m.RecipeDTO) uuid.UUID { return r.ID })
	ownerIDs := unique(page.Data, func(r m.RecipeDTO) uuid.UUID { return r.OwnerID })

	var (
		metadata  = make(map[uuid.UUID]m.RecipeMetadataDTO, len(recipeIDs))
		covers    = make(map[uuid.UUID]string, len(recipeIDs))
		owners    map[uuid.UUID]string
		allergens map[uuid.UUID]m.RecipeAllergensDTO

		metadataErr, imagesErr, ownersErr, allergensErr error
	)

	var group errgroup.Group
	group.Go(func() error {
		var found []m.RecipeMetadataDTO
		found, metadataErr = s.Metadata.Metadata(ctx, recipeIDs)
		for _, item := range found {
			metadata[item.RecipeID] = item
		}
		return nil
	})
	group.Go(func() error {
		var found []m.ImageDataDTO
		found, imagesErr = s.Images.RecipeImages(ctx, recipeIDs)
		for _, image := range found {
			// The oldest image is the cover, as in GET /images/search.
			if _, ok := covers[image.EntityID]; !ok {
				covers[image.EntityID] = image.URL
			}
		}
		return nil
	})
	group.Go(func() error {
		owners, ownersErr = userNames(ctx, s.Users, ownerIDs, "")
		return nil
	})
	group.Go(func() error {
		allergens, allergensErr = s.recipeAllergens(ctx, recipeIDs)
		return nil
	})
	_ = group.Wait() // every failure above is optional and kept in its own variable

	cards := make([]RecipeCard, len(page.Data))
	for i, recipe := range page.Data {
		cards[i] = RecipeCard{
			ID:               recipe.ID,
			Name:             recipe.Name,
			CoverImageURL:    covers[recipe.ID],
			Tags:             append([]m.TagDTO{}, metadata[recipe.ID].Tags...),
			PrepTime:         metadata[recipe.ID].PreparationTime,
			OwnerDisplayName: owners[recipe.OwnerID],
			Visibility:       recipe.Visibility,
			Shared: recipe.OwnerID != callerID &&
				(q.Scope == m.ScopeShared || recipe.Visibility != m.VisibilityPublic),
			Allergens: allergens[recipe.ID],
		}
	}

	warnings = s.warn(ctx, warnings, PartMetadata, "tags and preparation times could not be loaded", metadataErr)
	warnings = s.warn(ctx, warnings, PartImages, "cover images could not be loaded", imagesErr)
	warnings = s.warn(ctx, warnings, PartOwners, "some owner names could not be loaded", ownersErr)
	warnings = s.warn(ctx, warnings, PartAllergens, "allergens could not be loaded", allergensErr)

	return CardPage{
		PaginatedResponse: m.PaginatedResponse[RecipeCard]{Data: cards, Pagination: page.Pagination},
		HiddenUnknown:     hiddenUnknown,
		Warnings:          warnings,
	}, nil
}

// filterIDs returns the recipes that match the filters other services know
// about, newest first. filtered is false when q has no such filter. An error
// fails the request: recipes that a filter should hide must never be shown.
func (s *ReadService) filterIDs(ctx context.Context, q BrowseQuery) (ids []uuid.UUID, filtered bool, err error) {
	byMetadata := q.Category != uuid.Nil || q.Tag != uuid.Nil
	byAllergens := len(q.Allergens.Without) > 0

	var labelled, safe []uuid.UUID
	group, ctx := errgroup.WithContext(ctx)
	if byMetadata {
		group.Go(func() (err error) {
			labelled, err = s.Metadata.SearchRecipeIDs(ctx, q.Category, q.Tag)
			return err
		})
	}
	if byAllergens {
		group.Go(func() (err error) {
			safe, err = s.Ingredients.SearchWithoutAllergens(ctx, q.Allergens)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return nil, false, upstream(PartFilter, err)
	}

	switch {
	case byMetadata && byAllergens:
		return intersect(safe, labelled), true, nil
	case byAllergens:
		return safe, true, nil
	default:
		return labelled, byMetadata, nil
	}
}

// intersect returns the IDs that are in both lists, in the order of a.
func intersect(a, b []uuid.UUID) []uuid.UUID {
	inB := make(map[uuid.UUID]struct{}, len(b))
	for _, id := range b {
		inB[id] = struct{}{}
	}
	var both []uuid.UUID
	for _, id := range a {
		if _, ok := inB[id]; ok {
			both = append(both, id)
		}
	}
	return both
}

// countHiddenUnknown returns how many recipes q would find if it included those
// with unknown allergens. It explains an empty result, so when it fails it only
// logs that.
func (s *ReadService) countHiddenUnknown(ctx context.Context, q BrowseQuery) int64 {
	if len(q.Allergens.Without) == 0 || q.Allergens.IncludeUnknown {
		return 0
	}
	q.Allergens.IncludeUnknown = true

	ids, _, err := s.filterIDs(ctx, q)
	if err == nil && len(ids) == 0 {
		return 0
	}
	var page m.PaginatedResponse[m.RecipeDTO]
	if err == nil {
		page, err = s.Recipes.List(ctx, clients.RecipeQuery{
			PaginationRequest: m.PaginationRequest{Page: 1, Limit: 1},
			Scope:             q.Scope,
			Search:            q.Search,
			IDs:               ids[:min(len(ids), hh.MaxFilterIDs)],
		})
	}
	if err != nil {
		hh.LogWithRequestID(ctx, s.Logger).Warnf("counting recipes with unknown allergens failed: %v", err)
		return 0
	}
	return page.Pagination.Total
}

// recipeAllergens returns the allergens of every recipe in recipeIDs. They are
// unknown for those that ingredient-service leaves out, and for all when it
// returns an error.
func (s *ReadService) recipeAllergens(ctx context.Context, recipeIDs []uuid.UUID) (map[uuid.UUID]m.RecipeAllergensDTO, error) {
	allergens := make(map[uuid.UUID]m.RecipeAllergensDTO, len(recipeIDs))
	for _, id := range recipeIDs {
		allergens[id] = m.UnknownRecipeAllergens(id)
	}
	found, err := s.Ingredients.RecipeAllergens(ctx, recipeIDs)
	if err != nil {
		return allergens, err
	}
	for _, recipe := range found {
		allergens[recipe.RecipeID] = recipe
	}
	return allergens, nil
}

// warn logs err and appends a warning for part, or does nothing on success.
func (s *ReadService) warn(ctx context.Context, warnings []Warning, part Part, message string, err error) []Warning {
	if err == nil {
		return warnings
	}
	hh.LogWithRequestID(ctx, s.Logger).Warnf("degraded response, %s: %v", part, err)
	return append(warnings, Warning{Part: part, Message: message})
}

// unique returns the distinct keys of items in first-seen order, without the
// missing ones.
func unique[T any](items []T, key func(T) uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(items))
	var keys []uuid.UUID
	for _, item := range items {
		k := key(item)
		if _, ok := seen[k]; ok || k == uuid.Nil {
			continue
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	return keys
}
