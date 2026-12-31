package httpapi

import (
	"context"
	"errors"
	"fmt"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/spec"
)

/*
Where runs report, and where deliberate asks can arrive.

The two halves share the connection and not the authority. Posting uses the bot
credential, HTTP inbound uses the signing secret, and Socket Mode uses an
app-level token. What still stays true is that a conversation grants nothing
to an agent: the Gate decides effects after the run starts.
*/

// ChannelAdmin is channel configuration, declared here by the consumer.
type ChannelAdmin interface {
	List(ctx context.Context) ([]admin.Channel, error)
	NamedIf(ctx context.Context, name string, allow func(settings.ScopeKind, domain.Scope) error) (admin.Channel, []admin.ChannelIdentity, error)
	WriteChannel(ctx context.Context, w admin.ChannelWrite) (domain.Revision, error)
	RemoveChannel(ctx context.Context, r admin.ChannelRemoval) error
	PutConversation(ctx context.Context, channelName string, conv admin.Conversation, by domain.UserID) error
	DeleteConversation(ctx context.Context, ref admin.ConversationRef, by domain.UserID) error
	Identities(ctx context.Context) ([]admin.ChannelIdentity, error)
	SeenAccounts(ctx context.Context) ([]admin.ChannelAccountSeen, error)
	BindIdentityIf(ctx context.Context, id admin.ChannelIdentity, by domain.UserID, allow func(settings.ScopeKind, domain.Scope) error) error
	UnbindIdentityIf(ctx context.Context, channelName, account string, by domain.UserID, allow func(settings.ScopeKind, domain.Scope) error) error
	BindInConversation(ctx context.Context, id admin.ConversationIdentity, by domain.UserID, allow func(settings.ScopeKind, domain.Scope) error) error
	UnbindInConversation(ctx context.Context, channelName, conversation, account string, by domain.UserID, allow func(settings.ScopeKind, domain.Scope) error) error
}

// Announcer posts one message, for proving the wiring.
type Announcer interface {
	PostIf(ctx context.Context, c channel.Conversation, m channel.Message, allow func(settings.ScopeKind, domain.Scope) error) (string, error)
}

// WithChannels wires channel configuration and the driver that proves it.
func (s *Server) WithChannels(channels ChannelAdmin, announcer Announcer) *Server {
	s.channels, s.announcer = channels, announcer
	return s
}

func (s *Server) ListChannels(
	ctx context.Context, _ openapi.ListChannelsRequestObject,
) (openapi.ListChannelsResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.ListChannels403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	// The vendors come from the process, not from the screen. A console that
	// decided for itself which kinds exist would offer one the binary cannot
	// build, and the failure would arrive as a saved connection that never
	// delivers.
	kinds := []string{}
	if s.channelListing != nil {
		kinds = s.channelListing.Kinds()
	}
	if s.channels == nil {
		return openapi.ListChannels200JSONResponse{
			Items: []openapi.Channel{}, Kinds: kinds,
		}, nil
	}

	configured, err := s.channels.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}

	// One read for every channel rather than one per channel: bindings are few
	// and a listing that queried per row would ask the same question five
	// times to draw five cards.
	bound, err := s.channels.Identities(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channel identities: %w", err)
	}
	seen, err := s.channels.SeenAccounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list seen channel accounts: %w", err)
	}

	p, _ := auth.PrincipalFrom(ctx)
	items := make([]openapi.Channel, 0, len(configured))
	for _, c := range configured {
		if item, listed := channelListed(p, c, bound, seen); listed {
			items = append(items, item)
		}
	}
	return openapi.ListChannels200JSONResponse{Items: items, Kinds: kinds}, nil
}

