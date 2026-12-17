// Package cli implements the agentic-board command line over injected providers.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/relux-works/agentic-board/internal/agentapi"
	"github.com/relux-works/agentic-board/internal/model"
)

type Discovery struct {
	Kind, Store, Project, ConfigFile, WorktreeRoot string
}

type RemoteProvider interface {
	model.DataProvider
	ServerVersion(ctx context.Context) (model.ServerVersion, error)
	ListProjects(ctx context.Context) ([]string, error)
	CreateProject(ctx context.Context, project string) error
}

type Options struct {
	Commit     string
	CWD        string
	Env        func(string) string
	In         io.Reader
	Out, Err   io.Writer
	OpenLocal  func(dir string) (model.DataProvider, error)
	InitLocal  func(dir, project string) (model.DataProvider, error)
	Discover   func(cwd string) (Discovery, error)
	OpenRemote func(endpoint, project, token string) (RemoteProvider, error)
}

// Run executes one command and returns its model exit code.
func Run(ctx context.Context, args []string, opts Options) int {
	if opts.Env == nil {
		opts.Env = os.Getenv
	}
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}

	inv, err := parse(args)
	s := commandRun{Options: opts, invocation: inv, output: output{opts.Out, inv.global.enabled("json")}}
	if err == nil {
		err = s.run(ctx)
	}
	if err != nil {
		asJSON := s.output.json || strings.EqualFold(s.flags.value("format"), "json")
		printError(opts.Err, asJSON, err)
	}
	return model.ExitCode(err)
}

type commandRun struct {
	Options
	invocation
	output
	expected *model.Revision
}

// parseIfMatchFlag accepts exact <uint64>, rev-<uint64>, or "rev-<uint64>".
func parseIfMatchFlag(raw string) (model.Revision, error) {
	value := raw
	if strings.HasPrefix(value, `"`) || strings.HasSuffix(value, `"`) {
		if !strings.HasPrefix(value, `"rev-`) || !strings.HasSuffix(value, `"`) {
			return 0, invalid("invalid --if-match revision %q", raw)
		}
		value = value[1 : len(value)-1]
	}
	if strings.HasPrefix(value, "rev-") {
		value = strings.TrimPrefix(value, "rev-")
	}
	if value == "" {
		return 0, invalid("invalid --if-match revision %q", raw)
	}
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, invalid("invalid --if-match revision %q", raw)
	}
	return model.Revision(n), nil
}

func (s *commandRun) run(ctx context.Context) (err error) {
	if s.global.enabled("help") {
		return printHelp(s.Out, s.command)
	}
	// Pre-open syntactic validation: reject malformed global/command flags with
	// exit 2 and ZERO discovery or provider calls.
	if s.global.enabled("version") {
		if s.command != "" || len(s.args) > 0 {
			return invalid("--version cannot be combined with a command or positional arguments")
		}
	}
	if s.command == "" && !s.global.enabled("version") {
		return printHelp(s.Out, "")
	}
	if p := s.global.valuePtr("store"); p != nil && strings.TrimSpace(*p) == "" {
		return invalid("--store must not be empty")
	}
	if p := s.global.valuePtr("project"); p != nil {
		if strings.TrimSpace(*p) == "" {
			return invalid("--project must not be empty")
		}
		if !model.ValidProjectID(*p) {
			return invalid("invalid project ID %q", *p)
		}
	} else if envProj := s.Env("AGENTIC_BOARD_PROJECT"); envProj != "" && !model.ValidProjectID(envProj) {
		return invalid("invalid project ID %q", envProj)
	}
	if raw := s.global.valuePtr("if-match"); raw != nil {
		rev, parseErr := parseIfMatchFlag(*raw)
		if parseErr != nil {
			return parseErr
		}
		s.expected = &rev
	}
	if s.global.enabled("version") {
		return s.clientVersion()
	}
	if err := s.validate(); err != nil {
		return err
	}

	switch s.command {
	case "version":
		if !s.flags.enabled("remote") {
			return s.clientVersion()
		}
	case "init":
		return s.init(ctx)
	case "q":
		if s.setting("store", "AGENTIC_BOARD_STORE") == "" && s.setting("project", "AGENTIC_BOARD_PROJECT") == "" && agentapi.New(nil).IsPureMetadataQuery(s.args[0]) {
			return s.agentQuery(ctx, nil)
		}
	}

	store, project, explicitProject, err := s.target()
	if err != nil {
		return err
	}
	if s.command == "version" {
		remote, openErr := s.remote(store, project, false)
		if openErr != nil {
			return openErr
		}
		defer closeProvider(remote, &err)
		version, err := remote.ServerVersion(ctx)
		if err != nil {
			return err
		}
		return s.serverVersion(version)
	}
	provider, err := s.open(ctx, store, project, explicitProject)
	if err != nil {
		return err
	}
	defer closeProvider(provider, &err)
	return s.execute(ctx, provider)
}

