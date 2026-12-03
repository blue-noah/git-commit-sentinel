package telemetry

import (
	"net/url"
	"regexp"
	"strings"
)

// Repository kinds (ADR 0005).
const (
	RepoRemote   = "remote"
	RepoPersonal = "personal"
	RepoLocal    = "local"
)

var (
	hostPattern = regexp.MustCompile(`^[a-z0-9.-]+$`)
	pathPattern = regexp.MustCompile(`^[a-z0-9._-]+(/[a-z0-9._-]+)*$`)
	// scpLike is git's "[user@]host:path" form; a one-letter host is a Windows drive.
	scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]{2,}):(.+)$`)
)

// ClassifyRemote turns an origin URL into the repo of an event. The same
// repository gets the same host and path over SSH and HTTPS. Anything that
// is not a recognizable network remote is reported as local, without
// details, because a filesystem path holds the OS username.
func ClassifyRemote(remote string) Repo {
	host, path, ok := splitRemote(strings.TrimSpace(remote))
	if !ok {
		return Repo{Kind: RepoLocal}
	}
	host = strings.ToLower(host)
	path = strings.ToLower(strings.Trim(path, "/"))
	path = strings.TrimSuffix(path, ".git")
	path = strings.TrimPrefix(path, "scm/") // Bitbucket Server HTTPS clone URLs
	if strings.HasPrefix(path, "~") {
		return Repo{Kind: RepoPersonal}
	}
	if !hostPattern.MatchString(host) || !pathPattern.MatchString(path) {
		return Repo{Kind: RepoLocal}
	}
	return Repo{Kind: RepoRemote, Host: host, Path: path}
}

// splitRemote returns the host and the path of a network remote; the
// credentials and the port are dropped.
func splitRemote(remote string) (host, path string, ok bool) {
	if remote == "" {
		return "", "", false
	}
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme == "file" || u.Hostname() == "" {
			return "", "", false
		}
		return u.Hostname(), u.Path, true
	}
	if m := scpLike.FindStringSubmatch(remote); m != nil {
		return m[1], m[2], true
	}
	return "", "", false
}
