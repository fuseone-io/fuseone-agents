// Command agentd is the FuseOne Agents server.
//
// One binary, one Postgres, nothing else required (PRD DE-01). Subcommands
// select the role a process plays inside the installation.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/fuseone/agents/internal/authoring/drafts"
	"github.com/fuseone/agents/internal/channel"
	"github.com/fuseone/agents/internal/channel/connect"
	"github.com/fuseone/agents/internal/connectortools"
	"github.com/fuseone/agents/internal/settings"
	"github.com/fuseone/agents/internal/vault"

	"github.com/fuseone/agents/internal/admin"

	"github.com/fuseone/agents/internal/audit"
	"github.com/fuseone/agents/internal/auth"
	"github.com/fuseone/agents/internal/authoring"
	"github.com/fuseone/agents/internal/engine"
	"github.com/fuseone/agents/internal/finops"
	"github.com/fuseone/agents/internal/httpapi"
	"github.com/fuseone/agents/internal/known"
	"github.com/fuseone/agents/internal/ledger"
	"github.com/fuseone/agents/internal/memory"
	"github.com/fuseone/agents/internal/notify"
	"github.com/fuseone/agents/internal/policy"
	"github.com/fuseone/agents/internal/regression"
	"github.com/fuseone/agents/internal/scope"
	"github.com/fuseone/agents/internal/spec"
	"github.com/fuseone/agents/internal/standing"
	"github.com/fuseone/agents/internal/ticket"
	"github.com/fuseone/agents/internal/trigger"
	"github.com/fuseone/agents/internal/web"
	"github.com/fuseone/agents/internal/workitem"
)

