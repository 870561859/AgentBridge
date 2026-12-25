package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSelectRelease(t *testing.T) {
	const releases = `[
		{"tag_name":"v9.0.0","draft":true,"assets":[{"name":"AgentBridge.exe","state":"uploaded","size":1}]},
		{"tag_name":"v8.0.0","assets":[{"name":"agentbridge-windows.zip","state":"uploaded","size":1}]},
		{"tag_name":"v7.0.0","assets":[{"name":"AgentBridge.exe","state":"new","size":1}]},
		{"tag_name":"v0.2.0-rc.10","prerelease":true,"assets":[{"name":"AgentBridge.exe","state":"uploaded","size":1},{"name":"AgentBridge.exe.sig","state":"uploaded","size":64}]},
		{"tag_name":"v0.2.0-rc.9","prerelease":true,"assets":[{"name":"AgentBridge.exe","state":"uploaded","size":1}]},
		{"tag_name":"v0.1.0","assets":[{"name":"AgentBridge.exe","state":"uploaded","size":1}]}
	]`
	for current, want := range map[string]string{
		"v0.2.0-rc.9": "v0.2.0-rc.10", "v0.2.0-rc.10": "", "v0.0.9": "v0.1.0", "v0.1.0": "", "v0.2.0": "",
	} {
		got, err := selectRelease([]byte(releases), current)
		if err != nil || got.Tag != want || got.Signed != (want == "v0.2.0-rc.10") {
			t.Fatalf("%s: got %+v, %v", current, got, err)
		}
	}
	got, err := selectRelease([]byte(`[{"tag_name":"v0.1.0","assets":[{"name":"AgentBridge.exe","state":"uploaded","size":1}]}]`), "v0.1.0-rc.10")
	if err != nil || got.Tag != "v0.1.0" {
		t.Error("stable did not supersede RC")
	}
	for _, bad := range []string{"v1", "v1.0.0-rc.", "v1.00.0", "v1.0.1/../../x", "v1.1.1-rc.1\x00x", "v1.2.3-beta.5", "v1.1.1-rc.-1", "1.0.0"} {
		if _, ok := version(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func mock(t *testing.T, fn transport) {
	old := github.Transport
	t.Cleanup(func() { github.Transport = old })
	github.Transport = fn
}
func reply(code int, body []byte) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1}
}

func TestCheckRequest(t *testing.T) {
	calls := 0
	mock(t, func(req *http.Request) (*http.Response, error) {
		calls++
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 5*time.Second || time.Until(deadline) < 4*time.Second {
			t.Error("wrong timeout")
		}
		if req.URL.String() != releases || req.Method != "GET" || req.Body != nil || len(req.Header) != 1 || req.Header.Get("User-Agent") != "AgentBridge-Windows" {
			t.Fatal("unexpected request")
		}
		return reply(200, []byte("[]")), nil
	})
	if r, err := Check(t.Context()); err != nil || r.Tag != "" || calls != 1 {
		t.Fatalf("check %+v %v %d", r, err, calls)
	}
	for _, code := range []int{200, 403, 404, 429, 500} {
		mock(t, func(*http.Request) (*http.Response, error) { return reply(code, []byte("null")), nil })
		if _, err := Check(t.Context()); err == nil {
			t.Errorf("invalid or unavailable response %d treated as current", code)
		}
	}
	mock(t, func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err := Check(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}

func TestDownloadIntegrity(t *testing.T) {
	key, priv, _ := ed25519.GenerateKey(nil)
	old := publicKey
	t.Cleanup(func() { publicKey = old })
	publicKey = hex.EncodeToString(key)
	image := []byte("test image")
	r := Release{Tag: "v999.0.0", Size: int64(len(image)), Digest: fmt.Sprintf("%x", sha256.Sum256(image)), Signed: true}
	sig := ed25519.Sign(priv, []byte("AgentBridge windows-amd64\nv999.0.0\n"+r.Digest+"\n"))
	body := image
	mock(t, func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case "https://github.com/870561859/AgentBridge/releases/download/v999.0.0/AgentBridge.exe.sig":
			return reply(200, sig), nil
		case "https://github.com/870561859/AgentBridge/releases/download/v999.0.0/AgentBridge.exe":
			return reply(200, body), nil
		default:
			t.Fatal("unexpected download")
		}
		return nil, nil
	})
	var progress int64
	if got, err := r.DownloadProgress(t.Context(), func(n int64) {
		if n <= progress || n > r.Size {
			t.Fatal("unexpected progress", n)
		}
		progress = n
	}); err != nil || !bytes.Equal(got, image) || progress != r.Size {
		t.Fatal(err)
	}
	for _, v := range [][]byte{[]byte("fake image"), append(image, 1), image[:3]} {
		body = v
		if _, err := r.Download(t.Context()); !errors.Is(err, ErrIntegrity) {
			t.Errorf("accepted corrupt package %v", err)
		}
	}
	body = image
	sig[0] ^= 1
	if _, err := r.Download(t.Context()); !errors.Is(err, ErrIntegrity) {
		t.Error("accepted bad signature")
	}
	sig[0] ^= 1
	r.Tag = Current
	if r.verify(sig, key) {
		t.Fatal("signature not bound to tag")
	}
	if _, err := r.Download(t.Context()); !errors.Is(err, ErrIntegrity) {
		t.Fatal("accepted replay")
	}
}

func TestRestrictRedirect(t *testing.T) {
	base, _ := http.NewRequest("GET", "https://github.com/example", nil)
	for _, raw := range []string{"https://github.com.example.org/", "http://release-assets.githubusercontent.com/", "https://127.0.0.1/", "https://a@release-assets.githubusercontent.com/"} {
		dst, _ := url.Parse(raw)
		if github.CheckRedirect(&http.Request{URL: dst}, []*http.Request{base}) == nil {
			t.Errorf("unexpected redirect to %s", raw)
		}
	}
}

func TestLiveGitHub(t *testing.T) {
	if os.Getenv("AGENTBRIDGE_TEST_GITHUB") != "1" {
		t.Skip("opt-in public releases request")
	}
	data, err := fetch(t.Context(), releases, 4<<20)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v0.1.0-rc.2", Current} {
		r, err := selectRelease(data, v)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s -> %q", v, r.Tag)
	}
}

