package domain

// ToolNotify is the platform's own way for an agent to tell a room something
// (NT-022). The room is one an administrator opted in to agent notices, the
// model only picks it by name from the list sealed when the run started, and
// the platform posts the words under its own header. A guarded write: see
// internal/gate/guarded.go for what that waives and what it does not.
const ToolNotify ToolID = "$fuseone.notify"

/*
NoticeDestination is one room a run may notify, sealed on run_started.

Name is what the model picks. Channel and Conversation are the binding: the
connection and the conversation the name meant when the run started. A notice
is queued and posted against the binding, never against the name, so a label
reused by another room later never redirects one. Eligibility is checked
again on queuing and before every send; sealing the list decides what the
model is offered, not what is still allowed.
*/
type NoticeDestination struct {
	Name         string `json:"name"`
	Channel      string `json:"channel"`
	Conversation string `json:"conversation"`
}
