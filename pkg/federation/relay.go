package federation

import (
	"fmt"

	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/transport"
)

// RelayAuction exports every local bid for auctionID from src and pushes the
// (card, commitment, reveal) triples to the peer coordinator over an
// authenticated relay connection. The peer re-verifies each entry, so this
// is safe to run best-effort: a failed entry stops the batch and reports how
// many were admitted before the error.
func RelayAuction(dst *transport.Client, src *auction.Coordinator, auctionID string) (int, error) {
	sent := 0
	for _, e := range src.Export(auctionID) {
		if err := dst.Relay(e); err != nil {
			return sent, fmt.Errorf("federation: relay %s: %w", e.Bid.AgentID, err)
		}
		sent++
	}
	return sent, nil
}
