package slack_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/channel"
)

func postedToolsChanged(t *testing.T, tools []string) string {
	t.Helper()
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"ts":"1"}`)
	}))
	defer server.Close()
	if _, err := poster(server).Post(t.Context(), channel.Conversation{ID: "C07"}, channel.Message{
		Event: channel.EventToolsChanged, Server: "crm", Tools: tools,
		Link: "https://agents.example.com/integrations/mcp/crm",
	}); err != nil {
		t.Fatalf("post: %v", err)
	}
	return body
}

// The notice names the server, the tools, what it costs, and where to go.
func TestPost_toolsChanged_saysWhatIsRefusedAndWhereToReviewIt(t *testing.T) {
	body := postedToolsChanged(t, []string{"crm.lookup", "crm.close"})
	for _, want := range []string{
		"crm changed 2 tools", "refused until somebody reviews", "crm.lookup", "crm.close",
		"https://agents.example.com/integrations/mcp/crm",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the message does not carry %q: %s", want, body)
		}
	}
}

// A large change still arrives: past a bound the rest is counted, not named.
func TestPost_toolsChanged_manyTools_countsTheOnesItDoesNotName(t *testing.T) {
	tools := make([]string, 277)
	for i := range tools {
		tools[i] = fmt.Sprintf("crm.tool_%03d", i)
	}
	body := postedToolsChanged(t, tools)
	if !strings.Contains(body, "and 267 more") || strings.Contains(body, "crm.tool_010") {
		t.Errorf("want ten named and 267 counted: %s", body)
	}
}

// A server chooses its tools' names, and one must not page the whole channel.
func TestPost_toolsChanged_aNameThatIsABroadcast_staysText(t *testing.T) {
	body := postedToolsChanged(t, []string{"crm.<!channel>"})
	if strings.Contains(body, "<!channel>") || strings.Contains(body, `\u003c!channel\u003e`) {
		t.Errorf("the name would act in Slack: %s", body)
	}
}
