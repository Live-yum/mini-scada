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
	engine := os.Getenv("MINISCADA_STORAGE")
	checkpoint := os.Getenv("MINISCADA_TURSO_MVCC_CHECKPOINT_KIB")
	if checkpoint != "" && engine != "turso-mvcc" {
		return errors.New("MVCC checkpoint option requires MINISCADA_STORAGE=turso-mvcc")
	}
	switch engine {
	case "", "sqlite":
		return transport.Run()
	case "turso":
		return transport.RunWithLocalStore(local.OpenWAL, local.Snapshot)
	case "turso-mvcc":
		open, err := local.MVCCOpener(checkpoint)
		if err != nil {
			return err
		}
		return transport.RunWithLocalStore(open, local.Snapshot)
	default:
		return errors.New("MINISCADA_STORAGE must be sqlite, turso or turso-mvcc")
	}
}
