package stepup

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixturePage = `<!doctype html><html><head><title>Step-up fixture</title></head><body>
<button id="start">Start synthetic step-up</button><button id="lease">Explicit mock lease</button>
<button id="mock">Synthetic counter</button><button id="logout">Logout</button><output id="status"></output>
<script>
const sc={Host:"fixture-host",Engine:"codex",Profile:"fixture-profile",Thread:"fixture-thread"};
let lease;
async function call(path,body){const r=await fetch(path,{method:"POST",credentials:"same-origin",headers:{"Content-Type":"application/json","X-JJRemote-Stepup":"1"},body:JSON.stringify(body)});document.querySelector("#status").textContent=String(r.status);return r}
document.querySelector("#start").onclick=async()=>{const r=await call("/start",sc);if(r.ok)location.assign((await r.json()).authorizationURL)};
document.querySelector("#lease").onclick=async()=>{const r=await call("/lease",sc);if(r.ok)lease=await r.json()};
document.querySelector("#mock").onclick=()=>call("/mock",{Scope:sc,Lease:lease?.lease||"",Fence:lease?.fence||0});
document.querySelector("#logout").onclick=()=>call("/logout",{});
</script></body></html>`

func TestChromiumSyntheticStepup(t *testing.T) {
	if os.Getenv("JJREMOTE_STEPUP_BROWSER") != "1" {
		t.Skip("explicit optional disposable Chromium fixture")
	}
	e := setup(t)
	e.browserPage = true
	var state string
	e.issuer.browserAuth = func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize":
			q := r.URL.Query()
			if q.Get("redirect_uri") != e.gateway.URL+"/callback" || q.Get("client_id") != "fixture-client" || q.Get("prompt") != "login" || q.Get("max_age") != "0" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("nonce") == "" {
				http.Error(w, "fixture invalid", 403)
				return
			}
			e.issuer.mu.Lock()
			e.issuer.nonce = q.Get("nonce")
			e.issuer.challenge = q.Get("code_challenge")
			state = q.Get("state")
			e.issuer.mu.Unlock()
			w.Header().Set("Content-Type", "text/html")
			// Explicit simulated reauthentication, no real passkey or credentials.
			_ = template.Must(template.New("fixture").Parse(`<html><body><form action="/confirm" method="post"><button id="confirm">Simulate fresh passkey</button></form></body></html>`)).Execute(w, nil)
		case "/confirm":
			if r.Method != "POST" || r.Header.Get("Origin") != e.issuer.srv.URL {
				http.Error(w, "fixture invalid", 403)
				return
			}
			e.advance(2 * time.Second)
			e.issuer.mu.Lock()
			callbackState := state
			state = ""
			e.issuer.mu.Unlock()
			if callbackState == "" {
				http.Error(w, "fixture invalid", 403)
				return
			}
			http.Redirect(w, r, e.gateway.URL+"/callback?code=fixture-code&state="+url.QueryEscape(callbackState), 303)
		}
	}
	pin := sha256.Sum256(e.gateway.Certificate().RawSubjectPublicKeyInfo)
	pin2 := sha256.Sum256(e.issuer.srv.Certificate().RawSubjectPublicKeyInfo)
	pins := base64.StdEncoding.EncodeToString(pin[:])
	if pin2 != pin {
		pins += "," + base64.StdEncoding.EncodeToString(pin2[:])
	}
	script, err := filepath.Abs("../../web/tests/stepup-browser-fixture.mjs")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", script, e.gateway.URL, e.issuer.srv.URL, pins)
	// The script launches a new browser, pins only fixture certificates and
	// restricts all page requests to exact localhost fixture origins.
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Chromium fixture failed: %s", strings.TrimSpace(string(out)))
	}
	t.Log(strings.TrimSpace(string(out)))
	if e.s.mockWrites != 1 || len(e.s.leases) != 0 || len(e.s.sessions) != 0 {
		t.Fatal("browser fixture state mismatch")
	}
}
