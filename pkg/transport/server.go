package transport

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
)

// Server exposes a coordinator to agents over mutually-authenticated TLS.
// Protocol: newline-delimited JSON requests, one JSON reply each.
type Server struct {
	Coord *auction.Coordinator
	cfg   *tls.Config
	// SnapshotHandler, when set, verifies and ingests a federated reputation
	// snapshot pushed with the "rep" op. The peer's SPIFFE ID is passed
	// mTLS-authenticated — implementations must bind it to the snapshot's
	// claimed coordinator identity.
	SnapshotHandler func(peer string, raw []byte) error
	// PeersHandler, when set, answers the "peers" op with this
	// coordinator's advertised federation targets. The peer's SPIFFE ID is
	// passed mTLS-authenticated — implementations must authorize the
	// caller (peer lists are coordinator-to-coordinator information).
	PeersHandler func(peer string) ([]string, error)
	// NegOutHandler, when set, forwards a locally verified negotiation
	// offer to the coordinator hosting it (host SPIFFE). Nil → neg-out
	// is unsupported.
	NegOutHandler func(host string, e auction.NegOfferEntry) error
	// NegPullHandler, when set, fetches one negotiation's public state
	// from the hosting coordinator (host SPIFFE). Nil → neg-pull is
	// unsupported.
	NegPullHandler func(host, neg string) (*auction.NegotiationInfo, error)
}

// NewServer returns a Server requiring client SVIDs rooted in ca.
func NewServer(coord *auction.Coordinator, ca *x509.CertPool, cert tls.Certificate) *Server {
	return &Server{Coord: coord, cfg: ServerConfig(ca, cert)}
}

// NewServerTLS returns a Server with a caller-built TLS config — the
// entry point for SPIRE-backed configs (SPIRESource.ServerTLSConfig),
// which carry their own rotation source rather than a static cert.
func NewServerTLS(coord *auction.Coordinator, cfg *tls.Config) *Server {
	return &Server{Coord: coord, cfg: cfg}
}

// Config returns the server's TLS configuration for callers that manage their
// own listener lifecycle.
func (s *Server) Config() *tls.Config { return s.cfg }

// ListenAndServe accepts connections on addr until the listener errors.
func (s *Server) ListenAndServe(addr string) error {
	ln, err := tls.Listen("tcp", addr, s.cfg)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve accepts connections from ln until it is closed.
func (s *Server) Serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.handle(conn)
	}
}

type request struct {
	Op         string                 `json:"op"`
	Card       *a2a.CapabilityCard    `json:"card,omitempty"`
	Auction    string                 `json:"auction,omitempty"`
	Agent      string                 `json:"agent,omitempty"`
	Capability string                 `json:"capability,omitempty"`
	Commit     string                 `json:"commit,omitempty"` // base64
	Bid        *a2a.TaskBid           `json:"bid,omitempty"`
	Snap       json.RawMessage        `json:"snap,omitempty"`
	Peer       string                 `json:"peer,omitempty"` // target SPIFFE (grant-peer/revoke-peer)
	Neg        string                 `json:"neg,omitempty"`  // negotiation ID
	Offer      *a2a.Offer             `json:"offer,omitempty"`
	Attest     *a2a.Attestation       `json:"attestation,omitempty"` // neg-settle: signed execution proof
	Reason     string                 `json:"reason,omitempty"`      // neg-dispute: contestation reason
	NegEntry   *auction.NegOfferEntry `json:"negentry,omitempty"`    // neg-relay
	Host       string                 `json:"host,omitempty"`        // hosting coordinator SPIFFE (neg-out/neg-pull)
	TTL        int64                  `json:"ttl,omitempty"`         // neg-open: per-negotiation TTL nanoseconds
	Parties    []string               `json:"parties,omitempty"`     // neg-mopen: counterparty agent/SPIFFE IDs
	Fulfill    *a2a.Fulfillment       `json:"fulfillment,omitempty"` // neg-fulfill: signed deliverable anchor
}

type reply struct {
	OK        bool                     `json:"ok"`
	Error     string                   `json:"error,omitempty"`
	Result    *a2a.ConsensusResult     `json:"result,omitempty"`
	Peer      string                   `json:"peer,omitempty"`
	Status    *auction.Status          `json:"status,omitempty"`
	Peers     []string                 `json:"peers,omitempty"`
	Agreement *a2a.Agreement           `json:"agreement,omitempty"`
	NegInfo   *auction.NegotiationInfo `json:"neginfo,omitempty"` // neg-pull
}

