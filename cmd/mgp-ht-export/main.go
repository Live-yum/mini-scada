// mgp-ht-export converts one MGP into an HT resource ZIP without GDI+.
package main

import (
	"os"

	"mini-scada/internal/cli/mgphtctl"
)

func main() { os.Exit(mgphtctl.Run(os.Args[1:])) }
