// Package console serves the live coordinator dashboard: an embedded
// single-page UI plus read-only JSON APIs over coordinator state and the
// audit log. Stdlib only, no auth — bind to localhost or front it with a
// proxy in production.
package console

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

//go:embed index.html
var page []byte

// Handler serves the dashboard and its APIs:
//
//	GET /            embedded single-page console
//	GET /api/status  coordinator Status snapshot
//	GET /api/audit   audit events (tail ?n=, default 200)
func Handler(coord *auction.Coordinator, alog *audit.Log) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(coord.Status())
	})
	mux.HandleFunc("/api/audit", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n <= 0 || n > 5000 {
			n = 200
		}
		evs := alog.Events()
		if len(evs) > n {
			evs = evs[len(evs)-n:]
		}
		type evt struct {
			Seq     uint64 `json:"seq"`
			Type    string `json:"type"`
			Payload any    `json:"payload"`
			Hash    string `json:"hash"`
		}
		out := make([]evt, 0, len(evs))
		for _, ev := range evs {
			var payload any
			if json.Unmarshal(ev.Payload, &payload) != nil {
				// non-JSON payloads (open/commit/result records) go out as text
				payload = fmt.Sprintf("%q", ev.Payload)
			}
			out = append(out, evt{
				Seq:     ev.Seq,
				Type:    ev.Type,
				Payload: payload,
				Hash:    hex.EncodeToString(ev.Hash[:8]),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
	return mux
}
