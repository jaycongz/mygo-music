package plugin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/net/html"
)

var errRateLimited = errors.New("GitHub says to slow down; try again in a while")
var githubWeb = "https://github.com"
var defaultCommit = regexp.MustCompile(`"currentOid":"([0-9a-f]{40})"`)

// publicRelease uses only GitHub's public pages, without the API token.
// Reconstruct URLs from the requested repository instead of following arbitrary links.
func publicRelease(repo string) (*Release, error) {
	if !repoName.MatchString(repo) {
		return nil, ErrNoRepo
	}
	base := githubWeb + "/" + repo
	res, err := githubSend(base+"/releases/latest", "text/html")
	if err != nil {
		return nil, err
	}
	res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrNoRepo
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub releases: %s", res.Status)
	}
	path := res.Request.URL.Path
	if strings.EqualFold(strings.TrimSuffix(path, "/"), "/"+repo+"/releases") {
		// With no published release GitHub redirects to the release list.
		page, err := githubSend(base, "text/html")
		if err != nil {
			return nil, err
		}
		defer page.Body.Close()
		if page.StatusCode != http.StatusOK {
			return nil, ErrNoRepo
		}
		b, err := io.ReadAll(io.LimitReader(page.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		m := defaultCommit.FindSubmatch(b)
		if m == nil {
			return nil, errRateLimited
		}
		sha := string(m[1])
		return &Release{Repo: repo, Version: sha[:12], url: base + "/archive/" + sha + ".zip"}, nil
	}
	prefix := "/" + repo + "/releases/tag/"
	if len(path) <= len(prefix) || !strings.EqualFold(path[:len(prefix)], prefix) {
		return nil, errRateLimited
	}
	tag := path[len(prefix):]
	parts := strings.Split(tag, "/")
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, ErrNoRepo
		}
		parts[i] = url.PathEscape(p)
	}
	ref := strings.Join(parts, "/")
	assets, err := githubSend(base+"/releases/expanded_assets/"+ref, "text/html")
	if err != nil {
		return nil, err
	}
	defer assets.Body.Close()
	if assets.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub release assets: %s", assets.Status)
	}
	z := html.NewTokenizer(io.LimitReader(assets.Body, 2<<20))
	var names []string
	source := false
	download := "/" + repo + "/releases/download/" + tag + "/"
	for {
		t := z.Next()
		if t == html.ErrorToken {
			if z.Err() != io.EOF {
				return nil, z.Err()
			}
			break
		}
		if t != html.StartTagToken {
			continue
		}
		a := z.Token()
		if a.Data != "a" {
			continue
		}
		for _, attr := range a.Attr {
			if attr.Key != "href" {
				continue
			}
			u, err := url.Parse(attr.Val)
			if err != nil || u.Host != "" || u.Scheme != "" {
				continue
			}
			if strings.EqualFold(u.Path, "/"+repo+"/archive/refs/tags/"+tag+".zip") {
				source = true
			}
			if len(u.Path) <= len(download) || !strings.EqualFold(u.Path[:len(download)], download) {
				continue
			}
			name := u.Path[len(download):]
			if !strings.ContainsAny(name, "/\\") {
				names = append(names, name)
			}
		}
	}
	rel := &Release{Repo: repo, Version: tag}
	if i := pickAsset(names, runtime.GOOS, runtime.GOARCH); i >= 0 {
		rel.url = base + "/releases/download/" + ref + "/" + url.PathEscape(names[i])
	} else if source {
		rel.url = base + "/archive/refs/tags/" + ref + ".zip"
	} else {
		return nil, errRateLimited
	}
	return rel, nil
}