func (s *Server) PutChannel(
	ctx context.Context, req openapi.PutChannelRequestObject,
) (openapi.PutChannelResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.PutChannel403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil || req.Body == nil {
		return nil, errNoAdministration
	}
	// Stored where the request names, written by whoever holds provider:write
	// there or at the platform's administration (NT-019).
	at, stored, err := connectorScopeOrInstallation(req.Body.ScopeKind, req.Body.Company, req.Body.Area)
	if err != nil {
		return openapi.PutChannel400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(invalid(err.Error())),
		}, nil
	}
	caller, resp := s.configurerAt(ctx, at, stored)
	if resp != nil {
		return openapi.PutChannel403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	// Whether it is needed is not decided here. The administration takes the
	// connection's lock, sees what is attached under it and refuses — so a room
	// attached between this line and the write is seen by the write.
	_, ungoverned := s.governs(ctx)

	delivery := channel.DeliveryHTTP
	if req.Body.DeliveryMode != nil {
		delivery = string(*req.Body.DeliveryMode)
	}

	expect, err := domain.ParseIfMatch(req.Params.IfMatch)
	if err != nil {
		return openapi.PutChannel400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(invalid(err.Error())),
		}, nil
	}
	revision, err := s.channels.WriteChannel(ctx, admin.ChannelWrite{
		Channel: admin.Channel{
			Name:         req.Name,
			Kind:         string(req.Body.Kind),
			Workspace:    valueOr(req.Body.Workspace),
			DeliveryMode: delivery,
			Enabled:      orDefault(req.Body.Enabled, true),
		},
		Credentials: channel.Credentials{
			Token:    valueOr(req.Body.Token),
			AppToken: valueOr(req.Body.AppToken),
			Signing:  valueOr(req.Body.SigningSecret),
		},
		By: caller, Governs: ungoverned == nil, Expect: expect,
		At: at, Stored: stored,
	})
	if stale, ok := staleFrom(err); ok {
		return openapi.PutChannel412ApplicationProblemPlusJSONResponse{
			PreconditionFailedApplicationProblemPlusJSONResponse: stale,
		}, nil
	}
	switch {
	case errors.Is(err, settings.ErrNameTaken):
		return openapi.PutChannel409ApplicationProblemPlusJSONResponse{
			NameTakenApplicationProblemPlusJSONResponse: openapi.NameTakenApplicationProblemPlusJSONResponse(nameTaken()),
		}, nil
	case errors.Is(err, admin.ErrInstallationAuthority):
		return openapi.PutChannel403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *ungoverned,
		}, nil
	case admin.Invalid(err):
		return openapi.PutChannel400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
				invalid(err.Error())),
		}, nil
	case err != nil:
		// Not the request's fault, so not the request's problem to fix. A lock
		// that could not be taken or a vault that would not open is a failure,
		// and dressing it as a refusal sends somebody to correct a field that
		// was right.
		return nil, fmt.Errorf("configure channel: %w", err)
	}
	return openapi.PutChannel204Response{Headers: openapi.PutChannel204ResponseHeaders{ETag: string(revision)}}, nil
}

func (s *Server) DeleteChannel(
	ctx context.Context, req openapi.DeleteChannelRequestObject,
) (openapi.DeleteChannelResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.DeleteChannel403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil {
		return nil, errNoAdministration
	}
	p, _ := auth.PrincipalFrom(ctx)
	_, ungoverned := s.governs(ctx)
	expect, err := domain.ParseIfMatch(req.Params.IfMatch)
	if err != nil {
		return openapi.DeleteChannel400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(invalid(err.Error())),
		}, nil
	}
	// Authorized where the connection is stored as the removal finds it under
	// its lock, never where it was read before nor where the caller says: a
	// connection recreated elsewhere in between is not this caller's (NT-019).
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	err = s.channels.RemoveChannel(ctx, admin.ChannelRemoval{
		Name: req.Name, By: p.ID, Governs: ungoverned == nil, Expect: expect,
		Allow: func(kind settings.ScopeKind, stored domain.Scope) error {
			if _, refused = s.configurerAt(ctx, kind, stored); refused != nil {
				return errMCPServerRefused
			}
			return nil
		},
	})
	if refused != nil {
		return openapi.DeleteChannel403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *refused}, nil
	}
	if stale, ok := staleFrom(err); ok {
		return openapi.DeleteChannel412ApplicationProblemPlusJSONResponse{
			PreconditionFailedApplicationProblemPlusJSONResponse: stale,
		}, nil
	}
	if errors.Is(err, admin.ErrInstallationAuthority) {
		return openapi.DeleteChannel403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *ungoverned,
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("delete channel: %w", err)
	}
	return openapi.DeleteChannel204Response{}, nil
}

