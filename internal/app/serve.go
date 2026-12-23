package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/curator"
	"github.com/madkoding/motita/internal/gateway"
	"github.com/madkoding/motita/internal/gitforge"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/logx"
	"github.com/madkoding/motita/internal/netrules"
	"github.com/madkoding/motita/internal/procedures"
	"github.com/madkoding/motita/internal/sandbox"
	"github.com/madkoding/motita/internal/tui"
	"github.com/madkoding/motita/internal/voice"
)

// lifecycle is how a gateway process can be ended from inside it.
//
// restart is what the updater calls once a new binary is installed; shutdown is what
// POST /v1/shutdown calls, the graceful stop `gateway stop` asks for where there is no SIGTERM
// (Windows). Both are nil for the gateway inside a terminal's interface, whose lifetime belongs to
// that terminal (see gateway.Options.Restart and gateway.Options.Shutdown).
type lifecycle struct {
	restart  func()
	shutdown func()
}

// updateAPIURL is the release API the gateway's updater asks. Empty, the production value,
// means GitHub's. It is a package variable rather than a field of Options because it is a seam
// for the suite as a whole: every test that starts a real gateway (and the text interface, which
// asks its gateway for updates on start) would otherwise reach api.github.com, so TestMain
// points it at a local address once instead of each test remembering to.
var updateAPIURL string

// runServe runs the gateway and no interface.
//
// The runner is the same tui.AppRunner the text interface uses, which is the whole point of the
// design: there is ONE agent, and a client on a phone and a terminal in front of the machine talk
// to the same conversation, the same procedure library and the same memory.
func (op Options) runServe(
	ctx context.Context, fl flags, cfg config.Config, engine *llm.Client, box *sandbox.Sandbox, log *logx.Logger,
) int {
	// owned=false: this IS the service the user asked for. It stops when it is told to, and nothing
	// about the interface's lifetime has any say over it.
	// An upgrade ends this process by cancelling the same context a signal does, so there is ONE
	// way to stop and one shutdown. What differs is only what happens AFTER it: the flag says the
	// stop was an upgrade, and the new binary is started once the old one has let go of its port.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var upgraded atomic.Bool
	restart := func() {
		upgraded.Store(true)
		stop()
	}

	srv, err := op.startGateway(fl, cfg, engine, box, log, false, lifecycle{restart: restart, shutdown: stop})
	if err != nil {
		fmt.Fprintf(op.Err, "the gateway could not start: %v\n", err)
		return ConfigError
	}
	closeGateway := op.runGatewayLoop(srv, log, cfg.Agent.ShutdownTimeout)

	// Serve until the process is asked to stop. The signal handling already in run() cancels
	// this context; nothing else ends a server.
	<-ctx.Done()
	log.Info("the gateway is shutting down")
	closeGateway()

	// The description of a gateway that is no longer listening is worse than none: discovery trusts
	// it, and the next start would probe an address nothing answers on before deciding to bring its
	// own up. Removed here rather than by the client, because this process is the one that knows it
	// has stopped.
	_ = gateway.RemoveServiceFile(op.serviceFilePath())

	// The replacement is started LAST, after the listener is closed and the description removed:
	// started earlier it would find the port taken, exit, and leave no gateway at all. It is the
	// same spawn `gateway start` uses, so it comes up on the same configuration and address, as
	// the new binary at ExePath.
	if upgraded.Load() {
		// Not the cancelled ctx: that one is the reason we are here, and a spawn bound to it
		// would be killed before it started.
		if err := op.SpawnGateway(context.Background(), op.spawnSpec(fl)); err != nil {
			log.Error("the upgraded gateway could not be started", "error", err)
			return RunError
		}
		log.Info("the upgraded gateway was started")
	}
	return Success
}

