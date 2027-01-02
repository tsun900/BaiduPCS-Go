package baidupcs

import (
	"slices"
	"testing"
)

func TestUploadHostOrder(t *testing.T) {
	info := PCSInfo{Servers: []*PCSServer{nil,
		{ServerAddr: "https://c10.pcs.baidu.com"},
		{ServerAddr: "http://c9.pcs.baidu.com"},
		{ServerAddr: "https://c.pcs.baidu.com"},
		{ServerAddr: "https://c2.pcs.baidu.com"},
		{ServerAddr: "http://C10.pcs.baidu.com"},
		{ServerAddr: "https://d-test.baidupcs.com/path"},
		{ServerAddr: "https://badbaidu.com"},
		{ServerAddr: "https://pcs.baidu.com.example.org"},
		{ServerAddr: "https://name@c3.pcs.baidu.com"},
		{ServerAddr: "file://c4.pcs.baidu.com"},
		{ServerAddr: ""},
	}}
	want := []string{"c10.pcs.baidu.com", "c9.pcs.baidu.com", "c.pcs.baidu.com", "c2.pcs.baidu.com", "d-test.baidupcs.com"}
	if got := info.uploadHosts(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	info = PCSInfo{Server: []string{"pcs.baidu.com", "pcs.baidu.com", "https://c.pcs.baidu.com"}}
	if got := info.uploadHosts(); !slices.Equal(got, []string{"pcs.baidu.com", "c.pcs.baidu.com"}) {
		t.Fatal(got)
	}
}

func TestUploadFixedAddress(t *testing.T) {
	pcs := NewPCS(1, "")
	pcs.SetStaticPCSAddr(true)
	if err, hosts := pcs.CopyPCS().UploadHosts(); err != nil || len(hosts) != 0 {
		t.Fatal(err, hosts)
	}
}
