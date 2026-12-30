// Package changelog records who changed shared data, such as ingredients and
// tags. Every service that owns shared data keeps its own change_log table and
// writes to it in the transaction of the change itself, so there is never a
// change without its entry, or the other way around.
//
// It holds shared data only: never recipes, amounts, notes or stock.
package changelog

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"gorm.io/gorm"
)

// Kind is the kind of shared data that an entry is about.
type Kind string

// The kinds of shared data.
const (
	KindIngredient Kind = "ingredient"
	KindUnit       Kind = "unit"
	KindTag        Kind = "tag"
	KindCategory   Kind = "category"
	KindCuisine    Kind = "cuisine"
)

// Action is what happened to the shared data.
type Action string

// The actions that are recorded.
const (
	ActionCreated Action = "created"
	// ActionRenamed is a change of only the name.
	ActionRenamed Action = "renamed"
	ActionChanged Action = "changed"
	ActionMerged  Action = "merged"
	ActionDeleted Action = "deleted"
)

const (
	fieldName       = "name"
	fieldMergedInto = "merged_into"
)

// System is the user of changes that the service made itself, such as adding
// defaults and migrations.
var System = uuid.Nil

// Change is one value that changed. An empty side means that there was no value.
type Change struct {
	Field string `json:"field"`
	Old   string `json:"old,omitempty"`
	New   string `json:"new,omitempty"`
}

// Entry is one row of the change log.
type Entry struct {
	// ID is time-ordered, also between services, so it is the order of the log.
	ID        uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	Kind      Kind      `gorm:"type:varchar(20);not null" json:"kind"`
	SubjectID uuid.UUID `gorm:"type:uuid;not null;index" json:"subject_id"`
	// SubjectName is the name after the change, kept for when the subject is gone.
	SubjectName string `gorm:"not null" json:"subject_name"`
	Action      Action `gorm:"type:varchar(20);not null" json:"action"`
	// UserID is nil for System.
	UserID    *uuid.UUID `gorm:"type:uuid" json:"user_id"`
	Changes   []Change   `gorm:"type:jsonb;serializer:json;not null" json:"changes"`
	CreatedAt time.Time  `gorm:"not null;index" json:"created_at"`
}

// TableName implements GORM's Tabler.
func (Entry) TableName() string { return "change_log" }

// Value is one recorded property of a Subject. Text is empty when it has none.
type Value struct{ Field, Text string }

// Subject is a piece of shared data as it is before or after a change.
type Subject struct {
	Kind Kind
	ID   uuid.UUID
	Name string
	// Values are the properties besides the name, always all of them and in the
	// same order.
	Values []Value
}

func (s Subject) values() []Value {
	return append([]Value{{fieldName, s.Name}}, s.Values...)
}

// AutoMigrate creates the change_log table in db.
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(&Entry{})
}

// RecordCreate logs, inside tx, that user by created s.
func RecordCreate(tx *gorm.DB, by uuid.UUID, s Subject) error {
	return record(tx, by, ActionCreated, s, diff(nil, s.values()))
}

// RecordUpdate logs, inside tx, what user by changed. It does nothing when
// before and after are equal.
func RecordUpdate(tx *gorm.DB, by uuid.UUID, before, after Subject) error {
	changes := diff(before.values(), after.values())
	if len(changes) == 0 {
		return nil
	}
	action := ActionChanged
	if len(changes) == 1 && changes[0].Field == fieldName {
		action = ActionRenamed
	}
	return record(tx, by, action, after, changes)
}

// RecordMerge logs, inside tx, that user by merged from into into, which
// removed from.
func RecordMerge(tx *gorm.DB, by uuid.UUID, from, into Subject) error {
	return record(tx, by, ActionMerged, from, []Change{{Field: fieldMergedInto, New: into.Name}})
}

// RecordDelete logs, inside tx, that user by deleted s.
func RecordDelete(tx *gorm.DB, by uuid.UUID, s Subject) error {
	return record(tx, by, ActionDeleted, s, diff(s.values(), nil))
}

func record(tx *gorm.DB, by uuid.UUID, action Action, s Subject, changes []Change) error {
	entry := Entry{
		ID:          m.NewID(),
		Kind:        s.Kind,
		SubjectID:   s.ID,
		SubjectName: s.Name,
		Action:      action,
		Changes:     changes,
	}
	if by != System {
		entry.UserID = &by
	}
	if err := tx.Create(&entry).Error; err != nil {
		return fmt.Errorf("write change log: %w", err)
	}
	return nil
}

// diff lists the values that differ. Either side may be nil; otherwise both
// have the same fields in the same order.
func diff(before, after []Value) []Change {
	changes := []Change{}
	for i := range max(len(before), len(after)) {
		var change Change
		if before != nil {
			change.Field, change.Old = before[i].Field, before[i].Text
		}
		if after != nil {
			change.Field, change.New = after[i].Field, after[i].Text
		}
		if change.Old != change.New {
			changes = append(changes, change)
		}
	}
	return changes
}
