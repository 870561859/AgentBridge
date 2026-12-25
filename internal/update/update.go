// Package update checks the public Windows releases without access to SSH state.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	Current      = "v1.1.3"
	repo         = "870561859/AgentBridge"
	releases     = "https://api.github.com/repos/" + repo + "/releases?per_page=100"
	maxSize      = 15 << 20
	CheckTimeout = 5 * time.Second
)

//go:embed release.pub
var publicKey string

var ErrIntegrity = errors.New("更新包校验失败，请稍后重试")

type Release struct {
	Tag    string
	Size   int64
	Digest string
	Signed bool
	Notes  [2]string
}

func (r Release) Page() string {
	return "https://github.com/" + repo + "/releases/tag/" + r.Tag
}

// Only accept this project's canonical tags. A final version sorts after any
// candidate with the same three components.
func version(s string) ([4]int, bool) {
	var v [4]int
	base, rc, candidate := strings.Cut(s, "-rc.")
	parts := strings.Split(strings.TrimPrefix(base, "v"), ".")
	if !strings.HasPrefix(base, "v") || len(parts) != 3 {
		return v, false
	}
	v[3] = 1<<31 - 1
	if candidate {
		parts = append(parts, rc)
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 30)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return v, false
		}
		v[i] = int(n)
	}
	return v, true
}

type listing struct {
	Tag        string `json:"tag_name"`
	Body       string
	Draft      bool
	Prerelease bool
	Assets     []struct {
		Name   string
		Size   int64
		State  string
		Digest string
	}
}

func selectRelease(data []byte, current string) (Release, error) {
	var list []listing
	best, ok := version(current)
	if !ok || json.Unmarshal(data, &list) != nil || list == nil {
		return Release{}, errors.New("版本信息无效")
	}
	stable := !strings.Contains(current, "-rc.")
	var result Release
	for _, item := range list {
		v, ok := version(item.Tag)
		if !ok || item.Draft || stable && (item.Prerelease || strings.Contains(item.Tag, "-rc.")) {
			continue
		}
		if slices.Compare(v[:], best[:]) <= 0 {
			continue
		}
		candidate := Release{Tag: item.Tag}
		for _, asset := range item.Assets {
			if asset.State != "uploaded" {
				continue
			}
			switch asset.Name {
			case "AgentBridge.exe":
				candidate.Size = asset.Size
				candidate.Digest = strings.TrimPrefix(asset.Digest, "sha256:")
			case "AgentBridge.exe.sig":
				candidate.Signed = asset.Size == ed25519.SignatureSize
			}
		}
		if candidate.Size > 0 && candidate.Size <= maxSize {
			candidate.Notes = releaseNotes(item.Body)
			best, result = v, candidate
		}
	}
	return result, nil
}

var github = &http.Client{
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Only the EXE and its signature need to follow GitHub's CDN redirect.
		if len(via) == 1 && via[0].URL.Host == "github.com" && req.URL.Scheme == "https" &&
			req.URL.User == nil && (req.URL.Host == "release-assets.githubusercontent.com" || req.URL.Host == "objects.githubusercontent.com") {
			return nil
		}
		return errors.New("非预期的重定向")
	},
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	return fetchProgress(ctx, url, limit, nil)
}

type progressReader struct {
	io.Reader
	read   int64
	report func(int64)
}

func (r *progressReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if n > 0 {
		r.read += int64(n)
		r.report(r.read)
	}
	return n, err
}

func fetchProgress(ctx context.Context, url string, limit int64, report func(int64)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "AgentBridge-Windows")
	resp, err := github.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return nil, errors.New("无法获取 GitHub 发布文件")
	}
	body := io.LimitReader(resp.Body, limit+1)
	if report != nil {
		body = &progressReader{Reader: body, report: report}
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrIntegrity
	}
	return data, nil
}

func Check(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	data, err := fetch(ctx, releases, 4<<20)
	if err != nil {
		return Release{}, err
	}
	return selectRelease(data, Current)
}

// Bind the exact tag, platform and hash. A release cannot substitute an older
// signed executable, even if the entire GitHub response has been replaced.
func (r Release) verify(sig []byte, key ed25519.PublicKey) bool {
	message := fmt.Sprintf("AgentBridge windows-amd64\n%s\n%s\n", r.Tag, r.Digest)
	return len(key) == ed25519.PublicKeySize && ed25519.Verify(key, []byte(message), sig)
}

func (r Release) Download(ctx context.Context) ([]byte, error) {
	return r.DownloadProgress(ctx, nil)
}

// DownloadProgress reports cumulative executable bytes. Only a successful
// return authorizes installation, even when all bytes have arrived.
func (r Release) DownloadProgress(ctx context.Context, report func(int64)) ([]byte, error) {
	current, _ := version(Current)
	v, ok := version(r.Tag)
	if !ok || slices.Compare(v[:], current[:]) <= 0 || !r.Signed || r.Size <= 0 || r.Size > maxSize || len(r.Digest) != 64 {
		return nil, ErrIntegrity
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	base := "https://github.com/" + repo + "/releases/download/" + r.Tag + "/AgentBridge.exe"
	sig, err := fetch(ctx, base+".sig", ed25519.SignatureSize)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(publicKey))
	if err != nil || !r.verify(sig, key) {
		return nil, ErrIntegrity
	}
	image, err := fetchProgress(ctx, base, r.Size, report)
	if err != nil {
		return nil, err
	}
	if int64(len(image)) != r.Size || fmt.Sprintf("%x", sha256.Sum256(image)) != r.Digest {
		return nil, ErrIntegrity
	}
	return image, nil
}
