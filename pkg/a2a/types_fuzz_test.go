package a2a

import (
	"encoding/json"
	"testing"
)

// FuzzTaskBidDecode feeds arbitrary JSON into the wire decode path and
// exercises every method on whatever survives — no panic, no crash, and
// Verify must never accept a zero key.
func FuzzTaskBidDecode(f *testing.F) {
	f.Add([]byte(`{"AuctionID":"a","AgentID":"b","Price":1.5,"ETAMs":2,"Nonce":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Signature":[]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"Price":"x"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var bid TaskBid
		if err := json.Unmarshal(data, &bid); err != nil {
			return
		}
		_ = bid.Payload()
		_ = bid.Commitment()
		var card CapabilityCard
		if bid.Verify(&card) {
			t.Fatal("empty card verified a bid")
		}
	})
}
