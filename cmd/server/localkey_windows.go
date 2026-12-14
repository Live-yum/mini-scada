package main

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

// A local Windows account can keep its key outside the data directory and
// backups. Explicit environment configuration always takes precedence.
func init() {
	if os.Getenv("MINISCADA_MASTER_KEY") != "" {
		return
	}
	dir := os.Getenv("MINISCADA_DATA")
	if dir == "" {
		dir = "data"
	}
	path, err := filepath.Abs(dir)
	if err != nil {
		log.Fatal(err)
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return
	}
	hash := sha256.Sum256([]byte(strings.ToLower(path)))
	file := filepath.Join(root, "MiniSCADA", fmt.Sprintf("%x.dpapi", hash[:16]))
	blob, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || len(blob) == 0 || len(blob) > 4096 {
		log.Fatal("cannot read local Mini SCADA key")
	}
	in := windows.DataBlob{Size: uint32(len(blob)), Data: &blob[0]}
	var out windows.DataBlob
	if err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		log.Fatal("cannot open local Mini SCADA key")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	key := unsafe.Slice(out.Data, out.Size)
	defer clear(key)
	if len(key) != 32 {
		log.Fatal("invalid local Mini SCADA key")
	}
	if err = os.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString(key)); err != nil {
		log.Fatal("cannot initialize local Mini SCADA key")
	}
}
