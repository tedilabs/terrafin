package terraform

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/project"
)

type hostedAPI struct {
	config project.Config
	token  string
	client *http.Client
}

type serverWorkspace struct {
	ID         string
	Attributes struct {
		Name        string
		Execution   string   `json:"execution-mode"`
		Tags        []string `json:"tag-names"`
		Locked      bool
		Reason      string `json:"locked-reason"`
		Permissions struct {
			Unlock bool `json:"can-force-unlock"`
			Read   bool `json:"can-read-state-versions"`
		}
	}
	Relationships struct {
		Owner   struct{ Data struct{ ID, Type string } } `json:"locked-by"`
		Project struct{ Data struct{ ID string } }
		State   struct{ Data stateReference } `json:"current-state-version"`
	}
}

type Lock struct {
	Owner, Reason, State string
}

func (s serverWorkspace) lock() (Lock, error) {
	owner := s.Relationships.Owner.Data
	if !s.Attributes.Locked {
		return Lock{}, errors.New("workspace is not locked")
	}
	if !s.Attributes.Permissions.Unlock {
		return Lock{}, errors.New("server denied force-unlock permission")
	}
	if owner.ID == "" || owner.Type != "users" {
		return Lock{}, errors.New("cannot establish a user-held lock. Inspect the server")
	}
	return Lock{owner.ID, s.Attributes.Reason, s.Relationships.State.Data.ID}, nil
}

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]+)?$`)

func (r Runner) hosted(ctx context.Context, c project.Config) (hostedAPI, error) {
	if c.Kind == "cloud" {
		if c.Host == "" {
			c.Host = r.get("TF_CLOUD_HOSTNAME")
		}
		if c.Org == "" {
			c.Org = r.get("TF_CLOUD_ORGANIZATION")
		}
		if c.Project == "" {
			c.Project = r.get("TF_CLOUD_PROJECT")
		}
		if c.Name == "" && len(c.Tags) == 0 {
			c.Name = r.get("TF_WORKSPACE")
		}
	}
	if c.Host == "" {
		c.Host = "app.terraform.io"
	}
	c.Host = strings.ToLower(c.Host)
	if !hostPattern.MatchString(c.Host) || !project.ValidName(c.Org) {
		return hostedAPI{}, errors.New("supply a valid Terraform host and organization")
	}
	if c.Name == "" && c.Prefix == "" && len(c.Tags) == 0 || c.Name != "" && (c.Prefix != "" || len(c.Tags) > 0) {
		return hostedAPI{}, errors.New("specify one supported workspace selector")
	}
	token, err := r.token(ctx, c.Host)
	if err != nil {
		return hostedAPI{}, err
	}
	if token == "" {
		return hostedAPI{}, fmt.Errorf("no credentials for %s. Check terraform login, credentials_helper or TF_TOKEN_*", c.Host)
	}
	cl := &http.Client{Timeout: 15 * time.Second, Transport: r.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return hostedAPI{config: c, client: cl, token: token}, nil
}

// A helper can switch accounts without changing any Terraform files.
// Keep only a digest in the in-memory review and recheck it before writes.
func (r Runner) reviewHost(ctx context.Context, c project.Config, v *Review) (hostedAPI, error) {
	h, err := r.hosted(ctx, c)
	if err != nil {
		return hostedAPI{}, err
	}
	sum := sha256.Sum256([]byte(h.token))
	if v.credentialHash != [32]byte{} && v.credentialHash != sum {
		return hostedAPI{}, errors.New("hosted credentials changed. Prepare a new review")
	}
	if v.credentialHash == [32]byte{} {
		v.credentialHash = sum
	}
	return h, nil
}

func (h hostedAPI) request(ctx context.Context, method, endpoint string, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, "https://"+h.config.Host+"/api/v2/"+endpoint, nil)
	if err != nil {
		return errors.New("invalid server endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", "application/vnd.api+json")
	req.Header.Set("Accept", "application/vnd.api+json")
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("cannot reach %s. Check network and TLS settings", h.config.Host)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s returned HTTP %d. Check workspace and permissions", h.config.Host, resp.StatusCode)
	}
	if result != nil && json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result) != nil {
		return errors.New("invalid Terraform server response")
	}
	return nil
}

func (h hostedAPI) organization() string { return "organizations/" + url.PathEscape(h.config.Org) }

func (h hostedAPI) projectID(ctx context.Context) (string, error) {
	if h.config.Project == "" {
		return "", nil
	}
	var response struct {
		Data []struct {
			ID         string
			Attributes struct{ Name string }
		}
	}
	if err := h.request(ctx, "GET", h.organization()+"/projects?filter%5Bnames%5D="+url.QueryEscape(h.config.Project), &response); err != nil {
		return "", err
	}
	for _, p := range response.Data {
		if p.Attributes.Name == h.config.Project && p.ID != "" {
			return p.ID, nil
		}
	}
	return "", errors.New("server project not found or inaccessible")
}

func (h hostedAPI) matches(ctx context.Context, ws serverWorkspace, projectID string) (bool, error) {
	c := h.config
	if projectID != "" && ws.Relationships.Project.Data.ID != projectID {
		return false, nil
	}
	if c.Name != "" && ws.Attributes.Name != c.Name || !strings.HasPrefix(ws.Attributes.Name, c.Prefix) {
		return false, nil
	}
	if len(c.Tags) == 0 {
		return true, nil
	}
	var tags struct {
		Data []struct{ Attributes struct{ Key, Value string } }
	}
	fetched := false
	for key, value := range c.Tags {
		if value == "" && slices.Contains(ws.Attributes.Tags, key) {
			continue
		}
		if value == "" {
			return false, nil
		}
		if !fetched {
			if err := h.request(ctx, "GET", "workspaces/"+url.PathEscape(ws.ID)+"/tag-bindings", &tags); err != nil {
				return false, err
			}
			fetched = true
		}
		found := false
		for _, item := range tags.Data {
			if item.Attributes.Key == key && item.Attributes.Value == value {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

func (h hostedAPI) target(root string, ws serverWorkspace) (Target, error) {
	c := h.config
	name := ws.Attributes.Name
	cli := strings.TrimPrefix(name, c.Prefix)
	if c.Kind == "remote" && c.Name != "" {
		cli = "default"
	}
	if !project.ValidName(cli) || !project.ValidName(ws.ID) || !project.ValidName(name) || (c.Prefix != "" && (strings.HasPrefix(cli, c.Prefix) || cli == "default")) {
		return Target{}, errors.New("ambiguous or invalid remote workspace mapping")
	}
	t := Target{Root: root, Workspace: cli, Backend: c.Kind, Key: "tfe:" + c.Host + "/" + ws.ID,
		ServerName: name, ServerID: ws.ID, Location: c.Host + "/" + c.Org + "/" + name, Current: c.Name != ""}
	if ws.Attributes.Execution != "local" {
		t.Problem = "Local execution required · server mode " + ws.Attributes.Execution
	}
	return t, nil
}

func (h hostedAPI) read(ctx context.Context, name string) (serverWorkspace, error) {
	var item struct{ Data serverWorkspace }
	if !project.ValidName(name) {
		return item.Data, errors.New("invalid server workspace")
	}
	err := h.request(ctx, "GET", h.organization()+"/workspaces/"+url.PathEscape(name), &item)
	if err == nil && (item.Data.Attributes.Name != name || item.Data.ID == "") {
		err = errors.New("unexpected workspace identity")
	}
	return item.Data, err
}

func (h hostedAPI) list(ctx context.Context, root string, listed map[string]serverWorkspace) ([]Target, error) {
	pid, err := h.projectID(ctx)
	if err != nil {
		return nil, err
	}
	var targets []Target
	seen := map[string]bool{}
	for page := 1; page != 0; {
		var items []serverWorkspace
		if h.config.Name != "" {
			ws, e := h.read(ctx, h.config.Name)
			if e != nil {
				return nil, e
			}
			items = []serverWorkspace{ws}
			page = 0
		} else {
			var response struct {
				Data []serverWorkspace
				Meta struct {
					Pagination struct {
						Next int `json:"next-page"`
					}
				}
			}
			query := url.Values{"page[number]": {strconv.Itoa(page)}, "page[size]": {"100"}}
			if pid != "" {
				query.Set("filter[project][id]", pid)
			}
			if h.config.Prefix != "" {
				query.Set("search[name]", h.config.Prefix)
			}
			if err := h.request(ctx, "GET", h.organization()+"/workspaces?"+query.Encode(), &response); err != nil {
				return nil, err
			}
			items = response.Data
			next := response.Meta.Pagination.Next
			if next != 0 && next <= page {
				return nil, errors.New("invalid workspace pagination")
			}
			page = next
		}
		for _, ws := range items {
			match, e := h.matches(ctx, ws, pid)
			if e != nil {
				return nil, e
			}
			if !match {
				continue
			}
			t, e := h.target(root, ws)
			if e != nil {
				return nil, e
			}
			if seen[t.Key] {
				return nil, errors.New("duplicate workspace in server response")
			}
			seen[t.Key] = true
			listed[t.Key] = ws
			targets = append(targets, t)
		}
	}
	slices.SortFunc(targets, func(a, b Target) int { return strings.Compare(a.Workspace, b.Workspace) })
	return targets, nil
}

func (h hostedAPI) verify(ctx context.Context, t Target) (serverWorkspace, error) {
	ws, err := h.read(ctx, t.ServerName)
	if err != nil {
		return ws, err
	}
	pid, err := h.projectID(ctx)
	if err != nil {
		return ws, err
	}
	match, err := h.matches(ctx, ws, pid)
	if err != nil {
		return ws, err
	}
	now, err := h.target(t.Root, ws)
	if err != nil {
		return ws, err
	}
	if !match || now.Key != t.Key || now.Workspace != t.Workspace || now.Location != t.Location || now.ServerID != t.ServerID || now.Backend != t.Backend {
		return ws, errors.New("server workspace changed. Reload before running")
	}
	if now.Problem != "" {
		return ws, errors.New(now.Problem)
	}
	if !ws.Attributes.Permissions.Read {
		return ws, errors.New("cannot verify the current state. Check read-state permissions")
	}
	return ws, nil
}
func (t Target) Hosted() bool { return t.Backend == "cloud" || t.Backend == "remote" }

func (r Runner) prepareHostedUnlock(ctx context.Context, v *Review) (Outcome, error) {
	t := v.Job.Target
	h, err := r.reviewHost(ctx, v.work.conf, v)
	if err != nil {
		return Outcome{}, err
	}
	id := h.config.Org + "/" + t.ServerName
	if v.Job.Destination != id {
		return Outcome{}, errors.New("enter the exact organization/workspace lock ID")
	}
	ws, err := h.verify(ctx, t)
	if err != nil {
		return Outcome{}, err
	}
	v.lock, err = ws.lock()
	if err != nil {
		return Outcome{}, err
	}
	v.Expires = time.Now().Add(time.Minute)
	v.Body = text(fmt.Sprintf("A live writer can corrupt state.\n\n%s (%s)\nLock ID: %s\nOwner: %s\nReason: %s\nState version: %s\n\nThis server reuses lock IDs. Even after checking the owner a new writer could acquire the lock. Coordinate with other users first.", t.Location, t.ServerID, id, v.lock.Owner, v.lock.Reason, v.lock.State))
	v.Challenge = "unlock " + t.Label()
	return Outcome{Review: v}, nil
}

// Bind server-side recovery to the immutable ID, not a potentially reused name.
func (r Runner) changeHosted(ctx context.Context, v *Review) error {
	t := v.Job.Target
	h, err := r.reviewHost(ctx, v.work.conf, v)
	if err != nil {
		return err
	}
	ws, err := h.verify(ctx, t)
	if err != nil {
		return err
	}
	action := "safe-delete"
	switch v.Job.Action {
	case Unlock:
		now, e := ws.lock()
		if e != nil {
			return e
		}
		if v.lock != now {
			return errors.New("lock or state changed. Inspect the lock again")
		}
		action = "force-unlock"
	case Delete:
		if h.config.Name != "" || ws.Attributes.Locked {
			return errors.New("cannot delete a fixed or locked workspace")
		}
	default:
		return errors.New("unknown server action")
	}
	return h.request(ctx, "POST", "workspaces/"+url.PathEscape(ws.ID)+"/actions/"+action, nil)
}
