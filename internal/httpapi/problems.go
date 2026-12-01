package httpapi

import (
	"fmt"
	"net/http"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/httpapi/openapi"
)

/*
Refusals, named by a code rather than by a sentence.

The server said "Classificação inválida" to one caller and "Invalid stop" to
the next: half the refusals were in Portuguese, half in English, and none of
them went through i18n. A console in either language showed whichever the
server happened to hold, and a client that was not the console had nothing to
branch on but prose.

So the server names the condition and the reader chooses the words. `type`
carries a stable code, `detail` carries the particulars — an identifier, a
permission, a scope — and `title` is an English fallback for a client that
knows no codes. The alternative was negotiating on Accept-Language, which puts
two copies of every sentence in a Go binary and still leaves a machine client
parsing them.
*/

// Code is a stable name for a refusal. It appears in problem+json and in the
// console's catalogue, and it never changes once shipped.
type Code string

const (
	CodeNotFound     Code = "fuseone:not-found"
	CodeForbidden    Code = "fuseone:forbidden"
	CodeInvalidInput Code = "fuseone:invalid-input"
	CodeNotStored    Code = "fuseone:not-stored"
	CodeConflict     Code = "fuseone:conflict"
	// CodePreconditionFailed is a write refused by its If-Match: somebody else changed
	// the resource since the client read it. Its own code because the answer is to read
	// again and decide, which a generic conflict does not say.
	CodePreconditionFailed Code = "fuseone:precondition-failed"
	CodeUpstreamRefused    Code = "fuseone:upstream-refused"
	CodeUpstreamBusy       Code = "fuseone:upstream-busy"
	CodeUnavailable        Code = "fuseone:unavailable"
	// CodeSavedNotReachable is its own condition rather than a failure: the
	// configuration was stored and the far side did not answer. Saying only
	// "could not be reached" reads as nothing having been saved, beside a row
	// that just appeared on the screen.
	CodeSavedNotReachable Code = "fuseone:saved-not-reachable"
	// CodeNotSimulated is the one refusal the console answers with a route
	// rather than a sentence: an agent leaves Draft by being simulated, and
	// the useful reply is the way to do that.
	CodeNotSimulated Code = "fuseone:not-simulated"
	// CodeSimulatedRun is a person's decision on a simulated run: nothing it
	// held will ever happen, and a real approval on it would be a record of
	// a decision about nothing (NT-018 phase 0).
	CodeSimulatedRun Code = "fuseone:simulated-run"
	// CodeSourceInputErased is a run that cannot be opened from a recorded
	// one because the recorded input was erased or aged out (#16). Its own
	// code because the console says something specific: the content is gone
	// on purpose, and nothing will bring it back.
	CodeSourceInputErased Code = "fuseone:source-input-erased"
	// CodeStandingForbidden is a standing approval refused because the
	// agent's current version forbids them (#192). Its own code so the
	// console can say that the agent's definition is what refuses, and where
	// to change it, rather than print the store's sentence.
	CodeStandingForbidden Code = "fuseone:standing-forbidden"
	// CodeStageRefused is a publication refused by its own precondition: the
	// agent stands at the stage the publisher said it must not publish to.
	// Its own code so a publisher can tell it from a definition it got wrong.
	CodeStageRefused Code = "fuseone:stage-refused"
	// CodeVersionCollision is a publication whose version id already names other
	// bytes (NT-018). The id is 48 bits of the digest, so changing the
	// definition almost always gives another one, and a new collision is
	// refused the same way.
	CodeVersionCollision Code = "fuseone:version-collision"
	// CodeVersionDigestUnknown is a publication whose version id was published
	// before digests were kept, so nothing can show the bytes are the same
	// (NT-018). Changing the definition almost always gives another id.
	CodeVersionDigestUnknown Code = "fuseone:version-digest-unknown"
	// CodeCandidateUnreadable is a candidate whose every seal the caller may see
	// was erased, aged out or no longer matches its claim (NT-018 phase 2).
	CodeCandidateUnreadable Code = "fuseone:candidate-unreadable"
	// CodeCandidateScopeMoved is an activation of a version sealed in a scope the agent
	// no longer lives in (NT-018 phase 2).
	CodeCandidateScopeMoved Code = "fuseone:candidate-scope-moved"
	// CodeWebhookPathTaken is a version declaring a webhook path another agent already
	// answers on: activating it would aim that path's key at a different agent.
	CodeWebhookPathTaken Code = "fuseone:webhook-path-taken"
	// CodeIntegrationNameTaken is an integration whose name another scope
	// already holds (NT-019). Its own code, so the console can ask for another
	// name rather than report a failure. It never says which scope holds it.
	CodeIntegrationNameTaken Code = "fuseone:integration-name-taken"
	// CodeEgressNotAllowed is an MCP server outside the installation that
	// would send a request outside the platform's egress policy for its scope
	// (NT-019). The detail is the canonical origin refused and nothing else,
	// so the console can name it without parsing a sentence.
	CodeEgressNotAllowed Code = "fuseone:egress-not-allowed"
	// The move of a server out of the installation (NT-019): one stored at a
	// company or area already, published agents it would strand (listed
	// beside the problem), and a move sent without the revision it was read
	// at. Their own codes, so the console can say which.
	CodeServerNotAtInstallation Code = "fuseone:server-not-at-installation"
	CodeMoveStrandsAgents       Code = "fuseone:move-strands-agents"
	CodeUnsettledAttempts       Code = "fuseone:unsettled-attempts"
	CodePreconditionRequired    Code = "fuseone:precondition-required"
	// CodeNoMasterKey is a GitHub webhook's secret refused because the
	// installation has no master key to seal it with (#202). Its own code so
	// the console can say what to configure rather than report a failure.
	CodeNoMasterKey Code = "fuseone:no-master-key"
	// The two the memory form answers when what somebody typed looks like a
	// credential. Separate codes because the console does different things: one
	// is a refusal to explain, the other a question to ask. Neither carries the
	// text that triggered it.
	CodeMemorySecret       Code = "fuseone:memory-secret"
	CodeMemorySecretWarned Code = "fuseone:memory-secret-warned"
	// The two the sign-in flow answers with. Separate from the generic
	// refusals because the console does something with them rather than
	// showing them: one offers the sign-in button again, the other is what
	// the session gate waits for before rendering anything at all.
	CodeSignInFailed Code = "fuseone:sign-in-failed"
	CodeNotSignedIn  Code = "fuseone:not-signed-in"
	// The refusals of removing a person or replacing their grants. Separate
	// codes because the console says different things: change the group in the
	// provider, ask another administrator, grant identity management to
	// somebody else first, or that the person is gone.
	CodePersonNotLocal    Code = "fuseone:person-not-local"
	CodePersonIsYou       Code = "fuseone:person-is-you"
	CodePersonRemoved     Code = "fuseone:person-removed"
	CodeLastAdministrator Code = "fuseone:last-administrator"
	// The workbench conversation's refusals (NT-018 phase 3). Separate codes
	// because the console says different things: the assistant is off, its
	// model has no price, the day's ceiling is spent, another turn is on its
	// way, or the message is too long.
	CodeConversationOff      Code = "fuseone:conversation-off"
	CodeConversationUnpriced Code = "fuseone:conversation-unpriced"
	CodeConversationSpent    Code = "fuseone:conversation-spent"
	CodeTurnInFlight         Code = "fuseone:turn-in-flight"
	CodeTurnTooLarge         Code = "fuseone:turn-too-large"
	// Publishing from the workbench: the agent was published elsewhere since
	// the draft was based on it, the draft has no "never" block yet, or it
	// grants a tool no step reaches.
	CodeAgentMoved           Code = "fuseone:agent-moved"
	CodePublishNeedsNever    Code = "fuseone:publish-needs-never"
	CodePublishUnplacedTools Code = "fuseone:publish-unplaced-tools"
)

