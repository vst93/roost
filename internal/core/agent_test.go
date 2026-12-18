package core

import "testing"

func TestAgentProfilesKeepProviderSwitchAndDepthVocabulary(t *testing.T) {
	pi, ok := AgentProfileFor("pi")
	if !ok || !pi.ProviderSwitch {
		t.Errorf("pi profile = %+v ok=%v, want provider switching", pi, ok)
	}
	if len(pi.Efforts) == 0 || pi.Efforts[0] != ReasoningOff || pi.Efforts[len(pi.Efforts)-1] != ReasoningMax {
		t.Errorf("pi efforts = %v", pi.Efforts)
	}
	codex, ok := AgentProfileFor("codex")
	if !ok || codex.ProviderSwitch {
		t.Errorf("codex profile = %+v ok=%v, want a single provider", codex, ok)
	}
	for _, level := range codex.Efforts {
		if level == ReasoningOff || level == ReasoningMinimal {
			t.Errorf("codex depth vocabulary should not offer %q: %v", level, codex.Efforts)
		}
	}
	dsh, ok := AgentProfileFor("dsh")
	if !ok || !dsh.ProviderSwitch {
		t.Errorf("dsh profile = %+v ok=%v, want provider switching", dsh, ok)
	}
	if _, ok := AgentProfileFor("unknown-agent"); ok {
		t.Error("an unknown agent should report no profile")
	}
}
