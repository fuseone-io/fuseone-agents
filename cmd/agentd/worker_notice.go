package main

import (
	"context"
	"time"

	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/connect"
	"github.com/fuseone/agents/internal/contextshare"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/memory"
	"github.com/fuseone/agents/internal/notify"
	"github.com/fuseone/agents/internal/worker"
	"github.com/fuseone/agents/internal/workitem"
)

// noticeSweep is how often queued notices are posted. Somebody asked for the
// notice and may be watching the room, and the queue's first retry is a
// minute away, so this sits well inside both.
const noticeSweep = 15 * time.Second

/*
platformLayers stacks the platform's own tools over the layer that reaches
tool servers: context reads, memory, notices, and the work-item claim
outermost, so no layer below, and no server, is ever asked to run a call the
engine executes itself.

A worker that reads no configuration still serves the notice, as the
installation's tool every platform tool is, and refuses every call: there is no
room to check and no queue to hold one.
*/
func (p *workerParts) platformLayers(tools engine.Tools, catalog engine.Catalog, metrics *worker.MetricsRegistry) *workitem.Layer {
	contextTools := contextshare.New(tools, catalog, p.content)
	memoryTools := memory.NewLayer(contextTools, contextTools, p.content, p.memory).WithMetrics(metrics)
	noticeTools := notify.NewLayer(memoryTools, memoryTools, p.content, nil, nil)
	if p.configPool != nil && p.settings != nil {
		noticeTools = notify.NewLayer(memoryTools, memoryTools, p.content,
			notify.NewPostgres(p.configPool), channel.NewConfigured(p.settings))
	}
	noticeTools.WithMetrics(metrics)
	return workitem.NewLayer(noticeTools, noticeTools)
}

// noticeSweeper posts queued notices through poster, rechecking each room in
// the configuration this worker reads.
func (p *workerParts) noticeSweeper(poster channel.Poster, baseURL string) *notify.Sweeper {
	return notify.NewSweeper(notify.NewPostgres(p.configPool), channel.NewConfigured(p.settings),
		p.content, poster, engine.SystemClock{}, baseURL)
}

// deliverNotices runs the notice sweep until the worker stops (NT-022).
func deliverNotices(ctx context.Context, p *workerParts, baseURL string, metrics *worker.MetricsRegistry) {
	sweeper := p.noticeSweeper(channel.NewRouter(connect.New(p.settings)), baseURL)
	channelSweepLoop(ctx, noticeSweep, channel.MetricTaskNoticesDelivered, "notices delivered", metrics, func() (int, error) {
		return sweeper.Sweep(ctx, 20)
	})
}
