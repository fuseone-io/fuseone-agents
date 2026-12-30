package admin

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/domain"
)

/*
Who may be named to ask in a conversation (NT-026), as one rule for the save and the picker.

If the conversation names its agent, the people who may start that agent, in the agent's own
scope. If not, the people who may start at least one agent the conversation can reach: in its
scope, a scope above it, or an area inside it. The ask itself is judged later and on its own,
by run:trigger in the scope of the agent being started.
*/

// Starters lists who holds run:trigger in a scope, above it or in an area inside it: from
// the pool for the picker, inside a save's transaction for the save.
type Starters interface {
	StartersNamed(ctx context.Context, scope domain.Scope) ([]auth.Eligible, error)
	StartersNamedIn(ctx context.Context, tx pgx.Tx, scope domain.Scope) ([]auth.Eligible, error)
}

// CurrentAgents is the catalogue, by current version and then by scope, read the same two
// ways.
type CurrentAgents interface {
	List(ctx context.Context, scope domain.Scope, allVersions bool) ([]domain.AgentSummary, error)
	ListIn(ctx context.Context, tx pgx.Tx, scope domain.Scope, allVersions bool) ([]domain.AgentSummary, error)
}

// AskerRule decides which scope a conversation's askers are judged in.
type AskerRule struct {
	people Starters
	agents CurrentAgents
}

func NewAskerRule(people Starters, agents CurrentAgents) *AskerRule {
	return &AskerRule{people: people, agents: agents}
}

// ruleReads is where the rule reads: the pool, or the save's own transaction. A save holds
// the connection's lock while it judges, and a read that needed a second connection would
// wait on the saves queued behind that lock, holding theirs.
type ruleReads struct {
	starters func(ctx context.Context, scope domain.Scope) ([]auth.Eligible, error)
	agents   func(ctx context.Context, scope domain.Scope) ([]domain.AgentSummary, error)
}

func (r *AskerRule) fromPool() ruleReads {
	return ruleReads{
		starters: r.people.StartersNamed,
		agents: func(ctx context.Context, scope domain.Scope) ([]domain.AgentSummary, error) {
			return r.agents.List(ctx, scope, false)
		},
	}
}

func (r *AskerRule) inside(tx pgx.Tx) ruleReads {
	return ruleReads{
		starters: func(ctx context.Context, scope domain.Scope) ([]auth.Eligible, error) {
			return r.people.StartersNamedIn(ctx, tx, scope)
		},
		agents: func(ctx context.Context, scope domain.Scope) ([]domain.AgentSummary, error) {
			return r.agents.ListIn(ctx, tx, scope, false)
		},
	}
}

// Eligible is who the picker offers: id and display, nothing else.
func (r *AskerRule) Eligible(ctx context.Context, conv Conversation) ([]auth.Eligible, error) {
	return eligibleBy(ctx, r.fromPool(), conv)
}

// Ineligible is who of the people named the picker would not offer, read inside the save's
// transaction. One answer for somebody unknown, disabled or without the permission: the save
// names only ids its caller sent.
func (r *AskerRule) Ineligible(
	ctx context.Context, tx pgx.Tx, conv Conversation, people []domain.UserID,
) ([]domain.UserID, error) {
	eligible, err := eligibleBy(ctx, r.inside(tx), conv)
	if err != nil {
		return nil, err
	}
	admitted := make(map[domain.UserID]struct{}, len(eligible))
	for _, one := range eligible {
		admitted[one.ID] = struct{}{}
	}
	var out []domain.UserID
	for _, one := range people {
		if _, ok := admitted[one]; !ok {
			out = append(out, one)
		}
	}
	return out, nil
}

func eligibleBy(ctx context.Context, reads ruleReads, conv Conversation) ([]auth.Eligible, error) {
	scope, found, err := judgedIn(ctx, reads, conv)
	if err != nil || !found {
		return nil, err
	}
	return reads.starters(ctx, scope)
}

// judgedIn is the scope the rule asks about. An agent the conversation's scope does not
// publish is found nowhere, and nobody is eligible to ask for it.
func judgedIn(ctx context.Context, reads ruleReads, conv Conversation) (domain.Scope, bool, error) {
	if conv.Agent == "" {
		return conv.Scope, true, nil
	}
	listed, err := reads.agents(ctx, conv.Scope)
	if err != nil {
		return domain.Scope{}, false, fmt.Errorf("admin: read where %s lives: %w", conv.Agent, err)
	}
	for _, one := range listed {
		if one.ID == conv.Agent {
			return one.Scope, true, nil
		}
	}
	return domain.Scope{}, false, nil
}
