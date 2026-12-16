//go:build !windows && !linux

package mgphtctl

import "os"

// No existence check followed by a rename: a concurrent creator must never
// lose its file. Filesystems without hard-link support fail closed.
func publishHTArchive(staging, output string) error {
	return os.Link(staging, output)
}