// The serve command: the HTTP API and the console, and everything they read.

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "listen address")
	dsn := fs.String("dsn", os.Getenv("DATABASE_URL"), "PostgreSQL connection string; in-memory when empty")
	demo := fs.Bool("demo", false, "seed the ledger with example runs")
	baseURL := fs.String("base-url", envOr("FUSEONE_BASE_URL", "http://127.0.0.1:8080"),
		"the console's public URL; identity providers redirect back to it")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx := context.Background()

	if err := waitForStartupPostgres(ctx, *dsn); err != nil {
		return err
	}

	store, err := openStore(ctx, *dsn)
	if err != nil {
		return err
	}

	identity, err := openIdentity(ctx, *dsn, *baseURL)
	if err != nil {
		return err
	}
	content := demoContent(identity)
	if *demo {
		if err := seedDemo(ctx, store, content); err != nil {
			return fmt.Errorf("seed demo: %w", err)
		}
		slog.Info("seeded demo ledger")
	}

	api := ledgerAPI(store, version)
	if identity == nil {
		// The database branch below wires its own Postgres store; without
		// one, the console reads the store the demo was seeded into.
		api = api.WithContent(content)
	}
	// Held outside the block that builds it, because the channel hook is
	// mounted with the routes rather than with the administration area.
	var channels *admin.Channels
	var settingsStore *settings.Store
	// The master key, when set: GitHub webhooks seal their secret with it, and
	// the hook route mounted below opens it again.
	var masterVault *vault.Vault
	if identity != nil {
		// The administration area needs a database: it is where rulings and
		// their trail live. An installation on the in-memory ledger serves
		// runs and answers the admin endpoints empty.
		// One per process: its fence holds connections outside the pool, and that
		// budget only means something while there is one of it.
		corpus := regression.NewStore(identity.pool)
		draftStore := drafts.NewStore(identity.pool).WithCorpusFence(corpus)
		curator := admin.NewCurator(identity.pool)

		// The vault is optional here and required in the worker. This process
		// reports that a credential exists; it never opens one. Refusing to
		// boot without the key would stop an installation that has not
		// configured a provider yet from starting at all — and configuring one
		// is what the administration area is for.
		v, err := openVault()
		switch {
		case errors.Is(err, vault.ErrNoKey):
			slog.Warn("no master key; credentials cannot be stored from the console until one is set",
				"variable", vault.KeyEnv)
		case err != nil:
			// Set and wrong is not the same as unset. Warning here let a
			// console serve happily beside workers crash-looping on the same
			// value, which is a configuration mistake dressed as a broken
			// image.
			return fmt.Errorf("%s is set but unusable: %w", vault.KeyEnv, err)
		}
		// The ledger, held under its own name: `store` below is the settings
		// store and shadows it, and the battery gate needs the ledger.
		runs := store
		masterVault = v
		settingsStore = settings.NewStore(identity.pool, v)
		store := settingsStore
		// Forgetting health on removal, because this is the process that serves
		// the delete: without it a removed server stays on the screen as one
		// nobody configured, which cannot be edited or removed.
		integrations := admin.NewIntegrations(identity.pool, store).
			ForgettingHealth(admin.NewHealth(identity.pool))
		// Where runs report, and a way to prove the bot was invited without
		// waiting for one to park (NT-005 stage 1).
		drivers := connect.New(store)
		// The configured providers, built once: the authoring assistant asks
		// them to write, and the editor asks them how large an instruction is.
		providers := assistants(ctx, integrations)
		shipped, err := known.Load()
		if err != nil {
			return fmt.Errorf("load the known servers: %w", err)
		}
		// The driver table, so an inbound rule cannot be written for a
		// connection this binary has no way to talk to.
		channels = admin.NewChannels(identity.pool, store, drivers).
			// Who may be named to ask in a conversation (NT-026): judged by the
			// people who may start there, in the catalogue's current scopes.
			WithAskers(admin.NewAskerRule(auth.NewPostgres(identity.pool), spec.NewRegistry(identity.pool)))
		connectorSettings := connectortools.NewSettings(store)
		connectorInstances := admin.NewConnectorInstances(identity.pool, store)
		// Every door that makes a version current moves its schedules and webhooks in
		// the same transaction (#416): publishing from a file or the workbench, and
		// activating. Files reconcile at start-up as well, for agents kept in git.
		publisher := spec.NewPublisher(identity.pool, engine.SystemClock{}).
			WithReconciliation(trigger.NewPostgresSchedules(identity.pool), webhooksWith(identity.pool, masterVault))
		api = api.WithChannels(channels, drivers).
			WithChannelListing(drivers).
			WithCompanies(admin.NewCompanies(identity.pool)).
			WithAdministration(curator,
				notify.NewToolList(workitem.NewToolList(memory.NewToolList(connectortools.NewToolList(curator, connectorSettings)))),
				integrations).
			// What a ruling judged, for the second look at a tool its server
			// changed since.
			WithToolDefinitions(curator).
			// A person signing in to a remote MCP server from their browser,
			// back at this installation's address.
			WithMCPSignIn(mcpSignIn(integrations, *baseURL)).
			WithConnectorInstances(connectorInstances).
			// The rooms a run started from the console may notify (NT-022).
			WithNoticeRooms(channel.NewConfigured(store)).
			// What became of each notice a run queued, from the queue the
			// worker posts from (NT-022).
			WithNotices(notify.NewPostgres(identity.pool)).
			WithAgents(spec.NewRegistry(identity.pool)).
			// The stages a version declares, read one version at a time.
			WithDefinitions(spec.NewRegistry(identity.pool)).
			WithCeilings(admin.NewBudgets(identity.pool, store)).
			// The same store the worker writes into. Without it the console
			// can show that an approval is pending but not what it is for,
			// which is the one thing the approver needs.
			WithContent(ledger.NewContent(identity.pool)).
			// The same store, filing the case sets a simulation is run
			// against. A set is real customer records and belongs under the
			// installation's retention like every other bulky payload (AU-04).
			WithCases(ledger.NewContent(identity.pool)).
			WithMemory(memory.NewPostgres(identity.pool)).
			// What a memory is proved against when somebody brings it back:
			// the run it cites and the bytes that run produced. Without this
			// the console can disable a memory and never reactivate one.
			WithMemoryEvidence(runs, ledger.NewContent(identity.pool)).
			// The corrections a future version is checked against (FU-12),
			// and the last battery run against a version — which is what
			// stands between a broken corpus and somebody starting the agent.
			WithRegressions(corpus).
			WithBatteries(runs).
			// How long content is kept, and erasing it on request. Its own
			// permission: the one act here nobody can undo.
			// The key exports are signed with, and its public half.
			WithSigning(admin.NewSigning(identity.pool, store)).
			WithMoney(admin.NewMoney(identity.pool, store)).
			WithPlanningSpend(finops.NewSpend(identity.pool)).
			WithStdioEgressNetworkPolicyDeclared(
				os.Getenv("FUSEONE_STDIO_EGRESS_NETWORK_POLICY_DECLARED") == "true",
			).
			WithBranding(admin.NewBranding(identity.pool, store)).
			WithBrandAssets(admin.NewBrandAssets(identity.pool)).
			WithRetention(
				admin.NewRetention(identity.pool, store),
				admin.NewErasures(identity.pool, ledger.NewContent(identity.pool),
					admin.NewRetention(identity.pool, store), corpus).WithAuthoring(draftStore),
			).
			WithWebhooks(webhooksWith(identity.pool, masterVault)).
			WithAudit(audit.NewPostgres(identity.pool)).
			WithHealth(admin.NewHealth(identity.pool)).
			WithPolicies(policy.NewStore(identity.pool)).
			WithStandingApprovals(standing.NewStore(identity.pool), admin.NewStandingTrail(identity.pool)).
			WithAreas(scope.NewStore(identity.pool)).
			WithRates(integrations).
			WithAuthoring(authoring.NewStore(identity.pool, store)).
			WithAssistants(providers, authoring.NewStore(identity.pool, store)).
			// What an instruction costs, asked of the model that will read
			// it. Nothing on this side can compute it.
			WithTokenisers(providers).
			// Which providers a definition may name as its fallback. The
			// same registry, so a name configured but sealed here — this
			// process holds no vault — still counts as configured.
			WithProviderNames(providers).
			// What the platform ships about servers other people publish, so
			// the Curator confirms a proposal instead of inventing one per
			// tool name. It never becomes a classification on its own.
			WithKnown(shipped).
			WithPauses(spec.NewState(identity.pool)).
			// Taking an agent out of circulation, which is the only
			// removal there is: nothing here deletes a version.
			WithRetirements(spec.NewState(identity.pool)).
			// The workbench's drafts (NT-018 1b): working state beside the
			// versions, never one of them.
			WithDrafts(draftStore).
			// Candidates sealed from it, each seen only in its sealed scope (NT-018 phase 2).
			WithCandidates(spec.NewCandidateReader(identity.pool, ledger.NewContent(identity.pool))).
			// Activating one, or a published version, through the publication's locks.
			WithActivations(spec.NewActivations(publisher,
				spec.NewCandidateReader(identity.pool, ledger.NewContent(identity.pool)))).
			// The workbench's conversation (NT-018 phase 3): the same
			// registry, for the model, its price and a scope's providers.
			WithTurnModels(providers).
			WithStops(admin.NewStops(identity.pool)).
			WithMarks(admin.NewMarks(identity.pool)).
			WithComposition(spec.NewRegistry(identity.pool)).
			WithReplays(httpapi.NewReplays(
				policy.NewStore(identity.pool).Policies,
				spec.NewRegistry(identity.pool).Pack,
			)).
			WithStages(spec.NewState(identity.pool)).
			WithPromotions(spec.NewState(identity.pool)).
			WithPublisher(publisher)

		// Who may sign in, and what signing in grants. Saving registers the
		// provider straight away, so a configuration never needs a restart to
		// take effect — and start-up loads what is already stored.
		identityStore := admin.NewIdentity(identity.pool, store)
		identity.routes.WithIdentityProviders(identityStore)
		api = api.WithIdentity(identityStore, identity.oidc).
			WithPeople(auth.NewPostgres(identity.pool)).
			WithServiceAccounts(auth.NewPostgres(identity.pool)).
			// The narrow list an agent's author picks recipients from. The
			// same store, a different question: who may decide here, by name,
			// with no authority over the directory needed to ask it.
			WithEligibleApprovers(auth.NewPostgres(identity.pool)).
			// And the people who do not come from a provider at all, which
			// on an installation's first day is everybody.
			WithAccounts(auth.NewLocal(identity.pool, auth.NewPostgres(identity.pool)))
		registerProviders(ctx, identityStore, identity.oidc)
	}

	apiHandler := apiHandlerFor(api)

	// The API owns /api/; everything else is the console, which falls back to
	// index.html so browser routing works on a hard refresh. Ordering matters:
	// an unmatched /api path must 404 as JSON, never as the SPA shell.
	root := http.NewServeMux()

	// Authentication is required for the API and only for the API. The sign-in
	// routes below must stay reachable to an anonymous caller — that is how a
	// caller becomes authenticated — and the console's static assets carry
	// nothing worth protecting.
	if identity != nil {
		root.Handle("GET /api/v1/branding", apiProblems(apiHandler))
		root.Handle("/api/", apiProblems(identity.auth.Middleware(apiHandler)))
		root.Handle("GET /api/v1/me", identity.auth.Middleware(http.HandlerFunc(httpapi.MeHandler)))
		// Both probes are reachable without a credential. A probe cannot hold
		// one, and a health check that answers 401 reads as a dead pod to
		// every orchestrator — they report status and version, nothing a
		// caller could not learn by connecting.
		root.Handle("GET /api/v1/healthz", apiProblems(apiHandler))
		root.Handle("GET /api/v1/readyz", apiProblems(apiHandler))
		identity.routes.Mount(root)
		mountMCPSignInReturn(root, api, identity.auth.Middleware)
		// Uploaded logos and icons, outside the session middleware for the
		// same reason as branding itself: the sign-in screen shows them.
		httpapi.NewBrandAssetRoute(admin.NewBrandAssets(identity.pool)).Mount(root)

		// What a conversation says back (NT-005 stage 2). Outside /api/v1 and
		// outside the session middleware on purpose: it is a vendor's webhook,
		// it carries no cookie, and what authenticates it is a signature this
		// installation checks rather than anything the API knows about.
		if channels != nil {
			// The door reads two things and can do nothing else: the secret
			// that says a request is genuine, and who the account it names
			// speaks for. It is handed neither the driver table nor any act
			// that configures.
			hooks := httpapi.NewChannelHooks(
				api, admin.NewChannelDoor(identity.pool, settingsStore), identity.dir,
				time.Now, slog.Default()).
				// Where an ask waits between arriving and being opened. The
				// events path acknowledges only what it has already written
				// down, so a process that dies after answering has not lost
				// the question.
				WithArrivals(channel.NewInbox(identity.pool)).
				WithWatchRules(channel.NewConfigured(settingsStore)).
				WithTicketRoutes(channel.NewTicketRoutes(
					settingsStore, ticket.NewPostgres(identity.pool))).
				WithSeenAccounts(channels)
			hooks.Mount(root)
			hooks.MountEvents(root)
		}

		// Webhooks are outside the session middleware on purpose: the caller
		// is an ERP or a CRM, not a person with a browser. They are
		// authenticated by a secret an operator generated, and a path with no
		// secret answers exactly like a path that does not exist.
		webhookDoor(identity.pool, store, masterVault).Mount(root)
	} else {
		mountOpen(root, apiHandler)
	}

	root.Handle("/", web.Handler())

	srv := &http.Server{
		Addr:              *addr,
		Handler:           withRequestLog(withBodyLimit(root)),
		ReadHeaderTimeout: 10 * time.Second,
		// ReadTimeout bounds reading the request, body included: without it a
		// slow trickle holds a connection for ever. Responses are untouched,
		// so the run event stream stays long-lived; no write timeout for the
		// same reason.
		ReadTimeout: 60 * time.Second,
		IdleTimeout: 120 * time.Second,
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", *addr, "version", version, "console_embedded", web.Embedded())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	select {
	case err := <-errc:
		return err
	case <-sigCtx.Done():
		slog.Info("shutting down")
	}

	// In-flight requests finish; runs survive regardless because their state
	// is in the ledger, not in this process (PRD DE-15).
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
