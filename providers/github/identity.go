// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	githubAPI "github.com/google/go-github/v94/github"
)

type githubScope struct {
	orgID, userID int64
}

// PrepareImport resolves the immutable owner before listing. User SSH keys
// belong to the authenticated user, not the organization supplied to --owner.
func (p *GithubProvider) PrepareImport(ctx context.Context, services []string) error {
	p.scope = githubScope{}
	var org, user bool
	for _, name := range services {
		if name == "user_ssh_keys" {
			user = true
		} else {
			org = true
		}
	}
	scope, err := p.lookupScope(ctx, org, user)
	if err != nil {
		return err
	}
	p.scope = scope
	return nil
}

func (p *GithubProvider) lookupScope(ctx context.Context, org, user bool) (githubScope, error) {
	var scope githubScope
	var service GithubService
	service.SetArgs(p.serviceArgs())
	client, err := service.createClient()
	if err != nil {
		return scope, errors.New("github: cannot initialize identity client")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second+p.RateLimitWait.left())
	defer cancel()
	if org {
		owner, _, err := client.Organizations.Get(ctx, p.owner)
		if stop, ok := errors.AsType[*importreport.StopError](err); ok {
			return scope, stop
		}
		if err != nil || owner.GetID() <= 0 || !strings.EqualFold(owner.GetLogin(), p.owner) || owner.GetType() != "Organization" {
			return scope, errors.New("github: cannot verify the requested organization")
		}
		scope.orgID = owner.GetID()
	}
	if user {
		current, _, err := client.Users.Get(ctx, "")
		if stop, ok := errors.AsType[*importreport.StopError](err); ok {
			return scope, stop
		}
		if err != nil || current.GetID() <= 0 || current.GetType() != "User" {
			return scope, errors.New("github: cannot verify SSH key owner")
		}
		scope.userID = current.GetID()
	}
	return scope, nil
}

// VerifiedImportScope rejects a transfer or identity change mid-discovery.
func (p *GithubProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	if p.scope == (githubScope{}) {
		return "", errors.New("github: no verified discovery identity")
	}
	now, err := p.lookupScope(ctx, p.scope.orgID != 0, p.scope.userID != 0)
	if err != nil {
		return "", err
	}
	if now != p.scope {
		return "", errors.New("github: identity changed during discovery")
	}
	return terraformutils.ImportScopeDigest(ctx, p.GetName(), p.baseURL,
		"org="+strconv.FormatInt(now.orgID, 10), "user="+strconv.FormatInt(now.userID, 10))
}

func (g *GithubService) matchesOrg(org *githubAPI.Organization) bool {
	id, _ := g.Args["org_id"].(int64)
	return (org.GetID() == 0 || id == 0 || org.GetID() == id) &&
		(org.GetLogin() == "" || strings.EqualFold(org.GetLogin(), g.Args["owner"].(string)))
}

func (g *GithubService) ownsRepository(repo *githubAPI.Repository) bool {
	owner := g.Args["owner"].(string)
	id, _ := g.Args["org_id"].(int64)
	account := repo.GetOwner()
	return repo.GetName() != "" && strings.EqualFold(repo.GetFullName(), owner+"/"+repo.GetName()) &&
		(account.GetID() == 0 || id == 0 || account.GetID() == id) &&
		(account.GetLogin() == "" || strings.EqualFold(account.GetLogin(), owner)) &&
		(account.GetType() == "" || account.GetType() == "Organization") && g.matchesOrg(repo.GetOrganization())
}
