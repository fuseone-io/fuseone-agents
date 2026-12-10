package slack_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/slack"
)

/*
The files that come with an ask are read as evidence, under bounds.

Slack names a file in the event and describes it in files.info; the bytes live
behind the bot token at files.slack.com. Every refusal here is a closed code:
the reason a file was not read reaches a model and a person, and Slack's own
words — or a private URL — never do.
*/

type fileInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Mimetype string `json:"mimetype"`
	Filetype string `json:"filetype"`
	Size     int    `json:"size"`
	URL      string `json:"url_private_download"`
}

type fakeSlackFiles struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	infos  map[string]fileInfo
	bodies map[string]string
	// infoError answers every files.info with ok:false and this error.
	infoError  string
	downloads  []string
	authorized []string
	// onDownload runs after a download is served.
	onDownload func()
}

func newFakeSlackFiles(t *testing.T) *fakeSlackFiles {
	t.Helper()
	f := &fakeSlackFiles{t: t, infos: map[string]fileInfo{}, bodies: map[string]string{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeSlackFiles) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == "/api/files.info":
		f.authorized = append(f.authorized, r.Header.Get("Authorization"))
		if f.infoError != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": f.infoError, "needed": "files:read"})
			return
		}
		info, ok := f.infos[r.URL.Query().Get("file")]
		if !ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "file_not_found"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "file": info})
	case strings.HasPrefix(r.URL.Path, "/download/"):
		f.downloads = append(f.downloads, r.URL.Path)
		f.authorized = append(f.authorized, r.Header.Get("Authorization"))
		body, ok := f.bodies[r.URL.Path]
		if !ok {
			http.Error(w, "gone", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(body))
		if f.onDownload != nil {
			f.onDownload()
		}
	case r.URL.Path == "/redirect":
		f.downloads = append(f.downloads, r.URL.Path)
		http.Redirect(w, r, "/download/elsewhere", http.StatusFound)
	default:
		http.NotFound(w, r)
	}
}

// file registers a file Slack describes and serves.
func (f *fakeSlackFiles) file(id, name, mimetype, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := "/download/" + id
	f.infos[id] = fileInfo{ID: id, Name: name, Mimetype: mimetype, Size: len(body), URL: f.server.URL + path}
	f.bodies[path] = body
}

func (f *fakeSlackFiles) describe(info fileInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.infos[info.ID] = info
}

func (f *fakeSlackFiles) fetched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.downloads...)
}

func (f *fakeSlackFiles) poster() *slack.Poster {
	return slack.New("xoxb-test").
		WithEndpointBase(f.server.URL + "/api").
		WithFilesBase(f.server.URL)
}

func filePayload(ids ...string) []byte {
	files := make([]map[string]string, 0, len(ids))
	for _, id := range ids {
		files = append(files, map[string]string{"id": id})
	}
	raw, _ := json.Marshal(map[string]any{
		"type": "event_callback", "event_id": "Ev1",
		"event": map[string]any{"type": "message", "subtype": "file_share", "files": files},
	})
	return raw
}

func readAttachments(t *testing.T, p *slack.Poster, payload []byte) channel.Attachments {
	t.Helper()
	got, err := p.Attachments(context.Background(), payload)
	if err != nil {
		t.Fatalf("Attachments: %v", err)
	}
	return got
}

func TestAttachments_aTextFile_isReadWholeWithTheBotToken(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.file("F1", "partners.csv", "text/csv", "cidr\n10.0.0.0/8\n")

	got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

	want := channel.AttachmentFile{Name: "partners.csv", Type: "text/csv", Bytes: 16, Text: "cidr\n10.0.0.0/8\n"}
	if len(got.Files) != 1 || got.Files[0] != want {
		t.Fatalf("files = %+v, want %+v", got.Files, want)
	}
	for _, auth := range slackFiles.authorized {
		if auth != "Bearer xoxb-test" {
			t.Fatalf("authorization = %q, want the bot token on every call", auth)
		}
	}
}

func TestAttachments_noFiles_readsNothing(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)

	got := readAttachments(t, slackFiles.poster(), filePayload())

	if len(got.Files) != 0 || len(slackFiles.authorized) != 0 {
		t.Fatalf("files = %+v, calls = %d, want nothing read", got.Files, len(slackFiles.authorized))
	}
}

