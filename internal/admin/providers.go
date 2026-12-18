package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/settings"
)

/*
Model providers: what an installation configured, and the credential that goes
with each.

Its own file because the questions are its own. The address and the key are a
pair and are read as one; the list of models is somebody's paste and is
bounded; and the credential leaves the vault here.
*/

// Providers lists what is configured, saying only that a credential exists.
func (i *Integrations) Providers(ctx context.Context) ([]domain.ModelProvider, error) {
	rows, err := i.settings.List(ctx, settings.KindModelProvider)
	if err != nil {
		return nil, err
	}

	out := make([]domain.ModelProvider, 0, len(rows))
	for _, row := range rows {
		provider, err := providerFromRow(row)
		if errors.Is(err, errProviderScopeUnknown) {
			// Not listed: there is no scope to say it is configured at.
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, provider)
	}
	return out, nil
}

// providerFromRow reads one stored provider, without its credential.
func providerFromRow(row settings.Setting) (domain.ModelProvider, error) {
	// The scope first: a row of a kind a later release writes may hold a value
	// this binary cannot decode, and it is refused for its scope either way.
	scope, known := providerRuntimeScope(row.ScopeKind, row.Scope)
	if !known {
		return domain.ModelProvider{}, fmt.Errorf("%w: %s", errProviderScopeUnknown, row.Name)
	}
	var stored storedProvider
	if err := json.Unmarshal(row.Value, &stored); err != nil {
		return domain.ModelProvider{}, fmt.Errorf("admin: decode provider %s: %w", row.Name, err)
	}
	return domain.ModelProvider{
		Name: row.Name, Kind: stored.Kind, BaseURL: stored.BaseURL,
		Models:               stored.Models,
		AutoToolChoiceModels: stored.AutoToolChoiceModels,
		Enabled:              row.Enabled, HasKey: row.HasSecret,
		Scope:     scope,
		UpdatedBy: row.UpdatedBy, UpdatedAt: row.UpdatedAt,
	}, nil
}

// PutProvider records a provider. An empty key keeps the stored one while the
// kind and base URL stay the ones it was given for; a change to either needs
// the key again (see binding in credential_binding.go).
func (i *Integrations) PutProvider(ctx context.Context, by domain.UserID, scope domain.Scope, provider domain.ModelProvider, apiKey string) error {
	_, err := i.WriteProvider(ctx, ProviderWrite{By: by, Scope: scope, Provider: provider, APIKey: apiKey})
	return err
}

// ProviderWrite is a provider being configured, and the precondition it answers.
type ProviderWrite struct {
	By domain.UserID
	// Scope is the audit's: where the write is recorded.
	Scope    domain.Scope
	Provider domain.ModelProvider
	APIKey   string
	Expect   domain.IfMatch
	// At and Stored are where the row lives (NT-019, phase 3 writers). Zero
	// At is the installation, as every provider was before areas wrote theirs.
	At     settings.ScopeKind
	Stored domain.Scope
}

// providerRevised names a provider by its configuration and its key. The write does not
// need the stored key, so one sealed under a lost master key can still be replaced.
func (i *Integrations) providerRevised(expect domain.IfMatch) *revised {
	return &revised{
		expect:             expect,
		of:                 func(set settings.Setting) domain.Revision { return i.settings.Revision(set, []byte(set.Secret), nil) },
		ofUnreadable:       func(set settings.Setting) domain.Revision { return i.settings.RevisionUnreadable(set, nil) },
		replacesUnreadable: true,
	}
}

// WriteProvider stores a provider and answers its resulting revision.
func (i *Integrations) WriteProvider(ctx context.Context, w ProviderWrite) (domain.Revision, error) {
	by, scope, provider, apiKey := w.By, w.Scope, w.Provider, w.APIKey
	at, stored := w.At, w.Stored
	if at == "" {
		at, stored = settings.ScopeInstallation, domain.Scope{}
	}
	switch {
	case strings.TrimSpace(provider.Name) == "":
		return "", ErrNoName
	// Required only where the client cannot already know it. Anthropic's does;
	// an OpenAI-compatible endpoint, including a self-hosted one, is known
	// only to the installation. Demanding it from everybody asked for a value
	// nobody has and made the reference provider impossible to configure.
	case provider.Kind != "anthropic" && strings.TrimSpace(provider.BaseURL) == "":
		return "", ErrNoBaseURL
	}

	models, err := cleanModels(provider.Models)
	if err != nil {
		return "", err
	}
	// Cleaned and bounded exactly like the model list: it is the same kind
	// of paste, decoded by every process on every refresh.
	declared, err := cleanModels(provider.AutoToolChoiceModels)
	if err != nil {
		return "", err
	}
	value, err := json.Marshal(storedProvider{
		Kind: provider.Kind, BaseURL: provider.BaseURL, Models: models,
		AutoToolChoiceModels: declared,
	})
	if err != nil {
		return "", fmt.Errorf("admin: encode provider: %w", err)
	}

	revised := i.providerRevised(w.Expect)
	revised.lockedByGuard = true
	write := folded{
		by: by, scope: scope, action: "provider.configured", target: provider.Name,
		revised: revised,
		guard:   providerWriteGuard(provider.Name, at, stored),
		set: settings.Setting{
			ScopeKind: at,
			Scope:     stored,
			Kind:      settings.KindModelProvider,
			Name:      provider.Name,
			Value:     value,
			Secret:    apiKey,
			Enabled:   provider.Enabled,
			UpdatedBy: string(by),
		},
		detail: map[string]any{
			// The credential is never in the trail, only the fact that one arrived.
			"kind": provider.Kind, "baseURL": provider.BaseURL,
			"enabled": provider.Enabled, "keyChanged": apiKey != "",
		},
	}
	return writeRevised(ctx, i.pool, i.settings, withProviderKeyBound(write, provider, apiKey != ""))
}

