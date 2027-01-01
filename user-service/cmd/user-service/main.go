package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	c "user-service/internal/config"
	s "user-service/internal/user-service"
)

var (
	log = c.Logger

	republishMemberships = flag.Bool("republish-memberships", false, "Publish every current household membership once more, without causing notifications, then exit. See the runbook in README.md.")
)

func main() {
	flag.Parse()

	ctx, cancel := context.WithCancel(context.Background())

	sys := make(chan os.Signal, 1)
	signal.Notify(sys, syscall.SIGINT, syscall.SIGTERM, os.Interrupt)
	defer func() {
		signal.Stop(sys)
		cancel()
	}()

	go func() {
		select {
		case <-sys:
			log.Info("sigterm received. Exiting.")
			cancel()
		case <-ctx.Done():
		}
	}()

	if *republishMemberships {
		households, members, err := c.UserService.RepublishMemberships(ctx)
		fmt.Printf("republish-memberships: %d households, %d members queued\n", households, members)
		if err != nil {
			log.Fatalf("republish-memberships failed: %v", err)
		}
		return
	}

	s.UserService(ctx)

	ctx.Done()

}
