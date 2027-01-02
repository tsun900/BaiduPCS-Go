package pcsupload

import (
	"context"
	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestLateFailureDoesNotSkipNextRoute(t *testing.T) {
	p := baidupcs.NewPCS(1, "")
	p.SetPCSAddr("c10.pcs.baidu.com")
	u := &PCSUpload{pcs: p, remaining: []string{"c9.pcs.baidu.com"}, origin: "pcs.baidu.com"}
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() { defer wg.Done(); u.advanceRoute("c10.pcs.baidu.com") }()
	}
	wg.Wait()
	if got := p.GetPCSAddr(); got != "c9.pcs.baidu.com" {
		t.Fatal(got)
	}
	u.advanceRoute("c9.pcs.baidu.com")
	if got := p.GetPCSAddr(); got != "pcs.baidu.com" {
		t.Fatal(got)
	}
}

func TestPeriodicRotationKeepsFallbackInReserve(t *testing.T) {
	p := baidupcs.NewPCS(1, "")
	p.SetPCSAddr("c10.pcs.baidu.com")
	u := &PCSUpload{pcs: p, remaining: []string{"c9.pcs.baidu.com"}, origin: "pcs.baidu.com"}
	for i := 1; i <= 6; i++ {
		old := p.GetPCSAddr()
		u.rotateRoute(i*pcsPeriod - 1)
		if p.GetPCSAddr() != old {
			t.Fatal("last part of a group changed hosts")
		}
		u.rotateRoute(i * pcsPeriod)
		u.rotateRoute(i * pcsPeriod)
		want := "c10.pcs.baidu.com"
		if i%2 == 1 {
			want = "c9.pcs.baidu.com"
		}
		if p.GetPCSAddr() != want {
			t.Fatal(i, p.GetPCSAddr())
		}
	}
	u.advanceRoute("c10.pcs.baidu.com")
	u.advanceRoute("c9.pcs.baidu.com")
	if p.GetPCSAddr() != "pcs.baidu.com" {
		t.Fatal(p.GetPCSAddr())
	}
}

type routeTransport func(*http.Request) (*http.Response, error)

func (f routeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestServerErrorUsesNextAdvertisedHost(t *testing.T) {
	p := baidupcs.NewPCS(1, "")
	p.SetHTTPS(true)
	p.SetPCSAddr("pcs.baidu.com")
	p.GetClient().Transport = routeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("method") != "locateupload" {
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"servers":[{"server":"https://c10.pcs.baidu.com"},{"server":"https://c9.pcs.baidu.com"}]}`))}, nil
	})
	u := &PCSUpload{pcs: p}
	origin, err := u.Precreate()
	if err != nil || origin != "pcs.baidu.com" {
		t.Fatal(origin, err)
	}
	var hosts []string
	u.uploadClient(nil).Transport = routeTransport(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		if r.Body != nil {
			r.Body.Close()
		}
		if len(hosts) == 1 {
			return &http.Response{StatusCode: 500, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"md5":"saved"}`))}, nil
	})
	if _, e := u.TmpFile(context.Background(), "upload", "/test", 0, 0, EmptyReaderLen64{}); e == nil {
		t.Fatal("accepted server error")
	}
	if sum, e := u.TmpFile(context.Background(), "upload", "/test", 0, 0, EmptyReaderLen64{}); e != nil || sum != "saved" {
		t.Fatal(sum, e)
	}
	if !slices.Equal(hosts, []string{"c10.pcs.baidu.com", "c9.pcs.baidu.com"}) {
		t.Fatal(hosts)
	}
}