func (s *Server) handle(raw net.Conn) {
	defer raw.Close()
	conn, ok := raw.(*tls.Conn)
	if !ok {
		return
	}
	sess, err := Session(s.Coord, conn)
	if err != nil {
		return // unauthenticated or no SVID: drop silently
	}
	peer, _ := PeerSPIFFE(conn.ConnectionState())
	dec := json.NewDecoder(io.LimitReader(conn, 1<<20))
	enc := json.NewEncoder(conn)
	fail := func(e error) { enc.Encode(reply{OK: false, Error: e.Error()}) }
	for {
		var req request
		if err := dec.Decode(&req); err != nil {
			return // EOF or malformed: end the session
		}
		switch req.Op {
		case "register":
			if req.Card == nil {
				fail(errors.New("missing card"))
				continue
			}
			if err := sess.Register(*req.Card); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true, Peer: peer})
		case "open":
			if err := sess.OpenTTL(req.Auction, req.Capability, time.Duration(req.TTL)); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "commit":
			raw32, err := base64.StdEncoding.DecodeString(req.Commit)
			if err != nil || len(raw32) != 32 {
				fail(errors.New("bad commitment encoding"))
				continue
			}
			var c32 [32]byte
			copy(c32[:], raw32)
			if err := sess.Commit(req.Auction, req.Agent, c32); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "reveal":
			if req.Bid == nil {
				fail(errors.New("missing bid"))
				continue
			}
			if err := sess.Reveal(req.Bid); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "relay":
			if req.Card == nil || req.Bid == nil {
				fail(errors.New("missing card or bid"))
				continue
			}
			raw32, err := base64.StdEncoding.DecodeString(req.Commit)
			if err != nil || len(raw32) != 32 {
				fail(errors.New("bad commitment encoding"))
				continue
			}
			var c32 [32]byte
			copy(c32[:], raw32)
			if err := sess.Relay(auction.RelayEntry{Card: *req.Card, Commit: c32, Bid: req.Bid}); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "rep":
			if s.SnapshotHandler == nil {
				fail(errors.New("snapshots not accepted"))
				continue
			}
			if err := s.SnapshotHandler(peer, req.Snap); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "peers":
			if s.PeersHandler == nil {
				fail(errors.New("peer discovery not enabled"))
				continue
			}
			list, err := s.PeersHandler(peer)
			if err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true, Peers: list})
		case "grant-peer":
			if err := sess.GrantPeer(req.Peer); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "revoke-peer":
			if err := sess.RevokePeer(req.Peer); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-open":
			if err := sess.OpenNegotiationTTL(req.Neg, req.Agent, req.Capability, time.Duration(req.TTL)); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-mopen":
			if err := sess.OpenNegotiationMulti(req.Neg, req.Parties, req.Capability, time.Duration(req.TTL)); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-offer":
			if err := sess.Offer(req.Offer); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-accept":
			ag, err := sess.Accept(req.Neg)
			if err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true, Agreement: ag})
		case "neg-decline":
			if err := sess.Decline(req.Neg); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-settle":
			if err := sess.Settle(req.Neg, req.Attest); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-dispute":
			if err := sess.Dispute(req.Neg, req.Reason); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-fulfill":
			if req.Fulfill == nil {
				fail(auction.ErrBadCard)
				continue
			}
			if err := sess.Fulfill(req.Neg, req.Fulfill); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-chain":
			if err := sess.Chain(req.Neg, req.Auction); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-out":
			if s.NegOutHandler == nil {
				fail(errors.New("neg-out unsupported"))
				continue
			}
			e, err := sess.OutboundOffer(req.Host, req.Offer)
			if err != nil {
				fail(err)
				continue
			}
			if err := s.NegOutHandler(req.Host, e); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "neg-pull":
			if s.NegPullHandler == nil {
				fail(errors.New("neg-pull unsupported"))
				continue
			}
			info, err := s.NegPullHandler(req.Host, req.Neg)
			if err != nil {
				fail(err)
				continue
			}
			if info == nil || !slices.Contains(info.Peers, peer) {
				fail(auction.ErrNotParty)
				continue
			}
			enc.Encode(reply{OK: true, NegInfo: info})
		case "neg-relay":
			if req.NegEntry == nil {
				fail(auction.ErrBadCard)
				continue
			}
			if err := sess.RelayOffer(*req.NegEntry); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "status":
			st := s.Coord.Status()
			enc.Encode(reply{OK: true, Status: &st})
		case "cancel":
			if err := sess.Cancel(req.Auction); err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true})
		case "close":
			res, err := sess.Close(req.Auction)
			if err != nil {
				fail(err)
				continue
			}
			enc.Encode(reply{OK: true, Result: res})
		default:
			fail(fmt.Errorf("unknown op %q", req.Op))
		}
	}
}
