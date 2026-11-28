package remote

import (
	"fmt"
	"net/url"
	"strings"
)

// ProjectID normalizes a git remote URL into "host/path", the same for every
// spelling of one remote (ssh, scp-style, https, with or without ".git").
// Local-path remotes have no device-independent identity, so they are rejected.
func ProjectID(remoteURL string) (string, error) {
	raw := strings.TrimSpace(remoteURL)
	host, path, err := split(raw)
	if err != nil {
		return "", err
	}

	host = strings.ToLower(host)
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")

	if host == "" || path == "" {
		return "", fmt.Errorf("remote %q: missing host or path", raw)
	}
	// The id becomes a directory path in the store, so it must not escape it.
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("remote %q: invalid path segment %q", raw, seg)
		}
	}
	return host + "/" + path, nil
}

func split(raw string) (host, path string, err error) {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", fmt.Errorf("remote %q: %w", raw, err)
		}
		if u.Scheme == "file" {
			return "", "", fmt.Errorf("remote %q: local remotes have no project id, use clmd link", raw)
		}
		return u.Hostname(), u.Path, nil
	}

	// scp-like syntax ([user@]host:path) per git-clone(1): a colon before any slash.
	colon := strings.Index(raw, ":")
	slash := strings.Index(raw, "/")
	if colon > 0 && (slash == -1 || colon < slash) {
		host = raw[:colon]
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		return host, raw[colon+1:], nil
	}
	return "", "", fmt.Errorf("remote %q: local remotes have no project id, use clmd link", raw)
}
