package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
)

// Concurrent callers can share the cached font, including on platforms
// without system fonts where all MGP renders use the embedded fallback.
func TestFontConcurrentContoursAndDigest(t *testing.T) {
	font, err := parseFontBytes(embeddedFontData, "concurrent-test-font")
	if err != nil {
		t.Fatal(err)
	}
	chars := []rune("测试站运行界面给定频率状态报警ABCDEFGHIJ0123456789")
	glyphs := make([]int, len(chars))
	for i, char := range chars {
		glyphs[i] = font.glyphIndex(char)
		if glyphs[i] == 0 {
			t.Fatalf("embedded font lacks %q", char)
		}
	}
	sum := sha256.Sum256(embeddedFontData)
	wantDigest := hex.EncodeToString(sum[:])
	const workers = 16
	start := make(chan struct{})
	errors := make(chan error, workers)
	var done sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		done.Add(1)
		go func(offset int) {
			defer done.Done()
			<-start
			if got := font.digestHex(); got != wantDigest {
				errors <- fmt.Errorf("digest = %q", got)
				return
			}
			for i := 0; i < len(glyphs)*2; i++ {
				contours, err := font.glyphContours(glyphs[(i+offset)%len(glyphs)])
				if err != nil || len(contours) == 0 {
					errors <- fmt.Errorf("glyph contours: %d contours, %v", len(contours), err)
					return
				}
			}
		}(worker)
	}
	close(start)
	done.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
}

// Exercise the public rendering path with the same offline fallback used by
// minimal ARM installations, not just the cache methods in isolation.
func TestConcurrentRenderWithEmbeddedFont(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	const workers = 8
	start := make(chan struct{})
	type result struct {
		digest [sha256.Size]byte
		err    error
	}
	results := make(chan result, workers)
	var done sync.WaitGroup
	for i := 0; i < workers; i++ {
		done.Add(1)
		go func() {
			defer done.Done()
			<-start
			graph := testTextGraph(testTextObject(1, 10, 10, 360, 60, "测试站运行界面 ABC123", "宋体", 24, 0, 0))
			png, _, err := RenderPNG(graph)
			results <- result{digest: sha256.Sum256(png), err: err}
		}()
	}
	close(start)
	done.Wait()
	close(results)
	var reference [sha256.Size]byte
	first := true
	for result := range results {
		if result.err != nil {
			t.Errorf("并发渲染失败: %v", result.err)
			continue
		}
		if first {
			reference = result.digest
			first = false
		} else if result.digest != reference {
			t.Error("相同画面的并发渲染结果不一致")
		}
	}
}
