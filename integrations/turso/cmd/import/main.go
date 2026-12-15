package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	local "mini-scada/integrations/turso"
)

func main() {
	archive := flag.String("archive", "", "trusted Mini SCADA configuration backup")
	parent := flag.String("parent", "", "existing private sandbox parent; a fresh subdirectory is created")
	confirm := flag.Bool("confirm-stopped", false, "confirm source services and IoTDB are stopped")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected positional arguments")
	}
	dest, err := local.ImportBackup(context.Background(), *archive, *parent, *confirm)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(dest)
}
