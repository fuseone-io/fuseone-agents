package connectortools

import (
	"context"
	"errors"

	"github.com/fuseone/agents/internal/engine"
)

// cloudflareFailure turns a remote error into the result a run records.
func cloudflareFailure(err error) (engine.ToolResult, error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return engine.ToolResult{}, err
	}
	// A list past the instance's size sends the operator to maxEntries, not
	// to the network.
	if errors.Is(err, errCloudflareListTooLarge) {
		return failed(CodeConnectorListTooLarge), nil
	}
	// The class and never the body: an authorization refusal, a missing
	// list and a plain failure each send the operator to a different fix.
	var remote cloudflareRemoteError
	if errors.As(err, &remote) {
		switch remote.status {
		case 401, 403:
			return failed(CodeConnectorUpstreamAuth), nil
		case 404:
			return failed(CodeConnectorUpstreamNotFound), nil
		}
	}
	return failed(CodeConnectorUpstreamFailed), nil
}
