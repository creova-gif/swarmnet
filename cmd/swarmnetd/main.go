// Command swarmnetd runs the auction coordinator over mTLS.
//
// Dev mode only: it mints an ephemeral CA and server SVID in memory and
// writes the CA PEM next to the binary so clients can trust the server.
// Production deployments must load a real CA + SVID (e.g. via SPIRE) — the
// DevCA path exists to make the transport runnable without infrastructure.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/transport"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8443", "listen address")
	caOut := flag.String("ca-out", "ca.pem", "where to write the dev CA PEM")
	keyOut := flag.String("ca-key-out", "", "dev only: also write the CA private key PEM so agents can self-issue SVIDs")
	rateOps := flag.Int("rate-ops", 100, "per-agent op limit per window")
	flag.Parse()

	ca, err := transport.NewDevCA()
	if err != nil {
		log.Fatal(err)
	}
	cert, err := ca.Issue("spiffe://swarmnet/coordinator", "localhost", "swarmnet.test")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*caOut, ca.CertPEM(), 0o600); err != nil {
		log.Fatal(err)
	}
	if *keyOut != "" {
		kp, err := ca.KeyPEM()
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(*keyOut, kp, 0o600); err != nil {
			log.Fatal(err)
		}
		fmt.Fprintln(os.Stderr, "warning: dev CA key written — anyone holding it can mint SVIDs; dev use only")
	}

	coord := auction.NewCoordinator(
		audit.New(),
		auction.WithRateLimit(*rateOps, time.Minute),
		auction.WithReputation(0.2, 0.2),
		auction.WithReputationRecovery(0.01),
		auction.WithMaxBidsPerAuction(256),
	)
	srv := transport.NewServer(coord, ca.Pool, cert)
	abs, _ := filepath.Abs(*caOut)
	fmt.Printf("swarmnetd listening on %s (dev CA written to %s)\n", *addr, abs)
	log.Fatal(srv.ListenAndServe(*addr))
}
