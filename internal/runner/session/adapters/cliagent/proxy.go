//go:build unix

package cliagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/net/http/httpproxy"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The proxy of a CLI on the host (KIN-289): the operator sets the usual variables for the runner's service, or, for
// Claude Code, in the "env" of its own settings. The CLI gets them all set to the one proxy worked out here, so the
// runner's egress address check measures the very way the CLI takes. A sandboxed CLI never sees them.

var (
	proxyVars   = []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "HTTP_PROXY", "http_proxy"}
	noProxyVars = []string{"NO_PROXY", "no_proxy"}
)

// maxSettings bounds the CLI settings file read for its proxy.
const maxSettings = 1 << 20

// ErrProxyConfig: the proxy the CLI would use cannot be worked out, or the CLI does not support it.
var ErrProxyConfig = errors.New("unusable proxy configuration of the AI CLI")

// HostProxy is the proxy a CLI on the host uses: URL "" for none.
type HostProxy struct{ URL, NoProxy string }

// ProxyVars returns the proxy variables of an environment (the runner's service), for Config.ProxyEnv.
func ProxyVars(environ []string) []string {
	var out []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		for _, v := range append(append([]string{}, proxyVars...), noProxyVars...) {
			if k == v {
				out = append(out, kv)
			}
		}
	}
	return out
}

// HostProxy works out the proxy from Config.ProxyEnv and the CLI's own settings, which win. With an error (the settings
// cannot be read) it still returns the service's proxy.
func (a *Adapter) HostProxy() (HostProxy, error) {
	env := map[string]string{}
	for _, kv := range append(append([]string{}, a.Config.ProxyEnv...), a.Config.Env...) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = strings.TrimSpace(v)
		}
	}
	p := HostProxy{URL: firstOf(env, proxyVars), NoProxy: firstOf(env, noProxyVars)}
	if a.Dialect.Name() == domain.AgentClaude {
		own, err := claudeSettingsEnv(a.Config.Home)
		if err != nil {
			return p, err
		}
		if v := firstOf(own, proxyVars); v != "" {
			p.URL = v
		}
		if v := firstOf(own, noProxyVars); v != "" {
			p.NoProxy = v
		}
	}
	return p, nil
}

func firstOf(env map[string]string, names []string) string {
	for _, n := range names {
		if env[n] != "" {
			return env[n]
		}
	}
	return ""
}

func claudeSettingsEnv(home string) (map[string]string, error) {
	name := filepath.Join(home, ".claude", "settings.json")
	st, err := os.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxSettings {
		return nil, fmt.Errorf("%w: ~/.claude/settings.json is not readable", ErrProxyConfig)
	}
	b, err := os.ReadFile(name) //nolint:gosec // G304: the operator's own CLI settings
	if err != nil {
		return nil, fmt.Errorf("%w: ~/.claude/settings.json is not readable", ErrProxyConfig)
	}
	var s struct {
		Env map[string]any `json:"env"`
	}
	if json.Unmarshal(b, &s) != nil {
		return nil, fmt.Errorf("%w: ~/.claude/settings.json is not valid JSON", ErrProxyConfig)
	}
	out := map[string]string{}
	for k, v := range s.Env {
		if x, ok := v.(string); ok {
			out[k] = strings.TrimSpace(x)
		}
	}
	return out, nil
}

// env is the variables that make the CLI use the proxy.
func (p HostProxy) env() []string {
	if p.URL == "" {
		return nil
	}
	out := []string{}
	for _, n := range proxyVars {
		out = append(out, n+"="+p.URL)
	}
	if p.NoProxy != "" {
		for _, n := range noProxyVars {
			out = append(out, n+"="+p.NoProxy)
		}
	}
	return out
}

// Providers are the hosts a CLI's AI traffic goes to.
func Providers(cli string) []string {
	if cli == domain.AgentClaude {
		return []string{"api.anthropic.com"}
	}
	return []string{"api.openai.com", "chatgpt.com"}
}

// Exit is the proxy the CLI's AI traffic takes now (nil: none, the machine's own routes). An error means that it
// cannot be told, so nothing may be assumed about the address.
func (a *Adapter) Exit() (*url.URL, error) {
	p, err := a.HostProxy()
	if err != nil || p.URL == "" {
		return nil, err
	}
	cfg := httpproxy.Config{HTTPSProxy: p.URL, NoProxy: p.NoProxy}
	via := cfg.ProxyFunc()
	var out *url.URL
	for i, host := range Providers(a.Dialect.Name()) {
		u, err := via(&url.URL{Scheme: "https", Host: host})
		if err != nil {
			return nil, fmt.Errorf("%w: not a proxy URL", ErrProxyConfig) // the error text could echo a password
		}
		if i > 0 && (u == nil) != (out == nil) {
			return nil, fmt.Errorf("%w: NO_PROXY covers only some of the provider's hosts", ErrProxyConfig)
		}
		out = u
	}
	if out != nil && out.Scheme != "http" && out.Scheme != "https" {
		return nil, fmt.Errorf("%w: the CLI supports only http and https proxies", ErrProxyConfig)
	}
	return out, nil
}

// secrets is the proxy's password, to be masked in attempt output.
func (p HostProxy) secrets() []string {
	u, err := url.Parse(p.URL)
	if err != nil || u.User == nil {
		return nil
	}
	pw, ok := u.User.Password()
	if !ok || pw == "" {
		return nil
	}
	out := []string{pw}
	if _, raw, ok := strings.Cut(strings.SplitN(strings.TrimPrefix(p.URL, u.Scheme+"://"), "@", 2)[0], ":"); ok && raw != pw {
		out = append(out, raw) // as written, percent-encoded
	}
	return out
}
