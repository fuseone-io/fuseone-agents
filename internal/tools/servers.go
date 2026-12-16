// Package tools connects registered MCP servers to the agent loop.
//
// It is the only place the platform reaches outside itself, and it enforces
// the rule that makes open authoring safe: what a tool does to the world is
// decided centrally by the Curator, never by the agent's author and never by
// the server that supplies the tool (PRD DE-12).
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/fuseone/agents/internal/domain"
)

/*
The tool servers this installation is connected to.

Registering is the Curator's act and it grants nothing: a tool arrives
unclassified whatever its server claims about it, and does nothing at all until
somebody rules on it (PRD DE-12, DE-13).
*/
// AddServer registers a connected MCP server and imports its tools.
//
// Every imported tool arrives unclassified and untrusted, and the Gate refuses
// an unclassified tool at the contract check. It used to arrive read-only,
// which reads as a restriction and behaves as a permission — read is allowed,
// so importing a server created one permitted tool per name it offered.
//
// A server still cannot grant itself write access by describing a tool as one.
// That was always the argument, and unclassified is what it argues for:
// refusing the server's claim without acting on it in either direction.
func (c *Catalog) AddServer(
	ctx context.Context, name string, session Session, surface *[]string, options ...ServerOption,
) error {
	if name == "" {
		return fmt.Errorf("tools: server needs a name")
	}
	var opts serverOptions
	for _, option := range options {
		option(&opts)
	}
	var retiring []Session
	// Run after the unlock below: closing a person's session is a request.
	defer func() { closeAll(retiring) }()

	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		return fmt.Errorf("tools: list tools from %s: %w", name, err)
	}

	/*
		Digested before anything is stored, so a definition nobody can hash
		fails discovery rather than entering the catalogue.

		The alternative was a sentinel digest that matches nothing. It refuses,
		which is the safe direction, and it refuses silently in a value that
		travels to the screen and back — where a client echoing it would make
		it match. A hash that cannot be computed is not a state to encode; it
		is a server this platform cannot describe, and saying so out loud is
		the only answer that stays true when the value moves.
	*/
	definitions, err := definitionsOf(name, listed.Tools)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	old := c.sessions[name]
	c.sessions[name] = &liveSession{session}
	if opts.callTimeout > 0 {
		c.timeouts[name] = opts.callTimeout
	} else {
		delete(c.timeouts, name)
	}
	if limiter := newServerLimiter(opts.rateLimit, time.Now()); limiter != nil {
		c.limiters[name] = limiter
	} else {
		delete(c.limiters, name)
	}
	if cache := newResultCache(opts.cache); cache != nil {
		c.caches[name] = cache
	} else {
		delete(c.caches, name)
	}
	c.provenance[name] = opts.provenance
	c.scopes[name] = serverScope(opts.scope)
	// A person's session was opened under the configuration being replaced.
	if pool := c.personal[name]; pool != nil {
		retiring = pool.detach()
		delete(c.personal, name)
	}
	if opts.personal != nil {
		c.personal[name] = newPersonalPool(*opts.personal, c.clockOrNow())
	}
	for id, entry := range c.entries {
		if entry.Server == name {
			delete(c.entries, id)
		}
	}
	for _, t := range listed.Tools {
		entry := c.newEntry(name, t, surface, definitions[t.Name], opts.provenance)
		c.entries[entry.ID] = entry
	}
	if old != nil {
		// The new session is already live. A stale session that resists close
		// is a cleanup problem, not a failed import that should make the caller
		// close the replacement it just installed.
		_ = old.Close()
	}
	return nil
}