// A file Slack says is too large is not fetched; one that turns out larger
// than Slack said is not read in part.
func TestAttachments_pastTheFileBound_isNamedNotTruncated(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	big := strings.Repeat("a", channel.MaxAttachmentBytes+1)
	slackFiles.file("F-said", "big.log", "text/plain", big)
	slackFiles.file("F-lied", "lied.log", "text/plain", big)
	lied := slackFiles.infos["F-lied"]
	lied.Size = 10
	slackFiles.describe(lied)

	got := readAttachments(t, slackFiles.poster(), filePayload("F-said", "F-lied"))

	for _, f := range got.Files {
		if f.Skipped != channel.AttachmentTooLarge || f.Text != "" {
			t.Fatalf("file = %+v, want too_large with no text", f)
		}
	}
	if fetched := slackFiles.fetched(); len(fetched) != 1 || fetched[0] != "/download/F-lied" {
		t.Fatalf("fetched = %v, want only the file whose size was understated", fetched)
	}
}

// Exactly at the bound is read: the bound is inclusive.
func TestAttachments_atTheFileBound_isRead(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.file("F1", "edge.log", "text/plain", strings.Repeat("a", channel.MaxAttachmentBytes))

	got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

	if got.Files[0].Skipped != "" || len(got.Files[0].Text) != channel.MaxAttachmentBytes {
		t.Fatalf("file = %+v, want the whole file read", got.Files[0].Skipped)
	}
}

func TestAttachments_notText_isNamedAndNotFetched(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.file("F-png", "graph.png", "image/png", "\x89PNG")

	got := readAttachments(t, slackFiles.poster(), filePayload("F-png"))

	if got.Files[0].Skipped != channel.AttachmentNotText || len(slackFiles.fetched()) != 0 {
		t.Fatalf("file = %+v, fetched = %v, want not_text unfetched", got.Files[0], slackFiles.fetched())
	}
}

// A text type is a claim; the bytes are checked too.
func TestAttachments_textTypeWithBinaryBytes_isNotText(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{"nul": "a\x00b", "invalid-utf8": "a\xffb"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			slackFiles := newFakeSlackFiles(t)
			slackFiles.file("F1", "x.txt", "text/plain", body)

			got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

			if got.Files[0].Skipped != channel.AttachmentNotText || got.Files[0].Text != "" {
				t.Fatalf("file = %+v, want not_text with no text", got.Files[0])
			}
		})
	}
}

// A text file Slack types generically is still read by its file type.
func TestAttachments_aTextFiletypeWithAGenericMimetype_isRead(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.file("F1", "rules.yaml", "application/octet-stream", "allow: []\n")
	info := slackFiles.infos["F1"]
	info.Filetype = "yaml"
	slackFiles.describe(info)

	got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

	if got.Files[0].Text != "allow: []\n" {
		t.Fatalf("file = %+v, want the yaml read", got.Files[0])
	}
}

func TestAttachments_withoutTheFilesScope_isNamed(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.infoError = "missing_scope"

	got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

	if got.Files[0].Skipped != channel.AttachmentMissingScope {
		t.Fatalf("file = %+v, want missing_scope", got.Files[0])
	}
}

// The token goes only to Slack's files host. A URL elsewhere, even one Slack
// itself described, is not fetched with it.
func TestAttachments_aURLOffTheFilesHost_isNeverFetched(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	elsewhere := newFakeSlackFiles(t)
	elsewhere.file("F1", "x.txt", "text/plain", "secret")
	slackFiles.describe(fileInfo{ID: "F1", Name: "x.txt", Mimetype: "text/plain", Size: 6,
		URL: elsewhere.server.URL + "/download/F1"})

	got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

	if got.Files[0].Skipped != channel.AttachmentUnavailable || len(elsewhere.fetched()) != 0 {
		t.Fatalf("file = %+v, fetched elsewhere = %v, want unavailable unfetched", got.Files[0], elsewhere.fetched())
	}
}

