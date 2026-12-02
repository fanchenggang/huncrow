package gitx

import (
	"context"

	"encoding/json"
	"errors"

	"os"
	"path/filepath"

	"slices"

	"strings"
	"sync"

	"github.com/Licoy/huncrow/internal/fsutil"
)

// IntegrationPrefs stores the last safe form choices across repositories. It is a value snapshot.
type IntegrationPrefs struct {
	Merge, Pull, Update, Reset string
	Prune                      bool
}

var integrationPrefsMu sync.Mutex

func defaultIntegrationPrefs() IntegrationPrefs {
	return IntegrationPrefs{Merge: "default", Pull: "merge", Update: "merge", Reset: "mixed"}
}

func readGitFormState(path string, value any) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, value)
}
func writeGitFormState(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, data, 0600)
}
func gitFormFile(stateDir, name string) string {
	return filepath.Join(stateDir, "git-forms", name+".json")
}

func loadIntegrationPrefs(stateDir string) (IntegrationPrefs, error) {
	prefs := defaultIntegrationPrefs()
	if stateDir == "" {
		return prefs, nil
	}
	var stored IntegrationPrefs
	if err := readGitFormState(gitFormFile(stateDir, "integrate"), &stored); err != nil {
		return prefs, err
	}
	if validMergeOption(stored.Merge) {
		prefs.Merge = stored.Merge
	}
	if validPullMode(stored.Pull) {
		prefs.Pull = stored.Pull
	}
	if validPullMode(stored.Update) {
		prefs.Update = stored.Update
	}
	if stored.Reset == "soft" {
		prefs.Reset = "soft"
	}
	prefs.Prune = stored.Prune
	return prefs, nil
}
func validMergeOption(s string) bool {
	return slices.Contains([]string{"default", "noFf", "squash", "noCommit"}, s)
}
func validPullMode(s string) bool { return s == "merge" || s == "rebase" }

// LoadIntegrationPrefs returns defaults when no preferences were saved.
func LoadIntegrationPrefs(stateDir string) (IntegrationPrefs, error) {
	integrationPrefsMu.Lock()
	defer integrationPrefsMu.Unlock()
	return loadIntegrationPrefs(stateDir)
}

// RememberIntegrationOption updates one preference without replacing choices from other windows.
// Accepted operations are merge, pull, update, reset, and prune ("true"/"false").
// A hard reset never changes the previously remembered safe reset mode.
func RememberIntegrationOption(stateDir, operation, choice string) error {
	integrationPrefsMu.Lock()
	defer integrationPrefsMu.Unlock()
	prefs, err := loadIntegrationPrefs(stateDir)
	if err != nil {
		return err
	}
	switch {
	case operation == "merge" && validMergeOption(choice):
		prefs.Merge = choice
	case operation == "pull" && validPullMode(choice):
		prefs.Pull = choice
	case operation == "update" && validPullMode(choice):
		prefs.Update = choice
	case operation == "reset" && choice == "hard":
		return nil
	case operation == "reset" && (choice == "mixed" || choice == "soft"):
		prefs.Reset = choice
	case operation == "prune" && (choice == "true" || choice == "false"):
		prefs.Prune = choice == "true"
	default:
		return errors.New("gitx: unknown integration preference")
	}
	if stateDir == "" {
		return nil
	}
	return writeGitFormState(gitFormFile(stateDir, "integrate"), prefs)
}

// MergeRequest maps one mutually exclusive form option to the integration command.
func MergeRequest(ref, option string, stash bool) (IntegrationRequest, error) {
	if !validMergeOption(option) {
		return IntegrationRequest{}, errors.New("gitx: invalid merge option")
	}
	return IntegrationRequest{Operation: "merge", Revision: ref, NoFF: option == "noFf", NoCommit: option == "noCommit", Squash: option == "squash", Stash: stash}, nil
}

// RemoteBranch is a configured remote name and its branch name on the server.
type RemoteBranch struct{ Remote, Branch string }

// DefaultPullTarget chooses an explicit selection, the actual mapped upstream,
// or the default remote and current local branch.
func (r *Repo) DefaultPullTarget(ctx context.Context, selected RemoteBranch) (RemoteBranch, error) {
	var p PushPreview
	_, err := r.fillRemoteForm(ctx, &p)
	if err != nil {
		return RemoteBranch{}, err
	}
	if selected.Remote != "" && selected.Branch != "" {
		combined := selected.Remote + "/" + selected.Branch
		best := RemoteBranch{}
		for _, remote := range p.Remotes {
			branch, found := strings.CutPrefix(combined, remote+"/")
			if found && branch != "" && len(remote) > len(best.Remote) {
				best = RemoteBranch{remote, branch}
			}
		}
		if best.Remote != "" {
			return best, nil
		}
		return selected, nil
	}
	if p.UpstreamRemote != "" {
		return RemoteBranch{p.UpstreamRemote, p.UpstreamBranch}, nil
	}
	return RemoteBranch{p.DefaultRemote, p.Branch}, nil
}

// HasTrackedChanges reports whether a stash choice is relevant to pull/update.
func (s Status) HasTrackedChanges() bool {
	for _, f := range s.Files {
		if f.Index != '?' && f.Index != '!' {
			return true
		}
	}
	return false
}
