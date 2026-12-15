package llm

import (
	"testing"

	"github.com/creova-gif/swarmnet/pkg/a2a"
)

func cards() []a2a.CapabilityCard {
	return []a2a.CapabilityCard{
		{AgentID: "agent-00"}, {AgentID: "agent-07"}, {AgentID: "agent-13"},
	}
}

func TestParseAgentID(t *testing.T) {
	cases := []struct {
		name, out, want string
	}{
		{"clean json", `{"agent_id":"agent-07"}`, "agent-07"},
		{"fenced", "```json\n{\"agent_id\":\"agent-13\"}\n```", "agent-13"},
		{"prose around", "I choose {\"agent_id\":\"agent-00\"} because it seems cheap.", "agent-00"},
		{"id mention fallback", "agent-07 is my pick", "agent-07"},
		{"unknown agent", `{"agent_id":"mallory"}`, ""},
		{"garbage", "no json here", ""},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		if got := parseAgentID(tc.out, cards()); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}