// runGatewayLoop starts the server in the background and returns the function that shuts it
// down.
//
// It is shared by both modes on purpose: -serve and the interface differ in what they DRAW, not
// in how the gateway is run, and two copies of this would be two places for the shutdown to
// drift. The interface in particular would silently stop closing its gateway if only one copy
// were fixed.
//
// The returned function is what the caller defers, and it does not block the shutdown on a
// client that never goes away: Server.Close is bounded by timeout, the configured graceful
// shutdown (agent.graceful_shutdown_timeout).
//
// It is bounded by a FRESH context and not by the process's. That one is what was cancelled to
// start the shutdown, so by the time the shutdown runs it is already done: a Close bounded by it
// gave every open stream no time at all, cut them instead of letting them end, and left the
// runs' final saves racing the process exit.
func (op Options) runGatewayLoop(srv *gateway.Server, log *logx.Logger, timeout time.Duration) func() {
	go func() {
		serve := func(*gateway.Server) error { return srv.Serve() }
		if op.ServeGateway != nil {
			serve = op.ServeGateway
		}
		if err := serve(srv); err != nil {
			log.Error("the gateway stopped with an error", "error", err)
		}
	}()

	closeGateway := func(_ *gateway.Server, closeCtx context.Context) error { return srv.Close(closeCtx) }
	if op.CloseGateway != nil {
		closeGateway = op.CloseGateway
	}
	return func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := closeGateway(srv, closeCtx); err != nil {
			log.Warn("the gateway did not shut down cleanly", "error", err)
		}
	}
}

