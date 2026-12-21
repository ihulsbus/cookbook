package main

import (
	"context"
	"os/signal"
	"syscall"

	s "bff-service/internal/bff-service"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	s.BFFService(ctx)
}
