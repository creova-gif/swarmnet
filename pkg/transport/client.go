package transport

import (
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
)

// Client is an agent's connection to a coordinator Server over mTLS.
type Client struct {
	conn net.Conn
	enc  *json.Encoder
	dec  *json.Decoder
}

// Dial connects to a coordinator and completes the mTLS handshake.
func Dial(addr string, cfg *tls.Config) (*Client, error) {
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn)}, nil
}

// DialExpect connects like Dial and additionally requires the server's
// SVID URI SAN to carry expectedSPIFFE — a CA-valid endpoint at an
// advertised address cannot stand in for a different peer coordinator.
func DialExpect(addr, expectedSPIFFE string, cfg *tls.Config) (*Client, error) {
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, err
	}
	got, err := PeerSPIFFE(conn.ConnectionState())
	if err != nil {
		conn.Close()
		return nil, err
	}
	if got != expectedSPIFFE {
		conn.Close()
		return nil, fmt.Errorf("transport: peer SVID %q, want %q", got, expectedSPIFFE)
	}
	return &Client{conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn)}, nil
}

// CloseConn releases the connection. (Named to avoid colliding with the
// auction "close" op.)
func (c *Client) CloseConn() error { return c.conn.Close() }

func (c *Client) call(req request) (reply, error) {
	if err := c.enc.Encode(req); err != nil {
		return reply{}, err
	}
	var r reply
	if err := c.dec.Decode(&r); err != nil {
		return reply{}, err
	}
	if !r.OK {
		return r, errors.New(r.Error)
	}
	return r, nil
}

// Peer returns the SPIFFE ID the server attested for this connection on
// its first register reply.
func (c *Client) Register(card a2a.CapabilityCard) (string, error) {
	r, err := c.call(request{Op: "register", Card: &card})
	return r.Peer, err
}

// OpenTTL declares an auction with a per-auction TTL override
// (0 uses the coordinator default, which may itself be unlimited).
func (c *Client) OpenTTL(auctionID, capability string, ttl time.Duration) error {
	_, err := c.call(request{Op: "open", Auction: auctionID, Capability: capability, TTL: int64(ttl)})
	return err
}

func (c *Client) Open(auctionID, capability string) error {
	return c.OpenTTL(auctionID, capability, 0)
}

func (c *Client) Commit(auctionID, agentID string, commit [32]byte) error {
	_, err := c.call(request{Op: "commit", Auction: auctionID, Agent: agentID,
		Commit: base64.StdEncoding.EncodeToString(commit[:])})
	return err
}

func (c *Client) Reveal(bid *a2a.TaskBid) error {
	_, err := c.call(request{Op: "reveal", Bid: bid})
	return err
}

// Relay pushes one federated bid proof (card + commitment + reveal) to the
// peer coordinator. The caller's SVID must be authorized as a federated peer.
func (c *Client) Relay(e auction.RelayEntry) error {
	_, err := c.call(request{Op: "relay", Card: &e.Card, Bid: e.Bid,
		Commit: base64.StdEncoding.EncodeToString(e.Commit[:])})
	return err
}

// PushReputation sends a signed reputation snapshot (opaque to transport;
// encoded by pkg/federation) to a peer coordinator.
func (c *Client) PushReputation(raw []byte) error {
	_, err := c.call(request{Op: "rep", Snap: raw})
	return err
}

// Peers asks a peer coordinator for its advertised federation targets
// ("spiffe@addr" entries). The caller's SVID must be authorized as a
// federated peer.
func (c *Client) Peers() ([]string, error) {
	r, err := c.call(request{Op: "peers"})
	if err != nil {
		return nil, err
	}
	return r.Peers, nil
}

// GrantPeer asks the coordinator to authorize a federated peer coordinator
// identity at runtime. The caller's SVID must be an authorized admin.
func (c *Client) GrantPeer(spiffeID string) error {
	_, err := c.call(request{Op: "grant-peer", Peer: spiffeID})
	return err
}

// RevokePeer asks the coordinator to withdraw a federated peer's relay
// authorization. The caller's SVID must be an authorized admin.
func (c *Client) RevokePeer(spiffeID string) error {
	_, err := c.call(request{Op: "revoke-peer", Peer: spiffeID})
	return err
}

// OpenNegotiationTTL declares a bilateral negotiation with a
// per-negotiation TTL override (0 uses the coordinator default).
func (c *Client) OpenNegotiationTTL(id, responderAgentID, capability string, ttl time.Duration) error {
	_, err := c.call(request{Op: "neg-open", Neg: id, Agent: responderAgentID, Capability: capability, TTL: int64(ttl)})
	return err
}

// OpenNegotiation declares a bilateral negotiation between the caller's
// registered agent and the named counterparty over a capability.
func (c *Client) OpenNegotiation(id, responderAgentID, capability string) error {
	_, err := c.call(request{Op: "neg-open", Neg: id, Agent: responderAgentID, Capability: capability})
	return err
}