func (s *Server) PutConversation(
	ctx context.Context, req openapi.PutConversationRequestObject,
) (openapi.PutConversationResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.PutConversation403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil || req.Body == nil {
		return nil, errNoAdministration
	}
	if namesAskers(req.Body.Askers) {
		return badConversation(errAskersRemoved), nil
	}
	scope := domain.Scope{
		Company: domain.CompanyID(req.Body.Company),
		Area:    domain.AreaID(valueOr(req.Body.Area)),
	}
	// Written at the conversation's scope, by whoever configures there
	// (NT-019), and a room for the whole installation by its governor too.
	// The connection it names is judged by the administration, under the
	// connection's lock.
	caller, resp := s.conversationWriter(ctx, scope)
	if resp != nil {
		return openapi.PutConversation403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}

	mode := conversationMode(req.Body.Mode)
	agent := domain.AgentID(valueOr(req.Body.Agent))
	runAs := domain.UserID(valueOr(req.Body.RunAs))
	// Validated whenever one is named, and not only where naming one is
	// required. A conversation that takes mentions may name an agent too, and a
	// configuration that only fails later — in the Slack thread, to somebody
	// who did not write it — is the failure this check exists to prevent.
	// An installation conversation starts nothing, so it names no agent — the
	// administration strips one on the way in. Checking it here would send
	// somebody to publish an agent into a scope nothing can be published to.
	if agent != "" && !scope.IsInstallation() {
		starts := channel.StartsFromMentions(mode) || channel.StartsFromWatch(mode) || channel.StartsTickets(mode)
		reason, err := s.refuseConversationAgent(ctx, agent, scope, starts)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			return badConversation(reason), nil
		}
	}
	if channel.StartsFromWatch(mode) || channel.StartsTickets(mode) {
		if agent == "" {
			return badConversation("watched messages need an agent to start"), nil
		}
		if runAs == "" {
			return badConversation("runAs is required"), nil
		}
		if resp := s.refuseRunAsDelegation(ctx, caller, runAs); resp != nil {
			return openapi.PutConversation403ApplicationProblemPlusJSONResponse{
				ForbiddenApplicationProblemPlusJSONResponse: *resp,
			}, nil
		}
		reason, err := s.refuseRunAsPrincipal(ctx, runAs, scope)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			return badConversation(reason), nil
		}
	}

	err := s.channels.PutConversation(ctx, req.Name, admin.Conversation{
		ID:                 req.Conversation,
		Label:              valueOr(req.Body.Label),
		Scope:              scope,
		Mode:               mode,
		Sources:            valueOrSlice(req.Body.Sources),
		Agent:              agent,
		RunAs:              runAs,
		ThreadContext:      orDefault(req.Body.ThreadContext, false),
		Attachments:        orDefault(req.Body.Attachments, false),
		DirectApprovals:    orDefault(req.Body.DirectApprovals, false),
		FinishedAnswerOnly: orDefault(req.Body.FinishedAnswerOnly, false),
		FormattedAnswers:   orDefault(req.Body.FormattedAnswers, false),
		AllowedMentions:    allowedMentionsOf(req.Body.AllowedMentions),
		Ticket:             ticketRuleOf(req.Body.Ticket),
		Wants:              wantsOf(req.Body.Wants),
		Enabled:            orDefault(req.Body.Enabled, true),
	}, caller)
	switch {
	case admin.Invalid(err):
		return openapi.PutConversation400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
				invalid(err.Error())),
		}, nil
	case err != nil:
		return nil, fmt.Errorf("configure conversation: %w", err)
	}
	return openapi.PutConversation204Response{}, nil
}

