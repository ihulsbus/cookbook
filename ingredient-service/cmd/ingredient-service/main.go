package main

import (
	"context"
	"flag"
	"ingredient-service/internal/allergenimport"
	c "ingredient-service/internal/config"
	s "ingredient-service/internal/ingredient-service"
	"os"
	"os/signal"
	"syscall"
)

var (
	log = c.Logger

	importAllergens = flag.Bool("import-allergens", false, "Read allergens.csv from standard input, show which unknown allergens it can fill in, then exit. See PRODUCTION.md.")
	apply           = flag.Bool("apply", false, "With -import-allergens: also store them.")
)

func main() {
	flag.Parse()

	if *importAllergens {
		rows, err := allergenimport.Parse(os.Stdin)
		if err == nil {
			err = allergenimport.Run(rows, c.IngredientRepository, c.AllergenRepository, *apply, os.Stdout)
		}
		if err != nil {
			log.Fatalf("import-allergens failed: %v", err)
		}
		return
	}

	ctx, cancel := context.WithCancel(c.Ctx)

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

	s.IngredientService(ctx)

	ctx.Done()

}
