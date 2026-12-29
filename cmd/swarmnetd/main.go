// Command swarmnetd runs the auction coordinator over mTLS.
//
// Dev mode only: it mints an ephemeral CA and server SVID in memory and
// writes the CA PEM next to the binary so clients can trust the server.
// Production deployments must load a real CA + SVID (e.g. via SPIRE) — the
// DevCA path exists to make the transport runnable without infrastructure.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
	"github.com/creova-gif/swarmnet/pkg/console"
	"github.com/creova-gif/swarmnet/pkg/federation"
	"github.com/creova-gif/swarmnet/pkg/transport"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8443", "listen address")
	caOut := flag.String("ca-out", "ca.pem", "where to write the dev CA PEM")
	keyOut := flag.String("ca-key-out", "", "dev only: also write the CA private key PEM so agents can self-issue SVIDs")
	caIn := flag.String("ca", "", "dev only: load an existing CA cert PEM instead of minting (pair with -ca-key for shared-CA federation)")
	caKeyIn := flag.String("ca-key", "", "dev only: CA private key PEM matching -ca")
	spireSocket := flag.String("spire-socket", "", "SPIRE agent workload API socket (e.g. /tmp/spire-agent/public/api.sock): issue+rotate SVIDs via SPIRE instead of the dev CA")
	spiffeID := flag.String("spiffe", "spiffe://swarmnet/coordinator", "this coordinator's SPIFFE ID")
	peers := flag.String("peers", "", "federated peers as spiffe@addr pairs, comma-separated (e.g. spiffe://swarmnet/coordinator-b@127.0.0.1:8444); outbound targets also authorized inbound")
	acceptPeers := flag.String("accept-peers", "", "additional SPIFFE IDs authorized as federated peers for inbound ops only (relay, rep, peers) — never dialed, comma-separated")
	negTTL := flag.Duration("neg-ttl", 0, "negotiation time-to-live: open negotiations expire after this (0 = never); swept every 30s")
	maxNeg := flag.Int("max-neg", 0, "concurrent live negotiation cap (open or agreed); 0 = unlimited")
	maxNegParties := flag.Int("max-neg-parties", 8, "counterparty cap per multi-party negotiation (neg-mopen)")
	maxAgents := flag.Int("max-agents", 0, "registered agent cap; 0 = unlimited")
	maxOpen := flag.Int("max-open", 0, "concurrent open auction cap; 0 = unlimited")
	maxBids := flag.Int("max-bids", 256, "per-auction bidder cap")
	auctionTTL := flag.Duration("auction-ttl", 0, "auction time-to-live: open auctions expire after this (0 = never); swept every 30s")
	peerInterval := flag.Duration("peer-interval", 30*time.Second, "federation push interval (bid relay + reputation snapshot + peer gossip)")
	admins := flag.String("admins", "", "admin SPIFFE IDs allowed to open/close any auction, comma-separated")
	trustDomain := flag.String("trust-domain", "", "restrict registration to this SPIFFE trust domain (empty = accept any)")
	rateOps := flag.Int("rate-ops", 100, "per-agent op limit per window")
	auditPath := flag.String("audit", "", "audit log file: replayed at boot, appended per event (durable audit trail)")
	opsAddr := flag.String("ops", "", "ops HTTP address for /healthz and /status (e.g. :9091); empty = disabled")
	consoleAddr := flag.String("console", "", "console HTTP address for the live dashboard (e.g. :9090); empty = disabled")
	flag.Parse()

	var srvCfg *tls.Config
	var dialCfg *tls.Config
	var spire *transport.SPIRESource
	if *spireSocket != "" {
		var err error
		spire, err = transport.NewSPIRESource(context.Background(), *spireSocket)
		if err != nil {
			log.Fatal(err)
		}
		defer spire.Close()
		issued, err := spire.SPIFFEID()
		if err != nil {
			log.Fatal(err)
		}
		if *spiffeID == "" || *spiffeID == "spiffe://swarmnet/coordinator" {
			spiffeID = &issued
		} else if *spiffeID != issued {
			log.Fatalf("-spiffe %s does not match the SPIRE-issued SVID %s", *spiffeID, issued)
		}
		srvCfg = spire.ServerTLSConfig()
		dialCfg = spire.ClientTLSConfig()
		fmt.Printf("SPIRE: serving as %s\n", *spiffeID)
	}

	var ca *transport.DevCA
	if spire == nil && *caIn != "" {
		certPEM, err := os.ReadFile(*caIn)
		if err != nil {
			log.Fatal(err)
		}
		keyPEM, err := os.ReadFile(*caKeyIn)
		if err != nil {
			log.Fatal(err)
		}
		ca, err = transport.LoadDevCA(certPEM, keyPEM)
		if err != nil {
			log.Fatal(err)
		}
	} else if spire == nil {
		var err error
		ca, err = transport.NewDevCA()
		if err != nil {
			log.Fatal(err)
		}
	}
	var cert tls.Certificate
	if spire == nil {
		var err error
		cert, err = ca.Issue(*spiffeID, "localhost", "swarmnet.test")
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
		srvCfg = transport.ServerConfig(ca.Pool, cert)
		dialCfg = &tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      ca.Pool,
			ServerName:   "swarmnet.test",
		}
	}

	alog := audit.New()
	var auditFile *os.File
	if *auditPath != "" {
		f, err := os.OpenFile(*auditPath, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			log.Fatal(err)
		}
		auditFile = f
		loaded, err := audit.Load(f)
		if err != nil {
			log.Fatalf("audit: %v", err)
		}
		if loaded.Len() > 0 {
			alog = loaded
			fmt.Printf("replayed %d audit events from %s\n", loaded.Len(), *auditPath)
		}
		alog.Sink(syncWriter{f})
	}

	// peerSet is the outbound federation dial set: -peers seeds plus
	// targets discovered by gossip. relayAuth is the inbound allowlist:
	// outbound peers plus any -accept-peers identities.
	peerSet := federation.NewPeerSet(*spiffeID)
	var peerSPIFFEs []string
	if *peers != "" {
		for _, p := range strings.Split(*peers, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			id, _, ok := strings.Cut(p, "@")
			if !ok {
				log.Fatalf("peers: %q is not spiffe@addr", p)
			}
			peerSet.Add(p)
			peerSPIFFEs = append(peerSPIFFEs, id)
		}
	}
	if *acceptPeers != "" {
		for _, id := range strings.Split(*acceptPeers, ",") {
			if id = strings.TrimSpace(id); id != "" {
				peerSPIFFEs = append(peerSPIFFEs, id)
			}
		}
	}

	var adminIDs []string
	if *admins != "" {
		for _, a := range strings.Split(*admins, ",") {
			if a = strings.TrimSpace(a); a != "" {
				adminIDs = append(adminIDs, a)
			}
		}
	}

	coord := auction.NewCoordinator(
		alog,
		auction.WithRateLimit(*rateOps, time.Minute),
		auction.WithReputation(0.2, 0.2),
		auction.WithReputationRecovery(0.01),
		auction.WithMaxBidsPerAuction(*maxBids),
		auction.WithMaxOpenAuctions(*maxOpen),
		auction.WithFederatedPeers(peerSPIFFEs...),
		auction.WithAdmins(adminIDs...),
		auction.WithTrustDomain(*trustDomain),
		auction.WithNegTTL(*negTTL),
		auction.WithMaxOpenNegotiations(*maxNeg),
		auction.WithMaxNegParties(*maxNegParties),
		auction.WithMaxAgents(*maxAgents),
		auction.WithAuctionTTL(*auctionTTL),
	)
	if alog.Len() > 0 {
		if err := coord.Restore(alog); err != nil {
			log.Fatalf("audit restore: %v", err)
		}
		fmt.Printf("restored coordinator state (%d agents)\n", len(coord.Status().Agents))
	}
	srv := transport.NewServerTLS(coord, srvCfg)
	srv.SnapshotHandler = federation.SnapshotHandler(coord)
	srv.PeersHandler = federation.PeerListHandler(coord.IsPeer, peerSet)
	// Cross-coordinator negotiation courier: local agents lodge signed
	// offers for remotely hosted negotiations (neg-out) and pull remote
	// negotiation state (neg-pull). The host is resolved from the
	// discovered/configured peer set and its SVID is pinned by DialExpect.
	srv.NegOutHandler = func(host string, e auction.NegOfferEntry) error {
		addr, ok := peerSet.AddrOf(host)
		if !ok {
			return fmt.Errorf("unknown negotiation host %s", host)
		}
		cli, err := transport.DialExpect(addr, host, dialCfg)
		if err != nil {
			return err
		}
		defer cli.CloseConn()
		return cli.RelayOffer(e)
	}
	srv.NegPullHandler = func(host, neg string) (*auction.NegotiationInfo, error) {
		addr, ok := peerSet.AddrOf(host)
		if !ok {
			return nil, fmt.Errorf("unknown negotiation host %s", host)
		}
		cli, err := transport.DialExpect(addr, host, dialCfg)
		if err != nil {
			return nil, err
		}
		defer cli.CloseConn()
		st, err := cli.Status()
		if err != nil {
			return nil, err
		}
		for i := range st.Negotiations {
			if st.Negotiations[i].ID == neg {
				return &st.Negotiations[i], nil
			}
		}
		return nil, auction.ErrNegNotOpen
	}

	if len(peerSet.List()) > 0 {
		_, coordKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatal(err)
		}
		go federate(coord, dialCfg, *spiffeID, coordKey, peerSet, *peerInterval)
		fmt.Printf("federating with %d peer(s) every %s\n", len(peerSet.List()), *peerInterval)
	}

	if *negTTL > 0 || *auctionTTL > 0 {
		go func() {
			for range time.Tick(30 * time.Second) {
				if n := coord.SweepNegotiations(); n > 0 {
					log.Printf("expired %d negotiation(s)", n)
				}
				if n := coord.SweepAuctions(); n > 0 {
					log.Printf("expired %d auction(s)", n)
				}
			}
		}()
	}

	if *opsAddr != "" {
		mux := http.NewServeMux()
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintln(w, "ok")
		})
		mux.HandleFunc("/status", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(coord.Status())
		})
		go func() {
			if err := http.ListenAndServe(*opsAddr, mux); err != nil {
				log.Printf("ops listener: %v", err)
			}
		}()
		fmt.Printf("ops endpoints on %s (/healthz, /status)\n", *opsAddr)
	}

	if *consoleAddr != "" {
		go func() {
			if err := http.ListenAndServe(*consoleAddr, console.Handler(coord, alog)); err != nil {
				log.Printf("console listener: %v", err)
			}
		}()
		fmt.Printf("console on http://%s\n", *consoleAddr)
	}

	ln, err := tls.Listen("tcp", *addr, srv.Config())
	if err != nil {
		log.Fatal(err)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		ln.Close()
	}()

	if spire != nil {
		fmt.Printf("swarmnetd listening on %s (SVIDs via SPIRE)\n", *addr)
	} else {
		abs, _ := filepath.Abs(*caOut)
		fmt.Printf("swarmnetd listening on %s (dev CA written to %s)\n", *addr, abs)
	}
	if err := srv.Serve(ln); err != nil {
		log.Fatal(err)
	}
	if auditFile != nil {
		auditFile.Close()
	}
	if err := alog.Err(); err != nil {
		log.Printf("audit sink: %v", err)
	}
}