// badConversation is the one shape a refused configuration takes. Written once
// because the alternative is five copies of a four-line wrapper, and a reader
// counting braces rather than reading the rules.
func badConversation(reason string) openapi.PutConversation400ApplicationProblemPlusJSONResponse {
	return openapi.PutConversation400ApplicationProblemPlusJSONResponse{
		BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
			invalid(reason)),
	}
}

func (s *Server) refuseConversationAgent(
	ctx context.Context, agent domain.AgentID, scope domain.Scope, starts bool,
) (string, error) {
	if s.agents == nil {
		return "", nil
	}
	/*
		A conversation names its agent in configuration rather than in Slack
		text, but the same two facts still have to intersect: this is the scope
		the conversation speaks for, and the published version declared that a
		conversation may start it. Without this check, a client can save a
		configuration that only fails later, in the Slack thread.
	*/
	published, err := s.agents.List(ctx, scope, false)
	if err != nil {
		return "", fmt.Errorf("list agents startable from channel: %w", err)
	}
	for _, one := range published {
		if one.ID != agent {
			continue
		}
		// A room that starts nothing binds its agent only to limit who may
		// post there (NT-022), so a scheduled reporter qualifies.
		if !starts {
			return "", nil
		}
		for _, trigger := range one.Triggers {
			if trigger.Type == spec.TriggerChannel {
				return "", nil
			}
		}
		return "this conversation's agent must declare the Conversation trigger in this scope", nil
	}
	return "this conversation's agent must be published in this scope", nil
}

func (s *Server) refuseRunAsDelegation(
	ctx context.Context, caller, runAs domain.UserID,
) *openapi.ForbiddenApplicationProblemPlusJSONResponse {
	if runAs == "" || runAs == caller {
		return nil
	}
	/*
		Naming somebody else here is delegation.

		For watched messages that principal becomes OnBehalfOf, and personal MCP
		credentials are keyed by that exact principal. A channel configurer may
		configure where messages arrive, but they may not turn another person's
		GitHub, Google or Slack credential into the identity of an automated run.
		That is identity administration, so it uses the same installation-wide
		scope as People and identity-provider mappings.
	*/
	if err := auth.Require(ctx, domain.PermIdentityWrite, identityScope); err != nil {
		body := forbidden(domain.PermIdentityWrite, identityScope)
		return &body
	}
	return nil
}

func (s *Server) refuseRunAsPrincipal(
	ctx context.Context, runAs domain.UserID, scope domain.Scope,
) (string, error) {
	if runAs == "" || s.people == nil {
		return "", nil
	}
	found, err := s.people.People(ctx)
	if err != nil {
		return "", fmt.Errorf("list people for runAs: %w", err)
	}
	for _, person := range found {
		if person.ID == string(runAs) {
			if person.Disabled {
				return "runAs principal is not known or is disabled", nil
			}
			for _, grant := range person.Grants {
				if grant.Scope.Contains(scope) {
					return "", nil
				}
			}
			return "runAs principal has no grant in this scope", nil
		}
	}
	return "runAs principal is not known or is disabled", nil
}

