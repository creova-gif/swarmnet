package audit

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

var ErrSinkFailed = errors.New("audit: sink write failed")

// record is the on-disk form of an Event (JSONL, one per line).
type record struct {
	Seq     uint64 `json:"seq"`
	Type    string `json:"type"`
	Payload []byte `json:"payload"`
	Prev    string `json:"prev"`
	Hash    string `json:"hash"`
}

func encode(ev Event) []byte {
	b, _ := json.Marshal(record{
		Seq:     ev.Seq,
		Type:    ev.Type,
		Payload: ev.Payload,
		Prev:    hex.EncodeToString(ev.Prev[:]),
		Hash:    hex.EncodeToString(ev.Hash[:]),
	})
	return append(b, '\n')
}

// Sink attaches a writer (typically a buffered file) so every subsequent
// Append is persisted. A write failure is latched in Err(). Attach before the
// first Append: Load expects a complete chain from genesis.
func (l *Log) Sink(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sink = w
}

// Err reports a latched sink write failure, if any.
func (l *Log) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sinkErr
}

// Load replays a JSONL event stream into a Log, verifying the hash chain.
// A log created this way appends seamlessly onto the loaded head.
func Load(r io.Reader) (*Log, error) {
	l := New()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec record
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("audit: decode record: %w", err)
		}
		prev, err := hex.DecodeString(rec.Prev)
		if err != nil {
			return nil, fmt.Errorf("audit: decode prev: %w", err)
		}
		hash, err := hex.DecodeString(rec.Hash)
		if err != nil {
			return nil, fmt.Errorf("audit: decode hash: %w", err)
		}
		if len(prev) != 32 || len(hash) != 32 {
			return nil, ErrChainBroken
		}
		ev := Event{Seq: rec.Seq, Type: rec.Type, Payload: rec.Payload}
		copy(ev.Prev[:], prev)
		copy(ev.Hash[:], hash)
		l.events = append(l.events, ev)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := l.Verify(); err != nil {
		return nil, err
	}
	if len(l.events) > 0 {
		l.head = l.events[len(l.events)-1].Hash
	}
	return l, nil
}
