package main

import (
	"fmt"
	"os"

	"github.com/austin/datagen/internal/cli"
)

func main() {
	// Load ./.env before building commands so flag defaults (e.g. --api-key from
	// $HONEYCOMB_API_KEY) pick up values from the file.
	cli.LoadDotEnv(".env")
	if err := cli.NewRoot().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