// federate periodically pushes this coordinator's open-auction bids and
// reputation snapshot to each peer in the set, then asks the peer for its
// own targets — gossiping discovered coordinators into the outbound set.
// Best-effort: a peer being down or refusing is logged and retried next
// interval. Discovered peers are outbound targets only; inbound relay
// authorization always stays operator-configured.
func federate(coord *auction.Coordinator, dialCfg *tls.Config,
	selfSPIFFE string, coordKey ed25519.PrivateKey, peerSet *federation.PeerSet, interval time.Duration) {
	tick := func() {
		for _, p := range peerSet.List() {
			id, addr, _ := strings.Cut(p, "@")
			cli, err := transport.DialExpect(addr, id, dialCfg)
			if err != nil {
				log.Printf("federation %s: dial: %v", addr, err)
				continue
			}
			for _, a := range coord.Status().Auctions {
				if a.Closed {
					continue
				}
				if n, err := federation.RelayAuction(cli, coord, a.ID); err != nil {
					log.Printf("federation %s: relay %s (%d sent): %v", addr, a.ID, n, err)
				}
			}
			if err := federation.PushSnapshot(cli, coord, selfSPIFFE, coordKey); err != nil {
				log.Printf("federation %s: snapshot: %v", addr, err)
			}
			if specs, err := cli.Peers(); err != nil {
				log.Printf("federation %s: peers: %v", addr, err)
			} else if n := peerSet.Merge(specs); n > 0 {
				log.Printf("federation %s: discovered %d new peer(s)", addr, n)
			}
			cli.CloseConn()
		}
	}
	tick()
	for range time.Tick(interval) {
		tick()
	}
}

// syncWriter fsyncs each write so audit events survive a crash.
type syncWriter struct{ f *os.File }

func (w syncWriter) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if err == nil {
		err = w.f.Sync()
	}
	return n, err
}
