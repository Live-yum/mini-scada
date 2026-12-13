package main

import (
	"log"
	"mini-scada/internal/transport"
)

func main() {
	if err := transport.Run(); err != nil {
		log.Fatal(err)
	}
}
