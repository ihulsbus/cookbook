//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"sync"

	"github.com/google/uuid"
)

const authentikToken = "integration-test"

// directory stands in for the part of Authentik's API that user-service uses.
type directory struct {
	mu     sync.Mutex
	users  []map[string]any
	groups []map[string]any
}

func newDirectory() *directory {
	// The group that all households are under.
	return &directory{groups: []map[string]any{{"pk": uuid.NewString(), "name": "households"}}}
}

// addUser adds a user whose username is their ID.
func (d *directory) addUser() uuid.UUID {
	d.mu.Lock()
	defer d.mu.Unlock()
	id := uuid.New()
	d.users = append(d.users, map[string]any{"pk": len(d.users) + 1, "uuid": id.String(), "username": id.String(), "name": "User " + id.String()})
	return id
}

func (d *directory) register(mux *http.ServeMux) {
	handle := func(pattern string, handler func(r *http.Request, body map[string]any) any) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+authentikToken {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)

			d.mu.Lock()
			defer d.mu.Unlock()
			result := handler(r, body)
			if result == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeJSON(w, result)
		})
	}
	const users, groups = "/api/v3/core/users/", "/api/v3/core/groups/"

	handle("GET "+users+"{$}", func(r *http.Request, _ map[string]any) any {
		return matching(d.users, r, "uuid", "username", "email")
	})
	handle("GET "+users+"{pk}/", func(r *http.Request, _ map[string]any) any {
		pk, _ := strconv.Atoi(r.PathValue("pk"))
		if pk < 1 || pk > len(d.users) {
			return nil
		}
		user := map[string]any{"groups": d.groupsOf(pk)}
		for key, value := range d.users[pk-1] {
			user[key] = value
		}
		return user
	})
	handle("GET "+groups+"{$}", func(r *http.Request, _ map[string]any) any { return matching(d.groups, r, "name") })
	handle("POST "+groups+"{$}", func(_ *http.Request, body map[string]any) any {
		body["pk"] = uuid.NewString()
		d.groups = append(d.groups, body)
		return body
	})
	handle("GET "+groups+"{pk}/", func(r *http.Request, _ map[string]any) any {
		if i := d.group(r); i >= 0 {
			return d.groups[i]
		}
		return nil
	})
	handle("PATCH "+groups+"{pk}/", func(r *http.Request, body map[string]any) any {
		i := d.group(r)
		if i < 0 {
			return nil
		}
		d.groups[i]["users"] = body["users"]
		return d.groups[i]
	})
	handle("DELETE "+groups+"{pk}/", func(r *http.Request, _ map[string]any) any {
		i := d.group(r)
		if i < 0 {
			return nil
		}
		d.groups = slices.Delete(d.groups, i, i+1)
		return map[string]any{}
	})
}

// group returns the index of the group in r's path, or -1.
func (d *directory) group(r *http.Request) int {
	return slices.IndexFunc(d.groups, func(g map[string]any) bool { return g["pk"] == r.PathValue("pk") })
}

func (d *directory) groupsOf(userPK int) []any {
	found := []any{}
	for _, group := range d.groups {
		members, _ := group["users"].([]any)
		if slices.Contains(members, any(float64(userPK))) {
			found = append(found, group["pk"])
		}
	}
	return found
}

// matching returns the items that have the value of each of keys that is in
// r's query, as one page.
func matching(items []map[string]any, r *http.Request, keys ...string) any {
	found := []map[string]any{}
	for _, item := range items {
		if !slices.ContainsFunc(keys, func(key string) bool {
			return r.URL.Query().Has(key) && item[key] != r.URL.Query().Get(key)
		}) {
			found = append(found, item)
		}
	}
	return map[string]any{"pagination": map[string]any{"next": 0}, "results": found}
}
