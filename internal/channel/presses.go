package channel

/*
ReceivesPresses answers whether a connection can receive what somebody presses
on its messages, which is what lets those messages carry buttons.

Over HTTP the press is proved by the signing secret. Over Socket Mode it
arrives down the session the app-level token opens, and that session is the
proof. Anything else — a mode this version does not know, a credential
missing for the mode in use — offers no button, because a button that cannot
come back promises a surface that is switched off.
*/
func ReceivesPresses(conn Connection, creds Credentials) bool {
	switch {
	case DeliversOverSocket(conn.DeliveryMode):
		return creds.AppToken != ""
	case DeliversOverHTTP(conn.DeliveryMode):
		return creds.Signing != ""
	default:
		return false
	}
}
