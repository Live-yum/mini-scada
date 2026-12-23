package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAggregate(t *testing.T) {
	root := filepath.Join("..", "..", "..", "internal", "mgp", "testdata", "fixtures")
	item := entry{Path: "fixture_line.mgp"}
	data, err := os.ReadFile(filepath.Join(root, item.Path))
	if err != nil {
		t.Fatal(err)
	}
	item.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	item.Bytes = int64(len(data))
	s, err := aggregate(root, []entry{item})
	if err != nil || s.Drawings != 1 || s.Top != 1 || s.Recursive != 1 || s.Kinds["22"] != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	wrongSize, wrongHash := item, item
	wrongSize.Bytes++
	wrongHash.SHA256 = "invalid"
	for _, files := range [][]entry{nil, {item, item}, {wrongSize}, {wrongHash}} {
		if _, err := aggregate(root, files); err == nil {
			t.Fatal("invalid manifest accepted")
		}
	}
}
