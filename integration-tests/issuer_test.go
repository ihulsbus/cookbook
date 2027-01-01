//go:build integration

package integration

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	audience = "cookbook-web"
	keyID    = "test-key"
)

// issuer is a minimal OIDC provider standing in for Authentik.
type issuer struct {
	server *httptest.Server
	key    *rsa.PrivateKey
	// directory is on the same host, where user-service looks for it.
	directory *directory
}

func newIssuer() (*issuer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}

	i := &issuer{key: key, directory: newDirectory()}
	mux := http.NewServeMux()
	i.directory.register(mux)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"issuer": i.url(), "jwks_uri": i.url() + "/jwks"})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		encode := base64.RawURLEncoding.EncodeToString
		writeJSON(w, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": keyID,
			"n": encode(key.N.Bytes()),
			"e": encode(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	i.server = httptest.NewServer(mux)
	return i, nil
}

func (i *issuer) url() string { return i.server.URL }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// user is a caller with a valid token.
type user struct {
	id    uuid.UUID
	token string
}

// newUser returns a caller in the given Authentik groups.
func (i *issuer) newUser(t *testing.T, groups ...string) user {
	t.Helper()

	id := i.directory.addUser()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss":    i.url(),
		"aud":    audience,
		"sub":    id.String(),
		"groups": groups,
		"iat":    time.Now().Unix(),
		"exp":    time.Now().Add(time.Hour).Unix(),
	})
	token.Header["kid"] = keyID
	signed, err := token.SignedString(i.key)
	require.NoError(t, err)
	return user{id: id, token: signed}
}