// OpenNegotiationMulti declares a negotiation between the caller's
// registered agent and 2+ counterparties (ADR 0016). Each party is an
// agent ID or a bare SPIFFE ID pending a card; order fixes the
// round-robin offer order. A 0 TTL uses the coordinator default.
func (c *Client) OpenNegotiationMulti(id string, responders []string, capability string, ttl time.Duration) error {
	_, err := c.call(request{Op: "neg-mopen", Neg: id, Parties: responders, Capability: capability, TTL: int64(ttl)})
	return err
}

// Offer extends a negotiation with a signed offer — valid on the caller's
// turn only; the coordinator enforces round numbering and alternation.
func (c *Client) Offer(o *a2a.Offer) error {
	_, err := c.call(request{Op: "neg-offer", Offer: o})
	return err
}

// Accept settles a negotiation on the standing offer.
func (c *Client) Accept(id string) (*a2a.Agreement, error) {
	r, err := c.call(request{Op: "neg-accept", Neg: id})
	if err != nil {
		return nil, err
	}
	return r.Agreement, nil
}

// RelayOffer pushes a federated negotiation offer (responder card + signed
// offer) into a negotiation hosted by this coordinator. Requires the
// caller's identity to be an authorized federated peer.
func (c *Client) RelayOffer(e auction.NegOfferEntry) error {
	_, err := c.call(request{Op: "neg-relay", NegEntry: &e})
	return err
}

// OutboundOffer lodges a signed offer at this (home) coordinator for
// forwarding to the negotiation hosted by the coordinator identified by
// host SPIFFE. The offer is signature-verified locally before relay.
func (c *Client) OutboundOffer(host string, o *a2a.Offer) error {
	_, err := c.call(request{Op: "neg-out", Host: host, Offer: o})
	return err
}

// PullNegotiation fetches a negotiation's public state from the hosting
// coordinator through this (home) coordinator's peer connection. Only a
// party to the negotiation may pull it (ErrNotParty otherwise).
func (c *Client) PullNegotiation(host, neg string) (*auction.NegotiationInfo, error) {
	r, err := c.call(request{Op: "neg-pull", Host: host, Neg: neg})
	if err != nil {
		return nil, err
	}
	return r.NegInfo, nil
}

// Decline walks away from a negotiation with no agreement.
func (c *Client) Decline(id string) error {
	_, err := c.call(request{Op: "neg-decline", Neg: id})
	return err
}

// SettleNegotiation attests that this session's agent has executed its
// side of an agreed negotiation. It settles once both parties attest.
// Pass a signed Attestation for portable third-party proof, or nil for a
// session-bound claim.
func (c *Client) SettleNegotiation(id string, att *a2a.Attestation) error {
	_, err := c.call(request{Op: "neg-settle", Neg: id, Attest: att})
	return err
}

// Status fetches a coordinator state snapshot (agents, auctions, results).
func (c *Client) Status() (*auction.Status, error) {
	r, err := c.call(request{Op: "status"})
	if err != nil {
		return nil, err
	}
	return r.Status, nil
}

// DisputeNegotiation formally contests an agreed negotiation — terminal,
// audit-logged, and replayable. The reason is operator-readable evidence
// for off-protocol resolution.
func (c *Client) DisputeNegotiation(id, reason string) error {
	_, err := c.call(request{Op: "neg-dispute", Neg: id, Reason: reason})
	return err
}

// FulfillNegotiation anchors a signed deliverable record to a
// post-agreement negotiation — the fulfillment bridge (ADR 0017).
// Records are evidence, not transitions: a third party can verify the
// deliverable hash offline against the fulfilling party's card.
func (c *Client) FulfillNegotiation(id string, f *a2a.Fulfillment) error {
	_, err := c.call(request{Op: "neg-fulfill", Neg: id, Fulfill: f})
	return err
}

// ChainNegotiation opens an execution auction bound to a post-agreement
// negotiation (ADR 0018): the auction inherits the agreement's
// capability and enforces the agreed price as a reserve ceiling.
func (c *Client) ChainNegotiation(id, auctionID string) error {
	_, err := c.call(request{Op: "neg-chain", Neg: id, Auction: auctionID})
	return err
}

// Cancel retires an open auction without settlement (opener or admin only).
func (c *Client) Cancel(auctionID string) error {
	_, err := c.call(request{Op: "cancel", Auction: auctionID})
	return err
}

// Settle closes the auction and returns the consensus result.
func (c *Client) Settle(auctionID string) (*a2a.ConsensusResult, error) {
	r, err := c.call(request{Op: "close", Auction: auctionID})
	if err != nil {
		return nil, err
	}
	return r.Result, nil
}
