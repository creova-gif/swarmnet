# SwarmNet: Open-Core A2A Multi-Agent Auction & Consensus Protocol

- **Full Spec:** [SwarmNet: Open-Core A2A Multi-Agent Auction & Consensus Protocol](https://docs.google.com/document/d/11MR0X3KZh7Kog4Wi81cWNHHcgxNgHkQzAeEfN2iIMAE/edit?usp=drivesdk&ouid=110227624285917376281)
- **Roadmap:** [00 - Sorvex Labs](https://docs.google.com/document/d/1mg1C239N5HJAvd8HAl2oJxnJRkkxJv0Fdq8p9hslbyA/edit?usp=drivesdk&ouid=110227624285917376281)

## Goal
A2A capability discovery, Contract-Net sealed-bid task auctions, bilateral offer/counter-offer negotiation, and Byzantine-resilient consensus for heterogeneous agents — the substrate for agents negotiating with agents.

## Day 1–5 Quickstart — done 2026-12-12, see TASKS.md
- [x] Define typed A2A CapabilityCard, TaskBid, and ConsensusResult schemas — `pkg/a2a`
- [x] Implement Contract-Net sealed-bid auction coordinator + Byzantine-resilient quorum verifier — `pkg/auction`, `pkg/consensus`
- [x] Run 20-agent simulation with 30% deliberately faulty agents verifying >= 90% accuracy retention — `pkg/sim` (100% correct awards)
- [x] Measure auction dispatch overhead (< 15ms) and cost savings vs. static routing — 3.6ms dispatch, 61.5% savings (synthetic)