func (s *Server) DeleteConversation(
	ctx context.Context, req openapi.DeleteConversationRequestObject,
) (openapi.DeleteConversationResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.DeleteConversation403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil {
		return nil, errNoAdministration
	}

	// The scope comes from what is stored rather than from the request: a
	// caller naming a scope could delete a conversation belonging to another.
	scope, found := s.scopeOfConversation(ctx, req.Name, req.Conversation)
	if !found {
		return openapi.DeleteConversation204Response{}, nil
	}
	// Authorized at the scope it is stored at, and removed at that scope
	// only: a conversation recreated elsewhere since is a different row, and
	// this removal does not reach it.
	caller, resp := s.conversationConfigurer(ctx, scope)
	if resp != nil {
		return openapi.DeleteConversation403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	// The same authority the room needed to exist. Otherwise a company
	// configurer silences the one room that hears what nobody else does.
	if scope.IsInstallation() {
		if _, resp := s.governs(ctx); resp != nil {
			return openapi.DeleteConversation403ApplicationProblemPlusJSONResponse{
				ForbiddenApplicationProblemPlusJSONResponse: *resp,
			}, nil
		}
	}
	if err := s.channels.DeleteConversation(ctx, admin.ConversationRef{
		Channel: req.Name, ID: req.Conversation, Scope: scope,
	}, caller); err != nil {
		return nil, fmt.Errorf("delete conversation: %w", err)
	}
	return openapi.DeleteConversation204Response{}, nil
}

func (s *Server) scopeOfConversation(
	ctx context.Context, channelName, id string,
) (domain.Scope, bool) {
	configured, err := s.channels.List(ctx)
	if err != nil {
		return domain.Scope{}, false
	}
	for _, c := range configured {
		if c.Name != channelName {
			continue
		}
		for _, conv := range c.Conversations {
			if conv.ID == id {
				return conv.Scope, true
			}
		}
	}
	return domain.Scope{}, false
}

func channelFrom(
	reader domain.Principal, c admin.Channel, bound []admin.ChannelIdentity, seen []admin.ChannelAccountSeen,
) openapi.Channel {
	delivery := channel.StoredDeliveryMode(c.DeliveryMode)
	out := openapi.Channel{
		Name: c.Name, Kind: c.Kind, Enabled: c.Enabled,
		DeliveryMode:  &delivery,
		HasCredential: c.HasCredential, HasSigning: ptr(c.HasSigning),
		HasAppToken:   ptr(c.HasAppToken),
		Conversations: make([]openapi.ChannelConversation, 0, len(c.Conversations)),
	}
	if c.Workspace != "" {
		out.Workspace = ptr(c.Workspace)
	}
	identities := make([]openapi.ChannelIdentity, 0)
	// Bound anywhere on this connection is not a hint to bind again: a seen
	// account linked in a conversation stays out of the suggestions too.
	boundHere := make(map[string]struct{})
	for _, id := range bound {
		if id.Channel != c.Name {
			continue
		}
		boundHere[id.Account] = struct{}{}
		// A binding made in a conversation is shown on its conversation, not
		// as one that speaks in all of them.
		if id.Conversation == "" {
			identities = append(identities, identityOut(id))
		}
	}
	out.Identities = &identities
	seenAccounts := make([]openapi.ChannelSeenAccount, 0)
	for _, account := range seen {
		if account.Channel != c.Name {
			continue
		}
		if _, alreadyBound := boundHere[account.Account]; alreadyBound {
			continue
		}
		item := openapi.ChannelSeenAccount{
			Account: account.Account, LastSeen: account.LastSeen,
		}
		if account.Conversation != "" {
			item.Conversation = ptr(account.Conversation)
		}
		seenAccounts = append(seenAccounts, item)
	}
	out.SeenAccounts = &seenAccounts

	for _, conv := range c.Conversations {
		item := openapi.ChannelConversation{
			Id: conv.ID, Enabled: conv.Enabled,
			Scope: openapi.Scope{
				Company: string(conv.Scope.Company), Area: string(conv.Scope.Area),
			},
		}
		if conv.Label != "" {
			item.Label = ptr(conv.Label)
		}
		mode := channel.StoredMode(conv.Mode)
		item.Mode = &mode
		if len(conv.Sources) > 0 {
			item.Sources = &conv.Sources
		}
		if conv.Agent != "" {
			item.Agent = ptr(string(conv.Agent))
		}
		if conv.RunAs != "" {
			item.RunAs = ptr(string(conv.RunAs))
		}
		if conv.FinishedAnswerOnly {
			item.FinishedAnswerOnly = ptr(true)
		}
		if conv.FormattedAnswers {
			item.FormattedAnswers = ptr(true)
		}
		item.AllowedMentions = allowedMentionsOut(conv.AllowedMentions)
		item.Identities = identitiesIn(bound, c.Name, conv.ID)
		if conv.DirectApprovals {
			item.DirectApprovals = ptr(true)
		}
		if conv.Ticket != nil {
			item.Ticket = &openapi.TicketRule{
				OpenFrom:    openapi.TicketRuleOpenFrom(conv.Ticket.OpenFrom),
				AddressFrom: conv.Ticket.AddressFrom,
				Patterns:    append([]string(nil), conv.Ticket.Patterns...),
			}
			if conv.Ticket.RootFrom != "" {
				item.Ticket.RootFrom = ptr(conv.Ticket.RootFrom)
			}
			if conv.Ticket.ReviewIn != "" {
				item.Ticket.ReviewIn = ptr(conv.Ticket.ReviewIn)
			}
			if len(conv.Ticket.ClosesOn) > 0 {
				closes := append([]string(nil), conv.Ticket.ClosesOn...)
				item.Ticket.ClosesOn = &closes
			}
		}
		if conv.ThreadContext {
			item.ThreadContext = ptr(true)
		}
		if conv.Attachments {
			item.Attachments = ptr(true)
		}
		if len(conv.Wants) > 0 {
			item.Wants = &conv.Wants
		}
		out.Conversations = append(out.Conversations, item)
	}
	return out
}

func conversationMode(mode *openapi.ConversationMode) string {
	if mode == nil {
		return channel.ConversationMentions
	}
	return string(*mode)
}

func ticketRuleOf(rule *openapi.TicketRule) *channel.TicketRule {
	if rule == nil {
		return nil
	}
	out := &channel.TicketRule{
		OpenFrom: string(rule.OpenFrom), AddressFrom: rule.AddressFrom,
		Patterns: append([]string(nil), rule.Patterns...),
	}
	if rule.RootFrom != nil {
		out.RootFrom = *rule.RootFrom
	}
	if rule.ReviewIn != nil {
		out.ReviewIn = *rule.ReviewIn
	}
	if rule.ClosesOn != nil {
		out.ClosesOn = append([]string(nil), *rule.ClosesOn...)
	}
	return out
}

func valueOrSlice(v *[]string) []string {
	if v == nil {
		return nil
	}
	return *v
}

func wantsOf(wants *[]openapi.PutConversationJSONBodyWants) []string {
	if wants == nil {
		return nil
	}
	out := make([]string, 0, len(*wants))
	for _, w := range *wants {
		out = append(out, string(w))
	}
	return out
}

// orDefault reads an optional body field, falling back to what the contract
// declares as its default. Distinct from valueOr, which gives the zero value:
// `enabled` absent means true, and a zero there would switch off every channel
// configured by a client that left the field out.
func orDefault[T any](v *T, fallback T) T {
	if v == nil {
		return fallback
	}
	return *v
}

/*
TestConversation posts one message saying what it is.

Configuring a channel otherwise means waiting for a run to park to discover
whether the bot was ever invited — and a notification that silently goes
nowhere is the failure this whole stage exists to avoid. The refusal carries
the channel's own word for what went wrong, because "not_in_channel" tells an
operator what to do and "post failed" tells them to go and find out.
*/
func (s *Server) TestConversation(
	ctx context.Context, req openapi.TestConversationRequestObject,
) (openapi.TestConversationResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.TestConversation403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil || s.announcer == nil {
		return nil, errNoAdministration
	}

	scope, found := s.scopeOfConversation(ctx, req.Name, req.Conversation)
	if !found {
		if _, resp := s.configurerAt(ctx, settings.ScopeInstallation, domain.Scope{}); resp != nil {
			return openapi.TestConversation403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *resp}, nil
		}
		return openapi.TestConversation400ApplicationProblemPlusJSONResponse(
			invalid("no such conversation is configured")), nil
	}
	if _, resp := s.conversationConfigurer(ctx, scope); resp != nil {
		return openapi.TestConversation403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	// The same authority the room needed to exist: a post into the room that
	// hears every company is not a configurer's to make (NT-019).
	if scope.IsInstallation() {
		if _, resp := s.governs(ctx); resp != nil {
			return openapi.TestConversation403ApplicationProblemPlusJSONResponse{
				ForbiddenApplicationProblemPlusJSONResponse: *resp,
			}, nil
		}
	}

	// Posted through the connection as the post reads it: one whose scope no
	// longer contains the room's, replaced since the listing, posts nothing.
	ref, err := s.announcer.PostIf(ctx,
		channel.Conversation{Channel: req.Name, ID: req.Conversation},
		channel.Message{Event: eventTest, Scope: scope}, carriesRoom(scope))
	if err != nil {
		return openapi.TestConversation400ApplicationProblemPlusJSONResponse(
			invalid(err.Error())), nil
	}
	return openapi.TestConversation200JSONResponse{Delivered: true, Ref: &ref}, nil
}

// eventTest is not one of the events a run produces. It exists so the driver
// renders a message that says it is a test rather than one that reads like a
// run nobody can find.
const eventTest channel.Event = "test"

// Lister answers which conversations a connection can be pointed at, and which
// vendors this binary can connect at all.
type Lister interface {
	ConversationsIf(ctx context.Context, channel string, allow func(settings.ScopeKind, domain.Scope) error) ([]channel.Available, error)
	Kinds() []string
}

// WithChannelListing wires the picker's source.
func (s *Server) WithChannelListing(l Lister) *Server {
	s.channelListing = l
	return s
}

/*
ListAvailableConversations offers the places the bot is already in.

Nobody should have to find `C0123ABCDEF`. What an operator knows is `#alertas`,
so that is what they pick — and because the listing is what the bot is a member
of, the picker cannot offer somewhere the message would fail to arrive.
*/
func (s *Server) ListAvailableConversations(
	ctx context.Context, req openapi.ListAvailableConversationsRequestObject,
) (openapi.ListAvailableConversationsResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.ListAvailableConversations403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channelListing == nil || s.channels == nil {
		return nil, errNoAdministration
	}
	// The listing uses the connection's token, so it is for whoever
	// configures the connection, judged on the row whose token it opens
	// (NT-019). A name no connection holds is the installation's.
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	judged := false
	allow := s.connectionRefused(ctx, &refused)
	found, err := s.channelListing.ConversationsIf(ctx, req.Name, func(kind settings.ScopeKind, stored domain.Scope) error {
		judged = true
		return allow(kind, stored)
	})
	if refused != nil {
		return openapi.ListAvailableConversations403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *refused}, nil
	}
	if err != nil {
		// Never judged means no connection this caller may be told about:
		// asked as the installation's, so nobody learns what exists elsewhere.
		// Judged and allowed, the reason is theirs to read.
		if !judged {
			if _, resp := s.configurerAt(ctx, settings.ScopeInstallation, domain.Scope{}); resp != nil {
				return openapi.ListAvailableConversations403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *resp}, nil
			}
		}
		// The channel's own reason. An app granted chat:write and not
		// channels:read can post and cannot list, and an empty answer there
		// would read as "the bot is in no channels" — which sends somebody to
		// fix the wrong thing entirely.
		return openapi.ListAvailableConversations400ApplicationProblemPlusJSONResponse(
			invalid(err.Error())), nil
	}

	items := make([]struct {
		Id      string `json:"id"`
		Name    string `json:"name"`
		Private *bool  `json:"private,omitempty"`
	}, 0, len(found))
	for _, c := range found {
		private := c.Private
		items = append(items, struct {
			Id      string `json:"id"`
			Name    string `json:"name"`
			Private *bool  `json:"private,omitempty"`
		}{Id: c.ID, Name: c.Name, Private: &private})
	}
	return openapi.ListAvailableConversations200JSONResponse{Items: items}, nil
}

