package git

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"

	"github.com/Hack4Impact-UMD/professor/sandbox"
)

func githubRepoUrl(repoPath string) string {
	return "https://github.com/" + repoPath + ".git"
}

func cloneAuthEnv(pat string) map[string]string {
	if pat == "" {
		return nil
	}
	creds := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + pat))
	return map[string]string{
		"GIT_CONFIG_COUNT":   "1",
		"GIT_CONFIG_KEY_0":   "http.https://github.com/.extraHeader",
		"GIT_CONFIG_VALUE_0": "Authorization: Basic " + creds,
	}
}

func CloneRepo(ctx context.Context, sb sandbox.Sandbox, repoPath string, dest string, pat string) error {
	repo := githubRepoUrl(repoPath)

	url, err := url.Parse(repo)

	if err != nil {
		return err
	}

	if url.Host != "github.com" {
		return errors.New("repo URL host name must be github.com")
	}

	if _, _, err :=
		sb.Exec(ctx, &sandbox.SandboxCommand{
			Args: []string{
				"git", "clone", "--depth", "1", repo, dest,
			},
			Env: cloneAuthEnv(pat),
		}); err != nil {
		return err
	}

	return nil
}