// startGateway binds the listener and returns the running server.
//
// The token is read or created here rather than in the TUI, because BOTH modes need it and a
// server that generated one in two places would eventually generate two.
//
// owned says whether the process that asked for this gateway is responsible for shutting it down.
// It is written into the service file and NOT inferred from who called what, because the inference
// is wrong in the case that matters: a user starts a service and then opens a terminal, and "the
// interface started it" would be false - the interface found it. Getting it wrong either kills a
// service the user asked to keep, or leaks one nobody asked for.
//
// The file is written with the EFFECTIVE address (srv.Addr()), not the one that was asked for: with
// a port of 0 the real port is chosen at bind time, and writing the zero down would leave a file
// nobody can use.
//
// life is how the service ends: see lifecycle.
func (op Options) startGateway(
	fl flags, cfg config.Config, engine *llm.Client, box *sandbox.Sandbox, log *logx.Logger, owned bool,
	life lifecycle,
) (*gateway.Server, error) {
	if strings.EqualFold(strings.TrimSpace(fl.gateway), "off") {
		return nil, errors.New("the gateway was turned off with -gateway off")
	}
	// The token is generated BEFORE the listener is bound: a gateway that could not keep its
	// token must not be listening at all, and a listener that opened first would have to be
	// closed again on a path nothing exercises.
	token, err := gateway.LoadOrCreateToken(cfg.Gateway.TokenFile)
	if err != nil {
		return nil, err
	}
	listen := cfg.GatewayListen()
	if v := strings.TrimSpace(fl.gateway); v != "" {
		listen = v
	}
	runner := tui.NewAppRunner(op.Out, op.Err, cfg, engine, box, log)

	// ONE procedure store for every conversation this process will ever hold.
	//
	// Shared deliberately: the store is the library AND its usage ledger, and the ledger is a
	// file read once into memory. Two conversations with two stores over one file would each save
	// their own view over the other's.
	// One store means one in-memory truth, and the ledger's lock makes it safe from two runs.
	store := procedures.Open(cfg, log)
	runner.UseStore(store)

	// The maintenance pass this process can trigger from a front end. It is built even
	// when the periodic pass is DISABLED: `POST /v1/curator/run` is a person asking for
	// a pass now, and somebody who turned the schedule off has not asked for the command
	// to disappear.
	cur := curator.New(cfg.Curator, store, engine, log, buildSkillRunner)

	// The background self-improvement fork, built ONCE for this process.
	//
	// It used to be built only inside runPlan, which is the command line's one-shot plan run:
	// the served gateway therefore had no review at all, and a conversation held in the browser
	// never produced a skill on its own. It is built here, where the ONE store is, and handed to
	// the runner every conversation in this process shares.
	//
	// It is built even when the review is configured OFF, and that is deliberate: the fork's
	// MaybeRun is the single place that reads cfg.Review.Enabled. A second test of the same
	// switch, here, is how the two would drift apart.
	reviewer := op.newReview(cfg.Review, engine, store, log, buildSkillRunner)
	runner.SetReview(reviewer)

	// NewService is what lets a client open a conversation of its own. It is wired in BOTH modes,
	// because the interface's gateway IS the gateway -serve starts: the difference between them is
	// what they DRAW, not who may talk to them.
	newService := func() (gateway.Service, error) {
		r := tui.NewAppRunner(op.Out, op.Err, cfg, engine, box, log)
		r.UseStore(store)
		// Every conversation gets the same fork: one library, one review budget.
		r.SetReview(reviewer)
		return r, nil
	}

	// The origin rules are PARSED here, once, and the parsed policy is what the server enforces.
	//
	// Parsing at startup rather than per request is deliberate: a malformed rule has to fail while
	// the gateway is being built, where the failure is a message on the terminal that names the
	// offending entry - not on the first request from an origin the operator believed they had
	// allowed, where the only symptom is a 403 that looks like a bug.
	allow, err := netrules.Parse(cfg.Gateway.Allow)
	if err != nil {
		return nil, fmt.Errorf("gateway.allow: %w", err)
	}

	// schedule.enabled=false means NOTHING is scheduled, which is why the directory is
	// WITHHELD rather than merely ignored: the store the gateway opens is the thing that
	// persists the tasks and runs the watcher, and a store opened with a watcher running IS
	// scheduling - exactly what the setting asks not to happen.
	scheduleDirValue := scheduleDir()
	if !cfg.Schedule.Enabled {
		scheduleDirValue = ""
	}

	// A key saved from the browser's settings goes beside the file this gateway runs on, and a
	// provider switch in any conversation must find it there.
	config.UseCredentialsBeside(resolvedConfigPath(fl))
	config.UseSecretsBeside(resolvedConfigPath(fl))
	if path := resolvedConfigPath(fl); path != "" {
		// What each provider has consumed outlives a restart, in a file beside the configuration.
		llm.PersistUsage(filepath.Join(filepath.Dir(path), "usage.json"))
	}
	srv, err := op.newGateway(gateway.Options{
		Service:     runner,
		NewService:  newService,
		MaxSessions: cfg.Gateway.MaxSessions,
		// The conversations' archives live beside the configuration, like the sessions.
		// Deleting a conversation deletes its own.
		ContextDir: config.ContextDir(),
		// Opt-in: a session with no project gets a plain directory unless this is set.
		FreeSessionGit: cfg.Gateway.FreeSessionGit,
		Listen:         listen,
		Token:          token,
		Allow:          allow,
		Hosts:          cfg.Gateway.Hosts,
		Origins:        cfg.Gateway.Origins,
		MaxBodyKB:      cfg.Gateway.MaxBodyKB,
		Version:        op.Version,
		ExePath:        op.ExePath,
		// Empty outside the tests: GitHub's release API.
		UpdateAPIURL: updateAPIURL,
		// The git logins: the connection the user makes in the settings, which the
		// credential helper then serves to every git a session runs.
		GitAuthDir: config.AuthDir(),
		GitMachine: gitforge.NewMachine(),
		Restart:    life.restart,
		Shutdown:   life.shutdown,
		Log:        log,
		// The interface is served from THIS mux, so the page and the API share an origin
		// and no proxy or CORS is involved anywhere.
		WebUI: cfg.Gateway.WebUI,
		// Sessions persist to ~/.motita/sessions so they survive a restart.
		SessionDir: sessionDir(),
		// Projects persist to ~/.motita/projects.
		ProjectDir: projectDir(),
		// What an agent produced for the person is kept in ~/.motita/artifacts.
		ArtifactDir: artifactDir(),
		// The memory is plain Markdown in ~/.motita/memory, so Obsidian can open it.
		MemoryDir:      config.MemoryDir(),
		MemoryCacheDir: config.MemoryCacheDir(),
		EvalsFile:      config.EvalsFile(),
		ArtifactDays:   cfg.Gateway.ArtifactDays,
		// Scheduled tasks persist to ~/.motita/schedules, and the resolution at which a
		// due task is noticed comes from the configuration: a second default here is how
		// the two drift.
		ScheduleDir:      scheduleDirValue,
		ScheduleMinEvery: cfg.Schedule.MinEvery,
		ScheduleTick:     cfg.Schedule.Tick,
		// The workspace under which project folders are created.
		WorkspaceDir: cfg.Agent.WorkspaceDir,
		// The library and the maintenance pass, as the gateway sees them. Both are
		// PROCESS-WIDE: the skill endpoints answer about the one store above, and the
		// pass is the same object the periodic curator would use.
		Skills:  skillAdapter{runner: runner},
		Curator: curatorAdapter{c: cur},
		// The interface language is read from, and saved into, the same file this process
		// loaded: resolvedConfigPath is the one answer to "which file", shared with run.
		ConfigPath: resolvedConfigPath(fl),
		UILanguage: cfg.UI.Language,
		// Speech input, off unless voice.enabled; the recording is forwarded, never stored.
		Voice:         voiceFor(cfg),
		WakePhrases:   cfg.Voice.WakePhrases,
		MaxAudioBytes: cfg.VoiceMaxAudioBytes(),
		// A change saved from the settings builds its transcriber the same way, without a restart.
		VoiceFrom: voiceFor,
		// The gateway's voice, off unless voice.tts.enabled; the text is forwarded, never stored.
		Speech: speechFor(cfg),
		// A change saved from the settings builds its voice the same way, without a restart.
		SpeechFrom:     speechFor,
		SpeechVoices:   cfg.TTSVoices(),
		SpeechMaxChars: cfg.TTSMaxChars(),
		// Local voices, downloaded on request to ~/.motita/voices from a fixed catalog.
		VoiceModels: voiceLibrary(),
		// The optional https listener, beside the plain one the local clients use.
		TLSListen: cfg.Gateway.TLS.Listen,
		TLSCert:   cfg.Gateway.TLS.Cert,
		TLSKey:    cfg.Gateway.TLS.Key,
		// What the settings page shows and changes about the gateway's reach. See network.go.
		AllowRules: cfg.Gateway.Allow,
		Tailscale:  op.Tailscale,
		// Phone notifications: the gateway's push key and the browsers subscribed, in
		// ~/.motita/push.
		PushDir:   pushDir(),
		PrefsPath: prefsPath(),
		// What got in the way, in ~/.motita/friction.jsonl: local, never sent anywhere.
		FrictionFile: frictionFile(),
		// The other computers: this gateway's identity and the ones it is connected to, in
		// ~/.motita/peers.json, and whether it announces itself and looks for the others.
		PeerFile:  peerFile(),
		Discovery: cfg.Gateway.Discovery,
	}, cfg)
	if err != nil {
		return nil, err
	}

	// Published AFTER the bind, because the address is only known then, and BEFORE anything is
	// served: a client that looked in that window would find nothing and start a second gateway.
	//
	// A failure to write it is REPORTED and not fatal. The file is a convenience - it carries the
	// token and the pid for the commands that act on a service - while the gateway itself is
	// reachable at its address either way, and the port is fixed by default so it is findable
	// without help. Refusing to serve because a home directory is not writable would turn a
	// read-only `$HOME` (a container running as an immutable user is the ordinary case) into "the
	// gateway does not work at all", which is a far worse failure than the one it would prevent.
	// The end-to-end run is what found this: it serves with `HOME=/`.
	if err := op.WriteServiceFile(op.serviceFilePath(), gateway.ServiceFile{
		Address: srv.Addr(),
		Token:   token,
		PID:     os.Getpid(),
		Owned:   owned,
		// Recorded from the SERVER, which knows what it bound. Writing the configured address here
		// would record what was asked for, and with a wildcard bind that is "[::]" or "0.0.0.0" -
		// neither of which a later `status`, `stop` or client could call.
		Reachable: srv.ReachableFromNetwork(),
		// Recorded from the SERVER too, for the same reason: the rules that are in force are the
		// ones this process parsed and is applying, not a second reading of the configuration by a
		// later command.
		Allow: srv.AllowDescription(),
	}); err != nil {
		if log != nil {
			log.Warn("the gateway is serving but could not record where it is, so "+
				"`gateway status` and `gateway stop` will not find it; it is at "+srv.Addr(),
				"error", err.Error(), "path", op.serviceFilePath())
		}
	}
	return srv, nil
}

