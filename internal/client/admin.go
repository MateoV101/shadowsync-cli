package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

func (c *Client) SetTeamRole(ctx context.Context, eng, team, role string) error {
	return c.postJSON(ctx, "/v1/admin/members", map[string]string{"engagement": eng, "team": team, "role": role}, nil)
}

func (c *Client) DetachTeam(ctx context.Context, eng, team string) error {
	q := url.Values{"engagement": {eng}, "team": {team}}
	err := c.do(ctx, http.MethodDelete, "/v1/admin/members?"+q.Encode(), nil, nil, nil)
	return err
}

func (c *Client) RemoveMember(ctx context.Context, eng, operator string) (string, error) {
	q := url.Values{"engagement": {eng}, "operator": {operator}}
	var out struct{ Note string }
	err := c.do(ctx, http.MethodDelete, "/v1/admin/members?"+q.Encode(), nil, nil, &out)
	return out.Note, err
}

type EngagementSummary struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	State   string `json:"state"`
	Members int    `json:"members"`
}

func (c *Client) ListEngagements(ctx context.Context) ([]EngagementSummary, error) {
	var out []EngagementSummary
	err := c.do(ctx, http.MethodGet, "/v1/admin/engagements", nil, nil, &out)
	return out, err
}

type Grant struct {
	Operator string `json:"operator"`
	Source   string `json:"source"`
	Role     string `json:"role"`
}

type EngagementMembers struct {
	Members map[string]string `json:"members"`
	Grants  []Grant           `json:"grants"`
	Teams   map[string]string `json:"teams"`
}

func (c *Client) EngagementMembers(ctx context.Context, eng string) (EngagementMembers, error) {
	var out EngagementMembers
	err := c.do(ctx, http.MethodGet, "/v1/admin/engagements/"+url.PathEscape(eng)+"/members", nil, nil, &out)
	return out, err
}

type Team struct {
	Name        string            `json:"name"`
	Members     []string          `json:"members"`
	Engagements map[string]string `json:"engagements"`
}

func (c *Client) ListTeams(ctx context.Context) ([]Team, error) {
	var out []Team
	err := c.do(ctx, http.MethodGet, "/v1/admin/teams", nil, nil, &out)
	return out, err
}

func (c *Client) CreateTeam(ctx context.Context, name string) error {
	return c.postJSON(ctx, "/v1/admin/teams", map[string]string{"name": name}, nil)
}

func (c *Client) DeleteTeam(ctx context.Context, name string) error {
	err := c.do(ctx, http.MethodDelete, "/v1/admin/teams/"+url.PathEscape(name), nil, nil, nil)
	return err
}

func (c *Client) AddTeamMember(ctx context.Context, team, op string) error {
	return c.postJSON(ctx, "/v1/admin/teams/"+url.PathEscape(team)+"/members", map[string]string{"operator": op}, nil)
}

func (c *Client) RemoveTeamMember(ctx context.Context, team, op string) error {
	err := c.do(ctx, http.MethodDelete, "/v1/admin/teams/"+url.PathEscape(team)+"/members/"+url.PathEscape(op), nil, nil, nil)
	return err
}

type CreatedUser struct {
	Operator          string `json:"operator"`
	Admin             bool   `json:"admin"`
	TemporaryPassword string `json:"temporary_password"`
}

func (c *Client) CreateUser(ctx context.Context, name string, admin bool) (CreatedUser, error) {
	var out CreatedUser
	err := c.postJSON(ctx, "/v1/admin/users", map[string]any{"operator": name, "admin": admin}, &out)
	return out, err
}

type Job struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Eng      string         `json:"engagement"`
	State    string         `json:"state"`
	Progress string         `json:"progress"`
	Error    string         `json:"error"`
	Result   map[string]any `json:"result"`
}

func (c *Client) StartJob(ctx context.Context, eng, kind string) (Job, error) {
	var j Job
	err := c.postJSON(ctx, "/v1/admin/engagements/"+url.PathEscape(eng)+"/"+kind, map[string]string{}, &j)
	return j, err
}

func (c *Client) GetJob(ctx context.Context, id string) (Job, error) {
	var j Job
	err := c.do(ctx, http.MethodGet, "/v1/admin/jobs/"+url.PathEscape(id), nil, nil, &j)
	return j, err
}

func (c *Client) WaitJob(ctx context.Context, id string, progress func(string)) (Job, error) {
	last := ""
	for {
		j, err := c.GetJob(ctx, id)
		if err != nil {
			return j, err
		}
		if j.Progress != last && progress != nil {
			last = j.Progress
			progress(last)
		}
		switch j.State {
		case "done":
			return j, nil
		case "failed":
			return j, fmt.Errorf("%s failed: %s", j.Kind, j.Error)
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (c *Client) DownloadExport(ctx context.Context, id string, w io.Writer) (int64, error) {
	rctx, extend, stop := c.deadline(ctx, 0)
	defer stop()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, c.base+"/v1/admin/exports/"+url.PathEscape(id), nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.httpc().Do(req)
	if err != nil {
		return 0, timedOut(rctx, err, "export download")
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return 0, err
	}
	extend(resp.ContentLength)
	n, err := io.Copy(w, resp.Body)
	return n, timedOut(rctx, err, "export download")
}
