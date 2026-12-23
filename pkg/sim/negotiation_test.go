package sim

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
	"github.com/creova-gif/swarmnet/pkg/auction"
	"github.com/creova-gif/swarmnet/pkg/audit"
)

// Buyer/seller pairs negotiate with monotone-concession strategies: the
// buyer walks up toward its willingness-to-pay cap in fixed steps, the
// seller walks down toward its cost floor. An agreement is possible iff
// cap >= cost (the zone of possible agreement); the sim asserts every
// negotiation terminates in the right state, every agreed price lands
// inside ZOPA, and the audit chain verifies.

func TestNegotiationConvergence(t *testing.T) {
	l := audit.New()
	c := auction.NewCoordinator(l)

	type party struct {
		priv ed25519.PrivateKey
		card a2a.CapabilityCard
		sess *auction.BoundSession
	}
	mk := func(id, spiffe string) party {
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		card := a2a.CapabilityCard{
			AgentID: id, SPIFFEID: spiffe,
			Capabilities: []string{"bid"},
		}
		card.Sign(priv)
		if err := c.Register(card); err != nil {
			t.Fatal(err)
		}
		return party{priv: priv, card: card, sess: c.Session(spiffe)}
	}

	// (cap, cost): six pairs with ZOPA overlap, four without.
	pairs := [][2]float64{
		{100, 60}, {80, 40}, {120, 120}, {95, 95}, {60, 10}, {110, 55},
		{100, 110}, {80, 200}, {60, 90}, {150, 300},
	}
	agreed, declined := 0, 0
	for i, zopa := range pairs {
		cap, cost := zopa[0], zopa[1]
		buyer := mk(fmt.Sprintf("buyer-%02d", i), fmt.Sprintf("spiffe://swarmnet/buyer-%02d", i))
		seller := mk(fmt.Sprintf("seller-%02d", i), fmt.Sprintf("spiffe://swarmnet/seller-%02d", i))
		id := fmt.Sprintf("deal-%02d", i)
		if err := buyer.sess.OpenNegotiation(id, seller.card.AgentID, "bid"); err != nil {
			t.Fatal(err)
		}

		state := ""
		var ag *a2a.Agreement
		for round := 0; round < 64; round++ {
			info := negStatus(c, id)
			state = info.State
			if state != "open" {
				ag = info.Agreement
				break
			}
			var standing float64
			if info.Standing != nil {
				standing = *info.Standing
			}
			if round%2 == 0 {
				// Buyer on move: accept if standing <= cap, else concede.
				if info.Standing != nil && standing <= cap {
					got, err := buyer.sess.Accept(id)
					if err != nil {
						t.Fatalf("%s accept: %v", id, err)
					}
					ag, state = got, "agreed"
					break
				}
				price := 0.5 * cap
				if round > 0 {
					price = standing + 0.1*cap // step toward cap
				}
				if price > cap {
					if err := buyer.sess.Decline(id); err != nil {
						t.Fatalf("%s buyer decline: %v", id, err)
					}
					state = "declined"
					break
				}
				if err := buyer.sess.Offer(offerAt(id, buyer.card.AgentID, round, price, buyer.priv)); err != nil {
					t.Fatalf("%s buyer offer r%d: %v", id, round, err)
				}
			} else {
				// Seller on move: accept if standing >= cost, else concede.
				if info.Standing != nil && standing >= cost {
					got, err := seller.sess.Accept(id)
					if err != nil {
						t.Fatalf("%s accept: %v", id, err)
					}
					ag, state = got, "agreed"
					break
				}
				price := standing - 0.1*cost // step down toward cost
				if price < cost {
					price = cost
				}
				if err := seller.sess.Offer(offerAt(id, seller.card.AgentID, round, price, seller.priv)); err != nil {
					t.Fatalf("%s seller offer r%d: %v", id, round, err)
				}
			}
		}

		if cap >= cost {
			if state != "agreed" || ag == nil {
				t.Fatalf("%s (cap=%v cost=%v): want agreed, got %s", id, cap, cost, state)
			}
			if ag.Price < cost-1e-9 || ag.Price > cap+1e-9 {
				t.Fatalf("%s: agreed price %v outside ZOPA [%v,%v]", id, ag.Price, cost, cap)
			}
			agreed++
		} else {
			if state == "agreed" && ag != nil && ag.Price >= cost {
				// Seller may still accept a buyer offer above cost even
				// when cap < cost is impossible — but buyer never offers
				// above cap, so any agreement must be inside ZOPA... which
				// is empty. Reaching here means a bug.
				t.Fatalf("%s: agreement %v outside empty ZOPA (cap=%v cost=%v)", id, ag.Price, cap, cost)
			}
			if state != "declined" && state != "expired" {
				t.Fatalf("%s (cap=%v cost=%v): want declined/expired, got %s", id, cap, cost, state)
			}
			declined++
		}
	}
	if agreed != 6 || declined != 4 {
		t.Fatalf("agreed=%d declined=%d, want 6/4", agreed, declined)
	}
	if err := l.Verify(); err != nil {
		t.Fatal(err)
	}
}

func negStatus(c *auction.Coordinator, id string) auction.NegotiationInfo {
	for _, n := range c.Status().Negotiations {
		if n.ID == id {
			return n
		}
	}
	return auction.NegotiationInfo{}
}

func offerAt(id string, agent string, round int, price float64, priv ed25519.PrivateKey) *a2a.Offer {
	o := &a2a.Offer{NegotiationID: id, Round: round, AgentID: agent, Price: price}
	o.Sign(priv)
	return o
}
