// Command benchcli measures separate CLI processes with an isolated config on Linux.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		panic("usage: benchcli /path/to/BaiduPCS-Go [...]")
	}
	dir, err := os.MkdirTemp("", "pcs-bench")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	os.Setenv("BAIDUPCS_GO_CONFIG_DIR", dir)
	os.Setenv("HOME", "/home/benchmark")
	batch := []string{"sumfile"}
	for i := 0; i < 64; i++ {
		path := filepath.Join(dir, fmt.Sprintf("%03d.bin", i))
		if err := os.WriteFile(path, make([]byte, 4096), 0600); err != nil {
			panic(err)
		}
		batch = append(batch, path)
	}
	bins := os.Args[1:]
	fmt.Println("binary,case,sample,ns,peak_kib")
	for _, tc := range []struct {
		name string
		args []string
	}{{"version", []string{"--version"}}, {"help", []string{"help"}}, {"download_help", []string{"help", "download"}}, {"config", []string{"config"}}, {"sum64", batch}} {
		for i := -3; i < 31; i++ {
			for j := range bins {
				bin := bins[(i+3+j)%len(bins)]
				cmd := exec.Command(bin, tc.args...)
				cmd.Stderr = os.Stderr
				start := time.Now()
				if err := cmd.Run(); err != nil {
					panic(err)
				}
				elapsed := time.Since(start)
				if i >= 0 {
					fmt.Printf("%s,%s,%d,%d,%d\n", filepath.Base(filepath.Dir(bin)), tc.name, i, elapsed.Nanoseconds(), cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss)
				}
			}
		}
	}
}
