package pcsutil_test

import (
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil"
	"os"
	"path/filepath"
	"testing"
)

func TestWalkDir(t *testing.T) {
	dir := t.TempDir()
	for file, data := range map[string]string{"keep.TXT": "value", "empty.txt": "", "ignore.bin": "x"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := pcsutil.WalkDir(dir, ".txt")
	if err != nil || len(files) != 1 || files[0] != filepath.Join(dir, "keep.TXT") {
		t.Fatal(files, err)
	}
}
