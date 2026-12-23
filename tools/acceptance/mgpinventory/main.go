// Command mgpinventory counts features in trusted local MGP fixtures.
// It never renders, executes scripts, or emits object names or file paths.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"mini-scada/internal/importer"
	"mini-scada/internal/mgp"
	"mini-scada/internal/mgp/parse"
)

type entry struct {
	Path   string
	SHA256 string
	Bytes  int64
}

type summary struct {
	Drawings  int            `json:"drawings"`
	Top       int            `json:"topLevelObjects"`
	Recursive int            `json:"recursiveObjects"`
	Depth     int            `json:"maxDepth"`
	Kinds     map[string]int `json:"kinds"`
	Features  map[string]int `json:"featureCounts"`
}

func inspect(root string, item entry) (mgp.SourceInventory, error) {
	var empty mgp.SourceInventory
	if item.Bytes <= 0 || item.Bytes > importer.MaxArchive {
		return empty, fmt.Errorf("invalid file size")
	}
	path := item.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return empty, fmt.Errorf("cannot open input")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != item.Bytes {
		return empty, fmt.Errorf("invalid input or size mismatch")
	}
	data, err := io.ReadAll(io.LimitReader(f, item.Bytes+1))
	if err != nil || int64(len(data)) != item.Bytes || fmt.Sprintf("%x", sha256.Sum256(data)) != item.SHA256 {
		return empty, fmt.Errorf("content mismatch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	graph, err := parse.AnalyzeContext(ctx, data)
	if err != nil {
		return empty, fmt.Errorf("parse failed")
	}
	return mgp.InspectGraphContext(ctx, graph)
}

func aggregate(root string, files []entry) (summary, error) {
	s := summary{Kinds: map[string]int{}, Features: map[string]int{}}
	if len(files) == 0 {
		return summary{}, fmt.Errorf("empty inventory")
	}
	seen := map[string]bool{}
	for i, file := range files {
		if seen[file.SHA256] {
			return summary{}, fmt.Errorf("duplicate content at row %d", i+1)
		}
		seen[file.SHA256] = true
		x, err := inspect(root, file)
		if err != nil {
			return summary{}, fmt.Errorf("row %d: %w", i+1, err)
		}
		s.Drawings++
		s.Top += x.TopLevelObjects
		s.Recursive += x.RecursiveObjects
		s.Depth = max(s.Depth, x.MaxDepth)
		for k, v := range x.Kinds {
			s.Kinds[k] += v
		}
		for k, v := range x.FeatureCounts {
			s.Features[k] += v
		}
	}
	return s, nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: mgpinventory manifest.json")
		os.Exit(2)
	}
	b, err := os.ReadFile(os.Args[1])
	var files []entry
	if err != nil || json.Unmarshal(b, &files) != nil {
		fmt.Fprintln(os.Stderr, "invalid manifest")
		os.Exit(1)
	}
	s, err := aggregate(filepath.Dir(os.Args[1]), files)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(s)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
