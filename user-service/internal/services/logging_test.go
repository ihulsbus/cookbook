package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	hh "github.com/ihulsbus/cookbook/shared/http"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"user-service/internal/authentik"
)

// failingRepo cannot store anything.
type failingRepo struct{ *fakeRepo }

func (failingRepo) UpsertDisplayName(uuid.UUID, string) error { return errors.New("database down") }

// TestInvalidAuthentikData checks that data from Authentik that makes no sense
// is not explained to the caller, but can be found in the log by request ID.
func TestInvalidAuthentikData(t *testing.T) {
	t.Parallel()

	alice := authentik.User{PK: 1, UUID: uuid.NewString(), Username: "alice", Email: "alice@example.com"}
	broken := authentik.User{PK: 2, UUID: "not-a-uuid", Username: "broken", Email: "broken@example.com"}
	aliceID := uuid.MustParse(alice.UUID)
	brokenLookup := uuid.New()

	tests := map[string]func(ctx context.Context, s *UserService, ak *fakeAuthentik) error{
		"search": func(ctx context.Context, s *UserService, _ *fakeAuthentik) error {
			_, err := s.SearchUser(ctx, broken.Username)
			return err
		},
		"display name": func(ctx context.Context, s *UserService, ak *fakeAuthentik) error {
			ak.usersByUUID[brokenLookup.String()] = broken
			_, err := s.GetDisplayName(ctx, brokenLookup)
			return err
		},
		"add member": func(ctx context.Context, s *UserService, ak *fakeAuthentik) error {
			household := seedHousehold(ak, "home", alice)
			_, err := s.AddMember(ctx, household.PK, aliceID, broken.Username)
			return err
		},
		"member of a listed household": func(ctx context.Context, s *UserService, ak *fakeAuthentik) error {
			member := alice
			member.Groups = []string{seedHousehold(ak, "home", alice, broken).PK}
			ak.addUser(member)
			_, err := s.ListMyHouseholds(ctx, aliceID)
			return err
		},
		"owner of a household to delete": func(ctx context.Context, s *UserService, ak *fakeAuthentik) error {
			return s.DeleteHousehold(ctx, withInvalidOwner(ak, alice), aliceID)
		},
		"owner of a household to leave": func(ctx context.Context, s *UserService, ak *fakeAuthentik) error {
			return s.LeaveHousehold(ctx, withInvalidOwner(ak, alice), aliceID)
		},
	}

	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			logger, hook := logtest.NewNullLogger()
			ak := newFakeAuthentik()
			ak.addUser(alice)
			ak.addUser(broken)
			service := NewUserService(ak, newFakeRepo(), logger)

			var err error
			duringRequest(func(ctx context.Context) { err = call(ctx, service, ak) })

			assert.EqualError(t, err, "internal server error")
			require.NotEmpty(t, hook.AllEntries())
			assert.Equal(t, "req-1", hook.LastEntry().Data["requestID"])
		})
	}
}

func TestSearchUser_CacheFailureIsOnlyLogged(t *testing.T) {
	t.Parallel()
	logger, hook := logtest.NewNullLogger()
	ak := newFakeAuthentik()
	ak.addUser(authentik.User{PK: 1, UUID: uuid.NewString(), Username: "alice", Email: "alice@example.com"})
	service := NewUserService(ak, failingRepo{newFakeRepo()}, logger)

	var err error
	duringRequest(func(ctx context.Context) { _, err = service.SearchUser(ctx, "alice") })

	require.NoError(t, err)
	require.Len(t, hook.AllEntries(), 1)
	assert.Contains(t, hook.LastEntry().Message, "database down")
	assert.Equal(t, "req-1", hook.LastEntry().Data["requestID"])
}

// withInvalidOwner seeds a household whose owner attribute is not a user ID,
// and returns the household's ID.
func withInvalidOwner(ak *fakeAuthentik, member authentik.User) string {
	household := seedHousehold(ak, "home", member)
	household.Attributes = map[string]any{}
	for key, value := range ak.groups[household.PK].Attributes {
		household.Attributes[key] = value
		if value == member.UUID {
			household.Attributes[key] = "not-a-uuid"
		}
	}
	ak.groups[household.PK] = household
	return household.PK
}

// duringRequest runs call with the context of a request with ID req-1.
func duringRequest(call func(ctx context.Context)) {
	router := gin.New()
	router.Use(hh.RequestID())
	router.GET("/", func(c *gin.Context) { call(c.Request.Context()) })
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(hh.RequestIDHeader, "req-1")
	router.ServeHTTP(httptest.NewRecorder(), req)
}
