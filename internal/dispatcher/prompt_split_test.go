package dispatcher

import (
	"strings"
	"testing"
	"time"
)

func TestBuildPromptPartsSeparatesStaticSystemAndDynamicUser(t *testing.T) {
	cfg := supportTestConfig()
	rule, _ := cfg.route(supportGroup)
	msg := testMessage(supportGroup, "split-1")
	msg.Content = "UNTRUSTED_CHAT_PAYLOAD_123"
	b := batch{
		GroupID:         supportGroup,
		Messages:        []RelayMessage{msg},
		Rule:            rule,
		Config:          cfg,
		Warm:            true,
		WarmLevel:       4,
		SupportProgress: remindersHeading + `[]`,
	}

	sys, usr := buildPromptParts(b)
	combined := buildPrompt(b)
	if combined != sys+"\n"+usr {
		t.Fatal("buildPrompt must equal systemPrompt + newline + userPrompt")
	}
	if !strings.Contains(sys, "【助手沟通规则】") || !strings.Contains(sys, "可信调度规则：") {
		t.Fatalf("systemPrompt missing static rules: %s", sys)
	}
	if strings.Contains(sys, "UNTRUSTED_CHAT_PAYLOAD_123") || strings.Contains(sys, "参与热度4/6") || strings.Contains(sys, remindersHeading) {
		t.Fatalf("dynamic or untrusted chat data leaked into systemPrompt: %s", sys)
	}
	if !strings.Contains(usr, "UNTRUSTED_CHAT_PAYLOAD_123") || !strings.Contains(usr, "参与热度4/6") || !strings.Contains(usr, remindersHeading) {
		t.Fatalf("userPrompt missing dynamic turn data or chat JSON: %s", usr)
	}

	d := newTestDispatcher(t, cfg)
	req := d.backendRequest(b)
	if req.SystemPrompt != sys || req.UserPrompt != usr || req.Prompt != combined {
		t.Fatalf("backendRequest did not preserve split and combined prompts")
	}
}

func TestModelCurrencyReplyAcceptsVerifiedOfficialWebEvidence(t *testing.T) {
	cfg := testConfig()
	rule, _ := cfg.route(groupA)
	msg := testMessage(groupA, "mc-verified")
	msg.Content = "现在推荐哪个模型？"
	b := batch{
		GroupID:  groupA,
		Messages: []RelayMessage{msg},
		Rule:     rule,
		Config:   cfg,
		WebEvidence: []WebEvidence{{
			Tool:      "WebSearch",
			URLs:      []string{"https://openai.com/news"},
			CheckedAt: time.Now().UTC().Format(time.RFC3339Nano),
			OK:        true,
			Text:      "OpenAI announced GPT-5.1 today.",
		}},
	}
	reply := modelCurrencyReply(b, "官方公告里提到了 GPT-5.1，可以按预算对比体验")
	if !strings.Contains(reply, "GPT-5.1") {
		t.Fatalf("expected verified WebEvidence to allow model name, got %q", reply)
	}

	b.WebEvidence = nil
	blocked := modelCurrencyReply(b, "官方公告里提到了 GPT-5.1，可以按预算对比体验")
	if strings.Contains(blocked, "GPT-5.1") {
		t.Fatalf("expected unverified model name to be replaced, got %q", blocked)
	}
}