func (s *commandRun) setting(flag, env string) string {
	if value := s.global.valuePtr(flag); value != nil {
		return *value
	}
	return s.Env(env)
}

func (s *commandRun) target() (store, project string, explicitProject bool, err error) {
	store = s.setting("store", "AGENTIC_BOARD_STORE")
	project = s.setting("project", "AGENTIC_BOARD_PROJECT")
	explicitProject = s.global.valuePtr("project") != nil || s.Env("AGENTIC_BOARD_PROJECT") != ""
	if store == "" && s.Discover != nil {
		discovered, err := s.Discover(s.cwd())
		if err != nil {
			return "", "", false, err
		}
		store = discovered.Store
		if !explicitProject && discovered.Project != "" {
			project = discovered.Project
			if discovered.ConfigFile != "" {
				explicitProject = true
			}
		}
	}
	if store == "" {
		return "", "", false, invalid("no board found; run init or set --store")
	}
	return store, project, explicitProject, nil
}

func (s *commandRun) open(ctx context.Context, store, project string, explicitProject bool) (model.DataProvider, error) {
	if remoteStore(store) {
		return s.remote(store, project, true)
	}
	if explicitProject && !model.ValidProjectID(project) {
		return nil, invalid("invalid project ID %q", project)
	}
	if s.OpenLocal == nil {
		return nil, model.NewError(model.CodeUnavailable, "local provider is unavailable")
	}
	p, err := s.OpenLocal(s.localPath(store))
	if err != nil {
		return nil, err
	}
	if explicitProject {
		info, infoErr := p.Info(ctx)
		if infoErr != nil {
			_ = p.Close()
			return nil, infoErr
		}
		if info.Project != project {
			_ = p.Close()
			return nil, invalid("local board project %q does not match selected project %q", info.Project, project)
		}
	}
	return p, nil
}

func (s *commandRun) remote(store, project string, requireProject bool) (RemoteProvider, error) {
	if !remoteStore(store) {
		return nil, invalid("a remote store is required")
	}
	if (requireProject || project != "") && !model.ValidProjectID(project) {
		return nil, invalid("set --project to a valid project ID")
	}
	if s.OpenRemote == nil {
		return nil, model.NewError(model.CodeUnavailable, "remote provider is unavailable")
	}
	return s.OpenRemote(store, project, s.setting("token", "AGENTIC_BOARD_TOKEN"))
}

func remoteStore(store string) bool {
	return strings.HasPrefix(store, "http://") || strings.HasPrefix(store, "https://") || strings.HasPrefix(store, "unix://")
}

func (s *commandRun) cwd() string {
	if s.CWD != "" {
		return s.CWD
	}
	return "."
}

func (s *commandRun) localPath(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(s.cwd(), name)
}

func closeProvider(provider model.DataProvider, commandErr *error) {
	if err := provider.Close(); *commandErr == nil && err != nil {
		*commandErr = fmt.Errorf("close board: %w", err)
	}
}

func invalid(message string, args ...any) error {
	return model.NewError(model.CodeInvalidRequest, fmt.Sprintf(message, args...))
}
