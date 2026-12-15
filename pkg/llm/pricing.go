package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/creova-gif/swarmnet/pkg/a2a"
)

// PickAgent asks the model to choose the cheapest agent for a task given
// only the public capability cards — the honest LLM-wrapper baseline: the
// model sees the same information a routing LLM would (ids, capabilities,
// reliability) but never the true costs.
func PickAgent(ctx context.Context, c *Client, taskID string, cards []a2a.CapabilityCard) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Task %s needs one agent. Candidates (JSON):\n", taskID)
	for _, card := range cards {
		fmt.Fprintf(&b, "- %s caps=%v reliability=%.2f\n", card.AgentID, card.Capabilities, card.Reliability)
	}
	b.WriteString("Pick the agent you expect to be cheapest. Reply with ONLY JSON: {\"agent_id\":\"...\"}")
	sys := "You are a task-routing baseline for an agent marketplace benchmark. Answer with JSON only."
	for attempt := 0; attempt < 2; attempt++ {
		out, err := c.Chat(ctx, sys, b.String())
		if err != nil {
			return "", err
		}
		if id := parseAgentID(out, cards); id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("llm: could not parse agent_id from response")
}

// parseAgentID extracts a valid agent id from the model output — tolerant of
// markdown fences and prose around the JSON.
func parseAgentID(out string, cards []a2a.CapabilityCard) string {
	var parsed struct {
		AgentID string `json:"agent_id"`
	}
	if i := strings.Index(out, "{"); i >= 0 {
		if j := strings.LastIndex(out, "}"); j > i {
			json.Unmarshal([]byte(out[i:j+1]), &parsed)
		}
	}
	if parsed.AgentID == "" {
		// fall back to a substring match on any known id
		for _, card := range cards {
			if strings.Contains(out, card.AgentID) {
				parsed.AgentID = card.AgentID
				break
			}
		}
	}
	for _, card := range cards {
		if card.AgentID == parsed.AgentID {
			return card.AgentID
		}
	}
	return ""
}
