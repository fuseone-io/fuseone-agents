package httpapi

import "github.com/fuseone/agents/internal/trigger"

// NoticeRooms lists the rooms an agent may notify in a scope (NT-022).
type NoticeRooms interface {
	trigger.NoticeRooms
}

// WithNoticeRooms wires the rooms a run started here is sealed with, as every
// other way a run starts is.
func (s *Server) WithNoticeRooms(rooms NoticeRooms) *Server {
	s.noticeRooms = rooms
	return s
}
