package consensus

import (
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

// QuorumSize for n agents tolerating f = floor((n-1)/3) Byzantine faults: n-f.
// n=20 → f=6 → quorum 14.
func QuorumSize(n int) int { return n - (n-1)/3 }

type Vote struct {
	AgentID   string
	Result    a2a.ConsensusResult
	Signature []byte
}

func Digest(r *a2a.ConsensusResult) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf(
		"%s|%s|%f|%d", r.AuctionID, r.WinnerID, r.ClearingPrice, r.TotalBids)))
}

type Outcome struct {
	QuorumReached bool
	Agreeing      int
	Byzantine     []string
}

// Verify counts signed votes matching the coordinator's result. Double-voting
// (equivocation), bad signatures, unregistered voters, and dissenting digests
// are flagged Byzantine and excluded; evidence lands in the audit log.
func Verify(result *a2a.ConsensusResult, votes []Vote, cards map[string]a2a.CapabilityCard, n int, l *audit.Log) Outcome {
	want := Digest(result)
	seen := map[string][32]byte{}
	out := Outcome{}
	for _, v := range votes {
		card, ok := cards[v.AgentID]
		if !ok {
			out.Byzantine = append(out.Byzantine, v.AgentID)
			continue
		}
		d := Digest(&v.Result)
		if !ed25519.Verify(card.PublicKey, d[:], v.Signature) {
			out.Byzantine = append(out.Byzantine, v.AgentID)
			continue
		}
		if prev, dup := seen[v.AgentID]; dup {
			if prev == d {
				continue // identical rebroadcast: counted once, not flagged
			}
			out.Byzantine = append(out.Byzantine, v.AgentID)
			if prev == want {
				out.Agreeing-- // nullify the equivocator's earlier vote entirely
			}
			l.Append("equivocation", []byte(v.AgentID))
			continue
		}
		seen[v.AgentID] = d
		if d == want {
			out.Agreeing++
		} else {
			out.Byzantine = append(out.Byzantine, v.AgentID)
		}
	}
	out.QuorumReached = out.Agreeing >= QuorumSize(n)
	l.Append("consensus", []byte(fmt.Sprintf(
		"%s|agree=%d|byz=%d|quorum=%v",
		result.AuctionID, out.Agreeing, len(out.Byzantine), out.QuorumReached)))
	return out
}
