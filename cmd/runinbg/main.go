package main

import (
	"os"

	"runinbg/internal/app"
)

func main() {
	os.Exit(app.Main(os.Args[1:]))
}