// sessionDir returns the directory where conversations are persisted: ~/.motita/sessions.
// Empty when there is no home directory, which keeps the behaviour the tests have always had.
func sessionDir() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "sessions")
}

// artifactDir returns the directory where the files agents produced are kept: ~/.motita/artifacts.
func artifactDir() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "artifacts")
}

// projectDir returns the directory where projects are persisted: ~/.motita/projects.
func projectDir() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "projects")
}

// pushDir returns the directory where the phone notifications' key and subscriptions are kept:
// ~/.motita/push. Empty when there is no home directory, and then there are none.
// voiceLibrary is the catalog of local voices (and of the models the page listens with) and
// where they are kept, ~/.motita/voices, rid of what the catalog no longer has. Nil without a
// home directory.
func voiceLibrary() *voice.Library {
	d := config.Dir()
	if d == "" {
		return nil
	}
	lib := &voice.Library{Dir: filepath.Join(d, "voices"), Runtime: voice.OrtRuntime,
		Models: slices.Concat(voice.PiperVoices, voice.WhisperModels)}
	// What earlier catalogs downloaded and this one dropped (the Kokoro, Supertonic and
	// Chatterbox voices, the lower Piper tiers) is removed; a file
	// that cannot be is only left on disk, and the catalog is served all the same.
	_ = lib.Prune()
	return lib
}