// withProviderKeyBound judges the row as stored, under the guard's lock: a key
// left out stays only with the kind and base URL it was given for.
func withProviderKeyBound(write folded, provider domain.ModelProvider, sent bool) folded {
	write.fold = func(held settings.Setting) (settings.Setting, any, error) {
		if err := providerKeyStays(held, provider, sent); err != nil {
			return settings.Setting{}, nil, err
		}
		return write.set, write.detail, nil
	}
	return write
}

// MaxProviderModels and MaxModelName bound a list somebody pastes.
//
// Not a judgement about how many models an endpoint may serve — it is that this
// list is decoded by every process every thirty seconds, and a paste nobody
// meant to make would be paid for on every refresh, for ever, by an
// installation that cannot see why.
const (
	MaxProviderModels = 200
	MaxModelName      = 200
)

// ErrTooManyModels, ErrModelNameTooLong and ErrModelNameNotOneLine refuse a
// list that is not a list.
var (
	ErrTooManyModels       = errors.New("admin: more models than a provider list may hold")
	ErrModelNameTooLong    = errors.New("admin: a model name longer than any vendor uses")
	ErrModelNameNotOneLine = errors.New("admin: a model name containing a line break")
)

/*
cleanModels drops blanks and repeats from a list somebody typed.

Trimmed rather than refused: a trailing line or a stray space is not a mistake
worth stopping a save for, and an empty entry stored would show as a nameless
suggestion in the one control that exists to stop people guessing names.

A list past the bounds is refused rather than truncated. Silently keeping the
first two hundred of somebody's paste is the platform deciding which of their
models exist.
*/
func cleanModels(in []string) ([]string, error) {
	if len(in) > MaxProviderModels {
		return nil, fmt.Errorf("%w: %d, and the limit is %d",
			ErrTooManyModels, len(in), MaxProviderModels)
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, one := range in {
		one = strings.TrimSpace(one)
		if one == "" || seen[one] {
			continue
		}
		// Counted in characters, because the contract says characters. Measured
		// in bytes, a name of two hundred perfectly ordinary Unicode characters
		// was refused and told it was three hundred.
		if utf8.RuneCountInString(one) > MaxModelName {
			// The name is not in the error. It came from a paste that may be
			// anything, and a refusal that quotes its input is a refusal that
			// can be made to say whatever the sender chose.
			return nil, fmt.Errorf("%w: %d characters, and the limit is %d",
				ErrModelNameTooLong, utf8.RuneCountInString(one), MaxModelName)
		}
		// A name is one line. The console edits this list as lines, so a name
		// carrying a break comes back as two names the next time anybody saves
		// anything on that screen — a round trip that quietly rewrites a
		// configuration nobody touched.
		if strings.ContainsAny(one, "\r\n") {
			return nil, ErrModelNameNotOneLine
		}
		seen[one] = true
		out = append(out, one)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (i *Integrations) DeleteProvider(ctx context.Context, by domain.UserID, scope domain.Scope, name string) error {
	return i.RemoveProvider(ctx, Removal{By: by, Scope: scope, Name: name})
}

// Removal is a named thing going, and the precondition it answers.
type Removal struct {
	By     domain.UserID
	Scope  domain.Scope
	Name   string
	Expect domain.IfMatch
	// At and Stored are the exact row an MCP server's removal was authorized
	// for (NT-019). Zero finds the row by its name.
	At     settings.ScopeKind
	Stored domain.Scope
}

// RemoveProvider deletes a provider, if it is still at a revision the caller named.
func (i *Integrations) RemoveProvider(ctx context.Context, r Removal) error {
	at, stored := r.At, r.Stored
	if at == "" {
		at, stored = settings.ScopeInstallation, domain.Scope{}
	}
	return removeRevised(ctx, i.pool, i.settings, removal{
		by: r.By, at: at, stored: stored, recorded: r.Scope,
		kind: settings.KindModelProvider, name: r.Name, action: "provider.removed",
		revised: i.providerRevised(r.Expect),
		lock:    func(ctx context.Context, tx settings.DB) error { return lockProviderName(ctx, tx, r.Name) },
	})
}