func (s *Server) BindChannelIdentity(
	ctx context.Context, req openapi.BindChannelIdentityRequestObject,
) (openapi.BindChannelIdentityResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.BindChannelIdentity403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil || req.Body == nil {
		return nil, errNoAdministration
	}
	caller := callerOf(ctx)
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	allow, err := s.bindingAllowed(ctx, domain.UserID(req.Body.Principal), &refused)
	if err != nil {
		return nil, err
	}
	err = s.channels.BindIdentityIf(ctx, admin.ChannelIdentity{
		Channel:   req.Name,
		Account:   req.Account,
		Principal: domain.UserID(req.Body.Principal),
		Display:   s.displayOf(ctx, req.Body.Principal),
	}, caller, allow)
	if refused != nil {
		return openapi.BindChannelIdentity403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *refused}, nil
	}
	if err != nil {
		return openapi.BindChannelIdentity400ApplicationProblemPlusJSONResponse{
			BadRequestApplicationProblemPlusJSONResponse: openapi.BadRequestApplicationProblemPlusJSONResponse(
				invalid(err.Error())),
		}, nil
	}
	return openapi.BindChannelIdentity204Response{}, nil
}

func (s *Server) UnbindChannelIdentity(
	ctx context.Context, req openapi.UnbindChannelIdentityRequestObject,
) (openapi.UnbindChannelIdentityResponseObject, error) {
	if resp := configuresSomewhere(ctx); resp != nil {
		return openapi.UnbindChannelIdentity403ApplicationProblemPlusJSONResponse{
			ForbiddenApplicationProblemPlusJSONResponse: *resp,
		}, nil
	}
	if s.channels == nil {
		return nil, errNoAdministration
	}
	// Judged where the connection stands under its lock (NT-019).
	var refused *openapi.ForbiddenApplicationProblemPlusJSONResponse
	err := s.channels.UnbindIdentityIf(ctx, req.Name, req.Account, callerOf(ctx), s.connectionRefused(ctx, &refused))
	if refused != nil {
		return openapi.UnbindChannelIdentity403ApplicationProblemPlusJSONResponse{ForbiddenApplicationProblemPlusJSONResponse: *refused}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("unbind channel identity: %w", err)
	}
	return openapi.UnbindChannelIdentity204Response{}, nil
}