/*
refusal builds a problem body around a code.

The title is deliberately terse English and deliberately not a message: it
exists so a caller reading a raw response is not left guessing, and anything
that renders it to a person is doing the wrong thing.
*/
func refusal(status int, code Code, title, detail string) openapi.Problem {
	return openapi.Problem{
		Type: ptr(string(code)), Title: title, Status: status, Detail: ptr(detail),
	}
}

// notFound builds the shared problem body every 404 in the contract reuses.
//
// The identifier is the detail rather than part of a sentence: a console that
// wants to say "no run with id X" builds that around the code, and one that
// wants to say something else can.
func notFound(id string) openapi.NotFoundApplicationProblemPlusJSONResponse {
	return openapi.NotFoundApplicationProblemPlusJSONResponse(
		refusal(http.StatusNotFound, CodeNotFound, "Not found", id))
}

// forbidden names the permission and the scope, which is what somebody refused
// needs in order to ask the right person for it.
func forbidden(perm domain.Permission, scope domain.Scope) openapi.ForbiddenApplicationProblemPlusJSONResponse {
	return openapi.ForbiddenApplicationProblemPlusJSONResponse(
		refusal(http.StatusForbidden, CodeForbidden, "Forbidden",
			fmt.Sprintf("%s in %s", perm, scope)))
}

// invalid is a request the server understood and will not accept.
func invalid(detail string) openapi.Problem {
	return refusal(http.StatusBadRequest, CodeInvalidInput, "Invalid request", detail)
}

// notStored is a write the server accepted and could not complete.
func notStored(detail string) openapi.Problem {
	return refusal(http.StatusBadRequest, CodeNotStored, "Not stored", detail)
}

// conflicted is a request that contradicts the state it arrived at.
func conflicted(detail string) openapi.Problem {
	return refusal(http.StatusConflict, CodeConflict, "Conflict", detail)
}

// nameTaken is a write whose name another scope holds. The detail is fixed:
// the store's own message would be safe today, and a fixed one stays safe when
// that message changes.
func nameTaken() openapi.Problem {
	return refusal(http.StatusConflict, CodeIntegrationNameTaken, "Name taken",
		"another scope already holds this name; choose another")
}

// egressNotAllowed names the origin the egress policy refused.
func egressNotAllowed(origin string) openapi.Problem {
	return refusal(http.StatusBadRequest, CodeEgressNotAllowed, "Origin not allowed", origin)
}

// upstreamRefused is something outside this installation saying no.
func upstreamRefused(detail string) openapi.Problem {
	return refusal(http.StatusBadRequest, CodeUpstreamRefused, "Upstream refused", detail)
}

// upstreamRefusedLater is not a refusal of this request. The provider is
// overloaded, rate-limiting or unreachable, so a person should hear "try
// later" and not "the other side said no".
func upstreamRefusedLater(detail string) openapi.Problem {
	return refusal(http.StatusServiceUnavailable, CodeUpstreamBusy, "Upstream busy", detail)
}

// savedNotReachable is a configuration stored against something that did not
// answer. Both halves, because either alone is misleading.
func savedNotReachable(detail string) openapi.Problem {
	return refusal(http.StatusBadRequest, CodeSavedNotReachable,
		"Saved, but not reachable", detail)
}

// unavailable is something the installation depends on not answering.
func unavailable(detail string) openapi.Problem {
	return refusal(http.StatusBadGateway, CodeUnavailable, "Unavailable", detail)
}
