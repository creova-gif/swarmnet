package audit

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"sync"
)

var ErrChainBroken = errors.New("audit: hash chain broken")

type Event struct {
	Seq     uint64
	Type    string
	Payload []byte
	Prev    [32]byte
	Hash    [32]byte
}

type Log struct {
	mu      sync.Mutex
	events  []Event
	head    [32]byte
	sink    io.Writer
	sinkErr error
}

func New() *Log { return &Log{} }

func (l *Log) Append(typ string, payload []byte) Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	buf := make([]byte, 0, 32+len(typ)+len(payload))
	buf = append(buf, l.head[:]...)
	buf = append(buf, typ...)
	sum := sha256.Sum256(append(buf, payload...))
	ev := Event{
		Seq:     uint64(len(l.events)),
		Type:    typ,
		Payload: append([]byte{}, payload...),
		Prev:    l.head,
		Hash:    sum,
	}
	l.events = append(l.events, ev)
	l.head = sum
	if l.sink != nil && l.sinkErr == nil {
		if _, err := l.sink.Write(encode(ev)); err != nil {
			l.sinkErr = fmt.Errorf("%w: %v", ErrSinkFailed, err)
		}
	}
	return ev
}

func (l *Log) Verify() error {
	var prev [32]byte
	for _, ev := range l.events {
		if ev.Prev != prev {
			return ErrChainBroken
		}
		buf := make([]byte, 0, 32+len(ev.Type)+len(ev.Payload))
		buf = append(buf, prev[:]...)
		buf = append(buf, ev.Type...)
		buf = append(buf, ev.Payload...)
		if sha256.Sum256(buf) != ev.Hash {
			return ErrChainBroken
		}
		prev = ev.Hash
	}
	return nil
}

func (l *Log) Len() int { return len(l.events) }

// Events returns the logged events in order, for replay and reconstruction.
func (l *Log) Events() []Event { return l.events }