// RemoveServer disconnects a server and drops its tools.
//
// Both halves matter. A tool left behind by a server nobody is connected to
// would be offered to a planner, ruled on by the Gate, and then fail at the
// call — a refusal the trail explains badly. And a session left open is a
// process this installation started that keeps running until somebody stops
// it.
//
// Removing one that was never connected is not an error: the reconciler asks
// from a desired state rather than from knowledge of what is connected. A
// server whose session died still has tools to drop, so they go either way.
func (c *Catalog) RemoveServer(name string) error {
	var retiring []Session
	defer func() { closeAll(retiring) }()
	c.mu.Lock()
	defer c.mu.Unlock()

	session, connected := c.sessions[name]
	delete(c.sessions, name)
	delete(c.limiters, name)
	delete(c.timeouts, name)
	delete(c.caches, name)
	delete(c.provenance, name)
	delete(c.scopes, name)
	if pool := c.personal[name]; pool != nil {
		retiring = pool.detach()
		delete(c.personal, name)
	}
	for id, entry := range c.entries {
		if entry.Server == name {
			delete(c.entries, id)
		}
	}
	if !connected {
		return nil
	}
	if err := session.Close(); err != nil {
		return fmt.Errorf("tools: close %s: %w", name, err)
	}
	return nil
}

// Close shuts every session down.
func (c *Catalog) Close() error {
	var retiring []Session
	defer func() { closeAll(retiring) }()
	c.mu.Lock()
	defer c.mu.Unlock()

	var errs []error
	for name, s := range c.sessions {
		if err := s.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close %s: %w", name, err))
		}
	}
	clear(c.sessions)
	for _, pool := range c.personal {
		retiring = append(retiring, pool.detach()...)
	}
	clear(c.personal)
	clear(c.limiters)
	clear(c.caches)
	clear(c.provenance)
	return errors.Join(errs...)
}

// suggestion is what the platform already believes about this tool, if
// anything.
//
// Matched by the name the server answered with, so an entry that has aged
// degrades into silence rather than into a wrong answer — the worst a stale
// suggestion can do is leave the Curator where they would have been without
// one. Called with the lock held.
func (c *Catalog) suggestion(server, remoteName string) *Suggestion {
	if c.known == nil {
		return nil
	}
	found, ok := c.known.Suggest(server, remoteName)
	if !ok {
		return nil
	}

	effect, err := domain.ParseEffect(found.Effect)
	if err != nil {
		// A shipped effect the domain does not know is a typo in our own data,
		// and the safe reading of a typo is no opinion at all.
		return nil
	}
	return &Suggestion{
		Effect:        effect,
		Untrusted:     found.Untrusted,
		CompensatedBy: domain.ToolID(found.CompensatedBy),
		Why:           found.Why,
	}
}

/*
digestOf names one tool definition, stably and across processes.

What goes in is what a Curator reads before deciding: which server offers it,
what it calls itself, the sentence it describes itself with, and the arguments
it accepts. What stays out is anything that varies without the tool varying —
the order a server happened to list its tools in, a session id, a timestamp.

The whole input schema, not the properties the model is handed. `required`,
`additionalProperties` and `oneOf` all change what a call may contain while
every property keeps its name and type, and a tool that grows a required
`force` is not the tool that was allowed. Narrowing this to properties is how
the check passes while missing the change it exists for.

Canonical because `encoding/json` sorts map keys: two processes discovering the
same tool must compute the same digest, or every reconnect would look like a
change and every ruling would go stale on a restart.
*/
func digestOf(server, name, description string, schema any) (string, error) {
	shape := struct {
		Server      string `json:"server"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Schema      any    `json:"schema"`
	}{server, name, description, schema}

	canonical, err := json.Marshal(shape)
	if err != nil {
		return "", fmt.Errorf("its definition cannot be encoded: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

/*
chosen reports whether this installation brought a tool in.

Absent is not empty, and the difference is an upgrade. A server whose surface
nobody has ever picked goes on offering what it always did; one picked as empty
offers nothing. Reading the first as the second would stop every agent on the
platform the day it upgrades, which is the same mistake as reading an absent
digest as a mismatch.

A new tool on a server with a chosen surface arrives outside it, for the reason
a new tool arrives unclassified: nobody has said.
*/
func chosen(surface *[]string, remoteName string) bool {
	if surface == nil {
		return true
	}
	return slices.Contains(*surface, remoteName)
}
