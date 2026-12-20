package admin

import (
	"encoding/json"
	"fmt"

	"github.com/fuseone/agents/internal/domain"
)

// decodeRuling reads a ruling as encodeRuling stored it.
func decodeRuling(name string, raw []byte) (domain.ToolClassification, error) {
	var stored struct {
		Effect        string `json:"effect"`
		Untrusted     bool   `json:"untrusted"`
		Reason        string `json:"reason"`
		CompensatedBy string `json:"compensated_by"`
		Dedupe        *struct {
			WindowSeconds int      `json:"window_seconds"`
			ArgPaths      []string `json:"arg_paths"`
		} `json:"dedupe"`
		Digest            string                  `json:"digest"`
		AlsoJudged        []string                `json:"also_judged"`
		MatchedSuggestion domain.SuggestionSource `json:"matched_suggestion"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return domain.ToolClassification{}, fmt.Errorf("admin: decode ruling for %s: %w", name, err)
	}
	effect, err := domain.ParseEffect(stored.Effect)
	if err != nil {
		// A row nobody can read is not silently treated as anything: reading
		// a corrupt record as a classification would turn it into a
		// permission.
		return domain.ToolClassification{}, fmt.Errorf("admin: ruling for %s: %w", name, err)
	}
	dedupe := domain.ToolDedupe{}
	if stored.Dedupe != nil {
		dedupe = domain.ToolDedupe{
			WindowSeconds: stored.Dedupe.WindowSeconds, ArgPaths: stored.Dedupe.ArgPaths,
		}
		if err := dedupe.Validate(); err != nil {
			return domain.ToolClassification{}, fmt.Errorf("admin: ruling for %s: %w", name, err)
		}
	}
	return domain.ToolClassification{
		Tool: domain.ToolID(name), Effect: effect, Untrusted: stored.Untrusted, Reason: stored.Reason,
		CompensatedBy: domain.ToolID(stored.CompensatedBy), Dedupe: dedupe,
		Digest: stored.Digest, AlsoJudged: stored.AlsoJudged,
		MatchedSuggestion: stored.MatchedSuggestion,
	}, nil
}
