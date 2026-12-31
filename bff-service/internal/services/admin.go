package services

import (
	"bytes"
	"cmp"
	"context"
	"slices"

	"bff-service/internal/clients"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	hh "github.com/ihulsbus/cookbook/shared/http"
	m "github.com/ihulsbus/cookbook/shared/models"
	"golang.org/x/sync/errgroup"
)

const (
	// MaxChanges is the largest page of the change log. One more is asked from
	// each service, to see whether there is a next page.
	MaxChanges = 50

	systemName      = "System"
	unknownUserName = "Unknown user"
)

// ChangeReader reads the change log of one service.
type ChangeReader interface {
	Changes(ctx context.Context, filter changelog.Filter) ([]changelog.Entry, error)
	ChangeUsers(ctx context.Context) ([]uuid.UUID, error)
}

// GapCounter counts the ingredients with incomplete data.
type GapCounter interface {
	CountGaps(ctx context.Context) (int64, error)
	CountUnknownAllergens(ctx context.Context) (int64, error)
}

// ProblemKind is a kind of incomplete data that an admin can fix.
type ProblemKind string

const (
	// ProblemMissingValues are ingredients without a density or weight.
	ProblemMissingValues ProblemKind = "missing_values"
	// ProblemUnknownAllergens are ingredients with an unknown allergen.
	ProblemUnknownAllergens ProblemKind = "unknown_allergens"
)

// Problem says how many entries have a kind of incomplete data. It never says
// which recipes that affects, because they can be private.
type Problem struct {
	Kind ProblemKind `json:"kind"`
	// Count is nil when it could not be loaded.
	Count *int64 `json:"count,omitempty"`
}

// ChangeEntry is a change of shared data with the name of who made it.
type ChangeEntry struct {
	changelog.Entry
	// UserName is empty when the name could not be loaded.
	UserName string `json:"user_name"`
}

// ChangePage is a part of the change log, newest first.
type ChangePage struct {
	Data []ChangeEntry `json:"data"`
	// Next is what to pass as before for the next page. Nil on the last one.
	Next     *uuid.UUID `json:"next,omitempty"`
	Warnings []Warning  `json:"warnings"`
}

// ChangeUser is someone who changed shared data.
type ChangeUser struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// AdminService combines what the services know for the admin area. The caller
// must be an admin; the services check that too.
type AdminService struct {
	IngredientLog ChangeReader // ingredients and units
	MetadataLog   ChangeReader // tags, categories and cuisines
	Gaps          GapCounter
	Users         UserReader
	Logger        m.LoggerInterface
}

// Problems counts every kind of incomplete data. A count that cannot be loaded
// does not affect the others.
func (s *AdminService) Problems(ctx context.Context) []Problem {
	checks := []struct {
		kind  ProblemKind
		count func(context.Context) (int64, error)
	}{
		{ProblemMissingValues, s.Gaps.CountGaps},
		{ProblemUnknownAllergens, s.Gaps.CountUnknownAllergens},
	}

	problems := make([]Problem, len(checks))
	var group errgroup.Group
	for i, check := range checks {
		group.Go(func() error {
			problems[i].Kind = check.kind
			count, err := check.count(ctx)
			if err != nil {
				hh.LogWithRequestID(ctx, s.Logger).Warnf("counting %s failed: %v", check.kind, err)
				return nil
			}
			problems[i].Count = &count
			return nil
		})
	}
	_ = group.Wait() // failures are in the result
	return problems
}

