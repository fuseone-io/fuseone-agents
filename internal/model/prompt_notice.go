package model

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/fuseone/agents/internal/domain"
	"github.com/fuseone/agents/internal/engine"
)

/*
noticeNote names the rooms $fuseone.notify reaches in this run (NT-022).

The names are the ones sealed on run_started, so the note belongs to the
stable prefix: nothing the run does changes them. Each is quoted, because a
room's label is an administrator's free text and the model must copy it
exactly, not read it as part of the sentence around it. Without the tool on
offer the note says nothing; naming rooms the model cannot reach would invite
it to try.
*/
func noticeNote(in engine.PlanInput, schemas ToolSchemas, offered names) string {
	if schemas == nil || len(in.State.NoticeDestinations) == 0 ||
		!toolOffered(in.Tools, schemas, domain.ToolNotify) {
		return ""
	}
	quoted := make([]string, len(in.State.NoticeDestinations))
	for i, room := range in.State.NoticeDestinations {
		quoted[i] = strconv.Quote(room.Name)
	}
	return fmt.Sprintf(
		"Notices are available through `%s`. It posts a short plain-text notice to one of these rooms, named exactly as listed: %s. The platform adds a header naming this agent and run. Use it to tell people something they need to know; it is not a way to answer the person who asked. Never put secrets or credentials in a notice. A result saying the notice was queued means it was accepted for posting: it has not been posted yet, and posting can still fail.",
		offered.wire[domain.ToolNotify], strings.Join(quoted, ", "))
}
