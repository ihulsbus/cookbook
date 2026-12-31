package authz

import (
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	rabbitmqlib "github.com/wagslane/go-rabbitmq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PurgeHook hard-deletes everything a service holds for recipeID. It runs
// inside the same transaction that removes the RecipeAccess row, so a
// failure rolls both back and the recipe.purged message is redelivered.
// It must be idempotent: deleting rows that are already gone is a no-op.
type PurgeHook func(tx *gorm.DB, recipeID uuid.UUID) error

// Projector keeps RecipeAccess rows in sync with recipe-service's ECST
// events.
type Projector struct {
	db      *gorm.DB
	onPurge PurgeHook
}

// ProjectorOption configures optional Projector behaviour.
type ProjectorOption func(*Projector)

// WithPurgeHook registers the service's own cleanup for recipe.purged.
// Without one, a purge only removes the RecipeAccess row.
func WithPurgeHook(hook PurgeHook) ProjectorOption {
	return func(p *Projector) {
		p.onPurge = hook
	}
}

// NewProjector creates a Projector backed by db. db must already have
// RecipeAccess migrated into it (see AutoMigrate).
func NewProjector(db *gorm.DB, opts ...ProjectorOption) *Projector {
	p := &Projector{db: db}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Handle upserts the projection for event.RecipeID, applying it only if
// event.Version is strictly greater than what's stored. Each ECST event
// carries the full access state (not a delta), so applying the
// highest-Version one seen is always correct regardless of delivery order
// or duplicate redelivery.
func (p *Projector) Handle(event rmq.RecipeAccessState) error {
	sharesJSON, err := json.Marshal(event.Shares)
	if err != nil {
		return err
	}

	incoming := RecipeAccess{
		RecipeID:   event.RecipeID,
		OwnerID:    event.OwnerID,
		Visibility: event.Visibility,
		Shares:     sharesJSON,
		Version:    event.Version,
		Deleted:    event.Deleted,
	}

	return p.db.Transaction(func(tx *gorm.DB) error {
		var existing RecipeAccess

		err := tx.First(&existing, "recipe_id = ?", event.RecipeID).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// Another request or event may insert it at the same moment. The
				// newest version has to win then too.
				return tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "recipe_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"owner_id", "visibility", "shares", "version", "deleted", "updated_at"}),
					Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("recipe_accesses.version < excluded.version")}},
				}).Create(&incoming).Error
			}
			return err
		}

		if event.Version <= existing.Version {
			// Stale or duplicate delivery; already applied.
			return nil
		}

		return tx.Model(&existing).
			Select("OwnerID", "Visibility", "Shares", "Version", "Deleted").
			Updates(incoming).Error
	})
}

// HandlePurge runs the service's PurgeHook for recipeID and removes its
// RecipeAccess row, in one transaction. Purging a recipe that is already
// gone is a no-op, so redelivery is safe.
//
// A recipe.deleted redelivered after this would recreate the row with
// Deleted=true. That can't grant access, and it can only happen if the
// broker holds the message for the whole retention window.
func (p *Projector) HandlePurge(recipeID uuid.UUID) error {
	if recipeID == uuid.Nil {
		return errors.New("authz: purge without recipe ID")
	}

	return p.db.Transaction(func(tx *gorm.DB) error {
		if p.onPurge != nil {
			if err := p.onPurge(tx, recipeID); err != nil {
				return err
			}
		}
		return tx.Where("recipe_id = ?", recipeID).Delete(&RecipeAccess{}).Error
	})
}

// StartConsumer subscribes to recipe-service's lifecycle events and feeds
// each one to Handle, or to HandlePurge for recipe.purged. Undecodable
// messages are dead-lettered at once; database failures are retried up to
// the queue's delivery limit (see rmq.NewConsumer), then dead-lettered.
//
// Redelivery is safe without an event_id dedupe table: Handle drops any
// event whose Version is not newer than the stored one, and HandlePurge
// is a no-op for a recipe that is already gone.
func (p *Projector) StartConsumer(client *rmq.RabbitMQ, queueName, exchangeName string, opts ...rmq.ConsumerOption) (*rmq.Consumer, error) {
	routingKeys := []string{
		rmq.RecipeCreatedRoutingKey,
		rmq.RecipeUpdatedRoutingKey,
		rmq.RecipeDeletedRoutingKey,
		rmq.RecipePurgedRoutingKey,
		rmq.RecipeAccessChangedRoutingKey,
	}

	return rmq.NewConsumer(client, queueName, routingKeys, exchangeName, p.handleDelivery, opts...)
}

func (p *Projector) handleDelivery(d rabbitmqlib.Delivery) rabbitmqlib.Action {
	if d.RoutingKey == rmq.RecipePurgedRoutingKey {
		return p.handlePurgeDelivery(d)
	}

	var state rmq.RecipeAccessState

	switch d.RoutingKey {
	case rmq.RecipeCreatedRoutingKey, rmq.RecipeUpdatedRoutingKey, rmq.RecipeDeletedRoutingKey:
		var payload rmq.RecipePayload
		if err := json.Unmarshal(d.Body, &payload); err != nil {
			// Malformed: redelivering it would never succeed.
			return rabbitmqlib.NackDiscard
		}
		state = payload.ToAccessState()
	case rmq.RecipeAccessChangedRoutingKey:
		if err := json.Unmarshal(d.Body, &state); err != nil {
			return rabbitmqlib.NackDiscard
		}
	default:
		return rabbitmqlib.NackDiscard
	}

	if state.RecipeID == uuid.Nil {
		return rabbitmqlib.NackDiscard
	}

	if err := p.Handle(state); err != nil {
		return rabbitmqlib.NackRequeue
	}

	return rabbitmqlib.Ack
}

func (p *Projector) handlePurgeDelivery(d rabbitmqlib.Delivery) rabbitmqlib.Action {
	var payload rmq.RecipePurgedPayload
	if err := json.Unmarshal(d.Body, &payload); err != nil || payload.RecipeID == uuid.Nil {
		// Malformed: redelivering it would never succeed.
		return rabbitmqlib.NackDiscard
	}

	if err := p.HandlePurge(payload.RecipeID); err != nil {
		return rabbitmqlib.NackRequeue
	}

	return rabbitmqlib.Ack
}
