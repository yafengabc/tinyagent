package llm

import "encoding/json"

// EstimateTokens is a conservative estimate for budget decisions.
// ASCII ~4 bytes/token, CJK ~1 token/character.
func EstimateTokens(msgs []Message) int {
	n := 0
	for _, m := range msgs {
		n += 4
		n += estimateString(m.Content)
		for _, tc := range m.ToolCalls {
			n += estimateString(tc.Function.Name)
			n += estimateString(tc.Function.Arguments)
		}
	}
	return n
}

func EstimateToolDefs(defs []ToolDef) int {
	if len(defs) == 0 {
		return 0
	}
	b, _ := json.Marshal(defs)
	return estimateString(string(b))
}

func estimateString(s string) int {
	if s == "" {
		return 0
	}
	ascii, other := 0, 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	n := ascii/4 + other
	if n == 0 && len(s) > 0 {
		n = 1
	}
	return n
}
