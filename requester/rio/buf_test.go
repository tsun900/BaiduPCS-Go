package rio

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestBufferBoundaries(t *testing.T) {
	b := NewBuffer([]byte("data"))
	if n, err := b.WriteAt([]byte("1234"), 2); n != 2 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(n, err)
	}
	if n, err := b.ReadAt(make([]byte, 4), 3); n != 1 || !errors.Is(err, io.EOF) {
		t.Fatal(n, err)
	}
	if _, err := b.ReadAt(nil, -1); err == nil {
		t.Fatal("negative offset")
	}
	r := MultiReaderLen(nil, strings.NewReader("abc"), nil)
	if r.Len() != 3 {
		t.Fatal(r.Len())
	}
}
