package httpapi

import (
	"bytes"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/fuseone/agents/internal/domain"
)

/*
Every return from a browser sign-in leaves a line in the log with its closed
outcome and the server, and nothing the provider or the browser carried: no
code, no state, no description. Without it a sign-in that failed in
production could only be told apart by reading the database.
*/

func loggedSignIn(t *testing.T, w *signInWorld) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	w.s.mcpSignIn.Log = slog.New(slog.NewTextHandler(&out, nil))
	return &out
}

func TestSignInCallback_logsTheOutcomeAndTheServer_andNothingItCarried(t *testing.T) {
	cases := map[string]struct {
		query func(state string) string
		want  []string
	}{
		"connected": {
			query: func(state string) string { return "code=the-code-canary&state=" + url.QueryEscape(state) },
			want:  []string{"level=INFO", "outcome=connected", "server=signin"},
		},
		"denied at the provider": {
			query: func(state string) string {
				return "error=access_denied&error_description=the-description-canary&state=" + url.QueryEscape(state)
			},
			want: []string{"level=WARN", "outcome=denied", "server=signin"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newSignInWorld(t)
			out := loggedSignIn(t, w)
			state := w.start(t, as(domain.RoleAuthor)).Get("state")

			w.back(as(domain.RoleAuthor), c.query(state))

			line := out.String()
			for _, want := range c.want {
				if !strings.Contains(line, want) {
					t.Errorf("log %q lacks %q", line, want)
				}
			}
			for _, leaked := range []string{"canary", state} {
				if strings.Contains(line, leaked) {
					t.Errorf("log %q repeats %q", line, leaked)
				}
			}
		})
	}
}

// A return nobody began names no server, and still says what happened.
func TestSignInCallback_aReturnNotInFlight_isLoggedWithItsOutcome(t *testing.T) {
	w := newSignInWorld(t)
	out := loggedSignIn(t, w)

	w.back(as(domain.RoleAuthor), "code=x&state=nothing-in-flight")

	if line := out.String(); !strings.Contains(line, "outcome=expired") || strings.Contains(line, "nothing-in-flight") {
		t.Errorf("log = %q, want the expired outcome and not the state", line)
	}
}
