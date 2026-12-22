//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

// env is the running stack, shared by all tests: starting it takes most of
// the time. Tests stay independent by each creating their own recipes.
var env *environment

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	var err error
	env, err = startEnvironment(ctx)
	defer env.stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "start environment: %v\n", err)
		env.dumpLogs(os.Stderr)
		return 1
	}

	code := m.Run()
	if code != 0 {
		env.dumpLogs(os.Stderr)
	}
	return code
}
