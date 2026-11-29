// Command server runs the identity service.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/SpencerPergande/momentum/pkg/server"
	"github.com/SpencerPergande/momentum/services/identity/internal/app"
)

func main() {
	log := server.NewLogger(app.Name)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, log); err != nil {
		log.Error("identity stopped", "error", err)
		os.Exit(1)
	}
}
