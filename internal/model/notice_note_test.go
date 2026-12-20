package model_test

import (
	"context"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/model"
)

/*
The model learns the rooms it may notify from the platform, never from its
own guess (NT-022): the names sealed on run_started, listed in the stable part
of the prompt because they do not change while the run lasts. Without the tool
on offer there is nothing to name, and naming rooms the model cannot reach
would invite it to try.
*/
func TestNoticeNote_namesTheSealedRoomsOnlyWhenTheToolIsOffered(t *testing.T) {
	t.Parallel()
	rooms := []domain.NoticeDestination{
		{Name: "#sec-ops", Channel: "slack-main", Conversation: "C0OPS"},
		{Name: "#noc", Channel: "slack-main", Conversation: "C0NOC"},
	}
	for _, tc := range []struct {
		name     string
		kind     model.Kind
		response string
		system   func(map[string]any) string
	}{
		{name: "anthropic", kind: model.KindAnthropic, response: anthropicToolUse, system: anthropicPromptText},
		{name: "openai-compatible", kind: model.KindOpenAICompatible, response: openAIToolCall, system: openAIPromptText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			offered := serve(t, tc.response)
			in := input()
			in.Tools = append(in.Tools, domain.ToolNotify)
			in.State.NoticeDestinations = rooms
			if _, err := plannerFor(t, tc.kind, offered.server.URL, model.Config{}).Plan(context.Background(), in); err != nil {
				t.Fatalf("Plan: %v", err)
			}
			system := tc.system(offered.last())
			for _, want := range []string{"_fuseone__notify", `"#sec-ops"`, `"#noc"`} {
				if !strings.Contains(system, want) {
					t.Errorf("system prompt lacks %q:\n%s", want, system)
				}
			}

			absent := serve(t, tc.response)
			in.Tools = input().Tools
			if _, err := plannerFor(t, tc.kind, absent.server.URL, model.Config{}).Plan(context.Background(), in); err != nil {
				t.Fatalf("Plan without the tool: %v", err)
			}
			if system := tc.system(absent.last()); strings.Contains(system, "#sec-ops") {
				t.Fatalf("rooms named without the tool on offer:\n%s", system)
			}
		})
	}
}
