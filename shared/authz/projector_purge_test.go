package authz

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	rmq "github.com/ihulsbus/cookbook/shared/rabbitmq"
	"github.com/stretchr/testify/assert"
	rabbitmqlib "github.com/wagslane/go-rabbitmq"
	"gorm.io/gorm"
)

var deleteAccessSQL = regexp.QuoteMeta(`DELETE FROM "recipe_accesses" WHERE recipe_id = $1`)

func purgeDelivery(body string) rabbitmqlib.Delivery {
	var d rabbitmqlib.Delivery
	d.RoutingKey = rmq.RecipePurgedRoutingKey
	d.Body = []byte(body)
	return d
}

func TestProjectorHandlePurge(t *testing.T) {
	recipeID := uuid.New()

	tests := []struct {
		name       string
		hookErr    error
		withHook   bool
		deleteErr  error
		wantErr    bool
		wantCommit bool
	}{
		{name: "no hook removes the access row", wantCommit: true},
		{name: "hook runs before the access row goes", withHook: true, wantCommit: true},
		{name: "hook failure rolls back", withHook: true, hookErr: errors.New("s3 down"), wantErr: true},
		{name: "delete failure rolls back", withHook: true, deleteErr: errors.New("db down"), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDatabase(t)
			var hookCalledWith uuid.UUID
			var opts []ProjectorOption
			if tt.withHook {
				opts = append(opts, WithPurgeHook(func(tx *gorm.DB, id uuid.UUID) error {
					hookCalledWith = id
					return tt.hookErr
				}))
			}
			p := NewProjector(db, opts...)

			mock.ExpectBegin()
			if tt.hookErr == nil {
				exec := mock.ExpectExec(deleteAccessSQL).WithArgs(recipeID)
				if tt.deleteErr != nil {
					exec.WillReturnError(tt.deleteErr)
				} else {
					exec.WillReturnResult(sqlmock.NewResult(0, 1))
				}
			}
			if tt.wantCommit {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}

			err := p.HandlePurge(recipeID)

			assert.Equal(t, tt.wantErr, err != nil)
			if tt.withHook {
				assert.Equal(t, recipeID, hookCalledWith)
			}
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestProjectorHandlePurge_AlreadyPurgedIsNoop(t *testing.T) {
	db, mock := newMockDatabase(t)
	p := NewProjector(db)
	recipeID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(deleteAccessSQL).WithArgs(recipeID).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	assert.NoError(t, p.HandlePurge(recipeID))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestProjectorHandlePurge_RejectsNilID(t *testing.T) {
	db, mock := newMockDatabase(t)
	p := NewProjector(db)

	assert.Error(t, p.HandlePurge(uuid.Nil))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestProjectorHandleDelivery_Purged(t *testing.T) {
	recipeID := uuid.New()

	tests := []struct {
		name       string
		body       string
		expectSQL  bool
		sqlErr     error
		wantAction rabbitmqlib.Action
	}{
		{name: "valid purge acks", body: `{"recipe_id":"` + recipeID.String() + `","purged_at":"2026-12-21T00:00:00Z"}`, expectSQL: true, wantAction: rabbitmqlib.Ack},
		{name: "db failure requeues", body: `{"recipe_id":"` + recipeID.String() + `"}`, expectSQL: true, sqlErr: errors.New("db down"), wantAction: rabbitmqlib.NackRequeue},
		{name: "malformed json is discarded", body: `{not json`, wantAction: rabbitmqlib.NackDiscard},
		{name: "missing recipe id is discarded", body: `{"purged_at":"2026-12-21T00:00:00Z"}`, wantAction: rabbitmqlib.NackDiscard},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDatabase(t)
			p := NewProjector(db)

			if tt.expectSQL {
				mock.ExpectBegin()
				exec := mock.ExpectExec(deleteAccessSQL).WithArgs(recipeID)
				if tt.sqlErr != nil {
					exec.WillReturnError(tt.sqlErr)
					mock.ExpectRollback()
				} else {
					exec.WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectCommit()
				}
			}

			assert.Equal(t, tt.wantAction, p.handleDelivery(purgeDelivery(tt.body)))
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
