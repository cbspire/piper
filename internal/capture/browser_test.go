package capture

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/model"
)

var shared struct {
	once    sync.Once
	browser *Browser
	err     error
}

// processes caps the Chromium processes of the tests, the shared one included.
var processes = make(chan struct{}, 2)

func TestMain(m *testing.M) {
	code := m.Run()
	if shared.browser != nil {
		shared.browser.Close()
	}
	os.Exit(code)
}

func needChromium(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("browser test skipped with -short")
	}
	if _, err := FindChromium(""); err != nil {
		t.Skipf("browser test skipped: %v", err)
	}
}

// testBrowser returns the process most tests share.
func testBrowser(t *testing.T) *Browser {
	t.Helper()
	needChromium(t)
	shared.once.Do(func() {
		shared.browser, shared.err = Launch(context.Background(), Config{AllowInternal: []string{"127.0.0.1"}})
		if shared.err == nil {
			shared.browser.watch = 200 * time.Millisecond
		}
	})
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	return shared.browser
}

// variant returns the shared process with other settings. It is not closed.
func variant(t *testing.T, maxPixels int, watch time.Duration) *Browser {
	b := testBrowser(t)
	v := &Browser{config: b.config, policy: b.policy, proxy: b.proxy, version: b.version, agent: b.agent, ctx: b.ctx, watch: watch, shot: b.shot}
	v.config.MaxPixels = maxPixels
	return v
}

// ownBrowser returns a process for one test.
func ownBrowser(t *testing.T, ctx context.Context, c Config) *Browser {
	t.Helper()
	needChromium(t)
	processes <- struct{}{}
	b, err := Launch(ctx, c)
	if err != nil {
		<-processes
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close(); <-processes })
	return b
}

// site serves pages by path. A page whose key ends in .css is a stylesheet.
func site(t *testing.T, pages map[string]string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".css") {
			w.Header().Set("Content-Type", "text/css")
		} else {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	return s.URL
}

func quick() model.Options {
	o := model.DefaultOptions()
	o.WaitUntil = "load"
	o.WaitExtra = 0
	o.Scroll = false
	o.Viewport = model.Viewport{Name: "test", Width: 800, Height: 600, DPR: 1}
	return o
}

func open(t *testing.T, b *Browser, url string, o model.Options, cred model.Credentials) *Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	s, err := b.Open(ctx, url, o, cred)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func capturePage(t *testing.T, s *Session) (*model.Page, *image.NRGBA) {
	t.Helper()
	p, img, err := s.Capture(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return p, img
}

func openHTML(t *testing.T, html string, o model.Options) *Session {
	t.Helper()
	return open(t, testBrowser(t), site(t, map[string]string{"/": html})+"/", o, model.Credentials{})
}

func find(t *testing.T, p *model.Page, match func(*model.Node) bool) *model.Node {
	t.Helper()
	for i := range p.Nodes {
		if match(&p.Nodes[i]) {
			return &p.Nodes[i]
		}
	}
	t.Fatal("node not found")
	return nil
}

func byID(t *testing.T, p *model.Page, id string) *model.Node {
	t.Helper()
	return find(t, p, func(n *model.Node) bool { return n.Kind == model.KindElement && n.Attrs["id"] == id })
}
