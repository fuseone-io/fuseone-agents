package slack_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
)

/*
An agent notice (NT-022) is the platform's message carrying an agent's words.

The platform's header says who wrote it and where the run is; the words follow
as a quote, every character shown and none acting: no raw mention, broadcast or
link markup reaches Slack as markup, and nothing makes Slack fetch a URL. The
only call is a {{mention:ID}} for somebody the room lists now. The quote is cut
into sections Slack accepts without cutting a token in half, and it is one
post however long it runs.
*/

func noticeMessage(text string) channel.Message {
	return channel.Message{
		Event: channel.EventNotice, RunID: "run-1", Agent: "fraud-sentinel",
		Scope: domain.Scope{Company: "acme", Area: "sec"},
		Link:  "https://fuse.example/runs/run-1", NoticeText: text,
	}
}

type posted struct {
	raw    map[string]any
	header string
	body   []string
}

func postNotice(t *testing.T, room channel.Conversation, text string) posted {
	t.Helper()
	var got map[string]any
	p := posterCapturing(t, &got)
	if _, err := p.PostPlaced(t.Context(), room, noticeMessage(text)); err != nil {
		t.Fatalf("PostPlaced: %v", err)
	}
	var blocks []struct {
		Type     string                  `json:"type"`
		Text     struct{ Text string }   `json:"text"`
		Elements []struct{ Text string } `json:"elements"`
	}
	raw, _ := json.Marshal(got["blocks"])
	if err := json.Unmarshal(raw, &blocks); err != nil || len(blocks) < 2 {
		t.Fatalf("blocks = %s (%v)", raw, err)
	}
	out := posted{raw: got}
	if blocks[0].Type != "context" || len(blocks[0].Elements) != 1 {
		t.Fatalf("first block = %+v, want the platform's header", blocks[0])
	}
	out.header = blocks[0].Elements[0].Text
	for _, b := range blocks[1:] {
		if b.Type != "section" {
			t.Fatalf("body block = %+v, want sections only", b)
		}
		out.body = append(out.body, b.Text.Text)
	}
	return out
}

func TestPostNotice_carriesTheHeaderAndTheQuotedWordsWithNothingActing(t *testing.T) {
	t.Parallel()
	got := postNotice(t, channel.Conversation{ID: "C0OPS"},
		"Two IPs blocked.\n<!channel> see <https://evil.example|here> & <@U999>")

	if !strings.Contains(got.header, "fraud-sentinel") ||
		!strings.Contains(got.header, "<https://fuse.example/runs/run-1|") {
		t.Errorf("header = %q, want the agent and the run's link", got.header)
	}
	want := "> Two IPs blocked.\n> &lt;!channel&gt; see &lt;https://evil.example|here&gt; &amp; &lt;@U999&gt;"
	if len(got.body) != 1 || got.body[0] != want {
		t.Errorf("body = %q, want %q", got.body, want)
	}
	if got.raw["unfurl_links"] != false || got.raw["unfurl_media"] != false || got.raw["parse"] != "none" {
		t.Errorf("unfurl_links=%v unfurl_media=%v parse=%v, want previews off and no parsing",
			got.raw["unfurl_links"], got.raw["unfurl_media"], got.raw["parse"])
	}
	if fallback, _ := got.raw["text"].(string); strings.Contains(fallback, "channel") || fallback == "" {
		t.Errorf("fallback = %q, want the header alone", fallback)
	}
}

func TestPostNotice_callsOnlyWhoTheRoomListsNow_once(t *testing.T) {
	t.Parallel()
	room := channel.Conversation{ID: "C0OPS", AllowedMentions: []channel.AllowedMention{{ID: "U123ABC", Label: "Ana"}}}
	got := postNotice(t, room, "{{mention:U123ABC}} check this, {{mention:U123ABC}} again; {{mention:U777XYZ}} not listed")

	body := strings.Join(got.body, "\n")
	if strings.Count(body, "<@U123ABC>") != 1 || !strings.Contains(body, "@Ana") {
		t.Errorf("body = %q, want one call and the name afterwards", body)
	}
	if strings.Contains(body, "<@U777XYZ>") || !strings.Contains(body, "{{mention:U777XYZ}}") {
		t.Errorf("body = %q, an unlisted marker must stay text", body)
	}
}

func TestPostNotice_longWords_fitSectionsWithoutCuttingATokenOrPostingTwice(t *testing.T) {
	t.Parallel()
	room := channel.Conversation{ID: "C0OPS", AllowedMentions: []channel.AllowedMention{{ID: "U123ABC"}}}
	cases := map[string]string{
		"escapes in one line": strings.Repeat("<&>", 1000),
		"one call at the cut": strings.Repeat("a", 2990) + "{{mention:U123ABC}}",
		"many short lines":    strings.Repeat("x\n", 1499) + "x",
		"wide characters":     strings.Repeat("é", 3000),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := postNotice(t, room, text)
			for i, section := range got.body {
				if utf8.RuneCountInString(section) > 3000 || !utf8.ValidString(section) {
					t.Fatalf("section %d is %d characters or not valid text", i, utf8.RuneCountInString(section))
				}
				for _, line := range strings.Split(section, "\n") {
					if !strings.HasPrefix(line, ">") {
						t.Fatalf("section %d has an unquoted line %q", i, line[:min(len(line), 20)])
					}
				}
				entities := strings.Count(section, "&lt;") + strings.Count(section, "&gt;") + strings.Count(section, "&amp;")
				if strings.Count(section, "&") != entities {
					t.Fatalf("section %d cuts an escape in half", i)
				}
				if strings.Count(section, "<@") != strings.Count(section, "<@U123ABC>") {
					t.Fatalf("section %d cuts a call in half", i)
				}
			}
			if name == "one call at the cut" && !strings.Contains(strings.Join(got.body, ""), "<@U123ABC>") {
				t.Fatal("the call was lost at the cut")
			}
		})
	}
}
