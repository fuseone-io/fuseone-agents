package main

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fuseone/agents/internal/admin"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/connect"
	"github.com/fuseone/agents/internal/settings"
)

// toolLapseSweep reads the whole catalogue, so it is slower than the refusals'
// sweep. A minute is still well before somebody finds a stopped agent.
const toolLapseSweep = time.Minute

const toolLapseLease = time.Minute

// watchToolLapses tells the people of a server's scope when the server
// redefined tools they had ruled on. The refusal itself is the catalogue's;
// this only says so before an agent does.
func watchToolLapses(
	ctx context.Context, store *settings.Store, pool *pgxpool.Pool, baseURL, owner string,
) {
	notice := channel.NewNotice(
		channel.NewConfigured(store),
		channel.NewRouter(connect.New(store)),
	)
	sweep(ctx, toolLapseSweep, "changed tools announced", func() (int, error) {
		return announceToolLapses(ctx, pool, notice, baseURL, owner)
	})
}

func announceToolLapses(
	ctx context.Context, pool *pgxpool.Pool, notice *channel.Notice, baseURL, owner string,
) (int, error) {
	listed, err := admin.NewCurator(pool).Tools(ctx)
	if err != nil {
		return 0, err
	}
	lapses := admin.NewToolLapses(pool)
	if err := lapses.Observe(ctx, listed); err != nil {
		return 0, err
	}
	pending, err := lapses.Claim(ctx, owner, toolLapseLease)
	if err != nil {
		return 0, err
	}
	sent := 0
	failures := []error{}
	for _, one := range pending {
		n, err := notice.AnnounceCount(ctx, one.Scope, toolLapseMessage(one, baseURL))
		sent += n
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if err := lapses.MarkAnnounced(ctx, one, owner, time.Now()); err != nil {
			failures = append(failures, err)
		}
	}
	return sent, errors.Join(failures...)
}

func toolLapseMessage(lapse admin.ServerLapse, baseURL string) channel.Message {
	m := channel.Message{Event: channel.EventToolsChanged, Scope: lapse.Scope, Server: lapse.Server}
	for _, one := range lapse.Tools {
		m.Tools = append(m.Tools, string(one.Tool))
	}
	if baseURL != "" {
		m.Link = baseURL + "/integrations/mcp/" + url.PathEscape(lapse.Server)
	}
	return m
}
