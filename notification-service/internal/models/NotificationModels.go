// Package models holds the tables and API models of notification-service.
package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	sm "github.com/ihulsbus/cookbook/shared/models"
)

// Type says what a notification is about. Clients write the text for it and
// skip a type that they do not know.
type Type string

const (
	// TypeRecipeShared has the data RecipeShared.
	TypeRecipeShared Type = "recipe_shared"
	// TypeHouseholdJoined has the data HouseholdJoined.
	TypeHouseholdJoined Type = "household_joined"
)

// RecipeShared is the data of TypeRecipeShared. The household is only set when
// the recipe was shared with a household instead of with the user.
type RecipeShared struct {
	RecipeID      uuid.UUID  `json:"recipe_id"`
	ActorID       uuid.UUID  `json:"actor_id"`
	HouseholdID   *uuid.UUID `json:"household_id,omitempty"`
	HouseholdName string     `json:"household_name,omitempty"`
}

// HouseholdJoined is the data of TypeHouseholdJoined.
type HouseholdJoined struct {
	HouseholdID   uuid.UUID `json:"household_id"`
	HouseholdName string    `json:"household_name"`
	ActorID       uuid.UUID `json:"actor_id"`
}

// Notification tells one user that something happened. It holds IDs rather
// than sentences, so that every client and language can use it, and no names of
// recipes and users, because what the reader may see can change.
//
// It is only the record. How it reaches the user is up to whoever reads it; a
// second way, such as push messages, can be added next to the API.
type Notification struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey"`
	// EventID and UserID together are unique, so handling an event twice
	// stores one notification.
	EventID uuid.UUID       `gorm:"type:uuid;not null;uniqueIndex:idx_notifications_event_user,priority:1"`
	UserID  uuid.UUID       `gorm:"type:uuid;not null;uniqueIndex:idx_notifications_event_user,priority:2;index:idx_notifications_user_created,priority:1"`
	Type    Type            `gorm:"type:varchar(50);not null"`
	Data    json.RawMessage `gorm:"type:jsonb;not null"`
	// CreatedAt is when it happened, which is earlier than when it was stored
	// if this service was down.
	CreatedAt time.Time `gorm:"not null;index:idx_notifications_user_created,priority:2;index"`
	ReadAt    *time.Time
}

// HouseholdMember is a local copy of who is in which household, filled by the
// events of user-service. Someone who left stays as Removed, so that an older
// event that arrives late cannot bring them back.
type HouseholdMember struct {
	HouseholdID   uuid.UUID `gorm:"type:uuid;primaryKey"`
	UserID        uuid.UUID `gorm:"type:uuid;primaryKey"`
	HouseholdName string    `gorm:"not null"`
	Version       int64     `gorm:"not null"`
	Removed       bool      `gorm:"not null;default:false"`
}

// NotificationDTO is a notification as returned to its user.
type NotificationDTO struct {
	ID        uuid.UUID       `json:"id"`
	Type      Type            `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
	ReadAt    *time.Time      `json:"read_at"`
}

// NotificationPage is one page of a user's notifications, newest first.
type NotificationPage struct {
	sm.PaginatedResponse[NotificationDTO]
	// UnreadCount is about all notifications, not only those on this page.
	UnreadCount int64 `json:"unread_count"`
}

// ToDTO returns what the user sees of n.
func (n Notification) ToDTO() NotificationDTO {
	return NotificationDTO{ID: n.ID, Type: n.Type, Data: n.Data, CreatedAt: n.CreatedAt, ReadAt: n.ReadAt}
}
