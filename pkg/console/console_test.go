package console

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

func TestConsoleEndpoints(t *testing.T) {
	l := audit.New()
	c := auction.NewCoordinator(l)
	srv := httptest.NewServer(Handler(c, l))
	defer srv.Close()

	res, err := srv.Client().Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("/ status %d", res.StatusCode)
	}

	res, err = srv.Client().Get(srv.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	var st auction.Status
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	res, err = srv.Client().Get(srv.URL + "/api/audit?n=5")
	if err != nil {
		t.Fatal(err)
	}
	var evs []map[string]any
	if err := json.NewDecoder(res.Body).Decode(&evs); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	res, err = srv.Client().Get(srv.URL + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatalf("/nope status %d, want 404", res.StatusCode)
	}
}
