package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/store"
)

func TestRemediations(t *testing.T) {
	const body = `{"reference":"https://reference.example/?token=abcdefgh","target":"https://target.example/","pages":["/a"],"viewports":[{"width":800,"height":600}]}`
	hold, asked := make(chan struct{}), make(chan remediate.Request, 5)
	r := newRig(t, func(c *Config) {
		c.Remediate = func(ctx context.Context, q remediate.Request) (*remediate.Log, error) {
			asked <- q
			q.Progress("loading the pages")
			select {
			case <-hold:
				return &remediate.Log{Improved: true, CSS: ".a{}"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	})
	wait := func(id string, done func(remediation) bool) remediation {
		t.Helper()
		for range 500 {
			if got := decode[remediation](t, r.want(200, r.do("GET", "/api/remediations/"+id, ""))); done(got) {
				return got
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timeout")
		return remediation{}
	}
	finished := func(r remediation) bool { return r.Status.Finished() }

	first := r.want(202, r.do("POST", "/api/remediations", body))
	if strings.Contains(first.Body.String(), "abcdefgh") {
		t.Error("the secret of the URL is shown")
	}
	id := decode[remediation](t, first).ID
	if q := <-asked; len(q.Pages) != 1 || q.Viewports[0].Name != "800x600" {
		t.Errorf("%+v", q)
	}
	wait(id, func(r remediation) bool { return r.Stage == "loading the pages" })
	r.want(http.StatusConflict, r.do("GET", "/api/remediations/"+id+"/export?format=css", ""))
	if got := decode[remediation](t, r.want(200, r.do("POST", "/api/remediations/"+id+"/cancel", "{}"))); got.Status != store.Cancelled {
		t.Errorf("%+v", got)
	}

	close(hold)
	id = decode[remediation](t, r.want(202, r.do("POST", "/api/remediations", body))).ID
	if got := wait(id, finished); got.Status != store.Done || got.Result == nil || got.Result.CSS != ".a{}" {
		t.Errorf("%+v", got)
	}
	if w := r.want(200, r.do("GET", "/api/remediations/"+id+"/export?format=css", "")); w.Body.String() != ".a{}" {
		t.Error(w.Body)
	}
	r.want(200, r.do("GET", "/api/remediations/"+id+"/export?format=json", ""))
	r.want(400, r.do("GET", "/api/remediations/"+id+"/export?format=x", ""))
	r.want(404, r.do("GET", "/api/remediations/none", ""))
	r.want(200, r.do("GET", "/api/remediations", ""))
	r.want(403, r.do("POST", "/api/remediations", strings.Replace(body, `"pages"`, `"options":{"allowInternal":["localhost:1"]},"pages"`, 1)))
	r.want(400, r.do("POST", "/api/remediations", strings.Replace(body, `"/a"`, `"//other.example"`, 1)))
}
