// Command agent is a swarmnet client: it self-issues a dev SVID, connects
// to a swarmnetd coordinator over mTLS, and runs protocol ops.
//
// Dev only: SVID issuance requires the coordinator's dev CA key (see
// swarmnetd -ca-key-out). Production agents hold SPIRE-issued SVIDs.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"flag"
	"log"
	"os"
	"strings"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/transport"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8443", "coordinator address")
	caCert := flag.String("ca-cert", "ca.pem", "dev CA cert PEM")
	caKey := flag.String("ca-key", "", "dev CA key PEM (for self-issuing the SVID)")
	serverName := flag.String("server-name", "swarmnet.test", "TLS server name")
	spireSocket := flag.String("spire-socket", "", "SPIRE agent workload API socket: use the SPIRE-issued SVID instead of self-issuing from -ca-key")
	spiffe := flag.String("spiffe", "", "agent SPIFFE ID, e.g. spiffe://swarmnet/agent-0 (required)")
	agent := flag.String("agent", "", "agent ID (required)")
	capability := flag.String("capability", "bid", "advertised capability")
	keyFile := flag.String("key", "", "agent signing key PEM; generated+persisted on first use (required for bid after register)")
	op := flag.String("op", "register", "register|open|cancel|bid|settle|status|grant-peer|revoke-peer|neg-open|neg-mopen|neg-offer|neg-accept|neg-decline|neg-settle|neg-dispute|neg-fulfill|neg-chain|neg-out|neg-pull")
	peerID := flag.String("peer", "", "peer coordinator SPIFFE ID (grant-peer/revoke-peer)")
	auction := flag.String("auction", "task-1", "auction ID")
	price := flag.Float64("price", 10, "bid price")
	neg := flag.String("neg", "neg-1", "negotiation ID (neg-* ops)")
	counter := flag.String("counter", "", "counterparty agent ID (neg-open)")
	terms := flag.String("terms", "", "offer terms, free-form (neg-offer)")
	reason := flag.String("reason", "", "contestation reason (neg-dispute)")
	host := flag.String("host", "", "hosting coordinator SPIFFE ID (neg-out/neg-pull)")
	ttlFlag := flag.Duration("ttl", 0, "per-object TTL override (open/neg-open)")
	round := flag.Int("round", 0, "offer round, coordinator-assigned sequence (neg-offer)")
	parties := flag.String("parties", "", "comma-separated counterparty agent/SPIFFE IDs, offer order (neg-mopen)")
	hashFlag := flag.String("hash", "", "deliverable digest, 64 hex chars (neg-fulfill)")
	uri := flag.String("uri", "", "optional deliverable locator (neg-fulfill)")
	flag.Parse()
	if *agent == "" {
		log.Fatal("-agent is required")
	}

	var cl *transport.Client
	if *spireSocket != "" {
		src, err := transport.NewSPIRESource(context.Background(), *spireSocket)
		if err != nil {
			log.Fatal(err)
		}
		defer src.Close()
		issued, err := src.SPIFFEID()
		if err != nil {
			log.Fatal(err)
		}
		if *spiffe == "" {
			*spiffe = issued
		} else if *spiffe != issued {
			log.Fatalf("-spiffe %s does not match the SPIRE-issued SVID %s", *spiffe, issued)
		}
		cl, err = transport.Dial(*addr, src.ClientTLSConfig())
		if err != nil {
			log.Fatal(err)
		}
	} else {
		if *spiffe == "" {
			log.Fatal("-spiffe is required (or use -spire-socket)")
		}
		certPEM, err := os.ReadFile(*caCert)
		if err != nil {
			log.Fatal(err)
		}
		keyPEM, err := os.ReadFile(*caKey)
		if err != nil {
			log.Fatalf("dev mode needs -ca-key (%v)", err)
		}
		ca, err := transport.LoadDevCA(certPEM, keyPEM)
		if err != nil {
			log.Fatal(err)
		}
		cert, err := ca.Issue(*spiffe)
		if err != nil {
			log.Fatal(err)
		}
		cl, err = transport.Dial(*addr, transport.ClientConfig(ca.Pool, cert, *serverName))
		if err != nil {
			log.Fatal(err)
		}
	}
	defer cl.CloseConn()

	priv := signingKey(*keyFile)
	card := a2a.CapabilityCard{
		AgentID:      *agent,
		SPIFFEID:     *spiffe,
		Capabilities: []string{*capability},
		CostPerTask:  *price,
	}
	card.Sign(priv)

	out := map[string]any{"op": *op}
	switch *op {
	case "register":
		peer, err := cl.Register(card)
		if err != nil {
			log.Fatal(err)
		}
		out["peer"] = peer
	case "open":
		if err := cl.OpenTTL(*auction, *capability, *ttlFlag); err != nil {
			log.Fatal(err)
		}
		out["auction"] = *auction
	case "bid":
		bid := &a2a.TaskBid{AuctionID: *auction, AgentID: *agent, Price: *price}
		if _, err := rand.Read(bid.Nonce[:]); err != nil {
			log.Fatal(err)
		}
		bid.Sign(priv)
		if err := cl.Commit(*auction, *agent, bid.Commitment()); err != nil {
			log.Fatal(err)
		}
		if err := cl.Reveal(bid); err != nil {
			log.Fatal(err)
		}
		out["auction"] = *auction
		out["price"] = *price
	case "cancel":
		if err := cl.Cancel(*auction); err != nil {
			log.Fatal(err)
		}
		out["auction"] = *auction
	case "settle":
		res, err := cl.Settle(*auction)
		if err != nil {
			log.Fatal(err)
		}
		out["result"] = res
	case "status":
		st, err := cl.Status()
		if err != nil {
			log.Fatal(err)
		}
		out["status"] = st
	case "grant-peer":
		if err := cl.GrantPeer(*peerID); err != nil {
			log.Fatal(err)
		}
		out["peer"] = *peerID
	case "revoke-peer":
		if err := cl.RevokePeer(*peerID); err != nil {
			log.Fatal(err)
		}
		out["peer"] = *peerID
	case "neg-open":
		if err := cl.OpenNegotiationTTL(*neg, *counter, *capability, *ttlFlag); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
	case "neg-mopen":
		rs := strings.Split(*parties, ",")
		if err := cl.OpenNegotiationMulti(*neg, rs, *capability, *ttlFlag); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
		out["parties"] = rs
	case "neg-offer":
		o := &a2a.Offer{
			NegotiationID: *neg,
			Round:         *round,
			AgentID:       *agent,
			Price:         *price,
			Terms:         *terms,
		}
		o.Sign(priv)
		if err := cl.Offer(o); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
		out["round"] = *round
		out["price"] = *price
	case "neg-accept":
		ag, err := cl.Accept(*neg)
		if err != nil {
			log.Fatal(err)
		}
		out["agreement"] = ag
	case "neg-decline":
		if err := cl.Decline(*neg); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
	case "neg-settle":
		att := &a2a.Attestation{NegotiationID: *neg, Peer: *spiffe}
		att.Sign(priv)
		if err := cl.SettleNegotiation(*neg, att); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
	case "neg-dispute":
		if err := cl.DisputeNegotiation(*neg, *reason); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
	case "neg-fulfill":
		h, err := hex.DecodeString(*hashFlag)
		if err != nil || len(h) != 32 {
			log.Fatalf("-hash must be a 32-byte hex digest (%v)", err)
		}
		f := &a2a.Fulfillment{NegotiationID: *neg, Peer: *spiffe, URI: *uri}
		copy(f.Hash[:], h)
		f.Sign(priv)
		if err := cl.FulfillNegotiation(*neg, f); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
		out["hash"] = *hashFlag
	case "neg-chain":
		if err := cl.ChainNegotiation(*neg, *auction); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
		out["auction"] = *auction
	case "neg-out":
		o := &a2a.Offer{
			NegotiationID: *neg,
			Round:         *round,
			AgentID:       *agent,
			Price:         *price,
			Terms:         *terms,
		}
		o.Sign(priv)
		if err := cl.OutboundOffer(*host, o); err != nil {
			log.Fatal(err)
		}
		out["neg"] = *neg
		out["host"] = *host
	case "neg-pull":
		info, err := cl.PullNegotiation(*host, *neg)
		if err != nil {
			log.Fatal(err)
		}
		out["negotiation"] = info
	default:
		log.Fatalf("unknown op %q", *op)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		log.Fatal(err)
	}
}

// signingKey loads the agent's persistent ed25519 key, generating and
// storing it on first use. Identity must survive across invocations or
// later signed messages will not match the registered card.
func signingKey(path string) ed25519.PrivateKey {
	if path == "" {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatal(err)
		}
		return priv
	}
	if der, err := os.ReadFile(path); err == nil {
		b, _ := pem.Decode(der)
		key, err := x509.ParsePKCS8PrivateKey(b.Bytes)
		if err != nil {
			log.Fatalf("parse %s: %v", path, err)
		}
		return key.(ed25519.PrivateKey)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		log.Fatal(err)
	}
	return priv
}
