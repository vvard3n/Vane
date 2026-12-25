package anyconnect

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"vane/internal/config"
	"vane/internal/tunnel"
)

const maxAuthRounds = 4

type serverEndpoint struct {
	Host     string // hostname or IP (without port)
	HostPort string // host:port (defaults to 443)
	Path     string // URL path (defaults to "/")
	BaseURL  string // https://host[:port]/path
}

func parseEndpoint(raw string) (serverEndpoint, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return serverEndpoint{}, errors.New("anyconnect: server address is required")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return serverEndpoint{}, fmt.Errorf("anyconnect: invalid server address %q: %w", raw, err)
	}
	host := u.Hostname()
	if host == "" {
		return serverEndpoint{}, fmt.Errorf("anyconnect: missing host in server address %q", raw)
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	hostPort := net.JoinHostPort(host, port)
	baseURL := "https://" + hostPort + path
	return serverEndpoint{
		Host:     host,
		HostPort: hostPort,
		Path:     path,
		BaseURL:  baseURL,
	}, nil
}

func normalizeCookie(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	if idx := strings.IndexByte(s, ';'); idx >= 0 {
		// Accept full Set-Cookie/Cookie header fragments like "webvpn=xyz; path=/".
		for part := range strings.SplitSeq(s, ";") {
			part = strings.TrimSpace(part)
			if v, ok := strings.CutPrefix(part, "webvpn="); ok {
				return strings.TrimSpace(v)
			}
		}
		s = strings.TrimSpace(s[:idx])
	}
	if v, ok := strings.CutPrefix(s, "webvpn="); ok {
		return strings.TrimSpace(v)
	}
	return s
}

func userAgent(prof config.VPNProfile) string {
	if ua := strings.TrimSpace(prof.UserAgent); ua != "" {
		return ua
	}
	return config.DefaultAnyConnectUserAgent
}

// --- XML structures for AnyConnect Aggregate Auth ---

type xmlConfigAuthResp struct {
	XMLName      xml.Name    `xml:"config-auth"`
	Type         string      `xml:"type,attr"`
	SessionToken string      `xml:"session-token"`
	Banner       string      `xml:"banner"`
	Error        *xmlError   `xml:"error"`
	Opaque       *xmlOpaque  `xml:"opaque"`
	Auth         *xmlAuthReq `xml:"auth"`
}

type xmlError struct {
	Param1 string `xml:"param1,attr"`
	Text   string `xml:",chardata"`
}

type xmlOpaque struct {
	IsFor string `xml:"is-for,attr"`
	Inner string `xml:",innerxml"`
}

type xmlAuthReq struct {
	ID      string   `xml:"id,attr"`
	Title   string   `xml:"title"`
	Message string   `xml:"message"`
	Error   string   `xml:"error"`
	Form    *xmlForm `xml:"form"`
}

type xmlForm struct {
	Action  string      `xml:"action,attr"`
	Method  string      `xml:"method,attr"`
	Inputs  []xmlInput  `xml:"input"`
	Selects []xmlSelect `xml:"select"`
}

type xmlInput struct {
	Type  string `xml:"type,attr"`
	Name  string `xml:"name,attr"`
	Label string `xml:"label,attr"`
	Value string `xml:",chardata"`
}

type xmlSelect struct {
	Name    string      `xml:"name,attr"`
	Label   string      `xml:"label,attr"`
	Options []xmlOption `xml:"option"`
}

type xmlOption struct {
	Selected string `xml:"selected,attr"`
	Value    string `xml:",chardata"`
}

type xmlInitReq struct {
	XMLName              xml.Name        `xml:"config-auth"`
	Client               string          `xml:"client,attr"`
	Type                 string          `xml:"type,attr"`
	AggregateAuthVersion string          `xml:"aggregate-auth-version,attr"`
	Version              xmlClientVer    `xml:"version"`
	DeviceID             string          `xml:"device-id"`
	GroupSelect          string          `xml:"group-select,omitempty"`
	GroupAccess          string          `xml:"group-access"`
	Capabilities         xmlCapabilities `xml:"capabilities"`
}

type xmlClientVer struct {
	Who  string `xml:"who,attr"`
	Text string `xml:",chardata"`
}

type xmlCapabilities struct {
	AuthMethod []string `xml:"auth-method"`
}

type xmlAuthReplyReq struct {
	XMLName              xml.Name        `xml:"config-auth"`
	Client               string          `xml:"client,attr"`
	Type                 string          `xml:"type,attr"`
	AggregateAuthVersion string          `xml:"aggregate-auth-version,attr"`
	Version              xmlClientVer    `xml:"version"`
	Opaque               *xmlOpaqueRaw   `xml:"opaque,omitempty"`
	Auth                 xmlAuthReplyVal `xml:"auth"`
	GroupSelect          string          `xml:"group-select,omitempty"`
}

