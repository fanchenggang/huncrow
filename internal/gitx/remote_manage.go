package gitx

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type Remote struct{ Name, FetchURL, PushURL string }
type RemoteEdit struct{ Action, Name, URL, NewName string }

var remoteCredential = regexp.MustCompile("(?i)([a-z][a-z0-9+.-]*://)[^\\s/?#]*@")
var remoteQuery = regexp.MustCompile("(?i)([a-z][a-z0-9+.-]*://[^\\s?#]+)\\?[^\\s'\"]+")
var ErrRemoteRefMissing = errors.New("gitx: remote ref no longer exists")

func redactRemote(text string) string {
	return remoteQuery.ReplaceAllString(remoteCredential.ReplaceAllString(text, "\x24{1}***@"), "\x24{1}?***")
}

// remoteCommandFailure preserves machine-readable Git errors and hides URL credentials from displays.
type remoteCommandFailure struct{ cause error }

func (e remoteCommandFailure) Error() string { return redactRemote(e.cause.Error()) }
func (e remoteCommandFailure) Unwrap() error { return e.cause }
func remoteFailure(err error) error {
	if err != nil {
		return remoteCommandFailure{err}
	}
	return nil
}

func (r *Repo) Remotes(ctx context.Context) ([]Remote, error) {
	out, err := r.run(ctx, "remote", "-v")
	if err != nil {
		return nil, remoteFailure(err)
	}
	var remotes []Remote
	for line := range strings.Lines(string(out)) {
		name, address, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !ok {
			continue
		}
		if len(remotes) == 0 || remotes[len(remotes)-1].Name != name {
			remotes = append(remotes, Remote{Name: name})
		}
		remote := &remotes[len(remotes)-1]
		if value, ok := strings.CutSuffix(address, " (fetch)"); ok {
			remote.FetchURL = redactRemote(value)
		}
		if value, ok := strings.CutSuffix(address, " (push)"); ok {
			remote.PushURL = redactRemote(value)
		}
	}
	return remotes, nil
}

func (r *Repo) requireRemote(ctx context.Context, name string) error {
	if !r.validRemoteName(ctx, name) {
		return errors.New("gitx: invalid remote name")
	}
	remotes, err := r.Remotes(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(remotes, func(v Remote) bool { return v.Name == name }) {
		return errors.New("gitx: remote is not configured")
	}
	return nil
}
func (r *Repo) validRemoteName(ctx context.Context, name string) bool {
	return !strings.Contains(name, "/") && r.ValidRefName(ctx, name)
}
func (r *Repo) EditRemote(ctx context.Context, o RemoteEdit) error {
	return r.write(ctx, func() error {
		if !r.validRemoteName(ctx, o.Name) {
			return errors.New("gitx: invalid remote name")
		}
		args := []string{"remote"}
		switch o.Action {
		case "add", "setUrl":
			if len(o.URL) == 0 || len(o.URL) > 2048 || strings.HasPrefix(o.URL, "-") || strings.IndexFunc(o.URL, func(v rune) bool { return unicode.IsSpace(v) || unicode.IsControl(v) }) >= 0 {
				return errors.New("gitx: invalid remote URL")
			}
			action := "add"
			if o.Action == "setUrl" {
				action = "set-url"
			}
			args = append(args, action, "--", o.Name, o.URL)
		case "rename":
			if !r.validRemoteName(ctx, o.NewName) {
				return errors.New("gitx: invalid new remote name")
			}
			args = append(args, "rename", "--", o.Name, o.NewName)
		case "remove":
			args = append(args, "remove", "--", o.Name)
		default:
			return errors.New("gitx: invalid remote edit action")
		}
		_, err := r.run(ctx, args...)
		return remoteFailure(err)
	})
}

func (r *Repo) remoteRefTip(ctx context.Context, remote, ref string) (string, error) {
	out, err := r.run(ctx, "ls-remote", "--refs", "--", remote, ref)
	if err != nil {
		return "", remoteFailure(err)
	}
	for line := range strings.Lines(string(out)) {
		sha, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if name == ref && validObjectID(sha) {
			return sha, nil
		}
	}
	return "", nil
}
func (r *Repo) changeRemoteRef(ctx context.Context, remote, prefix, name string, remove, force bool) error {
	return r.write(ctx, func() error {
		if err := r.requireRemote(ctx, remote); err != nil {
			return err
		}
		if err := validateRefArgument(name); err != nil {
			return err
		}
		ref := prefix + name
		if _, err := r.run(ctx, "check-ref-format", ref); err != nil {
			return err
		}
		tracking := "refs/remotes/" + remote + "/" + name
		cleanTracking := func() error {
			if prefix != localBranchPrefix {
				return nil
			}
			_, err := r.run(ctx, "update-ref", "--no-deref", "-d", tracking)
			return err
		}
		args := []string{"push", "--porcelain"}
		source := ref
		if remove || force {
			tip, err := r.remoteRefTip(ctx, remote, ref)
			if err != nil {
				return err
			}
			if remove && tip == "" {
				return errors.Join(ErrRemoteRefMissing, cleanTracking())
			}
			args = append(args, "--force-with-lease="+ref+":"+tip)
		}
		if remove {
			source = ""
		}
		_, err := r.run(ctx, append(args, "--", remote, source+":"+ref)...)
		if err != nil {
			return remoteFailure(err)
		}
		if remove {
			return cleanTracking()
		}
		return nil
	})
}

func (r *Repo) PushTag(ctx context.Context, remote, tag string, force bool) error {
	return r.changeRemoteRef(ctx, remote, tagPrefix, tag, false, force)
}
func (r *Repo) DeleteRemoteTag(ctx context.Context, remote, tag string) error {
	return r.changeRemoteRef(ctx, remote, tagPrefix, tag, true, false)
}
func (r *Repo) DeleteRemoteBranch(ctx context.Context, remote, branch string) error {
	return r.changeRemoteRef(ctx, remote, localBranchPrefix, branch, true, false)
}

func (r *Repo) fetchRemoteBranch(ctx context.Context, remote, branch string) (string, error) {
	tracking := "refs/remotes/" + remote + "/" + branch
	_, err := r.run(ctx, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--", remote, "+"+localBranchPrefix+branch+":"+tracking)
	if err != nil {
		return "", remoteFailure(err)
	}
	return r.resolveRevision(ctx, tracking, "^{commit}")
}

func (r *Repo) isCommitAncestor(ctx context.Context, older, newer string) (bool, error) {
	_, err := r.run(ctx, "merge-base", "--is-ancestor", older, newer)
	if hasExitCode(err, 1) {
		return false, nil
	}
	return err == nil, err
}

func (r *Repo) selectedPushSource(ctx context.Context, revision string) (string, error) {
	if revision == "" || revision == "HEAD" {
		return "HEAD", nil
	}
	if !validObjectID(revision) {
		return "", errors.New("gitx: push revision requires a full commit ID")
	}
	reachable, err := r.isCommitAncestor(ctx, revision, "HEAD")
	if err != nil {
		return "", err
	}
	if !reachable {
		return "", fmt.Errorf("gitx: %s is not reachable from HEAD", revision)
	}
	return revision, nil
}
