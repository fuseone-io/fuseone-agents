package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/netguard"
)

// FilesBase is where Slack serves a file's bytes. The bot token goes to this
// host and no other: a URL in a file's description is believed only when it
// points here.
const FilesBase = "https://files.slack.com"

// WithFilesBase points file downloads at another host, for tests.
func (p *Poster) WithFilesBase(base string) *Poster {
	p.filesBase = strings.TrimSuffix(base, "/")
	return p
}

/*
Attachments reads the text files a delivery carried.

The event names the files; files.info describes each, which is also where a
token without files:read finds out; the bytes come from files.slack.com behind
the bot token. Each file is read whole or not at all, and why one was not read
is one of the closed codes in channel — Slack's own words stay in the log.
*/
func (p *Poster) Attachments(ctx context.Context, payload []byte) (channel.Attachments, error) {
	ids, err := deliveredFiles(payload)
	if err != nil {
		return channel.Attachments{}, err
	}
	var out channel.Attachments
	if extra := len(ids) - channel.MaxAttachmentFiles; extra > 0 {
		// The event's list has no bound of its own: the rest are a number.
		out.Omitted, ids = extra, ids[:channel.MaxAttachmentFiles]
	}
	// Past the deadline the caller set for the whole set, every call below
	// is refused before it is sent, and the files left read as unavailable.
	total := 0
	for _, id := range ids {
		file := p.readFile(ctx, id, channel.MaxAttachmentTotalBytes-total)
		total += len(file.Text)
		out.Files = append(out.Files, file)
	}
	return out, nil
}

func deliveredFiles(payload []byte) ([]string, error) {
	var e struct {
		Event struct {
			Files []struct {
				ID string `json:"id"`
			} `json:"files"`
		} `json:"event"`
	}
	if err := json.Unmarshal(payload, &e); err != nil {
		return nil, fmt.Errorf("slack: unreadable delivery for its files: %w", err)
	}
	ids := make([]string, 0, len(e.Event.Files))
	for _, f := range e.Event.Files {
		if f.ID != "" {
			ids = append(ids, f.ID)
		}
	}
	return ids, nil
}

type slackFile struct {
	Name     string `json:"name"`
	Mimetype string `json:"mimetype"`
	Filetype string `json:"filetype"`
	Size     int    `json:"size"`
	URL      string `json:"url_private_download"`
}

// readFile reads one file within what is left of the total.
func (p *Poster) readFile(ctx context.Context, id string, left int) channel.AttachmentFile {
	info, skipped := p.fileInfo(ctx, id)
	out := channel.AttachmentFile{Name: info.Name, Type: info.Mimetype, Bytes: info.Size, Skipped: skipped}
	if out.Name == "" {
		out.Name = id
	}
	if skipped != "" {
		return out
	}
	if out.Skipped = sizeVerdict(info.Size, left); out.Skipped != "" {
		return out
	}
	if !textType(info.Mimetype, info.Filetype) {
		out.Skipped = channel.AttachmentNotText
		return out
	}
	body, skipped := p.download(ctx, info.URL)
	out.Bytes, out.Skipped = len(body), skipped
	if skipped == "" {
		out.Skipped = sizeVerdict(len(body), left)
	}
	if out.Skipped == "" && !textBytes(body) {
		out.Skipped = channel.AttachmentNotText
	}
	if out.Skipped == "" {
		out.Text = string(body)
	}
	return out
}

func sizeVerdict(size, left int) string {
	switch {
	case size > channel.MaxAttachmentBytes:
		return channel.AttachmentTooLarge
	case size > left:
		return channel.AttachmentLimitReached
	}
	return ""
}

func (p *Poster) fileInfo(ctx context.Context, id string) (slackFile, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		p.base+"/files.info?"+url.Values{"file": {id}}.Encode(), nil)
	if err != nil {
		return slackFile{}, channel.AttachmentUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := p.client.Do(req)
	if err != nil {
		return slackFile{}, channel.AttachmentUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	var answer struct {
		OK    bool      `json:"ok"`
		Error string    `json:"error"`
		File  slackFile `json:"file"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer); err != nil {
		return slackFile{}, channel.AttachmentUnavailable
	}
	if answer.Error == "missing_scope" {
		return slackFile{}, channel.AttachmentMissingScope
	}
	if !answer.OK {
		return slackFile{}, channel.AttachmentUnavailable
	}
	return answer.File, ""
}

// download fetches a file's bytes from the files host only, follows no
// redirect, and reads one byte past the bound so a larger file is seen as
// larger instead of cut.
func (p *Poster) download(ctx context.Context, raw string) ([]byte, string) {
	if !p.onFilesHost(raw) {
		return nil, channel.AttachmentUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, channel.AttachmentUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := p.files.Do(req)
	if err != nil {
		return nil, channel.AttachmentUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, channel.AttachmentUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, channel.MaxAttachmentBytes+1))
	if err != nil {
		return nil, channel.AttachmentUnavailable
	}
	return body, ""
}

func (p *Poster) onFilesHost(raw string) bool {
	base, err := url.Parse(p.filesBase)
	if err != nil {
		return false
	}
	target, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return target.Scheme == base.Scheme && target.Host == base.Host && target.User == nil
}

// filesClient refuses metadata addresses at dial time and never follows a
// redirect: a redirect is a second host the token was not meant for.
func filesClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	netguard.GuardHTTPTransport(transport)
	return &http.Client{
		Transport: netguard.RefuseEnvironmentProxy(transport),
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errRedirect
		},
	}
}

var errRedirect = errors.New("slack: a file download redirected")

// textFiletypes are Slack's own names for text it may type generically.
var textFiletypes = map[string]bool{
	"text": true, "csv": true, "tsv": true, "json": true, "yaml": true, "xml": true,
	"markdown": true, "log": true, "shell": true, "python": true, "javascript": true,
	"go": true, "sql": true, "diff": true, "ini": true, "toml": true,
}

var textMimetypes = map[string]bool{
	"application/json": true, "application/xml": true, "application/yaml": true,
	"application/x-yaml": true, "application/csv": true, "application/x-ndjson": true,
	"application/toml": true, "application/sql": true,
}

func textType(mimetype, filetype string) bool {
	mimetype = strings.ToLower(strings.TrimSpace(strings.SplitN(mimetype, ";", 2)[0]))
	return strings.HasPrefix(mimetype, "text/") || textMimetypes[mimetype] || textFiletypes[filetype]
}

func textBytes(body []byte) bool {
	return utf8.Valid(body) && !bytes.Contains(body, []byte{0})
}
