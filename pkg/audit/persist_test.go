package audit

import (
	"bytes"
	"testing"
)

func TestPersistRoundTrip(t *testing.T) {
	l := New()
	var buf bytes.Buffer
	l.Sink(&buf)
	l.Append("register", []byte("a"))
	l.Append("commit", []byte("b"))
	l.Append("reveal", []byte("c"))

	if err := l.Err(); err != nil {
		t.Fatal(err)
	}
	got, err := Load(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Len() != 3 {
		t.Fatalf("loaded %d events, want 3", got.Len())
	}
	// Appending to the loaded log must continue the chain.
	got.Append("result", []byte("d"))
	if err := got.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRejectsTampering(t *testing.T) {
	l := New()
	var buf bytes.Buffer
	l.Sink(&buf)
	l.Append("commit", []byte("x"))
	l.Append("reveal", []byte("y"))

	b := buf.Bytes()
	b[len(b)-3] ^= 0xff // corrupt the last record's hash hex
	if _, err := Load(bytes.NewReader(b)); err == nil {
		t.Fatal("expected chain verification failure on tampered log")
	}
}
