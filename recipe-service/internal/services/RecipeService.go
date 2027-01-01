package services

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
)

// notFound is the text of the error for a recipe that does not exist, or that
// the caller may not know about.
const notFound = "not found"

type RecipeRepository interface {
	FindAll(pagination m.PaginationRequest, requesterID uuid.UUID, requesterGroups []string, scope m.RecipeListScope, filter m.RecipeFilter, sortColumn string, sortDirection string) ([]m.Recipe, int64, error)
	FindSingle(recipe m.Recipe) (m.Recipe, error)
	FindShares(recipeID uuid.UUID) ([]m.RecipeShare, error)
	Create(recipe m.Recipe, outbox rmq.OutboxEvent) (m.Recipe, error)
	Update(recipe m.Recipe, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error)
	Delete(recipe m.Recipe, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) error
	UpsertShare(share m.RecipeShare, buildOutbox func(before, after []m.RecipeShare) ([]rmq.OutboxEvent, error)) error
	DeleteShare(recipeID uuid.UUID, targetType m.ShareTargetType, targetID string, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) error
	UpdateVisibility(recipe m.Recipe, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error)
	FindAllTrashed(pagination m.PaginationRequest, ownerID uuid.UUID, cutoff time.Time, filter m.RecipeFilter, sortColumn, sortDirection string) ([]m.Recipe, int64, error)
	FindTrashed(recipeID uuid.UUID) (m.Recipe, error)
	Restore(recipe m.Recipe, cutoff time.Time, buildOutbox func(shares []m.RecipeShare) (rmq.OutboxEvent, error)) (m.Recipe, error)
	PurgeExpired(cutoff time.Time, limit int, buildOutbox func(m.Recipe) (rmq.OutboxEvent, error)) (int, error)
}

// DefaultTrashRetention is how long a deleted recipe stays restorable when
// no WithTrashRetention option is given.
const DefaultTrashRetention = 30 * 24 * time.Hour

type RecipeService struct {
	recipe          RecipeRepository
	logger          m.LoggerInterface
	trashRetention  time.Duration
	bookURLTemplate string
	now             func() time.Time
}

// Option configures optional RecipeService behaviour.
type Option func(*RecipeService)

// WithTrashRetention sets how long a deleted recipe can be restored before
// the purger removes it. Values <= 0 keep DefaultTrashRetention.
func WithTrashRetention(retention time.Duration) Option {
	return func(s *RecipeService) {
		if retention > 0 {
			s.trashRetention = retention
		}
	}
}

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option {
	return func(s *RecipeService) {
		s.now = now
	}
}

