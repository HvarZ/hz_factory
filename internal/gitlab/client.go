// Package gitlab работает только с проектом origin на явно заданном сервере.
package gitlab

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hz/internal/git"
	"hz/internal/store"
)

type Client struct {
	project, api, token string
	http                *http.Client
}

var shaRE = regexp.MustCompile("^[a-f0-9]{40}([a-f0-9]{24})?$")
var sshRE = regexp.MustCompile(`^git@([^:]+):(.+)$`)

func Open(root, token string) (*Client, error) {
	remote, err := git.Origin(root)
	if err != nil {
		return nil, errors.New("a GitLab origin is required")
	}
	return newClient(os.Getenv("HZ_GITLAB_URL"), remote, token)
}
func newClient(site, remote, token string) (*Client, error) {
	site = strings.TrimRight(site, "/")
	host, err := url.Parse(site)
	if err != nil || host.Scheme != "https" || host.Host == "" || host.User != nil || host.Path != "" || host.RawQuery != "" || host.Fragment != "" || token == "" {
		return nil, errors.New("set HZ_GITLAB_URL (https://gitlab.example.com) and HZ_GITLAB_TOKEN")
	}
	path, err := projectPath(host, remote)
	if err != nil {
		return nil, err
	}
	return &Client{project: site + "/" + path, api: site + "/api/v4/projects/" + url.PathEscape(path) + "/merge_requests", token: token,
		http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func projectPath(host *url.URL, remote string) (string, error) {
	remote = sshRE.ReplaceAllString(remote, "ssh://git@$1/$2")
	u, err := url.Parse(remote)
	if err != nil || u.Hostname() != host.Hostname() || !(u.Scheme == "https" && u.Host == host.Host || u.Scheme == "ssh") {
		return "", errors.New("origin must point to the configured GitLab host over HTTPS or SSH")
	}
	path := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), ".git")
	if !strings.Contains(path, "/") || strings.Contains(path, "..") {
		return "", errors.New("could not identify the GitLab project from origin")
	}
	return path, nil
}

func (c *Client) request(method, path string, body, out any) error {
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequest(method, c.api+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GitLab %s %s: HTTP %d", method, path, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

type Info struct {
	MR          store.MR `json:"diff_refs"`
	Title       string   `json:"title"`
	Target      string   `json:"target_branch"`
	Description string   `json:"description"`
	State       string   `json:"state"`
	SHA         string   `json:"sha"`
}

func mrLink(project, link string) (string, int, error) {
	raw, _, _ := strings.Cut(link, "?")
	raw, _, _ = strings.Cut(raw, "#")
	raw = strings.TrimSuffix(raw, "/")
	id, ok := strings.CutPrefix(raw, project+"/-/merge_requests/")
	iid, err := strconv.Atoi(id)
	if !ok || err != nil || iid <= 0 || id != strconv.Itoa(iid) {
		return "", 0, errors.New("provide an MR URL for the origin project")
	}
	return raw, iid, nil
}

// FromMCP принимает данные из текущей сессии Codex без доступа к токену GitLab.
func FromMCP(remote, link, file string) (Info, error) {
	var data struct {
		Info
		URL string `json:"web_url"`
		IID int    `json:"iid"`
	}
	if err := store.ReadJSON(file, &data); err != nil {
		return Info{}, err
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return Info{}, errors.New("provide an HTTPS URL for the MR")
	}
	path, err := projectPath(u, remote)
	if err != nil {
		return Info{}, err
	}
	raw, iid, err := mrLink("https://"+u.Host+"/"+path, link)
	if err != nil {
		return Info{}, err
	}
	if data.URL != raw || data.IID != iid || data.Target == "" || data.Title == "" {
		return Info{}, errors.New("check web_url, iid, target_branch and title in the GitLab MCP response")
	}
	return data.Info.checked(raw, iid)
}

func (c *Client) ReadMR(link string) (Info, error) {
	var info Info
	raw, iid, err := mrLink(c.project, link)
	if err != nil {
		return Info{}, err
	}
	if err := c.request("GET", "/"+strconv.Itoa(iid), nil, &info); err != nil {
		return info, err
	}
	return info.checked(raw, iid)
}

func (info Info) checked(raw string, iid int) (Info, error) {
	ref := &info.MR
	if info.State != "opened" || ref.Head != info.SHA || !shaRE.MatchString(ref.Head) || !shaRE.MatchString(ref.Base) || !shaRE.MatchString(ref.Start) {
		return info, errors.New("MR is closed or GitLab has not prepared the diff yet")
	}
	ref.URL, ref.IID = raw, iid
	return info, nil
}
func (c *Client) Create(branch, base string, p *store.Publication) (string, error) {
	var result struct {
		URL string `json:"web_url"`
	}
	err := c.request("POST", "", map[string]string{"source_branch": branch, "target_branch": base, "title": p.Title, "description": p.Body}, &result)
	if err == nil && result.URL == "" {
		err = errors.New("GitLab returned no MR URL. Check the project")
	}
	return result.URL, err
}
func (c *Client) Comment(m store.MR, item store.Comment) error {
	info, err := c.ReadMR(m.URL)
	if err != nil {
		return err
	}
	if info.MR != m {
		return errors.New("MR changed. Start a new review")
	}
	body := map[string]any{"body": item.Body}
	if item.Line > 0 && item.File != "" {
		body["position"] = map[string]any{"position_type": "text", "base_sha": m.Base, "start_sha": m.Start, "head_sha": m.Head,
			"old_path": item.File, "new_path": item.File, "new_line": item.Line}
	} else if item.File != "" {
		body["body"] = "`" + item.File + "`\n\n" + item.Body
	}
	return c.request("POST", fmt.Sprintf("/%d/discussions", m.IID), body, nil)
}