type xmlOpaqueRaw struct {
	IsFor string `xml:"is-for,attr,omitempty"`
	Inner string `xml:",innerxml"`
}

type xmlAuthReplyVal struct {
	Username string `xml:"username,omitempty"`
	Password string `xml:"password,omitempty"`
}

func authenticate(ctx context.Context, opts tunnel.DialOptions, tlsCfg *tls.Config, ep serverEndpoint) (string, error) {
	if c := normalizeCookie(opts.Profile.Cookie); c != "" {
		return c, nil
	}

	prof := opts.Profile
	if prof.Username == "" || prof.Password == "" {
		return "", errors.New("anyconnect: username and password (or session cookie) are required")
	}

	dialTCP := opts.DialTCP
	if dialTCP == nil {
		var d net.Dialer
		d.Timeout = 20 * time.Second
		dialTCP = d.DialContext
	}

	tr := &http.Transport{
		DialContext:         dialTCP,
		TLSClientConfig:     tlsCfg.Clone(),
		ForceAttemptHTTP2:   false,
		DisableKeepAlives:   false,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	defer tr.CloseIdleConnections()

	httpClient := &http.Client{
		Transport: tr,
		Timeout:   30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}

	ua := userAgent(prof)
	targetURL := ep.BaseURL
	initBody, err := xml.Marshal(xmlInitReq{
		Client:               "vpn",
		Type:                 "init",
		AggregateAuthVersion: "2",
		Version:              xmlClientVer{Who: "vpn", Text: "5.1.0"},
		DeviceID:             "mac-arm64",
		GroupSelect:          prof.AuthGroup,
		GroupAccess:          ep.BaseURL,
		Capabilities:         xmlCapabilities{AuthMethod: []string{"single-sign-on-v2"}},
	})
	if err != nil {
		return "", err
	}
	payload := append([]byte(xml.Header), initBody...)

	var lastCookie string
	for round := 0; round < maxAuthRounds; round++ {
		respXML, cookie, finalURL, err := postAuthXML(ctx, httpClient, targetURL, ua, payload)
		if err != nil {
			return "", err
		}
		if cookie != "" {
			lastCookie = cookie
		}
		if finalURL != "" {
			targetURL = finalURL
		}

		if respXML.Banner != "" && opts.Logger != nil {
			opts.Logger.Debug("anyconnect banner", "text", strings.TrimSpace(respXML.Banner))
		}
		if respXML.Error != nil {
			msg := strings.TrimSpace(respXML.Error.Text)
			if respXML.Error.Param1 != "" {
				msg = strings.ReplaceAll(msg, "%s", respXML.Error.Param1)
			}
			if msg == "" {
				msg = "authentication rejected by server"
			}
			return "", fmt.Errorf("anyconnect auth error: %s", msg)
		}

		if strings.EqualFold(respXML.Type, "complete") {
			if tok := strings.TrimSpace(respXML.SessionToken); tok != "" {
				return normalizeCookie(tok), nil
			}
			if lastCookie != "" {
				return lastCookie, nil
			}
			return "", errors.New("anyconnect: server returned complete without session-token or webvpn cookie")
		}

		if respXML.Auth == nil || respXML.Auth.Form == nil {
			if lastCookie != "" && strings.TrimSpace(respXML.SessionToken) != "" {
				return normalizeCookie(respXML.SessionToken), nil
			}
			return "", fmt.Errorf("anyconnect: unexpected auth response type %q (missing form)", respXML.Type)
		}
		if respXML.Auth.Error != "" && round > 0 {
			return "", fmt.Errorf("anyconnect auth failed: %s", strings.TrimSpace(respXML.Auth.Error))
		}

		form := respXML.Auth.Form
		if form.Action != "" {
			if u, uerr := url.Parse(form.Action); uerr == nil {
				if base, berr := url.Parse(targetURL); berr == nil {
					targetURL = base.ResolveReference(u).String()
				}
			}
		}

		// Detect unsupported interactive fields (e.g. secondary OTP / SSO-only forms).
		var hasUser, hasPass bool
		var unsupported []string
		for _, inp := range form.Inputs {
			switch strings.ToLower(strings.TrimSpace(inp.Name)) {
			case "username":
				hasUser = true
			case "password":
				hasPass = true
			case "group_list", "":
			default:
				if strings.EqualFold(inp.Type, "hidden") || strings.EqualFold(inp.Type, "submit") {
					continue
				}
				label := strings.TrimSpace(inp.Name)
				if inp.Label != "" {
					label = fmt.Sprintf("%s (%s)", strings.TrimSpace(inp.Label), label)
				}
				unsupported = append(unsupported, label)
			}
		}
		if len(unsupported) > 0 {
			return "", fmt.Errorf("anyconnect: server requires extra interactive fields (%s); use Cookie direct mode after browser/SSO login", strings.Join(unsupported, ", "))
		}

		reply := xmlAuthReplyReq{
			Client:               "vpn",
			Type:                 "auth-reply",
			AggregateAuthVersion: "2",
			Version:              xmlClientVer{Who: "vpn", Text: "5.1.0"},
		}
		if respXML.Opaque != nil {
			reply.Opaque = &xmlOpaqueRaw{
				IsFor: respXML.Opaque.IsFor,
				Inner: respXML.Opaque.Inner,
			}
		}

		if sel := findGroupSelect(form.Selects); sel != nil {
			reply.GroupSelect = pickGroupOption(sel, prof.AuthGroup)
		}
		if hasUser {
			reply.Auth.Username = prof.Username
		}
		if hasPass {
			reply.Auth.Password = prof.Password
		}
		if !hasUser && !hasPass && reply.GroupSelect == "" {
			return "", errors.New("anyconnect: server returned an auth form without username/password or group selector; try Cookie direct mode")
		}

		body, err := xml.Marshal(reply)
		if err != nil {
			return "", err
		}
		payload = append([]byte(xml.Header), body...)
	}

	return "", fmt.Errorf("anyconnect: exceeded maximum auth rounds (%d)", maxAuthRounds)
}

func postAuthXML(ctx context.Context, client *http.Client, targetURL, ua string, body []byte) (xmlConfigAuthResp, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return xmlConfigAuthResp{}, "", "", err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("X-Transcend-Version", "1")
	req.Header.Set("X-Aggregate-Auth", "1")
	req.Header.Set("X-Support-HTTP-Auth", "true")

	resp, err := client.Do(req)
	if err != nil {
		return xmlConfigAuthResp{}, "", "", fmt.Errorf("anyconnect auth request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return xmlConfigAuthResp{}, "", "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return xmlConfigAuthResp{}, "", "", fmt.Errorf("anyconnect auth HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}

	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == "webvpn" && c.Value != "" {
			cookie = normalizeCookie(c.Value)
		}
	}

	var parsed xmlConfigAuthResp
	if err := xml.Unmarshal(data, &parsed); err != nil {
		return xmlConfigAuthResp{}, cookie, "", fmt.Errorf("anyconnect: failed to parse auth XML: %w", err)
	}
	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return parsed, cookie, finalURL, nil
}

func findGroupSelect(selects []xmlSelect) *xmlSelect {
	for i := range selects {
		name := strings.ToLower(strings.TrimSpace(selects[i].Name))
		if name == "group_list" || strings.Contains(name, "group") {
			return &selects[i]
		}
	}
	if len(selects) == 1 {
		return &selects[0]
	}
	return nil
}

func pickGroupOption(sel *xmlSelect, desired string) string {
	desired = strings.TrimSpace(desired)
	if desired != "" {
		for _, opt := range sel.Options {
			if strings.EqualFold(strings.TrimSpace(opt.Value), desired) {
				return strings.TrimSpace(opt.Value)
			}
		}
		return desired
	}
	for _, opt := range sel.Options {
		if strings.EqualFold(strings.TrimSpace(opt.Selected), "true") {
			return strings.TrimSpace(opt.Value)
		}
	}
	if len(sel.Options) > 0 {
		return strings.TrimSpace(sel.Options[0].Value)
	}
	return ""
}

// logout sends a best-effort HTTPS logout request on tunnel shutdown.
func logout(ctx context.Context, opts tunnel.DialOptions, tlsCfg *tls.Config, ep serverEndpoint, cookie string) {
	if cookie == "" {
		return
	}
	lctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	dialTCP := opts.DialTCP
	if dialTCP == nil {
		var d net.Dialer
		d.Timeout = 2 * time.Second
		dialTCP = d.DialContext
	}
	tr := &http.Transport{
		DialContext:     dialTCP,
		TLSClientConfig: tlsCfg.Clone(),
	}
	defer tr.CloseIdleConnections()

	u := fmt.Sprintf("https://%s/+CSCOE+/logout.html", ep.HostPort)
	req, err := http.NewRequestWithContext(lctx, http.MethodGet, u, nil)
	if err != nil {
		return
	}
	req.Header.Set("Cookie", "webvpn="+cookie)
	req.Header.Set("User-Agent", userAgent(opts.Profile))
	resp, err := (&http.Client{Transport: tr, Timeout: 2 * time.Second}).Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}
