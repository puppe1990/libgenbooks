package libgen

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// peekTimeout bounds the two HEAD probes (the mirror's get.php and the CDN it
// points at) on purpose: a blocked file CDN must not stall the web 302.
var peekTimeout = 3 * time.Second

// BrowserFile is the answer for a get.php link handed to a reader's browser.
// URL is empty when the link is unusable (the mirror answered with an HTML
// placeholder instead of the file), so the provider chain can keep walking.
type BrowserFile struct {
	URL      string
	Unsynced bool
}

// ResolveBrowserFile follows the mirror's get.php redirect and returns the file
// CDN URL the reader's browser should fetch. get.php answers browser-like user
// agents with a bare nginx placeholder, so redirecting the browser there saves
// that page as the book; the CDN behind the redirect serves the same signed
// key to any user agent. HEAD only: never pull the book through the app.
func (c *Client) ResolveBrowserFile(ctx context.Context, getURL string) BrowserFile {
	getURL = strings.TrimSpace(getURL)
	if getURL == "" {
		return BrowserFile{}
	}
	ctx, cancel := context.WithTimeout(ctx, peekTimeout)
	defer cancel()

	probe, err := c.headNoFollow(ctx, getURL)
	if err != nil {
		return BrowserFile{URL: getURL}
	}
	switch {
	case probe.unsynced:
		return BrowserFile{Unsynced: true}
	case probe.location != "":
		return c.fileAtRedirect(ctx, probe.location)
	case htmlPayload(probe.contentType):
		return BrowserFile{}
	default:
		return BrowserFile{URL: getURL}
	}
}

// fileAtRedirect checks the CDN target of a mirror redirect. A failed probe
// still hands the browser the CDN URL: the reader's request comes from a
// residential IP and may succeed where this server cannot.
func (c *Client) fileAtRedirect(ctx context.Context, target string) BrowserFile {
	cdn, err := c.headNoFollow(ctx, target)
	if err != nil {
		return BrowserFile{URL: target}
	}
	if cdn.unsynced {
		return BrowserFile{Unsynced: true}
	}
	if htmlPayload(cdn.contentType) {
		return BrowserFile{}
	}
	return BrowserFile{URL: target}
}

// headProbe is what one HEAD tells the resolver: where the mirror redirects,
// what it claims to serve, and whether the CDN is the unsynced error page.
type headProbe struct {
	location    string
	contentType string
	unsynced    bool
}

func (c *Client) headNoFollow(ctx context.Context, rawURL string) (headProbe, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return headProbe{}, err
	}
	req.Header.Set("User-Agent", c.peekUA())
	if c.BaseURL != "" {
		req.Header.Set("Referer", strings.TrimRight(c.BaseURL, "/")+"/")
	}
	client := c.peekClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := client.Do(req)
	if err != nil {
		return headProbe{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))

	contentType := resp.Header.Get("Content-Type")
	probe := headProbe{
		contentType: contentType,
		unsynced:    unsyncedCDNResponse(resp.StatusCode, contentType),
	}
	if location := strings.TrimSpace(resp.Header.Get("Location")); location != "" {
		probe.location = resolveRedirect(rawURL, location)
	}
	return probe, nil
}

// resolveRedirect turns a Location header into an absolute http(s) URL; an
// empty result keeps the caller on the link it already has.
func resolveRedirect(baseURL, location string) string {
	base, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	target, err := url.Parse(location)
	if err != nil {
		return ""
	}
	resolved := base.ResolveReference(target)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}
	return resolved.String()
}

func (c *Client) peekUA() string {
	if strings.TrimSpace(c.UserAgent) != "" {
		return c.UserAgent
	}
	return DefaultUserAgent
}

func (c *Client) peekClient() *http.Client {
	transport := http.DefaultTransport
	if c.HTTP != nil && c.HTTP.Transport != nil {
		transport = c.HTTP.Transport
	}
	return &http.Client{Transport: transport, Timeout: peekTimeout}
}

func unsyncedCDNResponse(status int, contentType string) bool {
	if status != http.StatusInternalServerError && status != http.StatusNotFound {
		return false
	}
	lower := strings.ToLower(contentType)
	return strings.Contains(lower, "text/html") || lower == ""
}