func TestAttachments_aRedirect_isNotFollowed(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.file("F-dest", "dest.txt", "text/plain", "moved")
	slackFiles.describe(fileInfo{ID: "F1", Name: "x.txt", Mimetype: "text/plain", Size: 5,
		URL: slackFiles.server.URL + "/redirect"})

	got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

	if got.Files[0].Skipped != channel.AttachmentUnavailable {
		t.Fatalf("file = %+v, want unavailable", got.Files[0])
	}
	if fetched := slackFiles.fetched(); len(fetched) != 1 || fetched[0] != "/redirect" {
		t.Fatalf("fetched = %v, want the redirect not followed", fetched)
	}
}

func TestAttachments_aFailedDownload_isUnavailable(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.describe(fileInfo{ID: "F1", Name: "x.txt", Mimetype: "text/plain", Size: 5,
		URL: slackFiles.server.URL + "/download/missing"})

	got := readAttachments(t, slackFiles.poster(), filePayload("F1"))

	if got.Files[0].Skipped != channel.AttachmentUnavailable {
		t.Fatalf("file = %+v, want unavailable", got.Files[0])
	}
}

// Past the count, the rest are one number: the event's file list has no bound
// of its own, and each extra entry recorded is work and bytes nobody chose.
func TestAttachments_pastTheFileCount_restAreCountedNotListed(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	ids := make([]string, 0, 500)
	for i := range 500 {
		id := fmt.Sprintf("F%d", i)
		ids = append(ids, id)
		if i < channel.MaxAttachmentFiles {
			slackFiles.file(id, id+".txt", "text/plain", "x")
		}
	}

	got := readAttachments(t, slackFiles.poster(), filePayload(ids...))

	if len(got.Files) != channel.MaxAttachmentFiles || got.Omitted != 500-channel.MaxAttachmentFiles {
		t.Fatalf("files = %d, omitted = %d; want %d listed and the rest counted",
			len(got.Files), got.Omitted, channel.MaxAttachmentFiles)
	}
	if calls := len(slackFiles.authorized); calls != 2*channel.MaxAttachmentFiles {
		t.Fatalf("calls = %d, want one description and one download per listed file", calls)
	}
}

// When the deadline passes, the files not yet read are unavailable and Slack
// is not asked for them.
func TestAttachments_pastTheDeadline_restAreUnavailableUnasked(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)
	slackFiles.file("F0", "a.txt", "text/plain", "a")
	slackFiles.file("F1", "b.txt", "text/plain", "b")
	ctx, cancel := context.WithCancel(context.Background())
	slackFiles.onDownload = cancel

	got, err := slackFiles.poster().Attachments(ctx, filePayload("F0", "F1"))
	if err != nil {
		t.Fatalf("Attachments: %v", err)
	}
	if got.Files[1].Skipped != channel.AttachmentUnavailable || len(slackFiles.authorized) != 2 {
		t.Fatalf("second = %+v, calls = %d; want it unavailable and never asked for", got.Files[1], len(slackFiles.authorized))
	}
}

// Five files at the bound are all read: the total is a ceiling five files at
// the per-file bound stay under.
func TestAttachments_fiveFilesAtTheBound_areAllRead(t *testing.T) {
	t.Parallel()
	if channel.MaxAttachmentFiles*channel.MaxAttachmentBytes > channel.MaxAttachmentTotalBytes {
		t.Fatalf("five files at the bound (%d) pass the total (%d)",
			channel.MaxAttachmentFiles*channel.MaxAttachmentBytes, channel.MaxAttachmentTotalBytes)
	}
	slackFiles := newFakeSlackFiles(t)
	body := strings.Repeat("a", channel.MaxAttachmentBytes)
	ids := []string{"F0", "F1", "F2", "F3", "F4"}
	for _, id := range ids {
		slackFiles.file(id, id+".log", "text/plain", body)
	}

	got := readAttachments(t, slackFiles.poster(), filePayload(ids...))

	for i, f := range got.Files {
		if f.Skipped != "" || len(f.Text) != channel.MaxAttachmentBytes {
			t.Fatalf("file %d = skipped %q, %d bytes; want all five read whole", i, f.Skipped, len(f.Text))
		}
	}
}

func TestAttachments_anUnreadablePayload_isAnError(t *testing.T) {
	t.Parallel()
	slackFiles := newFakeSlackFiles(t)

	if _, err := slackFiles.poster().Attachments(context.Background(), []byte("{")); err == nil {
		t.Fatal("err = nil, want an unreadable payload reported")
	}
}
