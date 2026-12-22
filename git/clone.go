package git

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"net/url"
	"strings"

	"github.com/Hack4Impact-UMD/professor/sandbox"
)

func githubRepoUrl(repoPath string) string {
	return "https://github.com/" + repoPath + ".git"
}

// Error omits Stderr because error strings are written to the public job doc.
type CloneError struct {
	Err    error
	Stderr string
}

func (e *CloneError) Error() string { return e.Err.Error() }

func (e *CloneError) Unwrap() error { return e.Err }

func encodeCreds(pat string) string {
	return base64.StdEncoding.EncodeToString([]byte("x-access-token:" + pat))
}

func redactPAT(s string, pat string) string {
	if pat == "" {
		return s
	}
	return strings.NewReplacer(encodeCreds(pat), "<redacted>", pat, "<redacted>").Replace(s)
}

func cloneAuthEnv(pat string) map[string]string {
	if pat == "" {
		return nil
	}
	return map[string]string{
		"GIT_CONFIG_COUNT":   "1",
		"GIT_CONFIG_KEY_0":   "http.https://github.com/.extraHeader",
		"GIT_CONFIG_VALUE_0": "Authorization: Basic " + encodeCreds(pat),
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

	env := map[string]string{
		"GIT_TRACE_CURL":         "1",
		"GIT_TRACE_CURL_NO_DATA": "1",
		"GIT_TRACE_REDACT":       "1",
	}
	maps.Copy(env, cloneAuthEnv(pat))

	if _, stderr, err := sb.Exec(ctx, &sandbox.SandboxCommand{
		Args: []string{"git", "clone", "--depth", "1", repo, dest},
		Env:  env,
	}); err != nil {
		return &CloneError{Err: err, Stderr: redactPAT(string(stderr), pat)}
	}

	return nil
}