// Changes returns the changes that match filter, from the logs of all services.
// It fails when one of them does: a history with holes would be misleading.
func (s *AdminService) Changes(ctx context.Context, filter changelog.Filter) (ChangePage, error) {
	limit := min(filter.Limit, MaxChanges)
	filter.Limit = limit + 1

	entries, err := collect(ctx, s.logsFor(filter.Kind), func(ctx context.Context, log ChangeReader) ([]changelog.Entry, error) {
		return log.Changes(ctx, filter)
	})
	if err != nil {
		return ChangePage{}, err
	}
	// The IDs are ordered by time, also between services.
	slices.SortFunc(entries, func(a, b changelog.Entry) int { return bytes.Compare(b.ID[:], a.ID[:]) })

	page := ChangePage{Warnings: []Warning{}}
	if len(entries) > limit {
		entries = entries[:limit]
		page.Next = &entries[limit-1].ID
	}

	names, err := userNames(ctx, s.Users, unique(entries, func(e changelog.Entry) uuid.UUID {
		if e.UserID == nil {
			return uuid.Nil
		}
		return *e.UserID
	}), unknownUserName)
	if err != nil {
		page.Warnings = append(page.Warnings, s.namesWarning(ctx, err))
	}

	page.Data = make([]ChangeEntry, len(entries))
	for i, entry := range entries {
		page.Data[i] = ChangeEntry{Entry: entry, UserName: systemName}
		if entry.UserID != nil {
			page.Data[i].UserName = names[*entry.UserID]
		}
	}
	return page, nil
}

// ChangeUsers returns everyone who changed something, by name. Users whose name
// is unknown or cannot be loaded come with an explanation instead of a name.
func (s *AdminService) ChangeUsers(ctx context.Context) ([]ChangeUser, error) {
	ids, err := collect(ctx, s.logsFor(""), func(ctx context.Context, log ChangeReader) ([]uuid.UUID, error) {
		return log.ChangeUsers(ctx)
	})
	if err != nil {
		return nil, err
	}
	ids = unique(ids, func(id uuid.UUID) uuid.UUID { return id })

	names, err := userNames(ctx, s.Users, ids, unknownUserName)
	if err != nil {
		s.namesWarning(ctx, err)
	}
	users := make([]ChangeUser, len(ids))
	for i, id := range ids {
		users[i] = ChangeUser{ID: id, Name: names[id]}
	}
	slices.SortFunc(users, func(a, b ChangeUser) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), bytes.Compare(a.ID[:], b.ID[:]))
	})
	return users, nil
}

func (s *AdminService) namesWarning(ctx context.Context, err error) Warning {
	hh.LogWithRequestID(ctx, s.Logger).Warnf("degraded response, %s: %v", PartUsers, err)
	return Warning{Part: PartUsers, Message: "some user names could not be loaded"}
}

// logsFor returns the logs that can have entries of kind, or all without one.
func (s *AdminService) logsFor(kind changelog.Kind) []ChangeReader {
	switch kind {
	case changelog.KindIngredient, changelog.KindUnit:
		return []ChangeReader{s.IngredientLog}
	case changelog.KindTag, changelog.KindCategory, changelog.KindCuisine:
		return []ChangeReader{s.MetadataLog}
	default:
		return []ChangeReader{s.IngredientLog, s.MetadataLog}
	}
}

// collect reads all logs in parallel and joins what they return.
func collect[T any](ctx context.Context, logs []ChangeReader, read func(context.Context, ChangeReader) ([]T, error)) ([]T, error) {
	found := make([][]T, len(logs))
	group, ctx := errgroup.WithContext(ctx)
	for i, log := range logs {
		group.Go(func() (err error) {
			found[i], err = read(ctx, log)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(found...), nil
}

// userNames resolves each user once. It returns the names it could find along
// with the first error. A user that no longer exists is not an error and gets
// the name unknown.
func userNames(ctx context.Context, users UserReader, ids []uuid.UUID, unknown string) (map[uuid.UUID]string, error) {
	found := make([]string, len(ids))

	var group errgroup.Group
	group.SetLimit(maxNameLookups)
	for i, id := range ids {
		group.Go(func() error {
			name, err := users.DisplayName(ctx, id)
			if clients.IsNotFound(err) {
				name, err = unknown, nil
			}
			found[i] = name
			return err
		})
	}
	err := group.Wait()

	names := make(map[uuid.UUID]string, len(ids))
	for i, id := range ids {
		names[id] = found[i]
	}
	return names, err
}
