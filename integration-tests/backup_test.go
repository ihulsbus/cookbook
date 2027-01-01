//go:build integration

package integration

import (
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
)

// A restore runs without a search_path, so everything a table needs while it
// is filled, such as the function of a generated column, must be found without.
func TestDatabasesCanBeRestoredFromABackup(t *testing.T) {
	t.Parallel()
	createIngredient(t, env.issuer.newUser(t), "Crème for a backup")

	for _, s := range env.services() {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			script := fmt.Sprintf(`set -e
				createdb -U admin restored_%[1]s
				pg_dump -U admin -d %[1]s -f /tmp/%[1]s.sql
				psql -U admin -d restored_%[1]s -q -v ON_ERROR_STOP=1 -f /tmp/%[1]s.sql > /dev/null`, databaseName(s.name))
			code, output, err := env.postgres.Exec(t.Context(), []string{"sh", "-c", script}, tcexec.Multiplexed())
			require.NoError(t, err)
			text, err := io.ReadAll(output)
			require.NoError(t, err)
			assert.Zero(t, code, string(text))
		})
	}
}