/*
displayOf is who the binding is to, for the screen.

Read at binding time and stored beside it, so the list stays readable when the
directory is unreachable and so a renamed person does not silently become a
different one on screen. It is a convenience and never the key: everything that
decides anything uses the principal.
*/
func (s *Server) displayOf(ctx context.Context, principal string) string {
	if s.people == nil {
		return ""
	}
	found, err := s.people.People(ctx)
	if err != nil {
		return ""
	}
	for _, person := range found {
		if string(person.ID) == principal {
			return person.Display
		}
	}
	return ""
}

// identityOut is one binding as the screen shows it.
func identityOut(id admin.ChannelIdentity) openapi.ChannelIdentity {
	item := openapi.ChannelIdentity{
		Account: id.Account, Principal: string(id.Principal),
	}
	if id.Display != "" {
		item.Display = ptr(id.Display)
	}
	if id.Unreadable {
		// Shown as broken rather than hidden. The runtime refuses an ask
		// on this row and names it, and an operator sent to fix it needs
		// to be able to see it.
		item.Unreadable = ptr(true)
	}
	if id.Misplaced {
		// Same reason, other fault: this one is readable and stored where
		// nothing reads it, so it grants nobody anything while looking
		// exactly like a binding that does.
		item.Misplaced = ptr(true)
	}
	return item
}
