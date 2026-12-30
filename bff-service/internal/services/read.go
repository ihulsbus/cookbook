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
	// maxOwnerLookups bounds the parallel user-service calls of one page.
	maxOwnerLookups = 8

	// browseSort keeps paging stable: recipe-service leaves the order
	// undefined without a sort.
	browseSort = "created_at:desc"
)

// RecipeReader reads recipes from recipe-service.
type RecipeReader interface {
	Get(ctx context.Context, id uuid.UUID) (m.RecipeDTO, error)
	List(ctx context.Context, query clients.RecipeQuery) (m.PaginatedResponse[m.RecipeDTO], error)
}

// IngredientReader reads amounts and the names they refer to.
type IngredientReader interface {
	Amounts(ctx context.Context, recipeID uuid.UUID) ([]m.AmountDTO, error)
	Ingredients(ctx context.Context, ids []uuid.UUID) ([]m.IngredientDTO, error)
	Units(ctx context.Context, ids []uuid.UUID) ([]m.UnitDTO, error)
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
// so failing to load them fails the request with ErrUpstream. Names, metadata
// and images only add a warning.
func (s *ReadService) Recipe(ctx context.Context, id uuid.UUID) (FullRecipe, error) {
	recipe, err := s.Recipes.Get(ctx, id)
	if err != nil {
		return FullRecipe{}, err
	}

	var (
		lines    []IngredientLine
		steps    []InstructionStep
		metadata []m.RecipeMetadataDTO
		images   []m.ImageDataDTO

		namesErr, metadataErr, imagesErr error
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
// which cards count as shared. The recipe list, and the category/tag filter
// if used, must succeed; tags, covers and owner names only add a warning.
func (s *ReadService) Browse(ctx context.Context, callerID uuid.UUID, q BrowseQuery) (CardPage, error) {
	warnings := []Warning{}

	query := clients.RecipeQuery{
		PaginationRequest: q.Pagination,
		Scope:             q.Scope,
		Sort:              browseSort,
		Search:            q.Search,
	}
	if q.Category != uuid.Nil || q.Tag != uuid.Nil {
		ids, err := s.Metadata.SearchRecipeIDs(ctx, q.Category, q.Tag)
		if err != nil {
			return CardPage{}, upstream(PartFilter, err)
		}
		if len(ids) == 0 {
			return CardPage{
				PaginatedResponse: m.PaginatedResponse[RecipeCard]{
					Data:       []RecipeCard{},
					Pagination: m.NewPaginationMetadata(q.Pagination.Page, q.Pagination.Limit, 0),
				},
				Warnings: warnings,
			}, nil
		}
		if len(ids) > hh.MaxFilterIDs {
			// IDs come newest first, so the oldest matches drop out.
			ids = ids[:hh.MaxFilterIDs]
			warnings = append(warnings, Warning{PartFilter, "too many recipes match the category or tag; only the newest are included"})
		}
		query.IDs = ids
	}

	page, err := s.Recipes.List(ctx, query)
	if err != nil {
		return CardPage{}, err
	}

	recipeIDs := unique(page.Data, func(r m.RecipeDTO) uuid.UUID { return r.ID })
	ownerIDs := unique(page.Data, func(r m.RecipeDTO) uuid.UUID { return r.OwnerID })

	var (
		metadata = make(map[uuid.UUID]m.RecipeMetadataDTO, len(recipeIDs))
		covers   = make(map[uuid.UUID]string, len(recipeIDs))
		owners   map[uuid.UUID]string

		metadataErr, imagesErr, ownersErr error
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
		owners, ownersErr = s.ownerNames(ctx, ownerIDs)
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
		}
	}

	warnings = s.warn(ctx, warnings, PartMetadata, "tags and preparation times could not be loaded", metadataErr)
	warnings = s.warn(ctx, warnings, PartImages, "cover images could not be loaded", imagesErr)
	warnings = s.warn(ctx, warnings, PartOwners, "some owner names could not be loaded", ownersErr)

	return CardPage{
		PaginatedResponse: m.PaginatedResponse[RecipeCard]{Data: cards, Pagination: page.Pagination},
		Warnings:          warnings,
	}, nil
}

// ownerNames resolves each distinct owner once. It returns the names it could
// find along with the first error. An owner that no longer exists is not an
// error and stays nameless.
func (s *ReadService) ownerNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	found := make([]string, len(ids))

	var group errgroup.Group
	group.SetLimit(maxOwnerLookups)
	for i, id := range ids {
		group.Go(func() error {
			name, err := s.Users.DisplayName(ctx, id)
			if err != nil && !clients.IsNotFound(err) {
				return err
			}
			found[i] = name
			return nil
		})
	}
	err := group.Wait()

	names := make(map[uuid.UUID]string, len(ids))
	for i, id := range ids {
		names[id] = found[i]
	}
	return names, err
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
