package pcsconfig

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	c := NewConfig(path)
	defer c.Close()
	if err := c.Init(); err != nil {
		t.Fatal(err)
	}
	c.SaveDir = "中文/123"
	c.MaxParallel = 7
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	c.MaxParallel = 2
	if err := c.Reload(); err != nil || c.SaveDir != "中文/123" || c.MaxParallel != 7 {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Save(); err != nil {
				t.Error(err)
			}
			if err := c.Reload(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.Reload(); err != ErrConfigContentsParseError {
		t.Fatal(err)
	}
}
