package rabbitmq

import (
	"time"

	"github.com/google/uuid"
)

// Event represents the metadata for a RabbitMQ event.
//
// EventID and SchemaVersion ride as AMQP message headers (set by Publish,
// see publisher.go), not in the JSON body, so they stay available for
// tracing/dedup without changing the payload's own shape.
type Event struct {
	Name          string
	RoutingKey    string
	Payload       interface{}
	EventID       uuid.UUID
	SchemaVersion int
}

// Predefined routing keys
const (
	// Recipes
	RecipeCreatedRoutingKey       = "recipe.created"
	RecipeUpdatedRoutingKey       = "recipe.updated"
	RecipeDeletedRoutingKey       = "recipe.deleted"
	RecipePurgedRoutingKey        = "recipe.purged"
	RecipeAccessChangedRoutingKey = "recipe.access.changed"
	RecipeSharedRoutingKey        = "recipe.shared"

	// Images
	ImageUpdatedRoutingKey = "image.updated"
	ImageDeletedRoutingKey = "image.deleted"

	// Households - published by user-service.
	HouseholdMemberAddedRoutingKey   = "household.member.added"
	HouseholdMemberRemovedRoutingKey = "household.member.removed"
)

// CurrentSchemaVersion is the schema version stamped on every event
// published by this module version. Bump it when a payload's field shapes
// change in a way consumers need to branch on.
const CurrentSchemaVersion = 1

// Predefined events
var (
	// Recipes
	RecipeCreatedEvent = Event{
		Name:          "RecipeCreated",
		RoutingKey:    RecipeCreatedRoutingKey,
		Payload:       RecipePayload{},
		SchemaVersion: CurrentSchemaVersion,
	}
	RecipeUpdatedEvent = Event{
		Name:          "RecipeUpdated",
		RoutingKey:    RecipeUpdatedRoutingKey,
		Payload:       RecipePayload{},
		SchemaVersion: CurrentSchemaVersion,
	}
	RecipeDeletedEvent = Event{
		Name:          "RecipeDeleted",
		RoutingKey:    RecipeDeletedRoutingKey,
		Payload:       RecipePayload{},
		SchemaVersion: CurrentSchemaVersion,
	}
	RecipeAccessChangedEvent = Event{
		Name:          "RecipeAccessChanged",
		RoutingKey:    RecipeAccessChangedRoutingKey,
		Payload:       RecipeAccessState{},
		SchemaVersion: CurrentSchemaVersion,
	}
	RecipeSharedEvent = Event{
		Name:          "RecipeShared",
		RoutingKey:    RecipeSharedRoutingKey,
		Payload:       RecipeSharedPayload{},
		SchemaVersion: CurrentSchemaVersion,
	}
	RecipePurgedEvent = Event{
		Name:          "RecipePurged",
		RoutingKey:    RecipePurgedRoutingKey,
		Payload:       RecipePurgedPayload{},
		SchemaVersion: CurrentSchemaVersion,
	}

	// Images
	ImageUpdatedEvent = Event{
		Name:          "ImageUpdated",
		RoutingKey:    ImageUpdatedRoutingKey,
		Payload:       ImagePayload{},
		SchemaVersion: CurrentSchemaVersion,
	}

	ImageDeletedEvent = Event{
		Name:          "ImageDeleted",
		RoutingKey:    ImageDeletedRoutingKey,
		Payload:       ImagePayload{},
		SchemaVersion: CurrentSchemaVersion,
	}

	// Households
	HouseholdMemberAddedEvent = Event{
		Name:          "HouseholdMemberAdded",
		RoutingKey:    HouseholdMemberAddedRoutingKey,
		Payload:       HouseholdMemberPayload{},
		SchemaVersion: CurrentSchemaVersion,
	}
	HouseholdMemberRemovedEvent = Event{
		Name:          "HouseholdMemberRemoved",
		RoutingKey:    HouseholdMemberRemovedRoutingKey,
		Payload:       HouseholdMemberPayload{},
		SchemaVersion: CurrentSchemaVersion,
	}
)

// ShareEntry grants a permission on a recipe to a user or a group.
type ShareEntry struct {
	TargetType string `json:"target_type" example:"user"` // "user" | "group"
	TargetID   string `json:"target_id"`
	Permission string `json:"permission" example:"read"` // "read" | "write"
}

