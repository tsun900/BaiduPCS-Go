package getip

import (
	"github.com/qjfoidnh/BaiduPCS-Go/requester"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fixture string

func (f fixture) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(f)))}, nil
}

func TestGetIP(t *testing.T) {
	c := requester.NewHTTPClient()
	c.Transport = fixture("192.0.2.1")
	if ip, err := IPInfoByClient(c); ip != "192.0.2.1" || err != nil {
		t.Fatal(ip, err)
	}
	c.Transport = fixture(`{"result":"2001:db8::1"}`)
	if ip, err := IPInfoFromNeteaseByClient(c); ip != "2001:db8::1" || err != nil {
		t.Fatal(ip, err)
	}
	c.Transport = fixture("bad")
	if _, err := IPInfoByClient(c); err != ErrParseIP {
		t.Fatal(err)
	}
}
