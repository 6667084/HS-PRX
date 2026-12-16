package main

import (
	"os"

	"github.com/6667084/HS-PRX/internal/cli"
)

func main() {
	os.Exit(cli.MainDesktop(os.Args[1:]))
}