func TestSignedArtifact(t *testing.T) {
	exe := os.Getenv("AGENTBRIDGE_TEST_RELEASE")
	if exe == "" {
		t.Skip("provide signed release path")
	}
	image, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(exe + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(publicKey))
	r := Release{Tag: Current, Digest: fmt.Sprintf("%x", sha256.Sum256(image))}
	if err != nil || !r.verify(sig, key) {
		t.Fatal("publisher signature failed")
	}
}

func TestReleaseNotes(t *testing.T) {
	body := "## Windows\r\n\r\n- **改进** `SFTP` 传输\r\n" +
		"[下载](https://example.com)\n<img src=x>\n```sh\nnot a change\n```\n" +
		"* 修复\u0000窗口\u202e显示\n- 第三条"
	b, err := json.Marshal([]map[string]any{
		{"tag_name": "v1.1.2", "body": body, "assets": []map[string]any{{"name": "AgentBridge.exe", "state": "uploaded", "size": 42}}},
		{"tag_name": "v1.1.3", "body": "wrong draft", "draft": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := selectRelease(b, "v1.1.1")
	if err != nil || r.Notes != [2]string{"改进 SFTP 传输", "修复窗口显示"} {
		t.Fatalf("%+v %v", r, err)
	}
	if got := releaseNotes("## 标题\n---\n> quote\nhttps://example.org"); got != [2]string{} {
		t.Fatal(got)
	}
	long := releaseNotes(strings.Repeat("测", 200))
	if len([]rune(long[0])) != 96 || !strings.HasSuffix(long[0], "…") {
		t.Fatal("unbounded notes")
	}
}
