package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// LatestReleaseAPI locates hrn's newest release.
const LatestReleaseAPI = "https://api.github.com/repos/cristiangirlea/harness/releases/latest"

// Cap untrusted downloads at 256 MiB.
const maxAsset = 256 << 20

// AssetName matches release.sh's hrn_<version>_<os>_<arch>[.exe], without the tag's v.
func AssetName(version, goos, goarch string) string {
	name := fmt.Sprintf("hrn_%s_%s_%s", strings.TrimPrefix(version, "v"), goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// VerifyChecksum matches data to name's text or binary SHA256SUMS entry.
func VerifyChecksum(sums []byte, name string, data []byte) error {
	var want string
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == name {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("SHA256SUMS does not list %s", name)
	}
	if len(want) != sha256.Size*2 {
		return fmt.Errorf("SHA256SUMS has no valid digest for %s", name)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("checksum mismatch for %s: SHA256SUMS says %s, the download is %s", name, want, got)
	}
	return nil
}

// ReleaseSource fetches platform binaries using GitHub or a configured API/client.
// Token authenticates only the API request, never asset downloads.
type ReleaseSource struct {
	API    string
	Client *http.Client
	Token  string
	GOOS   string
	GOARCH string
	Asset  func(tag, goos, goarch string) string
}

type releaseDoc struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// LatestTag names the newest release without downloading it.
func (s ReleaseSource) LatestTag(ctx context.Context) (string, error) {
	api, client := s.endpoint()
	doc, err := s.latest(ctx, client, api)
	return doc.TagName, err
}

func (s ReleaseSource) latest(ctx context.Context, client *http.Client, api string) (releaseDoc, error) {
	var doc releaseDoc
	body, err := s.get(ctx, client, api, "application/vnd.github+json", true)
	if err != nil {
		return doc, err
	}
	err = json.Unmarshal(body, &doc)
	return doc, err
}

func (s ReleaseSource) endpoint() (api string, client *http.Client) {
	api, client = s.API, s.Client
	if api == "" {
		api = LatestReleaseAPI
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	// A redirect is as untrusted as the address that led to it, so each hop passes the asset rule.
	checked, previous := *client, client.CheckRedirect
	checked.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("stopped after 5 redirects")
		}
		if err := assetURLAllowed(api, req.URL.String()); err != nil {
			return err
		}
		if previous != nil {
			return previous(req, via)
		}
		return nil
	}
	return api, &checked
}

// Fetch returns a checksum-verified binary path and release tag.
// Trust the API's SHA256SUMS; never write mismatched bytes as an executable.
func (s ReleaseSource) Fetch(ctx context.Context, dir string) (path, tag string, err error) {
	goos, goarch := s.GOOS, s.GOARCH
	api, client := s.endpoint()
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	doc, err := s.latest(ctx, client, api)
	if err != nil {
		return "", "", fmt.Errorf("release: %w", err)
	}
	if doc.TagName == "" {
		return "", "", errors.New("release: no tag_name in the response")
	}
	// Untrusted tags must not redirect writes outside dir.
	if strings.ContainsAny(doc.TagName, `/\`) || strings.Contains(doc.TagName, "..") {
		return "", "", fmt.Errorf("release: tag %q is not a plain version tag", doc.TagName)
	}
	asset := s.Asset
	if asset == nil {
		asset = AssetName
	}
	name := asset(doc.TagName, goos, goarch)
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." || strings.ContainsAny(name, `/\:`) {
		return "", "", fmt.Errorf("release: invalid asset name %q for tag %q", name, doc.TagName)
	}
	var binURL, sumsURL string
	for _, a := range doc.Assets {
		switch a.Name {
		case name:
			binURL = a.URL
		case "SHA256SUMS":
			sumsURL = a.URL
		}
	}
	if binURL == "" {
		return "", "", fmt.Errorf("release %s has no asset %s", doc.TagName, name)
	}
	if sumsURL == "" {
		return "", "", fmt.Errorf("release %s has no SHA256SUMS", doc.TagName)
	}
	for _, u := range []string{sumsURL, binURL} {
		if err := assetURLAllowed(api, u); err != nil {
			return "", "", err
		}
	}
	sums, err := s.get(ctx, client, sumsURL, "application/octet-stream", false)
	if err != nil {
		return "", "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	data, err := s.get(ctx, client, binURL, "application/octet-stream", false)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}
	if err := VerifyChecksum(sums, name, data); err != nil {
		return "", "", err
	}
	path = filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o755); err != nil {
		return "", "", err
	}
	return path, doc.TagName, nil
}

// Restrict response-supplied assets to the API origin or GitHub HTTPS hosts.
func assetURLAllowed(api, asset string) error {
	a, err := url.Parse(api)
	if err != nil {
		return err
	}
	u, err := url.Parse(asset)
	if err != nil || u.Host == "" {
		return fmt.Errorf("asset %q is not a GitHub URL", asset)
	}
	if u.Host == a.Host && u.Scheme == a.Scheme {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	github := host == "github.com" || strings.HasSuffix(host, ".github.com") ||
		host == "githubusercontent.com" || strings.HasSuffix(host, ".githubusercontent.com")
	if u.Scheme != "https" || !github {
		return fmt.Errorf("asset %q is not a GitHub URL over https", asset)
	}
	return nil
}

// Send tokens only to API requests; asset CDNs must never receive them.
func (s ReleaseSource) get(ctx context.Context, client *http.Client, url, accept string, withToken bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "hrn-update")
	if withToken && s.Token != "" {
		req.Header.Set("Authorization", "Bearer "+s.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GET %s: %d %s", url, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAsset+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAsset {
		return nil, fmt.Errorf("GET %s: larger than %d bytes", url, maxAsset)
	}
	return data, nil
}

func isWindows() bool { return runtime.GOOS == "windows" }