func peerFile() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "peers.json")
}

// frictionFile is the friction journal: ~/.motita/friction.jsonl, empty without a home.
func frictionFile() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "friction.jsonl")
}

// prefsPath is the file the web page's preferences are kept in, beside the configuration.
func prefsPath() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "ui-prefs.json")
}

func pushDir() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "push")
}

// scheduleDir returns the directory where scheduled tasks are persisted:
// ~/.motita/schedules. Empty when there is no home directory, which keeps the behaviour
// the tests have always had - and which the end-to-end container exercises, because it
// runs with HOME=/.
func scheduleDir() string {
	d := config.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, "schedules")
}

// newGateway builds the gateway, or the replacement a test injected.
//
// It is a seam of the same shape as ServeGateway, CloseGateway, DiscoverGateway and NewClient,
// and it follows their rule: the injected function receives exactly what the real call receives,
// so what a test observes is the wiring itself rather than a copy of it. The configuration is
// handed over because the options are DERIVED from it, and a test that asserted on a second copy
// of the derivation would be testing the test.
func (op Options) newGateway(opts gateway.Options, cfg config.Config) (*gateway.Server, error) {
	if op.NewGateway != nil {
		return op.NewGateway(opts, cfg)
	}
	return gateway.Start(opts)
}

// voiceFor is the transcription service the configuration asks for, or nil when speech input is
// off. Nil is returned as an untyped nil on purpose: a nil pointer inside the interface would read
// as "on" to the gateway.
// speechFor is the gateway's voice of a configuration: nil when voice.tts is off.
func speechFor(cfg config.Config) gateway.SpeechService {
	if !cfg.Voice.TTS.Enabled {
		return nil
	}
	return voice.Speaker{
		BaseURL: cfg.TTSBaseURL(), APIKey: cfg.TTSAPIKey(),
		Model: cfg.Voice.TTS.Model, Format: cfg.Voice.TTS.Format, API: cfg.Voice.TTS.API,
	}
}

func voiceFor(cfg config.Config) gateway.VoiceService {
	if !cfg.Voice.Enabled {
		return nil
	}
	return voice.Transcriber{
		BaseURL: cfg.VoiceBaseURL(), APIKey: cfg.VoiceAPIKey(),
		Model: cfg.Voice.Model, Language: cfg.Voice.Language,
	}
}
