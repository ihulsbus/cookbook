package main

import (
	"context"
	"os/signal"
	"syscall"

	s "notification-service/internal/notification-service"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	s.NotificationService(ctx)
}