// NewRecipeService builds a RecipeService. Create/Update/Delete write an
// outbox row in the same DB transaction as the change, and a
// shared/rabbitmq.Relay publishes from the outbox in the background
// (wired in config.go) - this service never publishes directly.
func NewRecipeService(recipeRepo RecipeRepository, logger m.LoggerInterface, opts ...Option) *RecipeService {
	s := &RecipeService{
		recipe:          recipeRepo,
		logger:          logger,
		trashRetention:  DefaultTrashRetention,
		bookURLTemplate: DefaultBookURLTemplate,
		now:             time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// TrashRetention reports how long a deleted recipe stays restorable.
func (s RecipeService) TrashRetention() time.Duration {
	return s.trashRetention
}

// trashCutoff is the oldest deleted_at that is still restorable.
func (s RecipeService) trashCutoff() time.Time {
	return s.now().Add(-s.trashRetention)
}

// FindAll gets all recipes visible to requesterID, narrowed by scope
// (?scope=mine|shared|public|all) and filter (?q=, ?ids=) and ordered by sort (?sort=created_at:desc).
// requesterGroups also surfaces recipes shared with a group requesterID
// belongs to.
func (s RecipeService) FindAll(pagination m.PaginationRequest, requesterID uuid.UUID, requesterGroups []string, scope m.RecipeListScope, filter m.RecipeFilter, sort string) (m.PaginatedResponse[m.RecipeDTO], error) {
	if scope == "" {
		scope = m.ScopeAll
	} else if !scope.Valid() {
		return m.PaginatedResponse[m.RecipeDTO]{}, errors.New("invalid scope")
	}

	sortColumn, sortDirection, err := parseSort(sort)
	if err != nil {
		return m.PaginatedResponse[m.RecipeDTO]{}, err
	}

	if scope == m.ScopeTrash {
		return s.findAllTrashed(pagination, requesterID, filter, sortColumn, sortDirection)
	}

	recipes, total, err := s.recipe.FindAll(pagination, requesterID, requesterGroups, scope, filter, sortColumn, sortDirection)
	if err != nil {
		return m.PaginatedResponse[m.RecipeDTO]{}, errors.New("internal server error")
	}

	return m.PaginatedResponse[m.RecipeDTO]{
		Data:       s.toDTOs(recipes),
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

// findAllTrashed lists requesterID's own restorable recipes, each with the
// time it will be purged.
func (s RecipeService) findAllTrashed(pagination m.PaginationRequest, requesterID uuid.UUID, filter m.RecipeFilter, sortColumn, sortDirection string) (m.PaginatedResponse[m.RecipeDTO], error) {
	recipes, total, err := s.recipe.FindAllTrashed(pagination, requesterID, s.trashCutoff(), filter, sortColumn, sortDirection)
	if err != nil {
		return m.PaginatedResponse[m.RecipeDTO]{}, errors.New("internal server error")
	}

	dtos := s.toDTOs(recipes)
	for i := range dtos {
		if dtos[i].DeletedAt != nil {
			purgeAt := dtos[i].DeletedAt.Add(s.trashRetention)
			dtos[i].PurgeAt = &purgeAt
		}
	}

	return m.PaginatedResponse[m.RecipeDTO]{
		Data:       dtos,
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

// parseSort validates and splits a "field:direction" ?sort value (e.g.
// "created_at:desc") into its column and direction. Only this small
// allowlist is ever accepted, and the repository interpolates exactly
// these pre-validated values into its ORDER BY, never the raw query
// string, so this can never become a SQL injection vector.
func parseSort(sort string) (column string, direction string, err error) {
	if sort == "" {
		return "", "", nil
	}

	parts := strings.SplitN(sort, ":", 2)
	if len(parts) != 2 {
		return "", "", errors.New("invalid sort")
	}

	switch parts[0] {
	case "created_at", "updated_at":
		column = parts[0]
	default:
		return "", "", errors.New("invalid sort")
	}

	switch parts[1] {
	case "asc", "desc":
		direction = parts[1]
	default:
		return "", "", errors.New("invalid sort")
	}

	return column, direction, nil
}

// FindSingle gets a specific recipe. A private recipe not owned by
// requesterID, and not shared with them or one of requesterGroups, is
// reported as not found, same as if it didn't exist, so its existence
// isn't leaked to other users.
func (s RecipeService) FindSingle(recipeDTO m.RecipeDTO, requesterID uuid.UUID, requesterGroups []string) (m.RecipeDTO, error) {
	recipe, err := s.recipe.FindSingle(recipeDTO.ConvertFromDTO())
	if err != nil {
		switch err.Error() {
		case notFound:
			return m.RecipeDTO{}, err
		default:
			return m.RecipeDTO{}, errors.New("internal server error")
		}
	}

	// Deleting and sharing stay with the owner, see Delete and UpsertShare.
	permissions := m.RecipePermissions{CanEdit: true, CanDelete: true, CanShare: true}
	if recipe.OwnerID != requesterID {
		shares, err := s.recipe.FindShares(recipe.ID)
		if err != nil {
			return m.RecipeDTO{}, errors.New("internal server error")
		}
		if !canRead(recipe, shares, requesterID, requesterGroups) {
			return m.RecipeDTO{}, errors.New(notFound)
		}
		permissions = m.RecipePermissions{CanEdit: canWrite(recipe, shares, requesterID, requesterGroups)}
	}

	found := s.toDTO(recipe)
	found.Permissions = &permissions
	return found, nil
}

// canRead reports whether requesterID (member of requesterGroups) may
// read recipe, given its owner, visibility, and explicit shares. Mirrors
// shared/authz's evaluate() so the two stay consistent: recipe-service
// enforces this on its own routes, shared/authz on every other service's.
func canRead(recipe m.Recipe, shares []m.RecipeShare, requesterID uuid.UUID, requesterGroups []string) bool {
	if recipe.OwnerID == requesterID {
		return true
	}
	if recipe.Visibility == m.VisibilityPublic {
		return true
	}
	return hasShareAccess(shares, requesterID, requesterGroups, m.SharePermissionRead)
}

// canWrite reports whether requesterID (member of requesterGroups) may
// write recipe's content, given its owner and explicit shares. Unlike
// canRead, visibility never grants write - only ownership or a write
// share does.
func canWrite(recipe m.Recipe, shares []m.RecipeShare, requesterID uuid.UUID, requesterGroups []string) bool {
	if recipe.OwnerID == requesterID {
		return true
	}
	return hasShareAccess(shares, requesterID, requesterGroups, m.SharePermissionWrite)
}

// hasShareAccess reports whether any share targets requesterID directly
// or one of requesterGroups, with at least perm. A write share also
// satisfies a read check, same as shared/authz's evaluate().
func hasShareAccess(shares []m.RecipeShare, requesterID uuid.UUID, requesterGroups []string, perm m.SharePermission) bool {
	for _, share := range shares {
		var targetsRequester bool
		switch share.TargetType {
		case m.ShareTargetUser:
			targetsRequester = share.TargetID == requesterID.String()
		case m.ShareTargetGroup:
			targetsRequester = containsString(requesterGroups, share.TargetID)
		}

		if !targetsRequester {
			continue
		}
		if perm == m.SharePermissionRead || share.Permission == m.SharePermissionWrite {
			return true
		}
	}
	return false
}

func containsString(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// Create handles recipe creation. ownerID comes from the authenticated
// Principal, never from the client-supplied DTO.
func (s RecipeService) Create(recipeDTO m.RecipeDTO, ownerID uuid.UUID) (m.RecipeDTO, error) {
	s.logger.Infof("%+v", recipeDTO)

	if recipeDTO.ID != uuid.Nil {
		return m.RecipeDTO{}, errors.New("existing id on new element is not allowed")
	}

	if recipeDTO.Name == "" {
		return m.RecipeDTO{}, errors.New("name is empty")
	}

	if recipeDTO.Description == "" {
		return m.RecipeDTO{}, errors.New("description is empty")
	}

	if recipeDTO.ServingCount == 0 {
		return m.RecipeDTO{}, errors.New("serving count 0 is not allowed")
	}

	if recipeDTO.Visibility == "" {
		recipeDTO.Visibility = m.VisibilityPrivate
	} else if !recipeDTO.Visibility.Valid() {
		return m.RecipeDTO{}, errors.New("invalid visibility")
	}

	source, err := normalizeSource(recipeDTO.Source)
	if err != nil {
		return m.RecipeDTO{}, err
	}
	recipeDTO.Source = source

	recipe := recipeDTO.ConvertFromDTO()
	// Generated here (not left to the DB default) so the outbox event
	// below can carry the real recipe ID before the row is even
	// inserted. NewID is time-ordered, unlike the DB's uuidv7() default.
	recipe.ID = m.NewID()
	recipe.OwnerID = ownerID

	// A brand new recipe can't have any shares yet - nothing to look up.
	outbox, err := buildOutboxEntry(rmq.RecipeCreatedEvent, recipe, time.Now(), false, nil)
	if err != nil {
		return m.RecipeDTO{}, errors.New("internal server error")
	}

	createdRecipe, err := s.recipe.Create(recipe, outbox)
	if err != nil {
		return m.RecipeDTO{}, err
	}

	return s.toDTO(createdRecipe), nil
}

// Update applies changes to a recipe. The owner, or a requester holding a
// write share on it, may update its content. Visibility stays the owner's
// decision, as in UpdateVisibility: anyone else's value is ignored.
func (s RecipeService) Update(recipeDTO m.RecipeDTO, requesterID uuid.UUID, requesterGroups []string) (m.RecipeDTO, error) {
	var updatedRecipe m.Recipe

	originalRecipe, err := s.recipe.FindSingle(recipeDTO.ConvertFromDTO())
	if err != nil {
		return m.RecipeDTO{}, err
	}

	if originalRecipe.OwnerID != requesterID {
		shares, err := s.recipe.FindShares(originalRecipe.ID)
		if err != nil {
			return m.RecipeDTO{}, errors.New("internal server error")
		}
		if !canWrite(originalRecipe, shares, requesterID, requesterGroups) {
			return m.RecipeDTO{}, errors.New(notFound)
		}
		recipeDTO.Visibility = originalRecipe.Visibility
	}

	if recipeDTO.Name == "" {
		recipeDTO.Name = originalRecipe.Name
	}

	if recipeDTO.Description == "" {
		recipeDTO.Description = originalRecipe.Description
	}

	if recipeDTO.ServingCount == 0 {
		recipeDTO.ServingCount = originalRecipe.ServingCount
	}

	if recipeDTO.Visibility == "" {
		recipeDTO.Visibility = originalRecipe.Visibility
	} else if !recipeDTO.Visibility.Valid() {
		return m.RecipeDTO{}, errors.New("invalid visibility")
	}

	source, err := normalizeSource(recipeDTO.Source)
	if err != nil {
		return m.RecipeDTO{}, err
	}
	recipeDTO.Source = source

	recipe := recipeDTO.ConvertFromDTO()
	recipe.OwnerID = originalRecipe.OwnerID
	if !source.Set {
		recipe.Source = originalRecipe.Source
	}

	updatedRecipe, err = s.recipe.Update(recipe, func(shares []m.RecipeShare) (rmq.OutboxEvent, error) {
		return buildOutboxEntry(rmq.RecipeUpdatedEvent, recipe, time.Now(), false, shares)
	})
	if err != nil {
		return m.RecipeDTO{}, err
	}

	return s.toDTO(updatedRecipe), nil
}

// Delete removes a recipe. Only the owner may delete it - a write share
// grants editing the recipe's content, not deleting it outright.
func (s RecipeService) Delete(recipeDTO m.RecipeDTO, requesterID uuid.UUID) error {
	originalRecipe, err := s.recipe.FindSingle(recipeDTO.ConvertFromDTO())
	if err != nil {
		return err
	}

	if originalRecipe.OwnerID != requesterID {
		return errors.New(notFound)
	}

	if err := s.recipe.Delete(originalRecipe, func(shares []m.RecipeShare) (rmq.OutboxEvent, error) {
		return buildOutboxEntry(rmq.RecipeDeletedEvent, originalRecipe, time.Now(), true, shares)
	}); err != nil {
		return err
	}

	return nil
}

// ListShares returns every explicit share on a recipe. Owner only -
// reported as "not found" for anyone else, same masking FindSingle uses,
// rather than a distinct permission error that would confirm the
// recipe's existence to a non-owner.
func (s RecipeService) ListShares(recipeID uuid.UUID, requesterID uuid.UUID) ([]m.RecipeShareDTO, error) {
	recipe, err := s.recipe.FindSingle(m.Recipe{ID: recipeID})
	if err != nil {
		return nil, err
	}

	if recipe.OwnerID != requesterID {
		return nil, errors.New(notFound)
	}

	shares, err := s.recipe.FindShares(recipeID)
	if err != nil {
		return nil, errors.New("internal server error")
	}

	return m.RecipeShare{}.ConvertAllToDTO(shares), nil
}

// UpsertShare creates or updates one explicit share on a recipe. Owner
// only; a write share does not grant re-sharing, so a write-share holder
// gets the same "not found" as anyone else here, not a permission error.
// A new share, unlike a changed permission, also publishes recipe.shared.
func (s RecipeService) UpsertShare(recipeID uuid.UUID, requesterID uuid.UUID, shareDTO m.RecipeShareDTO) (m.RecipeShareDTO, error) {
	recipe, err := s.recipe.FindSingle(m.Recipe{ID: recipeID})
	if err != nil {
		return m.RecipeShareDTO{}, err
	}

	if recipe.OwnerID != requesterID {
		return m.RecipeShareDTO{}, errors.New(notFound)
	}

	if !shareDTO.TargetType.Valid() {
		return m.RecipeShareDTO{}, errors.New("invalid target type")
	}

	if shareDTO.TargetID == "" {
		return m.RecipeShareDTO{}, errors.New("target id is required")
	}

	if shareDTO.TargetType == m.ShareTargetUser {
		if _, err := uuid.Parse(shareDTO.TargetID); err != nil {
			return m.RecipeShareDTO{}, errors.New("target id must be a valid user id")
		}
	}

	if !shareDTO.Permission.Valid() {
		return m.RecipeShareDTO{}, errors.New("invalid permission")
	}

	share := shareDTO.ConvertFromDTO(recipeID, requesterID)

	if err := s.recipe.UpsertShare(share, func(before, after []m.RecipeShare) ([]rmq.OutboxEvent, error) {
		access, err := buildAccessOutboxEntry(recipe, time.Now(), false, after)
		if err != nil || hasShare(before, share) {
			return []rmq.OutboxEvent{access}, err
		}
		shared, err := buildSharedOutboxEntry(share, s.now(), before)
		return []rmq.OutboxEvent{access, shared}, err
	}); err != nil {
		if err.Error() == notFound {
			return m.RecipeShareDTO{}, err
		}
		return m.RecipeShareDTO{}, errors.New("internal server error")
	}

	return share.ConvertToDTO(), nil
}

// DeleteShare removes one explicit share from a recipe. Owner only, same
// masking as UpsertShare/ListShares.
func (s RecipeService) DeleteShare(recipeID uuid.UUID, requesterID uuid.UUID, targetType m.ShareTargetType, targetID string) error {
	recipe, err := s.recipe.FindSingle(m.Recipe{ID: recipeID})
	if err != nil {
		return err
	}

	if recipe.OwnerID != requesterID {
		return errors.New(notFound)
	}

	if err := s.recipe.DeleteShare(recipeID, targetType, targetID, func(shares []m.RecipeShare) (rmq.OutboxEvent, error) {
		return buildAccessOutboxEntry(recipe, time.Now(), false, shares)
	}); err != nil {
		return err
	}

	return nil
}

// UpdateVisibility changes a recipe's Visibility. Owner only.
func (s RecipeService) UpdateVisibility(recipeID uuid.UUID, requesterID uuid.UUID, visibility m.Visibility) (m.RecipeDTO, error) {
	recipe, err := s.recipe.FindSingle(m.Recipe{ID: recipeID})
	if err != nil {
		return m.RecipeDTO{}, err
	}

	if recipe.OwnerID != requesterID {
		return m.RecipeDTO{}, errors.New(notFound)
	}

	if !visibility.Valid() {
		return m.RecipeDTO{}, errors.New("invalid visibility")
	}

	recipe.Visibility = visibility

	updated, err := s.recipe.UpdateVisibility(recipe, func(shares []m.RecipeShare) (rmq.OutboxEvent, error) {
		return buildAccessOutboxEntry(recipe, time.Now(), false, shares)
	})
	if err != nil {
		return m.RecipeDTO{}, errors.New("internal server error")
	}

	return s.toDTO(updated), nil
}

// GetAccessState returns the authoritative RecipeAccessState for
// recipeID, straight from the Recipe row and its current shares - no
// visibility filtering, because this is for the internal-only access
// endpoint that other services' shared/authz instances call on their own
// projection-miss, not for a client request.
func (s RecipeService) GetAccessState(recipeID uuid.UUID) (rmq.RecipeAccessState, error) {
	recipe, err := s.recipe.FindSingle(m.Recipe{ID: recipeID})
	if err != nil {
		return rmq.RecipeAccessState{}, err
	}

	shares, err := s.recipe.FindShares(recipeID)
	if err != nil {
		return rmq.RecipeAccessState{}, errors.New("internal server error")
	}

	return rmq.RecipeAccessState{
		RecipeID:   recipe.ID,
		OwnerID:    recipe.OwnerID.String(),
		Visibility: string(recipe.Visibility),
		Shares:     toShareEntries(shares),
		Version:    recipe.UpdatedAt.UnixNano(),
		Deleted:    false,
	}, nil
}

// Restore takes recipeID out of the trash and publishes
// recipe.access.changed with Deleted=false, so every service can serve it
// again with all its children intact. Owner only, and only within the
// retention window; anything else is "not found", the same masking
// FindSingle uses, so a non-owner can't probe for trashed recipes.
func (s RecipeService) Restore(recipeID, requesterID uuid.UUID) (m.RecipeDTO, error) {
	recipe, err := s.recipe.FindTrashed(recipeID)
	if err != nil {
		return m.RecipeDTO{}, err
	}

	cutoff := s.trashCutoff()
	if recipe.OwnerID != requesterID || recipe.DeletedAt.Time.Before(cutoff) {
		return m.RecipeDTO{}, errors.New(notFound)
	}

	restored, err := s.recipe.Restore(recipe, cutoff, func(shares []m.RecipeShare) (rmq.OutboxEvent, error) {
		return buildAccessOutboxEntry(recipe, s.now(), false, shares)
	})
	if err != nil {
		if err.Error() == notFound {
			return m.RecipeDTO{}, err
		}
		return m.RecipeDTO{}, errors.New("internal server error")
	}

	return s.toDTO(restored), nil
}

// PurgeExpired hard-deletes up to limit recipes trashed before cutoff and
// publishes recipe.purged for each, so every service deletes its children.
// Returns how many were purged; the purger calls it until fewer than limit.
func (s RecipeService) PurgeExpired(cutoff time.Time, limit int) (int, error) {
	purgedAt := s.now()
	return s.recipe.PurgeExpired(cutoff, limit, func(recipe m.Recipe) (rmq.OutboxEvent, error) {
		event := rmq.RecipePurgedEvent
		event.Payload = rmq.RecipePurgedPayload{RecipeID: recipe.ID, PurgedAt: purgedAt}
		return rmq.NewOutboxEntry(event)
	})
}

// hasShare reports whether shares has one for the same target as share.
func hasShare(shares []m.RecipeShare, share m.RecipeShare) bool {
	return slices.ContainsFunc(shares, func(other m.RecipeShare) bool {
		return other.TargetType == share.TargetType && other.TargetID == share.TargetID
	})
}

func toShareEntries(shares []m.RecipeShare) []rmq.ShareEntry {
	entries := make([]rmq.ShareEntry, 0, len(shares))
	for _, share := range shares {
		entries = append(entries, rmq.ShareEntry{
			TargetType: string(share.TargetType),
			TargetID:   share.TargetID,
			Permission: string(share.Permission),
		})
	}
	return entries
}

// buildOutboxEntry fills eventTemplate's payload with recipe's full
// content and access state, and returns the outbox row ready to insert
// alongside it.
//
// version is captured by the caller as time.Now(), not recipe.UpdatedAt:
// at this point the recipe row hasn't been written yet, so UpdatedAt is
// still zero, and "now" also guarantees a delete gets a version strictly
// after the last update's (GORM's soft-delete sets deleted_at only, not
// updated_at, so UpdatedAt could otherwise collide).
func buildOutboxEntry(eventTemplate rmq.Event, recipe m.Recipe, version time.Time, deleted bool, shares []m.RecipeShare) (rmq.OutboxEvent, error) {
	event := eventTemplate
	event.Payload = rmq.RecipePayload{
		ID:           recipe.ID,
		Name:         recipe.Name,
		Description:  recipe.Description,
		ServingCount: recipe.ServingCount,
		OwnerID:      recipe.OwnerID.String(),
		Visibility:   string(recipe.Visibility),
		Shares:       toShareEntries(shares),
		Version:      version.UnixNano(),
		Deleted:      deleted,
	}

	return rmq.NewOutboxEntry(event)
}

// buildAccessOutboxEntry is buildOutboxEntry for recipe.access.changed:
// used by the share/visibility endpoints, which change only a recipe's
// access state, never its content, so there's no reason to publish a
// full RecipePayload for them.
func buildAccessOutboxEntry(recipe m.Recipe, version time.Time, deleted bool, shares []m.RecipeShare) (rmq.OutboxEvent, error) {
	event := rmq.RecipeAccessChangedEvent
	event.Payload = rmq.RecipeAccessState{
		RecipeID:   recipe.ID,
		OwnerID:    recipe.OwnerID.String(),
		Visibility: string(recipe.Visibility),
		Shares:     toShareEntries(shares),
		Version:    version.UnixNano(),
		Deleted:    deleted,
	}

	return rmq.NewOutboxEntry(event)
}

// buildSharedOutboxEntry returns the recipe.shared event for a new share.
// before are the shares the recipe already had.
func buildSharedOutboxEntry(share m.RecipeShare, sharedAt time.Time, before []m.RecipeShare) (rmq.OutboxEvent, error) {
	event := rmq.RecipeSharedEvent
	event.Payload = rmq.RecipeSharedPayload{
		RecipeID:     share.RecipeID,
		TargetType:   string(share.TargetType),
		TargetID:     share.TargetID,
		SharedBy:     share.CreatedBy,
		SharedAt:     sharedAt,
		SharesBefore: toShareEntries(before),
	}

	return rmq.NewOutboxEntry(event)
}
