package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// resolveCustomProxyURL validates and optionally attaches proxy credentials from settings.
func resolveCustomProxyURL(settings AppSettings) (*url.URL, error) {
	rawURL := strings.TrimSpace(settings.ProxyURL)
	if rawURL == "" {
		return nil, errors.New("自定义代理地址不能为空")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errors.New("代理地址格式无效，例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New("仅支持 http、https、socks5 或 socks5h 代理")
	}
	if u.User == nil && (settings.ProxyUsername != "" || settings.ProxyPassword != "") {
		u.User = url.UserPassword(settings.ProxyUsername, settings.ProxyPassword)
	}
	return u, nil
}

// buildHTTPClient returns an http.Client honoring the configured proxy mode.
func buildHTTPClient(settings AppSettings, timeout time.Duration) (*http.Client, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	switch settings.ProxyMode {
	case "off":
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
		return &http.Client{Transport: tr, Timeout: timeout}, nil
	case "custom":
		proxyURL, err := resolveCustomProxyURL(settings)
		if err != nil {
			return nil, err
		}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = http.ProxyURL(proxyURL)
		return &http.Client{Transport: tr, Timeout: timeout}, nil
	default: // "system"
		tr := netproxy.Transport().Clone()
		return &http.Client{Transport: tr, Timeout: timeout}, nil
	}
}

// isProxyEnv reports whether a KEY=VALUE env entry is a standard proxy variable.
func isProxyEnv(entry string) bool {
	k, _, ok := strings.Cut(entry, "=")
	if !ok {
		return false
	}
	switch strings.ToUpper(k) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
		return true
	default:
		return false
	}
}

// appendProxyEnv appends proxy environment variables matching settings.ProxyMode.
func appendProxyEnv(env []string, settings AppSettings) []string {
	switch settings.ProxyMode {
	case "off":
		return env
	case "custom":
		if u, err := resolveCustomProxyURL(settings); err == nil {
			s := u.String()
			return append(env,
				"HTTP_PROXY="+s,
				"HTTPS_PROXY="+s,
				"ALL_PROXY="+s,
				"http_proxy="+s,
				"https_proxy="+s,
				"all_proxy="+s,
			)
		}
		return env
	default: // "system"
		httpProxy := resolveSystemProxyString("http://example.com/")
		httpsProxy := resolveSystemProxyString("https://example.com/")
		if httpProxy != "" {
			env = append(env, "HTTP_PROXY="+httpProxy, "http_proxy="+httpProxy)
		}
		if httpsProxy != "" {
			env = append(env, "HTTPS_PROXY="+httpsProxy, "https_proxy="+httpsProxy)
		}
		allProxy := httpsProxy
		if allProxy == "" {
			allProxy = httpProxy
		}
		if allProxy != "" {
			env = append(env, "ALL_PROXY="+allProxy, "all_proxy="+allProxy)
		}
		return env
	}
}

func resolveSystemProxyString(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return ""
	}
	proxyURL, err := netproxy.Proxy(&http.Request{URL: u})
	if err != nil || proxyURL == nil {
		return ""
	}
	return proxyURL.String()
}

func redactProxyURLString(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Redacted()
}

func hasEnvProxy() bool {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			return true
		}
	}
	return false
}

// parseScutilProxy extracts enabled HTTP/HTTPS/SOCKS/PAC proxies from macOS `scutil --proxy` output.
func parseScutilProxy(output string) SystemProxyInfo {
	kv := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	var info SystemProxyInfo
	if kv["HTTPEnable"] == "1" && kv["HTTPProxy"] != "" {
		host := kv["HTTPProxy"]
		if port := kv["HTTPPort"]; port != "" && port != "0" {
			host = net.JoinHostPort(host, port)
		}
		info.HTTPProxy = "http://" + host
	}
	if kv["HTTPSEnable"] == "1" && kv["HTTPSProxy"] != "" {
		host := kv["HTTPSProxy"]
		if port := kv["HTTPSPort"]; port != "" && port != "0" {
			host = net.JoinHostPort(host, port)
		}
		info.HTTPSProxy = "http://" + host
	}
	if kv["SOCKSEnable"] == "1" && kv["SOCKSProxy"] != "" {
		host := kv["SOCKSProxy"]
		if port := kv["SOCKSPort"]; port != "" && port != "0" {
			host = net.JoinHostPort(host, port)
		}
		info.SOCKSProxy = "socks5://" + host
	}
	if kv["ProxyAutoConfigEnable"] == "1" && kv["ProxyAutoConfigURLString"] != "" {
		info.PACURL = kv["ProxyAutoConfigURLString"]
	}
	return info
}

func detectSystemProxy() SystemProxyInfo {
	info := SystemProxyInfo{Source: "direct"}
	envActive := hasEnvProxy()

	if httpP := redactProxyURLString(resolveSystemProxyString("http://example.com/")); httpP != "" {
		info.HTTPProxy = httpP
	}
	if httpsP := redactProxyURLString(resolveSystemProxyString("https://example.com/")); httpsP != "" {
		info.HTTPSProxy = httpsP
	}

	if !envActive && runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
		cancel()
		if err == nil {
			sc := parseScutilProxy(string(out))
			if info.HTTPProxy == "" {
				info.HTTPProxy = sc.HTTPProxy
			}
			if info.HTTPSProxy == "" {
				info.HTTPSProxy = sc.HTTPSProxy
			}
			info.SOCKSProxy = sc.SOCKSProxy
			info.PACURL = sc.PACURL
		}
	} else if envActive {
		if allP := strings.TrimSpace(os.Getenv("ALL_PROXY")); allP != "" {
			if strings.HasPrefix(strings.ToLower(allP), "socks") {
				info.SOCKSProxy = redactProxyURLString(allP)
			}
		} else if allP := strings.TrimSpace(os.Getenv("all_proxy")); allP != "" {
			if strings.HasPrefix(strings.ToLower(allP), "socks") {
				info.SOCKSProxy = redactProxyURLString(allP)
			}
		}
	}

	info.Enabled = info.HTTPProxy != "" || info.HTTPSProxy != "" || info.SOCKSProxy != "" || info.PACURL != ""
	if info.Enabled {
		if envActive {
			info.Source = "env"
		} else {
			info.Source = "system"
		}
	}
	return info
}