// RecipePayload is the body for recipe.created/updated/deleted. It
// carries the recipe's full content AND full access state (not a
// delta), so consumers can apply it idempotently and out of order: drop
// the event when Version <= the consumer's own stored Version.
type RecipePayload struct {
	ID           uuid.UUID `json:"id" example:"505BBD89-5E8A-447F-9B4A-462CF56B124B"`
	Name         string    `json:"name" example:"apple pie"`
	Description  string    `json:"description" example:"pie with apples"`
	ServingCount int       `json:"servingcount" example:"4"`

	OwnerID    string       `json:"owner_id"`
	Visibility string       `json:"visibility" example:"private"`
	Shares     []ShareEntry `json:"shares"`
	Version    int64        `json:"version"`
	Deleted    bool         `json:"deleted"`
}

// ToAccessState extracts the access-state subset of a RecipePayload, for
// consumers (shared/authz) that only care about ownership/visibility/shares
// and not the recipe's content fields.
func (p RecipePayload) ToAccessState() RecipeAccessState {
	return RecipeAccessState{
		RecipeID:   p.ID,
		OwnerID:    p.OwnerID,
		Visibility: p.Visibility,
		Shares:     p.Shares,
		Version:    p.Version,
		Deleted:    p.Deleted,
	}
}

// RecipeAccessState is the body for recipe.access.changed - published
// when ownership, visibility or shares change without a full content
// update. Carries the full access state, not a delta, for the same
// reasons as RecipePayload.
type RecipeAccessState struct {
	RecipeID   uuid.UUID    `json:"recipe_id"`
	OwnerID    string       `json:"owner_id"`
	Visibility string       `json:"visibility" example:"private"`
	Shares     []ShareEntry `json:"shares"`
	Version    int64        `json:"version"`
	Deleted    bool         `json:"deleted"`
}

// RecipeSharedPayload is the body for recipe.shared: a recipe got a share it
// did not have yet. Every share also gives a recipe.access.changed, which says
// who has access now; this event says what happened, to tell people about it.
type RecipeSharedPayload struct {
	RecipeID   uuid.UUID `json:"recipe_id"`
	TargetType string    `json:"target_type" example:"user"` // "user" | "group"
	TargetID   string    `json:"target_id"`
	SharedBy   uuid.UUID `json:"shared_by"`
	SharedAt   time.Time `json:"shared_at"`
	// SharesBefore are the shares the recipe already had, to tell who could
	// open it before.
	SharesBefore []ShareEntry `json:"shares_before"`
}

// RecipePurgedPayload is published once a trashed recipe's retention
// window has passed and its row is hard-deleted. Consumers must
// hard-delete everything they hold for RecipeID, and treat a repeat
// delivery as a no-op.
type RecipePurgedPayload struct {
	RecipeID uuid.UUID `json:"recipe_id"`
	PurgedAt time.Time `json:"purged_at"`
}

type ImagePayload struct {
	ID         uuid.UUID `json:"id" example:"505BBD89-5E8A-447F-9B4A-462CF56B124B"`
	EntityType string    `json:"entity_type" example:"recipe"`
	EntityID   uuid.UUID `json:"entity_id" example:"505BBD89-5E8A-447F-9B4A-462CF56B124B"`
	Size       int64     `json:"size" example:"12345"`
	Type       string    `json:"type" example:"jpeg"`
}

// HouseholdMemberPayload is the body for household.member.added/removed,
// published by user-service whenever household membership changes.
type HouseholdMemberPayload struct {
	HouseholdID   uuid.UUID `json:"household_id"`
	HouseholdName string    `json:"household_name"`
	UserID        uuid.UUID `json:"user_id"`
	// ChangedBy is who added or removed UserID, which can be UserID itself.
	// It is uuid.Nil in a replay.
	ChangedBy uuid.UUID `json:"changed_by"`
	// Version is when it happened. Consumers drop an event about the same
	// household and user that is not newer than the last one they applied.
	Version int64 `json:"version"`
	// Replay marks an existing membership that is sent again to fill a
	// consumer's table. Nothing happened, so nobody should hear about it.
	Replay bool `json:"replay,omitempty"`
}
