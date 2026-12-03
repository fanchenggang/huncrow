package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/plugins/updater/native"

	"github.com/Licoy/huncrow/internal/app"
	"github.com/Licoy/huncrow/internal/cli"
	"github.com/Licoy/huncrow/internal/fonts"
	"github.com/Licoy/huncrow/internal/langpack"
	"github.com/Licoy/huncrow/internal/recovery"
	"github.com/Licoy/huncrow/internal/settings"
	"github.com/Licoy/huncrow/internal/userpath"
	"github.com/Licoy/huncrow/internal/workspace"
	"github.com/Licoy/huncrow/locales"
)

//go:embed mygo.json
var appConfig []byte

func main() {
	if code, ok := userpath.RunInstaller(os.Args[1:]); ok {
		os.Exit(code)
	}
	if err := fonts.Register(); err != nil {
		log.Fatal(err)
	}
	args := os.Args[1:]
	// The parser reports a missing cwd when it needs to resolve a relative path.
	wd, _ := os.Getwd()
	req, err := cli.Parse(args, wd)
	if err != nil {
		os.Exit(cliExit(err))
	}
	detach := cli.ShouldDetach(os.Getenv, mygo.IsDev())
	if err := os.Unsetenv("HUNCROW_CLI_DETACHED"); err != nil {
		log.Print(err)
	}
	if detach {
		exe, err := os.Executable()
		if err == nil {
			err = cli.Detach(exe, args)
		}
		if err == nil {
			return
		}
		log.Printf("huncrow: detach: %v", err)
	}
	if dir := os.Getenv("HUNCROW_USER_DATA"); dir != "" {
		mygo.App.SetPath(mygo.PathUserData, dir)
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	version, err := appVersion()
	if err != nil {
		log.Fatal(err)
	}
	a := app.NewApp(launchOptions(version))
	mygo.App.OnSecondInstance(func(args []string, wd string) {
		req, err := cli.Parse(args, wd)
		if err != nil {
			log.Printf("huncrow: second instance: %v", err)
			return
		}
		a.Open(req)
	})
	mygo.App.WhenReady(func() { a.Start(req) })
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func cliExit(err error) int {
	var usage *cli.UsageError
	switch {
	case errors.Is(err, cli.ErrHelp):
		fmt.Print(cli.Usage("huncrow"))
		return 0
	case errors.Is(err, cli.ErrVersion):
		version, err := appVersion()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(version)
		return 0
	case errors.As(err, &usage):
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprint(os.Stderr, cli.Usage("huncrow"))
		return 2
	default:
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
}

func appVersion() (string, error) {
	if version := mygo.App.Version(); version != "" {
		return version, nil
	}
	var config struct{ Version string }
	if err := json.Unmarshal(appConfig, &config); err != nil {
		return "", err
	}
	mygo.App.SetVersion(config.Version)
	return mygo.App.Version(), nil
}

func launchOptions(version string) app.Options {
	dataDir := userData()
	var langPackDir string
	if dataDir != "" {
		langPackDir = filepath.Join(dataDir, "locales")
	}
	packs, langPackErr := loadLanguagePacks(langPackDir)
	if langPackErr != nil {
		log.Printf("language packs: %v", langPackErr)
	}
	var quarantine recovery.QuarantineFunc
	if recovery.Enabled {
		quarantine = recovery.Quarantine
	}
	open, openSet := os.LookupEnv("HUNCROW_OPEN")
	_, skipOnboarding := os.LookupEnv("HUNCROW_SKIP_ONBOARDING")
	devTools := mygo.DevToolsDisabled
	if os.Getenv("HUNCROW_DEVTOOLS") != "" {
		devTools = mygo.DevToolsEnabled
	}
	return app.Options{
		UserData:       dataDir,
		StateDir:       stateDir(dataDir),
		HomeDir:        homeDir(),
		Environ:        os.Environ,
		Trasher:        trasher{},
		Quarantine:     quarantine,
		Watcher:        watchFiles,
		AppVersion:     version,
		Updates:        configureUpdates(dataDir),
		LangPacks:      packs,
		LangPackDir:    langPackDir,
		LangPackErr:    langPackErr,
		Open:           open,
		SkipOnboarding: openSet || skipOnboarding,
		DevTools:       devTools,
	}
}

func loadLanguagePacks(dir string) (langpack.Result, error) {
	result, err := langpack.Load(dir, locales.Files(), "en", locales.Catalog.Languages())
	if err != nil || len(result.Packs) == 0 {
		return result, err
	}
	if err := locales.Catalog.Add(result.FS()); err != nil {
		result.Packs = nil
		return result, err
	}
	return result, nil
}

func configureUpdates(dataDir string) appUpdates {
	s := settings.Defaults()
	if dataDir != "" {
		var err error
		s, _, err = settings.Load(app.SettingsPath(dataDir))
		if err != nil {
			log.Printf("load update settings: %v", err)
		}
	}
	mygo.Use(native.New(updater.Options{Interval: s.UpdateInterval()}))
	// Use registers the updater synchronously. Override its saved switch
	// before App.Run lets the ready callback start automatic scheduling.
	updater.SetAutomaticChecks(s.UpdateAutoCheck)
	return appUpdates{enabled: mygo.Updater.Enabled()}
}

type appUpdates struct{ enabled bool }

func (u appUpdates) Enabled() bool           { return u.enabled }
func (appUpdates) Check()                    { updater.CheckForUpdates() }
func (appUpdates) Available() string         { return updater.AvailableVersion() }
func (appUpdates) LastCheck() time.Time      { return updater.LastCheck() }
func (appUpdates) OnChange(fn func()) func() { return updater.OnChange(fn) }

func (appUpdates) SetAutomaticChecks(on bool) {
	// Each workbench can receive the same settings change. The plugin's
	// setter writes and reschedules even when its state is already current.
	if updater.AutomaticChecks() != on {
		updater.SetAutomaticChecks(on)
	}
}

// userData is the application data directory, with the automation
// override applied to both the workbench and its plugins.
func userData() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		log.Print(err)
		return ""
	}
	return dir
}

// stateDir is the directory of workspace state and recent folders.
func stateDir(userData string) string {
	if userData == "" {
		return ""
	}
	return filepath.Join(userData, "state")
}

// homeDir returns the user's home directory for terminal working directories
// and tilde path formatting.
func homeDir() string {
	dir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return dir
}

// trasher moves the workspace's entries to the system's trash.
type trasher struct{}

func (trasher) Trash(path string) error { return mygo.Shell.TrashItem(path) }

// watchFiles watches a directory of the workspace with MyGo's file
// watches.
func watchFiles(ctx context.Context, dir string, o workspace.WatchOptions) (workspace.Watcher, error) {
	fw, err := mygo.WatchFiles(ctx, dir, mygo.FileWatchOptions{Recursive: o.Recursive, Ignore: o.Ignore})
	if err != nil {
		return nil, watchError(err)
	}
	return fileWatcher{fw}, nil
}

type fileWatcher struct{ fw *mygo.FileWatcher }

func (w fileWatcher) Next(ctx context.Context) ([]workspace.WatchEvent, error) {
	events, err := w.fw.Next(ctx)
	if err != nil {
		return nil, watchError(err)
	}
	out := make([]workspace.WatchEvent, 0, len(events))
	for _, ev := range events {
		op, ok := watchOps[ev.Op]
		if !ok {
			continue
		}
		out = append(out, workspace.WatchEvent{Op: op, Path: ev.Path, OldPath: ev.OldPath, IsDir: ev.IsDir})
	}
	return out, nil
}

func (w fileWatcher) Close() error { return w.fw.Close() }

// watchOps are the workspace's operations of MyGo's file events.
var watchOps = map[mygo.FileOp]workspace.ChangeOp{
	mygo.FileCreate: workspace.Created,
	mygo.FileWrite:  workspace.Modified,
	mygo.FileRemove: workspace.Removed,
	mygo.FileRename: workspace.Renamed,
	mygo.FileHint:   workspace.Hint,
}

// watchError is the workspace's error of a watch's: ErrWatchLimit as the
// workspace's, which then watches the folders open in the tree.
func watchError(err error) error {
	if errors.Is(err, mygo.ErrWatchLimit) {
		return errors.Join(workspace.ErrWatchLimit, err)
	}
	return err
}
