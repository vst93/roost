package core

import "strings"

// AgentProfile is what the window knows about an agent's own model and
// reasoning controls when its runtime does not advertise them. ProviderSwitch
// separates agents that route across providers from agents that only pick a
// model inside one provider; Efforts is the depth vocabulary the agent's own
// controls offer, shallowest first.
type AgentProfile struct {
	ProviderSwitch bool
	Efforts        []string
}

var allReasoningLevels = []string{
	ReasoningOff, ReasoningMinimal, ReasoningLow, ReasoningMedium,
	ReasoningHigh, ReasoningXHigh, ReasoningMax,
}

var agentProfiles = map[string]AgentProfile{
	"pi":               {ProviderSwitch: true, Efforts: allReasoningLevels},
	"pi-coding-agent":  {ProviderSwitch: true, Efforts: allReasoningLevels},
	"hermes":           {ProviderSwitch: true, Efforts: allReasoningLevels},
	"hermes-agent":     {ProviderSwitch: true, Efforts: allReasoningLevels},
	"dsh":              {ProviderSwitch: true, Efforts: allReasoningLevels},
	"deepseek":         {ProviderSwitch: true, Efforts: allReasoningLevels},
	"deepseek-harness": {ProviderSwitch: true, Efforts: allReasoningLevels},
	"codex": {
		ProviderSwitch: false,
		Efforts:        []string{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh},
	},
	"openai-codex": {
		ProviderSwitch: false,
		Efforts:        []string{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh},
	},
	"claude": {
		ProviderSwitch: false,
		Efforts:        []string{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
	},
	"claude-code": {
		ProviderSwitch: false,
		Efforts:        []string{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
	},
}

// AgentProfileFor returns what the window knows about an agent's own model
// and reasoning controls. Unknown agents report false, so the picker falls
// back to what the runtime's model list says rather than guessing.
func AgentProfileFor(agent string) (AgentProfile, bool) {
	p, ok := agentProfiles[strings.ToLower(strings.TrimSpace(agent))]
	if !ok {
		return AgentProfile{}, false
	}
	p.Efforts = append([]string(nil), p.Efforts...)
	return p, true
}
