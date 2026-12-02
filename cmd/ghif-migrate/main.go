package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/database"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "up" && os.Args[1] != "down") {
		fmt.Fprintln(os.Stderr, "usage: ghif-migrate up|down")
		os.Exit(2)
	}
	url := os.Getenv("GHIF_DATABASE_URL")
	if url == "" {
		fmt.Fprintln(os.Stderr, "GHIF_DATABASE_URL is required")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, url)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer pool.Close()
	if os.Args[1] == "up" {
		err = database.MigrateUp(ctx, pool)
	} else {
		err = database.MigrateDownOne(ctx, pool)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("migrations", os.Args[1], "completed")
}
