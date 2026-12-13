package runner

// Pull requests are opened on the host's own page, in a browser.

import (
	"net/url"
	"regexp"
	"strings"
)

// GitWeb is the web side of a remote.
type GitWeb struct {
	Kind string // github, gitlab, bitbucket or ""
	Host string
	Path string // owner/repo
}

var scpRE = regexp.MustCompile(`^(?:[^/@:]+@)?([^/:]{2,}):([^/\\].*)$`) // git@host:owner/repo

// ParseRemote finds the host and repository a remote URL names.
func ParseRemote(remote string) (GitWeb, bool) {
	var w GitWeb
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil {
			return w, false
		}
		switch u.Scheme {
		case "http", "https":
			w.Host = u.Host
		case "ssh", "git":
			w.Host = u.Hostname() // the ssh port says nothing about the web server
		default:
			return w, false
		}
		w.Path = u.Path
	} else if m := scpRE.FindStringSubmatch(remote); m != nil {
		w.Host, w.Path = m[1], m[2]
	}
	w.Path = strings.TrimSuffix(strings.Trim(w.Path, "/"), ".git")
	if w.Host == "" || !strings.Contains(w.Path, "/") {
		return w, false
	}
	switch h := strings.ToLower(w.Host); {
	case h == "github.com" || strings.HasPrefix(h, "github."):
		w.Kind = "github"
	case strings.Contains(h, "gitlab"):
		w.Kind = "gitlab"
	case h == "bitbucket.org":
		w.Kind = "bitbucket"
	}
	return w, true
}

// CompareURL is the host's page for opening a pull (merge) request from head into base, or ""
// for a host brugo doesn't know.
func (w GitWeb) CompareURL(base, head string) string {
	// Branch names keep their slashes in a path, but not ?, # and the like.
	path := func(s string) string {
		parts := strings.Split(s, "/")
		for i := range parts {
			parts[i] = url.PathEscape(parts[i])
		}
		return strings.Join(parts, "/")
	}
	root := "https://" + w.Host + "/" + path(w.Path)
	switch w.Kind {
	case "github":
		return root + "/compare/" + path(base) + "..." + path(head) + "?expand=1"
	case "gitlab":
		return root + "/-/merge_requests/new?" + url.Values{
			"merge_request[source_branch]": {head}, "merge_request[target_branch]": {base}}.Encode()
	case "bitbucket":
		return root + "/pull-requests/new?" + url.Values{"source": {head}, "dest": {base}}.Encode()
	}
	return ""
}
