package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const githubKnownHost = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

type deployKey struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Key      string `json:"key"`
	ReadOnly bool   `json:"read_only"`
}

func ensureGitHubLogin() (commandResult, error) {
	var all commandResult
	gh := ghPath()
	if gh == "" {
		return all, errors.New("GitHub CLI not found; run run.bat again")
	}
	user, ur, err := currentGitHubUser(gh)
	all = mergeResult(all, ur)
	if err != nil || user != githubOwner {
		_, _ = runTimeout(15*time.Second, gh, "auth", "switch", "--hostname", "github.com", "--user", githubOwner)
		user, ur, err = currentGitHubUser(gh)
		all = mergeResult(all, ur)
	}
	if err != nil || user != githubOwner {
		return all, errGitHubAuthRequired
	}
	return all, nil
}

func ensureGitHub(cfg config) (config, commandResult, error) {
	all, err := ensureGitHubLogin()
	if err != nil {
		return cfg, all, err
	}
	gh := ghPath()

	_, friend := cfg.provider.(incusProvider)
	if cfg.Repo == "" && !friend {
		if existing := discoverServerRepo(cfg); existing != "" {
			r, viewErr := runTimeout(20*time.Second, gh, "repo", "view", existing, "--json", "isPrivate", "--jq", ".isPrivate")
			all = mergeResult(all, r)
			if viewErr == nil {
				if strings.TrimSpace(r.Stdout) != "true" {
					return cfg, all, errors.New("server GitHub repository is not private")
				}
				cfg.setRepo(cfg.Account, existing)
				if saveErr := saveConfig(cfg); saveErr != nil {
					return cfg, all, saveErr
				}
			} else if !looksNotFound(usefulOutput(r)) {
				return cfg, all, viewErr
			}
		}
	}

	if cfg.Repo == "" {
		base := repoSlug(cfg.domainFor(cfg.Account))
		if base == "" {
			base = repoSlug(cfg.nameFor(cfg.Account))
		}
		if base == "" {
			base = "web-server"
		}
		for i := 0; i < 20; i++ {
			name := base
			if i > 0 {
				name = fmt.Sprintf("%s-%d", base, i+1)
			}
			full := githubOwner + "/" + name
			view, viewErr := runTimeout(20*time.Second, gh, "repo", "view", full, "--json", "name")
			all = mergeResult(all, view)
			if viewErr == nil {
				continue
			}
			if !looksNotFound(usefulOutput(view)) {
				return cfg, all, viewErr
			}
			r, createErr := runTimeout(60*time.Second, gh, "repo", "create", full, "--private", "--disable-issues", "--disable-wiki")
			all = mergeResult(all, r)
			if createErr != nil {
				return cfg, all, createErr
			}
			cfg.setRepo(cfg.Account, full)
			if saveErr := saveConfig(cfg); saveErr != nil {
				return cfg, all, saveErr
			}
			break
		}
		if cfg.Repo == "" {
			return cfg, all, errors.New("could not choose a GitHub repository name")
		}
	} else {
		r, viewErr := runTimeout(20*time.Second, gh, "repo", "view", cfg.Repo, "--json", "isPrivate", "--jq", ".isPrivate")
		all = mergeResult(all, r)
		if viewErr != nil {
			if !looksNotFound(usefulOutput(r)) {
				return cfg, all, viewErr
			}
			create, createErr := runTimeout(60*time.Second, gh, "repo", "create", cfg.Repo, "--private", "--disable-issues", "--disable-wiki")
			all = mergeResult(all, create)
			if createErr != nil {
				return cfg, all, createErr
			}
		} else if strings.TrimSpace(r.Stdout) != "true" {
			return cfg, all, errors.New("configured GitHub repository is not private")
		}
	}

	if friend {
		// A writable deploy key must not let guest code run GitHub workflows.
		r, disableErr := runTimeout(30*time.Second, gh, "api", "--method", "PUT", "repos/"+cfg.Repo+"/actions/permissions", "-F", "enabled=false")
		if disableErr != nil {
			return cfg, mergeResult(all, r), disableErr
		}
	}
	pubResult, err := runRemoteBash(cfg, 45*time.Second, `set -e
mkdir -p /root/.ssh
chmod 700 /root/.ssh
test -f /root/.ssh/github-web || ssh-keygen -q -t ed25519 -N "" -C "cloud-web" -f /root/.ssh/github-web
cat /root/.ssh/github-web.pub`)
	all = mergeResult(all, pubResult)
	if err != nil {
		return cfg, all, err
	}
	pub := lastSSHKey(pubResult.Stdout)
	if pub == "" {
		return cfg, all, errors.New("server deploy key was not returned")
	}
	if err = ensureDeployKey(gh, cfg.Repo, pub); err != nil {
		return cfg, all, err
	}

	remoteURL := "git@github.com:" + cfg.Repo + ".git"
	script := `set -e
mkdir -p /root/.ssh /var/lib/website
chmod 700 /root/.ssh
touch /root/.ssh/known_hosts
ssh-keygen -R github.com -f /root/.ssh/known_hosts >/dev/null 2>&1 || true
printf '%s\n' ` + shellQuote(githubKnownHost) + ` >>/root/.ssh/known_hosts
cat >/root/.ssh/config <<'SSHCFG'
Host github.com
  HostName github.com
  User git
  IdentityFile /root/.ssh/github-web
  IdentitiesOnly yes
  BatchMode yes
  StrictHostKeyChecking yes
  ConnectTimeout 10
  ServerAliveInterval 15
  ServerAliveCountMax 3
SSHCFG
chmod 600 /root/.ssh/config

install -d -m 0755 /website
install -d -m 0750 /website/data
if [ ! -d /website/app/.git ]; then
  if [ -e /website/app ] && [ -n "$(find /website/app -mindepth 1 -print -quit 2>/dev/null)" ]; then
    echo '/website/app exists and is not a Git repository; refusing to overwrite it.' >&2
    exit 1
  fi
  rm -rf /website/app
  CLONE_DIR="/website/.app-clone.$"
  trap 'rm -rf "$CLONE_DIR"' EXIT
  rm -rf "$CLONE_DIR"
  git clone ` + shellQuote(remoteURL) + ` "$CLONE_DIR"
  mv "$CLONE_DIR" /website/app
  trap - EXIT
else
  CURRENT_REMOTE="$(git -C /website/app remote get-url origin 2>/dev/null || true)"
  if [ -n "$CURRENT_REMOTE" ] && [ "$CURRENT_REMOTE" != ` + shellQuote(remoteURL) + ` ]; then
    echo "Existing /website/app points to a different Git repository: $CURRENT_REMOTE" >&2
    exit 1
  fi
fi
git -C /website/app remote set-url origin ` + shellQuote(remoteURL) + `
git -C /website/app config user.name Pi
git -C /website/app config user.email ` + shellQuote(adminEmail) + `
`
	remoteResult, err := runRemoteScript(cfg, 90*time.Second, script)
	all = mergeResult(all, remoteResult)
	return cfg, all, err
}

func discoverServerRepo(cfg config) string {
	remote := `set -e
[ -d /website/app/.git ]
git -C /website/app remote get-url origin`
	r, err := runRemoteBash(cfg, 30*time.Second, remote)
	if err != nil {
		return ""
	}
	url := firstLine(r.Stdout)
	for _, prefix := range []string{"git@github.com:", "ssh://git@github.com/", "https://github.com/"} {
		if strings.HasPrefix(url, prefix) {
			name := strings.TrimSuffix(strings.TrimPrefix(url, prefix), ".git")
			if strings.HasPrefix(name, githubOwner+"/") && !strings.ContainsAny(name, " \t\r\n") {
				return name
			}
		}
	}
	return ""
}

func currentGitHubUser(gh string) (string, commandResult, error) {
	r, err := runTimeout(20*time.Second, gh, "api", "user", "--jq", ".login")
	return firstLine(r.Stdout), r, err
}
