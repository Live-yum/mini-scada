package main

import (
	"errors"
	"log"
	"os"

	local "mini-scada/integrations/turso"
	"mini-scada/internal/transport"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	switch os.Getenv("MINISCADA_STORAGE") {
	case "", "sqlite":
		return transport.Run()
	case "turso":
		return transport.RunWithLocalStore(local.OpenWAL, local.Snapshot)
	case "turso-mvcc":
		return transport.RunWithLocalStore(local.OpenMVCC, local.Snapshot)
	default:
		return errors.New("MINISCADA_STORAGE must be sqlite, turso or turso-mvcc")
	}
}
