package main

import (
	"fmt"
	"log"
	"log/slog"
	"os"

	"github.com/mirmudasir692/burrow/src/services"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	svc := &services.Service{
		BaseHost:   "burrow",
		PublicPort: 80,
		Log:        logger,
	}

	u, err := svc.ForwardPort(3000)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(u)
}
